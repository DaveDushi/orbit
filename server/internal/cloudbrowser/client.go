package cloudbrowser

// client.go: Orbit's calls to the browser host (orbit-cloud-browser.service) over its Unix socket.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"github.com/coollabsio/orbit/server/internal/cloudbrowser/host"
)

// Client talks to the browser host.
type Client struct {
	socket string
	http   *http.Client
}

// ErrHostBusy: all browsers of the host are in use.
var ErrHostBusy = errors.New("busy")

// hostError is the host's refusal, with its text.
type hostError struct {
	status int
	text   string
}

func (e *hostError) Error() string { return e.text }

// NewClient talks to the host at socket.
func NewClient(socket string) *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "unix", socket)
	}
	return &Client{socket: socket, http: &http.Client{Transport: &http.Transport{DialContext: dial,
		MaxIdleConns: 8, IdleConnTimeout: 30 * time.Second}}}
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://host"+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("the cloud browser host does not answer: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(response.Body).Decode(&problem)
		if response.StatusCode == http.StatusConflict && problem.Error == host.ErrBusy.Error() {
			return ErrHostBusy
		}
		return &hostError{status: response.StatusCode, text: problem.Error}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(out)
}

func browserPath(user string) string { return "/v1/browsers/" + url.PathEscape(user) }

// Start starts (or keeps) the person's browser.
func (c *Client) Start(ctx context.Context, user string, request host.StartRequest) (host.Info, error) {
	var info host.Info
	err := c.do(ctx, http.MethodPost, browserPath(user)+"/start", request, &info)
	return info, err
}

// Stop stops it; its profile is sealed.
func (c *Client) Stop(ctx context.Context, user string) error {
	return c.do(ctx, http.MethodPost, browserPath(user)+"/stop", map[string]any{}, nil)
}

// Clear stops it without saving and deletes its sealed profile.
func (c *Client) Clear(ctx context.Context, user string) error {
	return c.do(ctx, http.MethodDelete, browserPath(user), nil, nil)
}

// Info is the person's browser now.
func (c *Client) Info(ctx context.Context, user string) (host.Info, error) {
	var info host.Info
	err := c.do(ctx, http.MethodGet, browserPath(user), nil, &info)
	return info, err
}

// List is every running browser (Admin → Cloud browser).
func (c *Client) List(ctx context.Context) ([]host.Info, error) {
	var list struct {
		Browsers []host.Info `json:"browsers"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/browsers", nil, &list)
	return list.Browsers, err
}

// Step runs an agent step.
func (c *Client) Step(ctx context.Context, user string, step host.Step) (host.StepResult, error) {
	var result host.StepResult
	err := c.do(ctx, http.MethodPost, browserPath(user)+"/step", step, &result)
	return result, err
}

// PutUpload sends one file of an agent's upload batch to the person's browser (index: its place in the batch).
func (c *Client) PutUpload(ctx context.Context, user, batch string, index int, name string, size int64,
	body io.Reader) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://host"+browserPath(user)+"/uploads/"+
		url.PathEscape(batch)+"/"+strconv.Itoa(index)+"?name="+url.QueryEscape(name), body)
	if err != nil {
		return err
	}
	request.ContentLength = size
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("the cloud browser host does not answer: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(response.Body).Decode(&problem)
		return &hostError{status: response.StatusCode, text: problem.Error}
	}
	return nil
}

// HumanCheck is the page's human check now ("" when none).
func (c *Client) HumanCheck(ctx context.Context, user string) (string, error) {
	var answer struct {
		Check string `json:"check"`
	}
	err := c.do(ctx, http.MethodGet, browserPath(user)+"/human-check", nil, &answer)
	return answer.Check, err
}

// Live opens the person's live socket on the host.
func (c *Client) Live(ctx context.Context, user string, agentView bool) (*websocket.Conn, error) {
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", c.socket)
	}, HandshakeTimeout: 10 * time.Second}
	address := "ws://host" + browserPath(user) + "/live"
	if agentView {
		address += "?view=agent"
	}
	conn, response, err := dialer.DialContext(ctx, address, nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	return conn, err
}
