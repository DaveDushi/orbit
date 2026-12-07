package previews

import (
	"slices"
	"strings"
	"testing"
)

func TestVideosAndOfficeFilesGetPreviewsAndOtherFilesDoNot(t *testing.T) {
	for _, c := range []struct {
		mime, name string
		want       Kind
	}{{"video/quicktime", "a.MOV", Video}, {"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "a.xlsx", Document},
		{"text/csv", "a.csv", Document}, {"application/octet-stream", "Plan.DOCX", Document},
		{"application/octet-stream", "clip.mov", Video}, {"application/vnd.ms-excel", "export.csv", Document},
		{"image/png", "a.png", ""}, {"application/pdf", "a.pdf", ""}, {"application/zip", "a.xlsx", ""},
		{"application/octet-stream", "a.exe", ""}} {
		if got, _ := KindOf(c.mime, c.name); got != c.want {
			t.Errorf("%s %s: %q", c.mime, c.name, got)
		}
	}
	for _, c := range [][4]string{{"document", "text/csv", "Liste", "csv"}, {"document", "application/octet-stream", "a.XLS", "xls"},
		{"document", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "upload", "xlsx"},
		{"video", "video/quicktime", "IMG_1", "mov"}} {
		if got := InputExtension(Kind(c[0]), c[1], c[2]); got != c[3] {
			t.Errorf("%v: %s", c, got)
		}
	}
}

func has(args []string, pair [2]string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == pair[0] && args[i+1] == pair[1] {
			return true
		}
	}
	return false
}

func facts(video, pixels string, audio *string) VideoFacts {
	duration := 12.0
	return VideoFacts{DurationSeconds: &duration, VideoCodec: &video, PixelFormat: &pixels, AudioCodec: audio}
}

func TestH264IsRemuxedAndEverythingElseIsEncodedAgain(t *testing.T) {
	aac, pcm := "aac", "pcm_s16le"
	remux := TranscodeArgs(facts("h264", "yuv420p", &aac), "in.mov", "/tmp/out.mp4", 2)
	for _, pair := range [][2]string{{"-c:v", "copy"}, {"-c:a", "copy"}, {"-movflags", "+faststart"}, {"-format_whitelist", formats}} {
		if !has(remux, pair) {
			t.Errorf("remux lacks %v", pair)
		}
	}
	hevc := TranscodeArgs(facts("hevc", "yuv420p", &pcm), "in.mov", "/tmp/out.mp4", 2)
	if !has(hevc, [2]string{"-c:v", "libx264"}) || !has(hevc, [2]string{"-c:a", "aac"}) {
		t.Error("hevc")
	}
	tenBit := TranscodeArgs(facts("h264", "yuv420p10le", nil), "in.mp4", "/tmp/out.mp4", 1)
	if !has(tenBit, [2]string{"-c:v", "libx264"}) || !has(tenBit, [2]string{"-threads", "1"}) {
		t.Error("10 bit")
	}
}

func TestFFprobeOutputIsReadAndAFileWithoutVideoIsRefused(t *testing.T) {
	found, err := ParseProbe([]byte(`{"streams":[{"codec_type":"audio","codec_name":"aac"},{"codec_type":"video","codec_name":"hevc","pix_fmt":"yuv420p10le"}],"format":{"duration":"8.533"}}`))
	if err != nil || *found.VideoCodec != "hevc" || *found.AudioCodec != "aac" || *found.DurationSeconds != 8.533 || found.RemuxVideo() {
		t.Fatalf("%+v %v", found, err)
	}
	_, err = ParseProbe([]byte(`{"streams":[{"codec_type":"audio","codec_name":"mp3"}]}`))
	if tool, ok := err.(*ToolError); !ok || tool.Kind != "failed" {
		t.Fatal(err)
	}
}

func TestLibreOfficeRunsWithoutNetworkWithItsOwnProfileAndLimits(t *testing.T) {
	settings := DefaultSettings()
	command := DocumentCommand(t.Context(), settings, "/usr/bin/soffice", "/tmp/job", "/tmp/job/input.xlsx")
	args := command.Args[1:]
	if !strings.HasSuffix(command.Path, "unshare") && command.Args[0] != "unshare" {
		t.Fatal(command.Path)
	}
	if !slices.Equal(args[:5], []string{"--user", "--map-root-user", "--net", "--", "timeout"}) ||
		!slices.Contains(args, "--as=3221225472") || !slices.Contains(args, "-env:UserInstallation=file:///tmp/job/profile") ||
		!slices.Contains(command.Env, "HOME=/tmp/job/home") {
		t.Fatal(args)
	}
	settings.Sandbox = false
	plain := DocumentCommand(t.Context(), settings, "soffice", "/tmp/job", "/tmp/job/input.tsv")
	if plain.Args[0] != "timeout" || !slices.Contains(plain.Args, "--infilter=CSV:9,34,76,1") {
		t.Fatal(plain.Args)
	}
}

func TestAMissingToolIsReportedAsMissing(t *testing.T) {
	for _, program := range []string{"orbit-no-such-tool", "/no/such/soffice"} {
		if _, err := FindProgram(program); err == nil || err.(*ToolError).Kind != "missing" {
			t.Errorf("%s: %v", program, err)
		}
	}
}

func TestSettingsHaveSafeDefaultsAndRefuseUnknownKeys(t *testing.T) {
	defaults, err := SettingsFromVars(nil)
	if err != nil || defaults.TranscodeMaxBytes != 2*1024*mib || !defaults.Sandbox {
		t.Fatal(defaults, err)
	}
	custom, err := SettingsFromVars(map[string]string{"ORBIT_MEDIA_TRANSCODE_MAX_BYTES": "1000",
		"ORBIT_MEDIA_SANDBOX": "none", "ORBIT_OTHER": "x"})
	if err != nil || custom.TranscodeMaxBytes != 1000 || custom.Sandbox {
		t.Fatal(custom, err)
	}
	for _, bad := range []map[string]string{{"ORBIT_MEDIA_TRANSCODE_MAX_BYTE": "1"},
		{"ORBIT_MEDIA_DOCUMENT_MAX_BYTES": "0"}, {"ORBIT_MEDIA_SANDBOX": "bwrap"}} {
		if _, err := SettingsFromVars(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
