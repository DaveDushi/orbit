package host

// upload.go: files an agent puts into a page's file field (browser_upload on the cloud browser). Orbit checks the
// files and asks the driver first, then sends each file of the batch (PUT …/uploads/{batch}/{index}); it goes to
// <run>/uploads/<batch>/<index>/<name>, which the sandbox sees read-only as /uploads. The page reads a chosen file
// when it sends the form, maybe minutes later, so a batch stays for uploadLife or until the browser stops (the run
// folder goes, and it is never in the sealed profile). The step sets the files with DevTools
// (DOM.setFileInputFiles): on the marked <input type=file> (also a hidden one), on the input of the file chooser that
// a click on the page's own upload button opens (Page.setInterceptFileChooserDialog, so no dialog shows), on the
// field near that button, or as a drop on a drag and drop zone (putFiles).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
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
	chooserWait     = 3 * time.Second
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

// uploadStep puts the batch's files into the file field ref. A field that takes one file gets them one after the
// other (the page settles after each: most such sites upload a file as soon as it is chosen); the driver's one yes
// covers the batch.
func (b *Browser) uploadStep(ctx context.Context, t *tab, step Step) StepResult {
	paths, names := b.batchFiles(str(step.Args, "batch"))
	if len(paths) == 0 {
		return failed("The files did not reach the cloud browser. Try again.")
	}
	ref := str(step.Args, "ref")
	done, rounds := 0, 0
	var answer map[string]any
	site := b.pageSite(ctx, t)
	partial := func(reason string) StepResult {
		result := b.uploaded(ctx, t, step, answer, names[:done], rounds > 1)
		result.Text += fmt.Sprintf(" The other %d file(s) did not go in (%s): call browser_upload again with them.",
			len(paths)-done, reason)
		return result
	}
	for done < len(paths) {
		if done > 0 {
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 15*time.Second {
				return partial("the step ran out of time")
			}
			b.settle(ctx, t)
			b.quiet(ctx, t, 5*time.Second)
			// the driver said yes for the files on this site only
			if b.pageSite(ctx, t) != site {
				return partial("the page left " + site)
			}
		}
		n, at, problem := b.putFiles(ctx, t, ref, paths[done:])
		if problem != nil {
			if done == 0 {
				return *problem
			}
			return partial(problem.Detail)
		}
		done += n
		rounds++
		if at != nil {
			answer = at
		}
	}
	return b.uploaded(ctx, t, step, answer, names, rounds > 1)
}

// pageSite is the host of the tab's page.
func (b *Browser) pageSite(ctx context.Context, t *tab) string {
	info, err := b.op(ctx, t, "info", nil)
	if err != nil {
		return ""
	}
	parsed, err := url.Parse(str(info, "url"))
	if err != nil {
		return ""
	}
	return parsed.Host
}

// putFiles puts the first of paths (all of them, or one for a field that takes one) into the file field behind
// ref, and says how many went in:
//   - ref is an <input type=file> (also a hidden one, or one in a frame or a shadow root): DevTools sets its files,
//     and the page gets input and change events;
//   - ref is another element (the page's upload button, a label, a clickable text): a trusted click with the file
//     chooser caught, the files on the chooser's field (also a field the click only made);
//   - no chooser opened: the file field near ref (agent.js uploadField; the click may have added it);
//   - no field at all: a drop of the files on ref, for a drag and drop zone.
func (b *Browser) putFiles(ctx context.Context, t *tab, ref string, paths []string) (int, map[string]any, *StepResult) {
	marked, problem := b.markUpload(ctx, t, ref)
	if problem != nil {
		return 0, nil, problem
	}
	if marked != nil && marked["trigger"] != true {
		n, problem := b.setFiles(ctx, t, marked, paths)
		return n, nil, problem
	}
	n, located, problem := b.chooserFiles(ctx, t, ref, paths)
	if problem != nil || n > 0 {
		return n, located, problem
	}
	if marked, problem = b.markUpload(ctx, t, ref); problem != nil {
		return 0, nil, problem
	}
	if marked != nil {
		n, problem := b.setFiles(ctx, t, marked, paths)
		return n, located, problem
	}
	return b.dropFiles(ctx, t, ref, paths)
}

// markUpload is agent.js mark_upload: the file field behind ref, or nil when there is none.
func (b *Browser) markUpload(ctx context.Context, t *tab, ref string) (map[string]any, *StepResult) {
	marked, err := b.op(ctx, t, "mark_upload", map[string]any{"ref": ref})
	if err != nil {
		result := failed(err.Error() + b.diagnosis(t))
		return nil, &result
	}
	if problem := str(marked, "error"); problem != "" {
		if strings.Contains(problem, "not a file field") {
			return nil, nil
		}
		result := failed(problem)
		return nil, &result
	}
	return marked, nil
}

// setFiles puts paths into the field mark_upload kept (one file when it takes one).
func (b *Browser) setFiles(ctx context.Context, t *tab, marked map[string]any, paths []string) (int, *StepResult) {
	n := len(paths)
	if marked["multiple"] != true {
		n = 1
	}
	field, problem := b.pageObject(ctx, t, "(() => { const f = window[Symbol.for('orbit.agent.upload')]; delete "+
		"window[Symbol.for('orbit.agent.upload')]; return f && f.isConnected ? f : null })()")
	if problem != nil {
		return 0, problem
	}
	if err := b.cdp.call(ctx, t.session, "DOM.setFileInputFiles", map[string]any{"files": paths[:n],
		"objectId": field}, nil); err != nil {
		result := failed("The files could not be put into the field: " + err.Error())
		return 0, &result
	}
	return n, nil
}

// pageObject evaluates expression in the page: the remote object id of the element it returns.
func (b *Browser) pageObject(ctx context.Context, t *tab, expression string) (string, *StepResult) {
	var found struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := b.cdp.call(ctx, t.session, "Runtime.evaluate", map[string]any{"expression": expression}, &found); err != nil ||
		found.Result.ObjectID == "" {
		result := failed("The file field is gone (the page changed): take a new snapshot.")
		return "", &result
	}
	return found.Result.ObjectID, nil
}

// chooserFiles clicks a page control (an upload button) with the file chooser caught, and sets the files on the
// chooser's field. No chooser: 0 files and no problem.
func (b *Browser) chooserFiles(ctx context.Context, t *tab, ref string, paths []string) (int, map[string]any,
	*StepResult) {
	fail := func(text string) (int, map[string]any, *StepResult) {
		result := failed(text)
		return 0, nil, &result
	}
	located, err := b.op(ctx, t, "locate", map[string]any{"ref": ref})
	if err != nil {
		return fail(err.Error() + b.diagnosis(t))
	}
	if problem := str(located, "error"); problem != "" {
		return fail(problem)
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
		return fail(err.Error())
	}
	x, _ := num(located, "x")
	y, _ := num(located, "y")
	if err := b.click(ctx, t, x, y, 1); err != nil {
		return fail(err.Error())
	}
	var opened chooserEvent
	select {
	case opened = <-chooser:
	case <-time.After(chooserWait):
		return 0, located, nil
	case <-ctx.Done():
		return fail("The call ended.")
	}
	if opened.BackendNodeID == 0 {
		return fail("The page's file chooser has no file field the browser can fill.")
	}
	n := len(paths)
	if opened.Mode != "selectMultiple" {
		n = 1
	}
	if err := b.cdp.call(ctx, t.session, "DOM.setFileInputFiles", map[string]any{"files": paths[:n],
		"backendNodeId": opened.BackendNodeID}, nil); err != nil {
		return fail("The files could not be put into the field: " + err.Error())
	}
	return n, located, nil
}

// dropFiles drops the files on ref (agent.js drop): a holder field of the host's gets them first, so the page's
// drop event carries real files.
func (b *Browser) dropFiles(ctx context.Context, t *tab, ref string, paths []string) (int, map[string]any,
	*StepResult) {
	holder, problem := b.pageObject(ctx, t, "(() => { const i = document.createElement('input'); i.type = 'file'; "+
		"i.multiple = true; window[Symbol.for('orbit.agent.drop')] = i; return i })()")
	if problem != nil {
		return 0, nil, problem
	}
	if err := b.cdp.call(ctx, t.session, "DOM.setFileInputFiles", map[string]any{"files": paths, "objectId": holder},
		nil); err != nil {
		result := failed("The files could not be prepared for the drop: " + err.Error())
		return 0, nil, &result
	}
	dropped, err := b.op(ctx, t, "drop", map[string]any{"ref": ref})
	if err != nil {
		result := failed(err.Error() + b.diagnosis(t))
		return 0, nil, &result
	}
	if problem := str(dropped, "error"); problem != "" {
		if problem != "not a drop zone" {
			result := failed(problem)
			return 0, nil, &result
		}
		result := refused("That ref is not a file field, a click on it opened no file chooser, no file field is " +
			"near it, and it takes no dropped files. Take a new snapshot: give the ref of a file-field (hidden " +
			"ones are listed too) or of the page's upload button.")
		return 0, nil, &result
	}
	return len(paths), dropped, nil
}

// quiet waits until the page loaded nothing new for 500 ms (agent.js wait, state idle), at most max.
func (b *Browser) quiet(ctx context.Context, t *tab, max time.Duration) {
	end := time.Now().Add(max)
	for time.Now().Before(end) {
		answer, err := b.op(ctx, t, "wait", map[string]any{"state": "idle"})
		if err != nil || answer["met"] == true {
			return
		}
		select {
		case <-time.After(250 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
}

func (b *Browser) uploaded(ctx context.Context, t *tab, step Step, answer map[string]any, names []string,
	oneByOne bool) StepResult {
	result := b.after(ctx, t, step, answer)
	shown := names
	if len(shown) > 10 {
		shown = append(slices.Clone(names[:10]), fmt.Sprintf("and %d more", len(names)-10))
	}
	result.Text = fmt.Sprintf("The file field now has %d file(s): %s. Most sites upload them now or when the form "+
		"is sent: watch the page (browser_wait_for, browser_snapshot), then send the form if the task needs it.",
		len(names), strings.Join(shown, ", "))
	if oneByOne {
		result.Text += " The field takes one file, so they went in one after the other (the page settled after " +
			"each). If the page shows only the last one, it uploads only when the form is sent: then send the form " +
			"after each file instead."
	}
	return result
}
