package cloudbrowser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A burst of frames reaches a paced viewer as the first one at once and then the newest one per interval: the
// iPhone app's JS thread could not keep up with ~30 full frames a second (2026-12-22).
func TestPacerSendsTheNewestFrameAtMostOncePerInterval(t *testing.T) {
	const every = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	burst := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		frames := pace(ctx, &clientViewer{conn: conn}, every)
		for i := 0; i < 50; i++ {
			frames.frame([]byte{byte(i)})
			time.Sleep(2 * time.Millisecond)
		}
		close(burst)
		<-ctx.Done()
	}))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	var got []byte
	start := time.Now()
	<-burst // ~100 ms of frames, then nothing new
	for len(got) == 0 || got[len(got)-1] != 49 {
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		kind, data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("frames %v, then: %v", got, err)
		}
		if kind != websocket.BinaryMessage || len(data) != 1 {
			t.Fatalf("unexpected message %d %v", kind, data)
		}
		got = append(got, data[0])
	}
	if got[0] != 0 {
		t.Fatalf("the first frame did not go at once: %v", got)
	}
	if len(got) != 2 {
		t.Fatalf("a ~100 ms burst gave %d frames %v, want the first and the newest", len(got), got)
	}
	if elapsed := time.Since(start); elapsed < every/2 {
		t.Fatalf("the newest frame came after %v, before the interval", elapsed)
	}
}
