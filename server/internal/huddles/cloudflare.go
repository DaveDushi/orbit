package huddles

// cloudflare.go: the client of Cloudflare Realtime: the SFU's Connection API
// (https://developers.cloudflare.com/realtime/static/realtime-api-2024-05-21.yaml) and the TURN credentials API
// (https://developers.cloudflare.com/realtime/turn/generate-credentials/). The app secret and the TURN key token go
// in the Authorization header only: no error, log line or answer carries them.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPIBase is Cloudflare Realtime's API.
const DefaultAPIBase = "https://rtc.live.cloudflare.com/v1"

// Client calls Cloudflare Realtime.
type Client struct {
	// Base is the API base URL without a trailing slash (tests use a fake server).
	Base string
	HTTP *http.Client
}

// NewClient is a client of Cloudflare's API.
func NewClient() *Client {
	return &Client{Base: DefaultAPIBase, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// App is an SFU application's credentials.
type App struct {
	ID     string
	Secret string
}

// TurnKey is a TURN key's credentials.
type TurnKey struct {
	ID    string
	Token string
}

// SessionDescription is an SDP offer or answer.
type SessionDescription struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
}

// track is Cloudflare's TrackObject, with the result of one item.
type track struct {
	Location         string `json:"location,omitempty"`
	Mid              string `json:"mid,omitempty"`
	SessionID        string `json:"sessionId,omitempty"`
	TrackName        string `json:"trackName,omitempty"`
	Kind             string `json:"kind,omitempty"`
	Status           string `json:"status,omitempty"`
	ErrorCode        string `json:"errorCode,omitempty"`
	ErrorDescription string `json:"errorDescription,omitempty"`
}

// tracksAnswer is TracksResponse and CloseTracksResponse.
type tracksAnswer struct {
	ErrorCode                      string              `json:"errorCode"`
	ErrorDescription               string              `json:"errorDescription"`
	RequiresImmediateRenegotiation bool                `json:"requiresImmediateRenegotiation"`
	SessionDescription             *SessionDescription `json:"sessionDescription"`
	SessionID                      string              `json:"sessionId"`
	Tracks                         []track             `json:"tracks"`
}

// APIError is a refusal of Cloudflare, or no answer at all (Status 0).
type APIError struct {
	Status int
	Code   string
	Detail string
}

func (e *APIError) Error() string {
	if e.Status == 0 {
		return "Cloudflare Realtime could not be reached: " + e.Detail
	}
	return fmt.Sprintf("Cloudflare Realtime answered %d %s: %s", e.Status, e.Code, e.Detail)
}

// Refused is whether Cloudflare refused the credentials.
func (e *APIError) Refused() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// Gone is whether the session has no live connection (any more).
func (e *APIError) Gone() bool {
	return e.Status == http.StatusGone || e.Status == http.StatusNotFound
}

func (c *Client) call(ctx context.Context, bearer, method, path string, body, answer any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.Base+path, reader)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+bearer)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		// A url.Error names the method and the URL (app id, session id), never the header: keep only its cause.
		var urlError *url.Error
		if errors.As(err, &urlError) {
			err = urlError.Err
		}
		return &APIError{Detail: err.Error()}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return &APIError{Detail: "the answer could not be read"}
	}
	var failure struct {
		ErrorCode        string `json:"errorCode"`
		ErrorDescription string `json:"errorDescription"`
		// An answer where every item failed (503) has the reason in its items.
		Tracks []struct {
			ErrorCode        string `json:"errorCode"`
			ErrorDescription string `json:"errorDescription"`
		} `json:"tracks"`
	}
	_ = json.Unmarshal(data, &failure)
	if failure.ErrorCode == "" && response.StatusCode >= 300 && len(failure.Tracks) > 0 {
		failure.ErrorCode, failure.ErrorDescription = failure.Tracks[0].ErrorCode, failure.Tracks[0].ErrorDescription
	}
	if response.StatusCode >= 300 || failure.ErrorCode != "" {
		return &APIError{Status: response.StatusCode, Code: failure.ErrorCode, Detail: short(failure.ErrorDescription)}
	}
	if answer == nil {
		return nil
	}
	if err := json.Unmarshal(data, answer); err != nil {
		return &APIError{Status: response.StatusCode, Detail: "the answer is not the expected JSON"}
	}
	return nil
}

// short keeps an error text of Cloudflare small enough for a problem detail and a log line.
func short(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

func (app App) path(rest string) string { return "/apps/" + url.PathEscape(app.ID) + rest }

func sessionPath(app App, sessionID, rest string) string {
	return app.path("/sessions/" + url.PathEscape(sessionID) + rest)
}

// NewSession makes a session (one WebRTC connection) and returns its id.
func (c *Client) NewSession(ctx context.Context, app App) (string, error) {
	var answer tracksAnswer
	if err := c.call(ctx, app.Secret, http.MethodPost, app.path("/sessions/new"), nil, &answer); err != nil {
		return "", err
	}
	if answer.SessionID == "" {
		return "", &APIError{Status: http.StatusOK, Detail: "no session id in the answer"}
	}
	return answer.SessionID, nil
}

// trackResult is one track of a publish or a pull, as Cloudflare answered: Err is the reason an item failed.
type trackResult struct {
	Mid       string
	TrackName string
	SessionID string
	Err       string
}

func results(tracks []track) []trackResult {
	list := make([]trackResult, len(tracks))
	for i, t := range tracks {
		list[i] = trackResult{Mid: t.Mid, TrackName: t.TrackName, SessionID: t.SessionID}
		if t.ErrorCode != "" {
			list[i].Err = t.ErrorCode + ": " + short(t.ErrorDescription)
		}
	}
	return list
}

// localTrack is a track the session publishes: the media section of the client's offer and its new name.
type localTrack struct {
	Mid       string
	TrackName string
}

// Publish adds the client's tracks to its session (tracks/new, location local) and returns the SFU's answer.
func (c *Client) Publish(ctx context.Context, app App, sessionID, offer string, tracks []localTrack) (string, []trackResult, error) {
	body := struct {
		SessionDescription SessionDescription `json:"sessionDescription"`
		Tracks             []track            `json:"tracks"`
	}{SessionDescription: SessionDescription{Type: "offer", SDP: offer}}
	for _, t := range tracks {
		body.Tracks = append(body.Tracks, track{Location: "local", Mid: t.Mid, TrackName: t.TrackName})
	}
	var answer tracksAnswer
	if err := c.call(ctx, app.Secret, http.MethodPost, sessionPath(app, sessionID, "/tracks/new"), body, &answer); err != nil {
		return "", nil, err
	}
	if answer.SessionDescription == nil || answer.SessionDescription.Type != "answer" {
		return "", nil, &APIError{Status: http.StatusOK, Detail: "no SDP answer for the published tracks"}
	}
	return answer.SessionDescription.SDP, results(answer.Tracks), nil
}

// remoteTrack is a publication of another session.
type remoteTrack struct {
	SessionID string
	TrackName string
}

// Pull adds other sessions' publications to the session (tracks/new, location remote). The offer is the SFU's:
// the client answers it through Renegotiate. It is empty when no item succeeded.
func (c *Client) Pull(ctx context.Context, app App, sessionID string, tracks []remoteTrack) (string, []trackResult, error) {
	body := struct {
		Tracks []track `json:"tracks"`
	}{}
	for _, t := range tracks {
		body.Tracks = append(body.Tracks, track{Location: "remote", SessionID: t.SessionID, TrackName: t.TrackName})
	}
	var answer tracksAnswer
	if err := c.call(ctx, app.Secret, http.MethodPost, sessionPath(app, sessionID, "/tracks/new"), body, &answer); err != nil {
		return "", nil, err
	}
	offer := ""
	if answer.SessionDescription != nil && answer.SessionDescription.Type == "offer" {
		offer = answer.SessionDescription.SDP
	}
	return offer, results(answer.Tracks), nil
}

// Renegotiate gives the SFU the client's answer to an offer of Pull.
func (c *Client) Renegotiate(ctx context.Context, app App, sessionID, answerSDP string) error {
	body := struct {
		SessionDescription SessionDescription `json:"sessionDescription"`
	}{SessionDescription{Type: "answer", SDP: answerSDP}}
	return c.call(ctx, app.Secret, http.MethodPut, sessionPath(app, sessionID, "/renegotiate"), body, nil)
}

// Restart gives the SFU the client's ICE-restart offer of its session (new network candidates after a network change)
// and returns the SFU's answer. Cloudflare takes such an offer on tracks/new with autoDiscover and no tracks; the
// renegotiate route takes answers only. An offer with media sections the session does not have would publish them
// under random names: those are closed again and the offer is refused.
func (c *Client) Restart(ctx context.Context, app App, sessionID, offer string) (string, error) {
	body := struct {
		SessionDescription SessionDescription `json:"sessionDescription"`
		AutoDiscover       bool               `json:"autoDiscover"`
	}{SessionDescription{Type: "offer", SDP: offer}, true}
	var answer tracksAnswer
	if err := c.call(ctx, app.Secret, http.MethodPost, sessionPath(app, sessionID, "/tracks/new"), body, &answer); err != nil {
		return "", err
	}
	if len(answer.Tracks) > 0 {
		mids := []string{}
		for _, t := range answer.Tracks {
			if t.Mid != "" {
				mids = append(mids, t.Mid)
			}
		}
		if err := c.Close(ctx, app, sessionID, mids); err != nil {
			slog.Warn("closing the tracks of a restart offer", "error", err)
		}
		return "", errNewTracks
	}
	if answer.SessionDescription == nil || answer.SessionDescription.Type != "answer" {
		return "", &APIError{Status: http.StatusOK, Detail: "no SDP answer for the restart offer"}
	}
	return answer.SessionDescription.SDP, nil
}

// errNewTracks: a restart offer that also adds media.
var errNewTracks = &InvalidError{"offer"}

// Close stops tracks of the session by their mids, without an SDP exchange (force). A track that is closed
// already is not an error.
func (c *Client) Close(ctx context.Context, app App, sessionID string, mids []string) error {
	if len(mids) == 0 {
		return nil
	}
	body := struct {
		Tracks []track `json:"tracks"`
		Force  bool    `json:"force"`
	}{Force: true}
	for _, mid := range mids {
		body.Tracks = append(body.Tracks, track{Mid: mid})
	}
	return c.call(ctx, app.Secret, http.MethodPut, sessionPath(app, sessionID, "/tracks/close"), body, nil)
}

// ActiveMids is the mids of every track of the session that is not closed, published and pulled.
func (c *Client) ActiveMids(ctx context.Context, app App, sessionID string) ([]string, error) {
	var answer tracksAnswer
	if err := c.call(ctx, app.Secret, http.MethodGet, sessionPath(app, sessionID, ""), nil, &answer); err != nil {
		return nil, err
	}
	mids := []string{}
	for _, t := range answer.Tracks {
		if t.Status != "inactive" && t.Mid != "" {
			mids = append(mids, t.Mid)
		}
	}
	return mids, nil
}

// IceServer is one entry of RTCConfiguration.iceServers.
type IceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// stunOnly is what a client gets without a TURN key: Cloudflare's free STUN service.
func stunOnly() []IceServer {
	return []IceServer{{URLs: []string{"stun:stun.cloudflare.com:3478"}}}
}

// IceServers mints short-lived TURN credentials (generate-ice-servers) that end after ttl.
func (c *Client) IceServers(ctx context.Context, key TurnKey, ttl time.Duration) ([]IceServer, error) {
	var answer struct {
		IceServers []struct {
			URLs       json.RawMessage `json:"urls"`
			Username   string          `json:"username"`
			Credential string          `json:"credential"`
		} `json:"iceServers"`
	}
	path := "/turn/keys/" + url.PathEscape(key.ID) + "/credentials/generate-ice-servers"
	if err := c.call(ctx, key.Token, http.MethodPost, path, map[string]any{"ttl": int(ttl.Seconds())}, &answer); err != nil {
		return nil, err
	}
	servers := []IceServer{}
	for _, entry := range answer.IceServers {
		// urls is a list, or one string from older answers.
		var urls []string
		if err := json.Unmarshal(entry.URLs, &urls); err != nil {
			var one string
			if err := json.Unmarshal(entry.URLs, &one); err != nil {
				continue
			}
			urls = []string{one}
		}
		kept := []string{}
		for _, u := range urls {
			// Browsers block port 53: such a URL only makes the connection wait for a timeout.
			if !strings.Contains(u, ":53?") && !strings.HasSuffix(u, ":53") {
				kept = append(kept, u)
			}
		}
		if len(kept) > 0 {
			servers = append(servers, IceServer{URLs: kept, Username: entry.Username, Credential: entry.Credential})
		}
	}
	if len(servers) == 0 {
		return nil, &APIError{Status: http.StatusOK, Detail: "no ICE servers in the answer"}
	}
	return servers, nil
}
