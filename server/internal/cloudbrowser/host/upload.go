package host

// upload.go: files an agent puts into a page's file field (browser_upload on the cloud browser). Orbit checks the
// files and asks the driver first, then sends each file of the batch (PUT …/uploads/{batch}/{index}); it goes to
// <run>/uploads/<batch>/<index>/<name>, which the sandbox sees read-only as /uploads. The page reads a chosen file
// when it sends the form, maybe minutes later, so a batch stays for uploadLife or until the browser stops (the run
// folder goes, and it is never in the sealed profile). The step sets the files with DevTools
// (DOM.setFileInputFiles): on the marked <input type=file>, or on the input of the file chooser that a click on the
// page's own upload button opens (Page.setInterceptFileChooserDialog, so no dialog shows).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxUploadBytes is one file at most, MaxBatchBytes and MaxBatchFiles one batch (Orbit checks the same).
	MaxUploadBytes = 50 << 20
	MaxBatchBytes  = 500 << 20
	MaxBatchFiles  = 100
	// maxUploadsBytes: all batches of a browser; older ones go first
	maxUploadsBytes = 1 << 30
	uploadLife      = time.Hour
	chooserWait     = 5 * time.Second
)

var batchPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

var errBadUpload = errors.New("bad upload")

// chooserEvent is Page.fileChooserOpened.
type chooserEvent struct {
	Mode          string `json:"mode"`
	BackendNodeID int64  `json:"backendNodeId"`
}

func (b *Browser) uploadsDir() string { return filepath.Join(b.dir, "uploads") }

// SaveUpload keeps one file of a batch. It refuses a file over MaxUploadBytes and a batch over its limits; old
// batches go first (older than uploadLife, then the oldest while all are over maxUploadsBytes).
func (b *Browser) SaveUpload(batch string, index int, name string, body io.Reader) error {
	if !batchPattern.MatchString(batch) || index < 0 || index >= MaxBatchFiles {
		return errBadUpload
	}
	b.uploadMu.Lock()
	defer b.uploadMu.Unlock()
	b.pruneUploads(batch)
	dir := filepath.Join(b.uploadsDir(), batch, fmt.Sprintf("%03d", index))
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_, batchBytes := dirUsage(filepath.Join(b.uploadsDir(), batch))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, safeFileName(name))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	limit := min(int64(MaxUploadBytes), MaxBatchBytes-batchBytes)
	written, err := io.Copy(file, io.LimitReader(body, limit+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && written > limit {
		err = errors.New("the file is larger than 50 MB, or the batch larger than 500 MB")
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return err
	}
	return nil
}

// pruneUploads removes batches older than uploadLife, then the oldest ones while all are over maxUploadsBytes
// (never keep, the batch being written).
func (b *Browser) pruneUploads(keep string) {
	entries, err := os.ReadDir(b.uploadsDir())
	if err != nil {
		return
	}
	type batch struct {
		path  string
		at    time.Time
		bytes int64
	}
	batches := []batch{}
	total := int64(0)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !entry.IsDir() || entry.Name() == keep {
			continue
		}
		path := filepath.Join(b.uploadsDir(), entry.Name())
		if time.Since(info.ModTime()) > uploadLife {
			_ = os.RemoveAll(path)
			continue
		}
		_, bytes := dirUsage(path)
		total += bytes
		batches = append(batches, batch{path, info.ModTime(), bytes})
	}
	slices.SortFunc(batches, func(a, b batch) int { return a.at.Compare(b.at) })
	for _, old := range batches {
		if total <= maxUploadsBytes-MaxBatchBytes {
			return
		}
		_ = os.RemoveAll(old.path)
		total -= old.bytes
	}
}

// dirUsage is the regular files under dir: how many and their bytes.
func dirUsage(dir string) (int, int64) {
	count, bytes := 0, int64(0)
	_ = filepath.WalkDir(dir, func(_ string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				count++
				bytes += info.Size()
			}
		}
		return nil
	})
	return count, bytes
}

// batchFiles are a batch's files in order: their paths inside the sandbox and their names.
func (b *Browser) batchFiles(batch string) ([]string, []string) {
	if !batchPattern.MatchString(batch) {
		return nil, nil
	}
	b.uploadMu.Lock()
	defer b.uploadMu.Unlock()
	entries, err := os.ReadDir(filepath.Join(b.uploadsDir(), batch))
	if err != nil {
		return nil, nil
	}
	paths, names := []string{}, []string{}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil || !entry.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(b.uploadsDir(), batch, entry.Name()))
		if err != nil || len(files) != 1 || !files[0].Type().IsRegular() {
			continue
		}
		paths = append(paths, "/uploads/"+batch+"/"+entry.Name()+"/"+files[0].Name())
		names = append(names, files[0].Name())
	}
	return paths, names
}

// uploadStep puts the batch's files into the file field ref: an <input type=file>, or a page control that opens
// the file chooser.
func (b *Browser) uploadStep(ctx context.Context, t *tab, step Step) StepResult {
	paths, names := b.batchFiles(str(step.Args, "batch"))
	if len(paths) == 0 {
		return failed("The files did not reach the cloud browser. Try again.")
	}
	ref := str(step.Args, "ref")
	single := func() StepResult {
		return refused(fmt.Sprintf("That file field takes one file, and you gave %d: upload them one call at a time "+
			"(the driver's yes for this site may cover the next ones), or find a field that takes several.", len(paths)))
	}
	marked, err := b.op(ctx, t, "mark_upload", map[string]any{"ref": ref})
	if err != nil {
		return failed(err.Error() + b.diagnosis(t))
	}
	if problem := str(marked, "error"); problem != "" {
		if !strings.Contains(problem, "not a file field") {
			return failed(problem)
		}
		return b.uploadByChooser(ctx, t, step, ref, paths, names, single)
	}
	if marked["multiple"] != true && len(paths) > 1 {
		return single()
	}
	selector, _ := json.Marshal(`[data-orbit-upload="` + str(marked, "token") + `"]`)
	var found struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := b.cdp.call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": "document.querySelector(" +
		string(selector) + ")"}, &found); err != nil || found.Result.ObjectID == "" {
		return failed("The file field is gone (the page changed): take a new snapshot.")
	}
	if err := b.cdp.call(ctx, t.session, "DOM.setFileInputFiles", map[string]any{"files": paths,
		"objectId": found.Result.ObjectID}, nil); err != nil {
		return failed("The files could not be put into the field: " + err.Error())
	}
	return b.uploaded(ctx, t, step, nil, names)
}

// uploadByChooser clicks a page control (an upload button) with the file chooser caught, and sets the files on the
// chooser's input.
func (b *Browser) uploadByChooser(ctx context.Context, t *tab, step Step, ref string, paths, names []string,
	single func() StepResult) StepResult {
	located, err := b.op(ctx, t, "locate", map[string]any{"ref": ref})
	if err != nil {
		return failed(err.Error() + b.diagnosis(t))
	}
	if problem := str(located, "error"); problem != "" {
		return failed(problem)
	}
	chooser := make(chan chooserEvent, 1)
	b.mu.Lock()
	b.chooser = chooser
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.chooser = nil
		b.mu.Unlock()
		off, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = b.cdp.call(off, t.session, "Page.setInterceptFileChooserDialog", map[string]any{"enabled": false}, nil)
		cancel()
	}()
	if err := b.cdp.call(ctx, t.session, "Page.setInterceptFileChooserDialog", map[string]any{"enabled": true},
		nil); err != nil {
		return failed(err.Error())
	}
	x, _ := num(located, "x")
	y, _ := num(located, "y")
	if err := b.click(ctx, t, x, y, 1); err != nil {
		return failed(err.Error())
	}
	var opened chooserEvent
	select {
	case opened = <-chooser:
	case <-time.After(chooserWait):
		return refused("That ref is not a file field, and a click on it opened no file chooser: give the ref of " +
			"the page's file field (<input type=file>) or of its upload button.")
	case <-ctx.Done():
		return failed("The call ended.")
	}
	if opened.Mode != "selectMultiple" && len(paths) > 1 {
		return single()
	}
	if opened.BackendNodeID == 0 {
		return failed("The page's file chooser has no file field the browser can fill.")
	}
	if err := b.cdp.call(ctx, t.session, "DOM.setFileInputFiles", map[string]any{"files": paths,
		"backendNodeId": opened.BackendNodeID}, nil); err != nil {
		return failed("The files could not be put into the field: " + err.Error())
	}
	return b.uploaded(ctx, t, step, located, names)
}

func (b *Browser) uploaded(ctx context.Context, t *tab, step Step, answer map[string]any, names []string) StepResult {
	result := b.after(ctx, t, step, answer)
	shown := names
	if len(shown) > 10 {
		shown = append(slices.Clone(names[:10]), fmt.Sprintf("and %d more", len(names)-10))
	}
	result.Text = fmt.Sprintf("The file field now has %d file(s): %s. Most sites upload them now or when the form "+
		"is sent: watch the page (browser_wait_for, browser_snapshot), then send the form if the task needs it.",
		len(names), strings.Join(shown, ", "))
	return result
}
