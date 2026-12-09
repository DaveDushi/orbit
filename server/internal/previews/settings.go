package previews

// settings.go: ORBIT_MEDIA_*, the limits and tools of file previews (previews/settings.rs). The platform config
// ignores the prefix; this file reads it and refuses an unknown key, as the platform does for its own keys.

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const mib = 1024 * 1024

// Settings is what file previews may use on this server.
type Settings struct {
	// TranscodeMaxBytes: videos up to this size get a playable copy (default 2 GiB).
	TranscodeMaxBytes uint64
	// TranscodeMaxSeconds: videos that must be encoded again (not H.264) and are longer get no playable copy
	// (default 20 minutes). An H.264 video is only remuxed, at any length.
	TranscodeMaxSeconds uint64
	// VideoTimeout is the longest a video job may run (default 1 hour).
	VideoTimeout time.Duration
	// DocumentMaxBytes: office files up to this size get a PDF (default 100 MiB).
	DocumentMaxBytes uint64
	// DocumentTimeout is the longest LibreOffice may run for one file (default 120 s).
	DocumentTimeout time.Duration
	// DocumentMemoryBytes is the address space LibreOffice may use (default 3072 MiB).
	DocumentMemoryBytes uint64
	// FFmpegThreads is the threads of one ffmpeg run (default 2).
	FFmpegThreads uint32
	FFmpeg        string
	FFprobe       string
	// Soffice is LibreOffice (default soffice). Without it office files show "preview not available".
	Soffice string
	// Whisper is whisper.cpp's command-line program (default /usr/local/lib/orbit-whisper/whisper-cli, in a folder of
	// its own: it reads every file of its folder at start), which transcribes voice notes, and
	// WhisperModel its model file (default /usr/local/share/orbit/whisper/ggml-base-q5_1.bin). Without either,
	// voice notes get no transcript.
	Whisper      string
	WhisperModel string
	// WhisperThreads is the threads of one transcription (default 2).
	WhisperThreads uint32
	// WhisperTimeout is the longest one transcription may run (default 10 minutes).
	WhisperTimeout time.Duration
	// Sandbox runs LibreOffice in a user and network namespace (unshare), so a document cannot reach the network
	// (ORBIT_MEDIA_SANDBOX: unshare, the default, or none on a host without user namespaces).
	Sandbox bool
}

// DefaultSettings are the settings without ORBIT_MEDIA_* variables.
func DefaultSettings() Settings {
	return Settings{TranscodeMaxBytes: 2048 * mib, TranscodeMaxSeconds: 20 * 60, VideoTimeout: time.Hour,
		DocumentMaxBytes: 100 * mib, DocumentTimeout: 120 * time.Second, DocumentMemoryBytes: 3072 * mib,
		FFmpegThreads: 2, FFmpeg: "ffmpeg", FFprobe: "ffprobe", Soffice: "soffice", Sandbox: true,
		Whisper: "/usr/local/lib/orbit-whisper/whisper-cli", WhisperModel: "/usr/local/share/orbit/whisper/ggml-base-q5_1.bin", WhisperThreads: 2,
		WhisperTimeout: 10 * time.Minute}
}

// SettingsFromEnv reads ORBIT_MEDIA_* from the environment.
func SettingsFromEnv() (Settings, error) {
	vars := map[string]string{}
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok {
			vars[key] = value
		}
	}
	return SettingsFromVars(vars)
}

// SettingsFromVars reads ORBIT_MEDIA_* from vars; an unknown key or a bad value is an error.
func SettingsFromVars(vars map[string]string) (Settings, error) {
	settings := DefaultSettings()
	for key, value := range vars {
		name, ok := strings.CutPrefix(key, "ORBIT_MEDIA_")
		if !ok {
			continue
		}
		number := func() (uint64, error) {
			n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			if err != nil || n == 0 {
				return 0, fmt.Errorf("%s must be a positive whole number", key)
			}
			return n, nil
		}
		var err error
		var n uint64
		switch name {
		case "TRANSCODE_MAX_BYTES":
			settings.TranscodeMaxBytes, err = number()
		case "TRANSCODE_MAX_SECONDS":
			settings.TranscodeMaxSeconds, err = number()
		case "VIDEO_TIMEOUT_SECONDS":
			n, err = number()
			settings.VideoTimeout = time.Duration(n) * time.Second
		case "DOCUMENT_MAX_BYTES":
			settings.DocumentMaxBytes, err = number()
		case "DOCUMENT_TIMEOUT_SECONDS":
			n, err = number()
			settings.DocumentTimeout = time.Duration(n) * time.Second
		case "DOCUMENT_MEMORY_MB":
			n, err = number()
			settings.DocumentMemoryBytes = n * mib
		case "FFMPEG_THREADS":
			if n, err = number(); err == nil && n > 1<<32-1 {
				err = fmt.Errorf("%s is too large", key)
			}
			settings.FFmpegThreads = uint32(n)
		case "FFMPEG":
			settings.FFmpeg = value
		case "FFPROBE":
			settings.FFprobe = value
		case "SOFFICE":
			settings.Soffice = value
		case "WHISPER":
			settings.Whisper = value
		case "WHISPER_MODEL":
			settings.WhisperModel = value
		case "WHISPER_THREADS":
			if n, err = number(); err == nil && n > 64 {
				err = fmt.Errorf("%s is too large", key)
			}
			settings.WhisperThreads = uint32(n)
		case "WHISPER_TIMEOUT_SECONDS":
			n, err = number()
			settings.WhisperTimeout = time.Duration(n) * time.Second
		case "SANDBOX":
			switch value {
			case "unshare":
				settings.Sandbox = true
			case "none":
				settings.Sandbox = false
			default:
				err = fmt.Errorf("%s must be `unshare` or `none`", key)
			}
		default:
			err = fmt.Errorf("unknown setting %s", key)
		}
		if err != nil {
			return Settings{}, err
		}
	}
	return settings, nil
}
