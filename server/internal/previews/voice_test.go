package previews

import (
	"slices"
	"testing"
	"time"
)

func TestVoiceNotesAreAudioOfARecordersFormat(t *testing.T) {
	for detected, want := range map[string]string{"audio/mp4": "audio/mp4", "video/mp4": "audio/mp4",
		"video/webm": "audio/webm", "audio/webm": "audio/webm", "audio/ogg": "audio/ogg", "image/png": "",
		"video/quicktime": "", "audio/mpeg": "", "application/octet-stream": ""} {
		got, ok := VoiceMime(detected)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", detected, got, ok)
		}
	}
	if WavMillis(44) != 0 || WavMillis(44+32_000) != 1000 || WavMillis(10) != 0 {
		t.Fatal("wav length")
	}
}

func TestWhisperOutputBecomesAPlainTranscript(t *testing.T) {
	text, language, err := ParseWhisper([]byte(`{"result":{"language":"de"},"transcription":[` +
		`{"text":" [BLANK_AUDIO]"},{"text":" Hallo  Donna,\n"},{"text":" (music) bitte das Angebot schicken."}]}`))
	if err != nil || text != "Hallo Donna, bitte das Angebot schicken." || language == nil || *language != "de" {
		t.Fatalf("%q %v %v", text, language, err)
	}
	text, language, err = ParseWhisper([]byte(`{"transcription":[{"text":" [ Silence ]"}]}`))
	if err != nil || text != "" || language != nil {
		t.Fatalf("silence: %q %v %v", text, language, err)
	}
	if _, _, err := ParseWhisper([]byte("not json")); err == nil {
		t.Fatal("bad output")
	}
}

func TestVoiceToolArguments(t *testing.T) {
	copyArgs := PlayCopyArgs("in.webm", "out.m4a")
	for _, pair := range [][2]string{{"-f", "ipod"}, {"-c:a", "aac"}, {"-ac", "1"}, {"-protocol_whitelist", "file"},
		{"-map", "0:a:0"}} {
		if !has(copyArgs, pair) {
			t.Errorf("copy: %v", pair)
		}
	}
	settings := DefaultSettings()
	whisper := WhisperArgs(settings, "s.wav", "/tmp/x/transcript")
	for _, pair := range [][2]string{{"-l", "auto"}, {"-t", "2"}, {"-of", "/tmp/x/transcript"}, {"-f", "s.wav"}} {
		if !has(whisper, pair) {
			t.Errorf("whisper: %v", pair)
		}
	}
	if !slices.Contains(whisper, "-oj") || !slices.Contains(whisper, "-nt") {
		t.Errorf("whisper: %v", whisper)
	}
}

func TestWhisperSettings(t *testing.T) {
	settings, err := SettingsFromVars(map[string]string{"ORBIT_MEDIA_WHISPER": "/opt/w/whisper-cli",
		"ORBIT_MEDIA_WHISPER_MODEL": "/opt/w/small.bin", "ORBIT_MEDIA_WHISPER_THREADS": "4",
		"ORBIT_MEDIA_WHISPER_TIMEOUT_SECONDS": "90"})
	if err != nil || settings.Whisper != "/opt/w/whisper-cli" || settings.WhisperModel != "/opt/w/small.bin" ||
		settings.WhisperThreads != 4 || settings.WhisperTimeout != 90*time.Second {
		t.Fatalf("%+v %v", settings, err)
	}
	for _, bad := range []map[string]string{{"ORBIT_MEDIA_WHISPER_THREADS": "0"}, {"ORBIT_MEDIA_WHISPER_THREADS": "65"},
		{"ORBIT_MEDIA_WHISPER_TIMEOUT_SECONDS": "x"}} {
		if _, err := SettingsFromVars(bad); err == nil {
			t.Errorf("%v", bad)
		}
	}
	if defaults := DefaultSettings(); defaults.Whisper != "/usr/local/lib/orbit-whisper/whisper-cli" ||
		defaults.WhisperThreads != 2 {
		t.Fatalf("defaults: %+v", defaults)
	}
}
