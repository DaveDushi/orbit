package huddles

// routes.go: the huddle routes of a workspace's chat, and Admin → Huddles. Session-authenticated. Every answer and
// every problem is free of Cloudflare's secrets, session ids and track names.

import (
	"errors"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/push"
	"github.com/coollabsio/orbit/server/internal/session"
)

type routes struct {
	auth     *session.Authenticator
	store    *Store
	identity *identity.Store
}

// Register adds the huddle routes.
func Register(r *httpx.Router, auth *session.Authenticator, store *Store) {
	h := &routes{auth: auth, store: store, identity: identity.NewStore(store.db)}
	const chat = "/api/v1/workspaces/{workspace_id}/chat"
	const huddle = chat + "/huddles/{huddle_id}"
	r.Handle("GET "+chat+"/huddles", h.list)
	r.Handle("POST "+chat+"/conversations/{conversation_id}/huddle", h.join)
	r.Handle("POST "+huddle+"/publish", h.publish)
	r.Handle("POST "+huddle+"/unpublish", h.unpublish)
	r.Handle("POST "+huddle+"/subscribe", h.subscribe)
	r.Handle("POST "+huddle+"/renegotiate", h.renegotiate)
	r.Handle("POST "+huddle+"/restart", h.restart)
	r.Handle("POST "+huddle+"/unsubscribe", h.unsubscribe)
	r.Handle("POST "+huddle+"/state", h.setState)
	r.Handle("POST "+huddle+"/heartbeat", h.heartbeat)
	r.Handle("POST "+huddle+"/leave", h.leave)
	r.Handle("POST "+huddle+"/join", h.joinHuddle)
	r.Handle("POST "+huddle+"/invite", h.invite)
	r.Handle("POST "+huddle+"/decline", h.decline)
	r.Handle("POST "+huddle+"/ringing", h.ringing)
	r.Handle("GET /api/v1/admin/settings/huddles", h.getSettings)
	r.Handle("PUT /api/v1/admin/settings/huddles", h.saveSettings)
	r.Handle("DELETE /api/v1/admin/settings/huddles", h.removeSettings)
	registerNotes(r, h)
	registerVoice(r, h)
}

// problem maps the store's errors. cloudflareDetail: the problem carries Cloudflare's own reason (the admin's save);
// a member only learns that the call service did not answer.
func problem(c *httpx.Ctx, err error, cloudflareDetail bool) error {
	var (
		forbidden *ForbiddenError
		invalid   *InvalidError
		apiError  *APIError
		httpError *httpx.Error
	)
	switch {
	case errors.As(err, &httpError):
		return httpError
	case errors.Is(err, ErrNotFound):
		return httpx.NewError(http.StatusNotFound, "huddle_not_found", "Not found", "This huddle is not available.")
	case errors.As(err, &forbidden):
		return httpx.NewError(http.StatusForbidden, "huddle_forbidden", "Action forbidden", forbidden.Detail)
	case errors.As(err, &invalid):
		return httpx.Validation(invalid.Field)
	case errors.Is(err, ErrOff):
		return httpx.NewError(http.StatusConflict, "huddles_off", "Huddles are off",
			"An administrator must set up huddles first (Admin → Huddles).")
	case errors.Is(err, ErrFull):
		return httpx.NewError(http.StatusConflict, "huddle_full", "Huddle is full",
			"This huddle has the most people a huddle can hold.")
	case errors.Is(err, ErrQuota):
		return httpx.NewError(http.StatusConflict, "huddle_quota_reached", "Huddle limit reached",
			"The installation reached this month's limit for huddles. An administrator can change it (Admin → Huddles).")
	case errors.Is(err, ErrNoAppKey):
		return httpx.NewError(http.StatusServiceUnavailable, "app_key_required", "App key required",
			"The server needs an app key (ORBIT_APP_KEY) to keep the Cloudflare secrets.")
	case errors.As(err, &apiError):
		// The log has Cloudflare's status and reason; neither holds a secret.
		c.Log().Warn("Cloudflare Realtime", "status", apiError.Status, "code", apiError.Code, "detail", apiError.Detail)
		detail := "The call service did not answer. Try again in a moment."
		if cloudflareDetail {
			detail = apiError.Error()
			if apiError.Refused() {
				detail = "Cloudflare refused these credentials. Check the app id, the app secret and the TURN key."
			}
		}
		return httpx.NewError(http.StatusBadGateway, "huddle_unavailable", "Call service unavailable", detail)
	}
	return httpx.Internal(err)
}

// call is one authenticated request in a workspace.
type call struct {
	workspaceID id.ID
	actorID     id.ID
}

// enter authenticates (401) and parses the workspace id (404).
func (h *routes) enter(c *httpx.Ctx) (call, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return call{}, err
	}
	workspaceID, err := id.Parse(c.Path("workspace_id"))
	if err != nil {
		return call{}, problem(c, ErrNotFound, false)
	}
	return call{workspaceID: workspaceID, actorID: s.User.ID}, nil
}

// pathID is an id of the path; one that does not parse names nothing.
func pathID(c *httpx.Ctx, name string) (id.ID, error) {
	parsed, err := id.Parse(c.Path(name))
	if err != nil {
		return id.ID{}, problem(c, ErrNotFound, false)
	}
	return parsed, nil
}

// in is a call about the caller's participant of a huddle: every body has participant_id.
type in struct {
	call
	huddleID      id.ID
	participantID id.ID
}

// enterHuddle reads the body into body, then the ids. participantID points into body.
func (h *routes) enterHuddle(c *httpx.Ctx, body any, participantID *string) (in, error) {
	if err := c.DecodeJSON(body); err != nil {
		return in{}, err
	}
	k, err := h.enter(c)
	if err != nil {
		return in{}, err
	}
	huddleID, err := pathID(c, "huddle_id")
	if err != nil {
		return in{}, err
	}
	// A participant id that does not parse is nobody's: the same answer as an unknown one.
	participant, err := id.Parse(*participantID)
	if err != nil {
		return in{}, problem(c, ErrNotFound, false)
	}
	return in{call: k, huddleID: huddleID, participantID: participant}, nil
}

func (h *routes) list(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	huddles, err := h.store.List(c.Context(), k.workspaceID, k.actorID)
	if err != nil {
		return problem(c, err, false)
	}
	enabled, err := h.store.Enabled(c.Context())
	if err != nil {
		return problem(c, err, false)
	}
	rings, err := h.store.Rings(c.Context(), k.workspaceID, k.actorID)
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(map[string]any{"enabled": enabled, "items": huddles, "rings": rings})
}

func (h *routes) join(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	conversationID, err := pathID(c, "conversation_id")
	if err != nil {
		return err
	}
	joined, err := h.store.Join(c.Context(), k.workspaceID, k.actorID, conversationID, c.RequestID())
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(joined)
}

func (h *routes) publish(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string         `json:"participant_id"`
		Offer         string         `json:"offer"`
		Tracks        []PublishTrack `json:"tracks"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	published, err := h.store.Publish(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Offer,
		body.Tracks)
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(published)
}

func (h *routes) unpublish(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string   `json:"participant_id"`
		Kinds         []string `json:"kinds"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.Unpublish(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Kinds); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

func (h *routes) subscribe(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
		Tracks        []struct {
			ParticipantID string `json:"participant_id"`
			Kind          string `json:"kind"`
		} `json:"tracks"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	wanted := make([]SubscribeTrack, len(body.Tracks))
	for i, t := range body.Tracks {
		publisher, err := id.Parse(t.ParticipantID)
		if err != nil {
			return httpx.Validation("tracks")
		}
		wanted[i] = SubscribeTrack{ParticipantID: publisher, Kind: t.Kind}
	}
	subscribed, err := h.store.Subscribe(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, wanted)
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(subscribed)
}

func (h *routes) renegotiate(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
		Answer        string `json:"answer"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.Renegotiate(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Answer); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

func (h *routes) restart(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
		Offer         string `json:"offer"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	answer, err := h.store.Restart(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Offer)
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(map[string]string{"answer": answer})
}

func (h *routes) unsubscribe(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string   `json:"participant_id"`
		Mids          []string `json:"mids"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.Unsubscribe(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Mids); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

func (h *routes) setState(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
		Muted         bool   `json:"muted"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.SetMuted(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Muted); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

func (h *routes) heartbeat(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	huddle, err := h.store.Heartbeat(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID)
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(map[string]any{"huddle": huddle})
}

func (h *routes) leave(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.Leave(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, c.RequestID()); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

// joinHuddle joins a live huddle by its id: the way in for a person who was asked into it.
func (h *routes) joinHuddle(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	huddleID, err := pathID(c, "huddle_id")
	if err != nil {
		return err
	}
	joined, err := h.store.JoinHuddle(c.Context(), k.workspaceID, k.actorID, huddleID, c.RequestID())
	if err != nil {
		return problem(c, err, false)
	}
	return c.OK(joined)
}

func (h *routes) invite(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string   `json:"participant_id"`
		UserIDs       []string `json:"user_ids"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	users := make([]id.ID, len(body.UserIDs))
	for i, text := range body.UserIDs {
		if users[i], err = id.Parse(text); err != nil {
			return httpx.Validation("user_ids")
		}
	}
	if err := h.store.Invite(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, users, c.RequestID()); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

func (h *routes) decline(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	huddleID, err := pathID(c, "huddle_id")
	if err != nil {
		return err
	}
	// The iPhone app names its PushKit token: the call on that phone is over already. Older apps send no body.
	var body struct {
		VoipToken *string `json:"voip_token"`
	}
	if c.R.Header.Get("Content-Type") != "" {
		if err := c.DecodeJSON(&body); err != nil {
			return err
		}
	}
	voipToken := ""
	if body.VoipToken != nil {
		voipToken, _ = push.NormalizedToken(*body.VoipToken)
	}
	if err := h.store.Decline(c.Context(), k.workspaceID, k.actorID, huddleID, voipToken); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

// ringing: a device of the caller shows the ring, so the person who calls sees "Ringing".
func (h *routes) ringing(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	huddleID, err := pathID(c, "huddle_id")
	if err != nil {
		return err
	}
	if err := h.store.RingSeen(c.Context(), k.workspaceID, k.actorID, huddleID); err != nil {
		return problem(c, err, false)
	}
	return c.NoContent()
}

// ---- Admin → Huddles ------------------------------------------------------------------------------------------

// requireRoot is a session (401), then an installation admin (403).
func (h *routes) requireRoot(c *httpx.Ctx) (id.ID, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return id.ID{}, err
	}
	admin, err := h.identity.IsInstallationAdmin(c.Context(), s.User.ID)
	if err != nil {
		return id.ID{}, httpx.Internal(err)
	}
	if !admin {
		return id.ID{}, httpx.NewError(http.StatusForbidden, "installation_admin_required",
			"Installation administrator required", "Only an installation administrator may do this.")
	}
	return s.User.ID, nil
}

func (h *routes) getSettings(c *httpx.Ctx) error {
	if _, err := h.requireRoot(c); err != nil {
		return err
	}
	view, err := h.store.Settings(c.Context())
	if err != nil {
		return problem(c, err, true)
	}
	return c.OK(view)
}

func (h *routes) saveSettings(c *httpx.Ctx) error {
	var body struct {
		AppID string `json:"app_id"`
		// Absent or null keeps the saved secret.
		AppSecret *string `json:"app_secret"`
		// Absent, null or "": no TURN key.
		TurnKeyID    *string `json:"turn_key_id"`
		TurnKeyToken *string `json:"turn_key_token"`
		// Absent: the default.
		EgressCapGB *int64 `json:"egress_cap_gb"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	actorID, err := h.requireRoot(c)
	if err != nil {
		return err
	}
	input := SettingsInput{AppID: body.AppID, AppSecret: body.AppSecret, TurnToken: body.TurnKeyToken,
		EgressCapGB: DefaultCapGB}
	if body.TurnKeyID != nil {
		input.TurnKeyID = *body.TurnKeyID
	}
	if body.EgressCapGB != nil {
		input.EgressCapGB = *body.EgressCapGB
	}
	if err := h.store.SaveSettings(c.Context(), actorID, input, c.RequestID()); err != nil {
		return problem(c, err, true)
	}
	view, err := h.store.Settings(c.Context())
	if err != nil {
		return problem(c, err, true)
	}
	return c.OK(view)
}

func (h *routes) removeSettings(c *httpx.Ctx) error {
	actorID, err := h.requireRoot(c)
	if err != nil {
		return err
	}
	if err := h.store.RemoveSettings(c.Context(), actorID, c.RequestID()); err != nil {
		return problem(c, err, true)
	}
	return c.NoContent()
}
