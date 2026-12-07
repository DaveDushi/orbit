package previews

// convert.go: the converters (previews/convert.rs): ffprobe and ffmpeg for videos, LibreOffice for office files.
// Every tool runs at the lowest CPU priority (nice -n 19) with a time limit, and is killed when the job stops.
// LibreOffice also runs without network (a user and network namespace), with its own HOME and profile in the
// job's directory, and with an address-space limit.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// formats are the container formats ffmpeg may open: a file that is really a playlist (HLS, concat) is refused,
	// so a video can make ffmpeg fetch nothing but its own bytes.
	formats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,ogg,mpegts,flv,mpeg"
	// protocols are for a local file and for a Drive file's presigned URL.
	protocols     = "file,http,https,tcp,tls"
	maxVideoSide  = 1920
	maxPosterSide = 1280
	probeTimeout  = 60 * time.Second
	posterTimeout = 120 * time.Second
	// errorTail is the end of a tool's error output kept for the log.
	errorTail = 400
)

// ToolError is why a converter did not make its file.
type ToolError struct {
	// Kind: missing (the tool is not installed), failed, timed_out, cancelled, io.
	Kind   string
	Detail string
	Err    error
}

func (e *ToolError) Error() string {
	switch e.Kind {
	case "missing":
		return e.Detail + " is not installed"
	case "timed_out":
		return "the converter took too long"
	case "cancelled":
		return "the job stopped"
	case "io":
		return e.Err.Error()
	}
	return "the converter failed: " + e.Detail
}

func failed(detail string) *ToolError { return &ToolError{Kind: "failed", Detail: detail} }

// VideoFacts is what ffprobe found in a video.
type VideoFacts struct {
	DurationSeconds *float64
	VideoCodec      *string
	PixelFormat     *string
	AudioCodec      *string
}

// RemuxVideo: browsers play H.264 in 8-bit 4:2:0 everywhere: such a video is only copied into an MP4.
func (f VideoFacts) RemuxVideo() bool {
	return f.VideoCodec != nil && *f.VideoCodec == "h264" && f.PixelFormat != nil &&
		(*f.PixelFormat == "yuv420p" || *f.PixelFormat == "yuvj420p")
}

func (f VideoFacts) copyAudio() bool { return f.AudioCodec != nil && *f.AudioCodec == "aac" }

// ParseProbe reads ffprobe's JSON. A file without a video stream is not a video.
func ParseProbe(data []byte) (VideoFacts, error) {
	var probe struct {
		Streams []struct {
			CodecType *string `json:"codec_type"`
			CodecName *string `json:"codec_name"`
			PixFmt    *string `json:"pix_fmt"`
		} `json:"streams"`
		Format *struct {
			Duration *string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return VideoFacts{}, failed("unreadable ffprobe output: " + err.Error())
	}
	var facts VideoFacts
	found := false
	for _, stream := range probe.Streams {
		if stream.CodecType != nil && *stream.CodecType == "video" {
			facts.VideoCodec, facts.PixelFormat, found = stream.CodecName, stream.PixFmt, true
			break
		}
	}
	if !found {
		return VideoFacts{}, failed("the file has no video stream")
	}
	for _, stream := range probe.Streams {
		if stream.CodecType != nil && *stream.CodecType == "audio" {
			facts.AudioCodec = stream.CodecName
			break
		}
	}
	if probe.Format != nil && probe.Format.Duration != nil {
		if seconds, err := strconv.ParseFloat(*probe.Format.Duration, 64); err == nil {
			facts.DurationSeconds = &seconds
		}
	}
	return facts, nil
}

func probe(ctx context.Context, settings Settings, input string) (VideoFacts, error) {
	program, err := FindProgram(settings.FFprobe)
	if err != nil {
		return VideoFacts{}, err
	}
	output, err := run(ctx, nice(program, "-v", "error", "-protocol_whitelist", protocols, "-format_whitelist", formats,
		"-show_entries", "stream=codec_type,codec_name,pix_fmt:format=duration", "-of", "json", input), probeTimeout)
	if err != nil {
		return VideoFacts{}, err
	}
	return ParseProbe(output)
}

func scaleFilter(side int) string {
	return fmt.Sprintf(`scale='if(gt(iw\,ih)\,min(%d\,iw)\,-2)':'if(gt(iw\,ih)\,-2\,min(%d\,ih))'`, side, side)
}

// TranscodeArgs are the ffmpeg arguments that make a playable MP4 (H.264 and AAC, +faststart) of input.
func TranscodeArgs(facts VideoFacts, input, output string, threads uint32) []string {
	args := []string{"-nostdin", "-hide_banner", "-nostats", "-loglevel", "error", "-protocol_whitelist", protocols,
		"-format_whitelist", formats, "-i", input, "-map", "0:v:0", "-map", "0:a:0?", "-sn", "-dn"}
	if facts.RemuxVideo() {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p", "-vf",
			scaleFilter(maxVideoSide))
	}
	if facts.copyAudio() {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-b:a", "128k", "-ac", "2")
	}
	return append(args, "-threads", strconv.FormatUint(uint64(threads), 10), "-movflags", "+faststart", "-f", "mp4",
		"-y", output)
}

func transcode(ctx context.Context, settings Settings, facts VideoFacts, input, output string) error {
	program, err := FindProgram(settings.FFmpeg)
	if err != nil {
		return err
	}
	_, err = run(ctx, nice(program, TranscodeArgs(facts, input, output, settings.FFmpegThreads)...),
		settings.VideoTimeout)
	return err
}

// poster is a JPEG frame of the video, one second in (or at half of a shorter video).
func poster(ctx context.Context, settings Settings, input string, durationSeconds *float64, output string) error {
	program, err := FindProgram(settings.FFmpeg)
	if err != nil {
		return err
	}
	at := 1.0
	if durationSeconds != nil {
		at = min(*durationSeconds/2, 1.0)
	}
	if _, err := run(ctx, nice(program, "-nostdin", "-hide_banner", "-nostats", "-loglevel", "error",
		"-protocol_whitelist", protocols, "-format_whitelist", formats, "-ss", strconv.FormatFloat(at, 'f', 3, 64),
		"-i", input, "-frames:v", "1", "-vf", scaleFilter(maxPosterSide), "-q:v", "4", "-f", "image2", "-c:v",
		"mjpeg", "-threads", "1", "-y", output), posterTimeout); err != nil {
		return err
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 {
		return failed("no frame for a poster")
	}
	return nil
}

// DocumentCommand is the command that converts input (in directory) to directory/out/<stem>.pdf.
func DocumentCommand(ctx context.Context, settings Settings, soffice, directory, input string) *exec.Cmd {
	var args []string
	program := "timeout"
	if settings.Sandbox {
		program = "unshare"
		args = append(args, "--user", "--map-root-user", "--net", "--", "timeout")
	}
	seconds := max(int64(settings.DocumentTimeout/time.Second), 1)
	args = append(args, "--kill-after=10", strconv.FormatInt(seconds, 10), "prlimit",
		"--as="+strconv.FormatUint(settings.DocumentMemoryBytes, 10), "--", "nice", "-n", "19", soffice,
		"--headless", "--invisible", "--norestore", "--nologo", "--nodefault", "--nolockcheck",
		"-env:UserInstallation=file://"+filepath.Join(directory, "profile"))
	if filepath.Ext(input) == ".tsv" {
		// Tab separated, double quotes, UTF-8, from line 1.
		args = append(args, "--infilter=CSV:9,34,76,1")
	}
	args = append(args, "--convert-to", "pdf", "--outdir", filepath.Join(directory, "out"), input)
	command := exec.CommandContext(ctx, program, args...)
	command.Dir = directory
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + filepath.Join(directory, "home"),
		"TMPDIR=" + filepath.Join(directory, "tmp"), "LANG=C.UTF-8"}
	return command
}

// documentToPDF converts an office file to PDF with LibreOffice and returns the PDF's path.
func documentToPDF(ctx context.Context, settings Settings, directory, input string) (string, error) {
	soffice, err := FindProgram(settings.Soffice)
	if err != nil {
		return "", err
	}
	for _, folder := range []string{"profile", "out", "home", "tmp"} {
		if err := os.MkdirAll(filepath.Join(directory, folder), 0o700); err != nil {
			return "", &ToolError{Kind: "io", Err: err}
		}
	}
	// timeout inside the command stops LibreOffice first; this is the backstop.
	limit := settings.DocumentTimeout + 30*time.Second
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if _, err := runCommand(ctx, runCtx, DocumentCommand(runCtx, settings, soffice, directory, input)); err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	pdf := filepath.Join(directory, "out", stem+".pdf")
	if info, err := os.Stat(pdf); err != nil || info.Size() == 0 {
		return "", failed("LibreOffice wrote no PDF")
	}
	return pdf, nil
}

func nice(program string, args ...string) []string {
	return append([]string{"nice", "-n", "19", program}, args...)
}

// run runs a tool to its end and returns its standard output; a non-zero exit is failed with the end of its error
// output. The tool is killed when the time is up or the job stops.
func run(ctx context.Context, command []string, limit time.Duration) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return runCommand(ctx, runCtx, exec.CommandContext(runCtx, command[0], command[1:]...))
}

func runCommand(jobCtx, runCtx context.Context, command *exec.Cmd) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	command.Stdin = nil
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	switch {
	case jobCtx.Err() != nil:
		return nil, &ToolError{Kind: "cancelled"}
	case runCtx.Err() != nil:
		return nil, &ToolError{Kind: "timed_out"}
	case err == nil:
		return stdout.Bytes(), nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return nil, &ToolError{Kind: "io", Err: err}
	}
	// timeout exits with 124 when the time is up.
	if exit.ExitCode() == 124 {
		return nil, &ToolError{Kind: "timed_out"}
	}
	text := strings.TrimSpace(strings.ToValidUTF8(stderr.String(), "�"))
	if count := utf8.RuneCountInString(text); count > errorTail {
		runes := []rune(text)
		text = string(runes[count-errorTail:])
	}
	if text == "" {
		text = "exit status " + exit.String()
	}
	return nil, failed(text)
}

// FindProgram is the tool's path: as given when it has a /, else found on PATH.
func FindProgram(program string) (string, error) {
	missing := &ToolError{Kind: "missing", Detail: program}
	if strings.Contains(program, "/") {
		if info, err := os.Stat(program); err == nil && info.Mode().IsRegular() {
			return program, nil
		}
		return "", missing
	}
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		candidate := filepath.Join(directory, program)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate, nil
		}
	}
	return "", missing
}
