package host

// cdp.go: a small Chrome DevTools Protocol client over Chromium's --remote-debugging-pipe (fd 3: commands to the
// browser, fd 4: answers and events; each message is JSON ended by a NUL byte). Sessions are flat
// (Target.attachToTarget with flatten): a command names its page by sessionId. No debugging port is open, so no
// other process of the VM can drive the browser.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// cdpError is the browser's refusal of a command.
type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string { return fmt.Sprintf("cdp %d: %s", e.Code, e.Message) }

// errClosed: the browser is gone.
var errClosed = errors.New("the browser is closed")

type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

type cdpEvent struct {
	Method    string
	Params    json.RawMessage
	SessionID string
}

type cdpConn struct {
	writeMu sync.Mutex
	w       io.Writer
	mu      sync.Mutex
	next    int64
	waiting map[int64]chan cdpMessage
	closed  chan struct{}
	// events go to one reader in order (the browser's event loop)
	events chan cdpEvent
}

func newCDP(w io.Writer, r io.Reader) *cdpConn {
	c := &cdpConn{w: w, waiting: map[int64]chan cdpMessage{}, closed: make(chan struct{}),
		events: make(chan cdpEvent, 512)}
	go c.read(r)
	return c
}

func (c *cdpConn) read(r io.Reader) {
	defer func() {
		c.mu.Lock()
		select {
		case <-c.closed:
		default:
			close(c.closed)
		}
		c.mu.Unlock()
		close(c.events)
	}()
	reader := bufio.NewReaderSize(r, 1<<20)
	for {
		raw, err := reader.ReadBytes(0)
		if err != nil {
			return
		}
		var message cdpMessage
		if json.Unmarshal(raw[:len(raw)-1], &message) != nil {
			continue
		}
		if message.ID != 0 {
			c.mu.Lock()
			waiter := c.waiting[message.ID]
			delete(c.waiting, message.ID)
			c.mu.Unlock()
			if waiter != nil {
				waiter <- message
			}
			continue
		}
		select {
		case c.events <- cdpEvent{message.Method, message.Params, message.SessionID}:
		case <-c.closed:
			return
		}
	}
}

// call sends a command and waits for its answer; result may be nil.
func (c *cdpConn) call(ctx context.Context, session, method string, params any, result any) error {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = data
	}
	c.mu.Lock()
	select {
	case <-c.closed:
		c.mu.Unlock()
		return errClosed
	default:
	}
	c.next++
	id := c.next
	done := make(chan cdpMessage, 1)
	c.waiting[id] = done
	c.mu.Unlock()
	data, err := json.Marshal(cdpMessage{ID: id, Method: method, Params: raw, SessionID: session})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	_, err = c.w.Write(append(data, 0))
	c.writeMu.Unlock()
	if err != nil {
		c.forget(id)
		return errClosed
	}
	select {
	case answer := <-done:
		if answer.Error != nil {
			return answer.Error
		}
		if result != nil && len(answer.Result) > 0 {
			return json.Unmarshal(answer.Result, result)
		}
		return nil
	case <-c.closed:
		c.forget(id)
		return errClosed
	case <-ctx.Done():
		c.forget(id)
		return ctx.Err()
	}
}

func (c *cdpConn) forget(id int64) {
	c.mu.Lock()
	delete(c.waiting, id)
	c.mu.Unlock()
}
