package agent

// browser_upload.go: the files of browser_upload. On the desktop app (Windows) one file per call: the driver picks it
// on the PC, or a Drive file goes as a short download link (the app downloads it after the driver's yes). On the cloud
// browser a batch of up to maxUploadFiles: Drive files the driver may read (file_ids), or files of the run's /work
// that the sidecar staged here first (POST …/agent-tools/browser/files, a token per file). The cloud step asks the
// driver once per batch (an approval card with the names, the total size and the site; "Always allow" is per agent
// and site), then copies the files to the driver's browser on the host and sets them on the page's file field.
// Only the driver's own Drive access counts, and the files never leave this server except to the host.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// maxUploadBytes: one file an agent uploads to a site (the desktop downloads it first); a batch on the cloud
	// browser at most maxUploadFiles files and maxUploadBatchBytes (the host checks the same).
	maxUploadBytes      = 50 << 20
	maxUploadFiles      = 100
	maxUploadBatchBytes = 500 << 20
	// staged /work files: kept stageLife, at most maxStagedBytes per driver and maxAllStagedBytes on this server
	stageLife         = 30 * time.Minute
	maxStagedBytes    = 600 << 20
	maxAllStagedBytes = 2 << 30
)

// blockedUploadTypes are programs and scripts: an agent never uploads them to a site.
var blockedUploadTypes = []string{".exe", ".msi", ".msix", ".appx", ".bat", ".cmd", ".com", ".scr", ".pif", ".cpl",
	".ps1", ".psm1", ".vbs", ".vbe", ".js", ".jse", ".wsf", ".wsh", ".hta", ".msc", ".jar", ".dll", ".sys", ".lnk",
	".reg", ".apk", ".dmg", ".pkg", ".app", ".sh", ".deb", ".rpm"}

// CloudUpload is one file of a cloud upload: its name and size, and how to read it.
type CloudUpload struct {
	Name string
	Size int64
	// Key names the file in the approval (a Drive id, or the /work file's name and size).
	Key  string
	Open func(ctx context.Context) (io.ReadCloser, error)
}

// uploadProblem: why a file cannot go to a site, or "".
func uploadProblem(name string, size int64) string {
	if size > maxUploadBytes {
		return name + " is larger than 50 MB."
	}
	if slices.Contains(blockedUploadTypes, strings.ToLower(filepath.Ext(name))) {
		return name + " is a program or script: agents never upload those."
	}
	return ""
}

// browserUploadFile is the desktop's Drive file: one file the driver may read, signed for a short time (file_url,
// file_name). The desktop downloads it after the driver's yes.
func (s *Service) browserUploadFile(ctx context.Context, driver *Driver, args map[string]any) (string, error) {
	ids, _ := args["file_ids"].([]string)
	delete(args, "file_ids")
	if args["source"] == "work" || len(ids) != 1 {
		return "The driver's desktop app takes one Drive file per browser_upload (file_id); files from /work go " +
			"only to the cloud browser.", nil
	}
	if s.drive == nil {
		return "Orbit Drive is not available on this server.", nil
	}
	nodeID, _ := id.Parse(ids[0])
	detail, err := s.drive.Repository().Node(ctx, driver.WorkspaceID, driver.UserID, nodeID)
	if err != nil {
		return drive.FailureText(err), nil
	}
	if detail.Node.Kind != drive.File {
		return "That is a folder, not a file.", nil
	}
	if detail.Node.Size != nil && *detail.Node.Size > maxUploadBytes {
		return "The file is larger than 50 MB.", nil
	}
	urls, err := s.drive.DownloadURLs(ctx, driver.WorkspaceID, driver.UserID, []id.ID{nodeID}, true)
	if err != nil {
		return drive.FailureText(err), nil
	}
	if len(urls) == 0 {
		return "No such Drive file.", nil
	}
	args["file_url"] = urls[0].URL
	args["file_name"] = detail.Node.Name
	return "", nil
}

// cloudUploads are the batch of a cloud upload: Drive files the driver may read, or the driver's staged /work files.
func (s *Service) cloudUploads(ctx context.Context, driver *Driver, args map[string]any) ([]CloudUpload, string, error) {
	uploads := []CloudUpload{}
	total := int64(0)
	add := func(upload CloudUpload) string {
		if problem := uploadProblem(upload.Name, upload.Size); problem != "" {
			return "Nothing was uploaded: " + problem
		}
		total += upload.Size
		if total > maxUploadBatchBytes {
			return "Nothing was uploaded: the files are larger than 500 MB together. Upload them in smaller batches."
		}
		uploads = append(uploads, upload)
		return ""
	}
	switch args["source"] {
	case "pc":
		return nil, "The cloud browser has no PC to choose a file from: use source drive (file_ids) or work " +
			"(work_paths).", nil
	case "drive":
		if s.drive == nil {
			return nil, "Orbit Drive is not available on this server.", nil
		}
		ids, _ := args["file_ids"].([]string)
		for _, raw := range ids {
			nodeID, _ := id.Parse(raw)
			detail, err := s.drive.Repository().Node(ctx, driver.WorkspaceID, driver.UserID, nodeID)
			if err != nil {
				return nil, "Nothing was uploaded: " + raw + ": " + drive.FailureText(err), nil
			}
			if detail.Node.Kind != drive.File {
				return nil, "Nothing was uploaded: " + detail.Node.Name + " is a folder, not a file.", nil
			}
			size := int64(0)
			if detail.Node.Size != nil {
				size = *detail.Node.Size
			}
			workspace, user := driver.WorkspaceID, driver.UserID
			if problem := add(CloudUpload{Name: detail.Node.Name, Size: size, Key: nodeID.String(),
				Open: func(ctx context.Context) (io.ReadCloser, error) {
					return s.drive.OpenFile(ctx, workspace, user, nodeID)
				}}); problem != "" {
				return nil, problem, nil
			}
		}
	case "work":
		tokens, _ := args["staged"].([]string)
		for _, token := range tokens {
			staged := s.browser.stagedFile(token, driver)
			if staged == nil {
				return nil, "Nothing was uploaded: a /work file was not staged (or its 30 minutes passed). Try again.", nil
			}
			path := staged.path
			if problem := add(CloudUpload{Name: staged.name, Size: staged.size, Key: "work:" + staged.name + ":" +
				fmt.Sprint(staged.size), Open: func(context.Context) (io.ReadCloser, error) {
				return os.Open(path)
			}}); problem != "" {
				return nil, problem, nil
			}
		}
	}
	if len(uploads) == 0 {
		return nil, "Give the files: file_ids (Drive) or work_paths (/work).", nil
	}
	return uploads, "", nil
}

// UploadSummary is the batch as the approval card and the audit row say it: how many, the first names, the size.
func UploadSummary(uploads []CloudUpload) string {
	names := []string{}
	total := int64(0)
	for i, upload := range uploads {
		total += upload.Size
		if i < 5 {
			names = append(names, upload.Name)
		}
	}
	if len(uploads) > 5 {
		names = append(names, fmt.Sprintf("and %d more", len(uploads)-5))
	}
	files := "1 file"
	if len(uploads) != 1 {
		files = fmt.Sprintf("%d files", len(uploads))
	}
	return fmt.Sprintf("%s (%s; %s)", files, strings.Join(names, ", "), sizeText(int(total)))
}

// stagedFile is a /work file the sidecar sent for a browser upload.
type stagedFile struct {
	user, workspace id.ID
	name, path      string
	size            int64
	at              time.Time
}

type uploadStage struct {
	once  sync.Once
	dir   string
	err   error
	files map[string]*stagedFile
}

// dropStaged removes staged files after their upload call: the sidecar stages them again for the next call.
func (r *browserRelay) dropStaged(tokens []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, token := range tokens {
		if file := r.stage.files[token]; file != nil {
			_ = os.Remove(file.path)
			delete(r.stage.files, token)
		}
	}
}

func (r *browserRelay) stagedFile(token string, driver *Driver) *stagedFile {
	r.mu.Lock()
	defer r.mu.Unlock()
	file := r.stage.files[token]
	if file == nil || file.user != driver.UserID || file.workspace != driver.WorkspaceID ||
		time.Since(file.at) > stageLife {
		return nil
	}
	return file
}

// pruneStaged removes expired files; it returns the driver's bytes and all bytes still staged. r.mu is held.
func (r *browserRelay) pruneStaged(user id.ID) (int64, int64) {
	mine, all := int64(0), int64(0)
	for token, file := range r.stage.files {
		if time.Since(file.at) > stageLife {
			_ = os.Remove(file.path)
			delete(r.stage.files, token)
			continue
		}
		all += file.size
		if file.user == user {
			mine += file.size
		}
	}
	return mine, all
}

// stageBrowserFile keeps one /work file for a cloud upload (multipart, part "file"); its answer is the token that
// browser_upload's staged list names. Only the driver's agent session may stage, for the driver's own uploads.
func (s *Service) stageBrowserFile(c *httpx.Ctx) error {
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	if scope := agentctx.Of(c.Context()); scope != nil && scope.Tools != nil && !browserToolAllowed(scope.Tools, "browser_upload") {
		return refusedJSON(c, "This agent's tools do not include browser_upload.")
	}
	reader, err := c.R.MultipartReader()
	if err != nil {
		return refusedJSON(c, "Send the file as multipart form data (part file).")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		return refusedJSON(c, "Send the file as multipart form data (part file).")
	}
	defer part.Close()
	name := strings.TrimSpace(filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/")))
	if name == "" || name == "." || name == "/" || len(name) > 255 || strings.ContainsFunc(name, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) {
		return refusedJSON(c, "The file needs a plain name.")
	}
	if problem := uploadProblem(name, 0); problem != "" {
		return refusedJSON(c, problem)
	}
	relay := s.browser
	relay.stage.once.Do(func() {
		relay.stage.dir, relay.stage.err = os.MkdirTemp("", "orbit-browser-uploads-")
	})
	if relay.stage.err != nil {
		return unavailable(relay.stage.err)
	}
	relay.mu.Lock()
	mine, all := relay.pruneStaged(driver.UserID)
	relay.mu.Unlock()
	if mine+maxUploadBytes > maxStagedBytes || all+maxUploadBytes > maxAllStagedBytes {
		return refusedJSON(c, "Too many files wait for an upload now; try again in a few minutes.")
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	token := hex.EncodeToString(raw)
	path := filepath.Join(relay.stage.dir, token)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return unavailable(err)
	}
	size, err := io.Copy(file, io.LimitReader(part, maxUploadBytes+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil || size > maxUploadBytes {
		_ = os.Remove(path)
		if err == nil {
			return refusedJSON(c, name+" is larger than 50 MB.")
		}
		return refusedJSON(c, "The file did not arrive whole.")
	}
	relay.mu.Lock()
	relay.stage.files[token] = &stagedFile{user: driver.UserID, workspace: driver.WorkspaceID, name: name, path: path,
		size: size, at: time.Now()}
	relay.mu.Unlock()
	return c.OK(map[string]any{"status": "ok", "token": token, "name": name, "size": size})
}
