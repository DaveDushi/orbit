package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// bands is a page part of tall colored blocks; the last one is blue with a green "Stores" box at its bottom.
const bands = `<div style="height:900px;background:#ffff00"></div><div style="height:900px;background:#ff00ff"></div>
<div style="height:900px;background:#00ffff"></div><div style="height:900px;background:#0000ff;position:relative">
<button id="stores" style="position:absolute;bottom:40px;left:100px;width:300px;height:120px;background:#00ff00;border:0">Stores</button></div>`

var screenshotPages = map[string]string{
	// the window scrolls
	"/long": `<!doctype html><title>Long</title><body style="margin:0">` + bands,
	// an app layout: a fixed header, and only an inner box scrolls (the window does not)
	"/inner": `<!doctype html><title>Inner</title><body style="margin:0;overflow:hidden">
<header style="position:fixed;top:0;left:0;right:0;height:80px;background:#ff0000">Header</header>
<main id="box" tabindex="0" style="position:fixed;top:80px;bottom:0;left:0;right:0;overflow:auto">` + bands + `</main>`,
	// a sticky header over a scrolling window
	"/sticky": `<!doctype html><title>Sticky</title><body style="margin:0">
<header style="position:sticky;top:0;height:80px;background:#ff0000;z-index:2">Header</header>` + bands,
	// a picture that loads only when it comes near the view
	"/lazy": `<!doctype html><title>Lazy</title><body style="margin:0"><div style="height:3000px;background:#ffff00"></div>
<img loading="lazy" src="/orange.png" width="1280" height="800" style="display:block">`,
}

// TestScreenshotsShowTheView: browser_screenshot is what the live view shows, also after End, in an inner scroll
// box, under a sticky header and with lazy pictures; with ref it is that element only.
func TestScreenshotsShowTheView(t *testing.T) {
	chrome, bwrap := chromeForTest(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/orange.png" {
			picture := image.NewRGBA(image.Rect(0, 0, 64, 40))
			for i := range picture.Pix {
				picture.Pix[i] = []byte{255, 128, 0, 255}[i%4]
			}
			w.Header().Set("Content-Type", "image/png")
			_ = png.Encode(w, picture)
			return
		}
		_, _ = io.WriteString(w, screenshotPages[r.URL.Path])
	}))
	defer site.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(Config{StateDir: state, Chrome: chrome, Bwrap: bwrap, Self: self,
		TestAllow: []string{strings.TrimPrefix(site.URL, "http://")}, NoChromeSandbox: os.Geteuid() == 0}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll("test end")
	key := randomKey(t)
	ctx := context.Background()
	b, err := manager.Start(ctx, "55555555-2222-3333-4444-555555555555", StartRequest{
		Key: base64.StdEncoding.EncodeToString(key[:]), MaxConcurrent: 1, Limits: Limits{MemoryMB: 1024, IdleMinutes: 10}})
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"127.0.0.1"}
	step := func(tool string, args map[string]any) StepResult {
		t.Helper()
		result := b.Run(ctx, Step{Tool: tool, Args: args, Allowed: allowed})
		if result.Status != "ok" {
			t.Fatalf("%s %v: %+v", tool, args, result)
		}
		return result
	}
	shot := func(args map[string]any) image.Image {
		t.Helper()
		result := step("browser_screenshot", args)
		data, err := base64.StdEncoding.DecodeString(result.Image)
		if err != nil {
			t.Fatal(err)
		}
		picture, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return picture
	}
	save := func(name string, picture image.Image) {
		if dir := os.Getenv("ORBIT_TEST_SHOTS"); dir != "" {
			var out bytes.Buffer
			_ = jpeg.Encode(&out, picture, &jpeg.Options{Quality: 80})
			_ = os.WriteFile(dir+"/"+name+".jpg", out.Bytes(), 0o644)
		}
	}
	// at checks the color at a point (x, y as fractions of the picture)
	at := func(name string, picture image.Image, x, y float64, want color.RGBA) {
		t.Helper()
		bounds := picture.Bounds()
		r, g, bl, _ := picture.At(bounds.Min.X+int(x*float64(bounds.Dx())), bounds.Min.Y+int(y*float64(bounds.Dy()))).RGBA()
		got := color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), 255}
		if diff(got.R, want.R)+diff(got.G, want.G)+diff(got.B, want.B) > 90 {
			save(name, picture)
			t.Fatalf("%s: at %.2f,%.2f the picture is %v, want %v", name, x, y, got, want)
		}
	}
	red, blue, green, yellow, orange := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255},
		color.RGBA{0, 255, 0, 255}, color.RGBA{255, 255, 0, 255}, color.RGBA{255, 128, 0, 255}
	ref := func(outline, name string) string {
		t.Helper()
		for _, line := range strings.Split(outline, "\n") {
			if strings.Contains(line, name) {
				if _, after, ok := strings.Cut(line, "[ref="); ok {
					return strings.TrimSuffix(strings.Fields(after)[0], "]")
				}
			}
		}
		t.Fatalf("no %q in %s", name, outline)
		return ""
	}

	// the owner watches the whole time: the screencast runs while the agent takes its pictures
	viewer, stop := b.Watch(false)
	defer stop()
	latest := func() image.Image {
		t.Helper()
		var frame []byte
		deadline := time.After(3 * time.Second)
		for {
			select {
			case frame = <-viewer.Frames:
			case <-viewer.Texts:
			case <-deadline:
				if frame == nil {
					t.Fatal("no live frame")
				}
				picture, err := jpeg.Decode(bytes.NewReader(frame))
				if err != nil {
					t.Fatal(err)
				}
				// the agent's captures (a half-size preview, an element) never reach the live view
				if picture.Bounds().Dx() != viewWidth || picture.Bounds().Dy() != viewHeight {
					t.Fatalf("a live frame is %v, want the whole view", picture.Bounds())
				}
				return picture
			}
		}
	}

	// a long page, End: the bottom of the page (the report: a white band, then all white)
	step("browser_open", map[string]any{"url": site.URL + "/long"})
	at("long top", shot(nil), 0.5, 0.5, yellow)
	step("browser_press", map[string]any{"key": "End"})
	end := shot(nil)
	if end.Bounds().Dx() != viewWidth || end.Bounds().Dy() != viewHeight {
		t.Fatalf("the picture is %v, want %d×%d", end.Bounds(), viewWidth, viewHeight)
	}
	at("long end", end, 0.5, 0.1, blue)
	at("long end", end, 0.5, 0.5, blue)
	at("long end stores", end, 200.0/viewWidth, 1-100.0/viewHeight, green)
	if frame := latest(); meanDiff(end, frame) > 12 {
		save("long-end", end)
		save("long-end-frame", frame)
		t.Fatalf("the picture after End differs from the live view by %.1f per channel", meanDiff(end, frame))
	}
	// the same again (the report: repeated pictures stayed white), and after a hover
	step("browser_hover", map[string]any{"ref": ref(step("browser_snapshot", nil).Text, `button "Stores"`)})
	at("long hover", shot(nil), 0.5, 0.5, blue)
	// an element: scrolled into view and cut to its box
	step("browser_press", map[string]any{"key": "Home"})
	stores := ref(step("browser_snapshot", nil).Text, `button "Stores"`)
	element := shot(map[string]any{"ref": stores})
	if w, h := element.Bounds().Dx(), element.Bounds().Dy(); w < 290 || w > 340 || h < 110 || h > 160 {
		t.Fatalf("the element picture is %d×%d, want about 300×120 (with a small margin)", w, h)
	}
	at("element", element, 0.2, 0.5, green)
	save("element", element)

	// an inner scroll box under a fixed header (the window does not scroll), scrolled to its end
	step("browser_open", map[string]any{"url": site.URL + "/inner"})
	tb, err := b.activeTab(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.cdp.call(ctx, tb.session, "Runtime.evaluate", map[string]any{
		"expression": "(b => b.scrollTop = b.scrollHeight)(document.getElementById('box'))"}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	inner := shot(nil)
	at("inner header", inner, 0.5, 30.0/viewHeight, red)
	at("inner box", inner, 0.5, 0.5, blue)
	if frame := latest(); meanDiff(inner, frame) > 12 {
		save("inner", inner)
		save("inner-frame", frame)
		t.Fatalf("the inner box picture differs from the live view by %.1f per channel", meanDiff(inner, frame))
	}
	box := step("browser_snapshot", map[string]any{"all": true}).Text
	element = shot(map[string]any{"ref": ref(box, `button "Stores"`)})
	save("inner-element", element)
	at("inner element", element, 0.2, 0.5, green)

	// a sticky header, End
	step("browser_open", map[string]any{"url": site.URL + "/sticky"})
	step("browser_press", map[string]any{"key": "End"})
	sticky := shot(nil)
	at("sticky header", sticky, 0.5, 30.0/viewHeight, red)
	at("sticky end", sticky, 0.5, 0.5, blue)

	// a lazy picture at the bottom
	step("browser_open", map[string]any{"url": site.URL + "/lazy"})
	step("browser_press", map[string]any{"key": "End"})
	step("browser_wait_for", map[string]any{"state": "idle", "timeout_ms": 5000.0})
	lazy := shot(nil)
	at("lazy", lazy, 0.5, 0.5, orange)
	if frame := latest(); meanDiff(lazy, frame) > 12 {
		t.Fatalf("the lazy picture differs from the live view by %.1f per channel", meanDiff(lazy, frame))
	}
	save("long-end", end)

	// a still page gets no more frames (the trailing picture makes no frame of its own)
	time.Sleep(time.Second)
	count := 0
	deadline := time.After(2 * time.Second)
	for waiting := true; waiting; {
		select {
		case <-viewer.Frames:
			count++
		case <-viewer.Texts:
		case <-deadline:
			waiting = false
		}
	}
	if count > 1 {
		t.Fatalf("%d frames in 2 s of a still page", count)
	}
}

func diff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// meanDiff is the mean difference per color channel of two pictures of the same view (sampled on a grid).
func meanDiff(a, b image.Image) float64 {
	total, count := 0, 0
	for gy := 1; gy < 20; gy++ {
		for gx := 1; gx < 20; gx++ {
			ar, ag, ab, _ := a.At(a.Bounds().Dx()*gx/20, a.Bounds().Dy()*gy/20).RGBA()
			br, bg, bb, _ := b.At(b.Bounds().Dx()*gx/20, b.Bounds().Dy()*gy/20).RGBA()
			total += diff(uint8(ar>>8), uint8(br>>8)) + diff(uint8(ag>>8), uint8(bg>>8)) + diff(uint8(ab>>8), uint8(bb>>8))
			count += 3
		}
	}
	return float64(total) / float64(count)
}
