package huddles

// voice_routes.go: the routes of the listening agent (.ai/huddle-voice.md): its switch in a huddle, the workspace's
// choice, the Workers AI account of Admin → Huddles, and the WebSocket that Cloudflare's adapters open.

import (
	"errors"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
)

func registerVoice(r *httpx.Router, h *routes) {
	const huddle = "/api/v1/workspaces/{workspace_id}/chat/huddles/{huddle_id}"
	r.Handle("POST "+huddle+"/voice", h.startVoice)
	r.Handle("POST "+huddle+"/voice/stop", h.stopVoice)
	r.Handle("POST "+huddle+"/voice/quiet", h.quietVoice)
	r.Handle("GET "+huddle+"/voice/tips", h.voiceTips)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/settings/huddle-tips", h.getTipSettings)
	r.Handle("PUT /api/v1/workspaces/{workspace_id}/settings/huddle-tips", h.saveTipSettings)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/settings/huddle-voice", h.getVoiceSettings)
	r.Handle("PUT /api/v1/workspaces/{workspace_id}/settings/huddle-voice", h.saveVoiceSettings)
	r.Handle("GET /api/v1/admin/settings/huddles/ai", h.getAISettings)
	r.Handle("PUT /api/v1/admin/settings/huddles/ai", h.saveAISettings)
	// Cloudflare's adapters: no session, the token in the path is the proof (voice_room.go).
	r.HandleHTTP("GET "+voicePath+"{token}", http.HandlerFunc(h.store.voiceHandler), true)
}

func voiceProblem(c *httpx.Ctx, err error) error {
	var (
		off     *VoiceOffError
		aiError *AIError
	)
	switch {
	case errors.As(err, &off):
		return httpx.NewError(http.StatusConflict, "huddle_voice_off", "The agent cannot listen", off.Detail)
	case errors.As(err, &aiError):
		c.Log().Warn("Workers AI", "status", aiError.Status, "detail", aiError.Detail)
		detail := aiError.Error()
		if aiError.Status == http.StatusUnauthorized || aiError.Status == http.StatusForbidden {
			detail = "Cloudflare refused this token: it needs the Workers AI Read and Edit permissions of this account."
		}
		return httpx.NewError(http.StatusBadGateway, "workers_ai_unavailable", "Workers AI unavailable", detail)
	}
	return problem(c, err, false)
}

func (h *routes) voiceSwitch(c *httpx.Ctx, change func(k in) error) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := change(k); err != nil {
		return voiceProblem(c, err)
	}
	return c.NoContent()
}

func (h *routes) startVoice(c *httpx.Ctx) error {
	return h.voiceSwitch(c, func(k in) error {
		return h.store.StartVoice(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, c.RequestID())
	})
}

func (h *routes) stopVoice(c *httpx.Ctx) error {
	return h.voiceSwitch(c, func(k in) error {
		return h.store.StopVoice(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, c.RequestID())
	})
}

func (h *routes) quietVoice(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
		Quiet         bool   `json:"quiet"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.SetVoiceQuiet(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Quiet,
		c.RequestID()); err != nil {
		return voiceProblem(c, err)
	}
	return c.NoContent()
}

func (h *routes) getVoiceSettings(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	settings, err := h.store.GetVoiceSettings(c.Context(), k.workspaceID, k.actorID)
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(settings)
}

func (h *routes) saveVoiceSettings(c *httpx.Ctx) error {
	var body VoiceSettingsInput
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	settings, err := h.store.SaveVoiceSettings(c.Context(), k.workspaceID, k.actorID, body, c.RequestID())
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(settings)
}

func (h *routes) getAISettings(c *httpx.Ctx) error {
	if _, err := h.requireRoot(c); err != nil {
		return err
	}
	view, err := h.store.AISettings(c.Context())
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(view)
}

func (h *routes) saveAISettings(c *httpx.Ctx) error {
	var body struct {
		// "": remove the account.
		AccountID string `json:"account_id"`
		// Absent or null keeps the saved token.
		Token *string `json:"token"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	actorID, err := h.requireRoot(c)
	if err != nil {
		return err
	}
	if err := h.store.SaveAISettings(c.Context(), actorID, body.AccountID, body.Token, c.RequestID()); err != nil {
		return voiceProblem(c, err)
	}
	view, err := h.store.AISettings(c.Context())
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(view)
}

// voiceTips is the caller's own private tips of a huddle; nobody else's.
func (h *routes) voiceTips(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	huddleID, err := pathID(c, "huddle_id")
	if err != nil {
		return err
	}
	tips, err := h.store.Tips(c.Context(), k.workspaceID, k.actorID, huddleID)
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(map[string]any{"items": tips})
}

func (h *routes) getTipSettings(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	settings, err := h.store.GetTipSettings(c.Context(), k.workspaceID, k.actorID)
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(settings)
}

func (h *routes) saveTipSettings(c *httpx.Ctx) error {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	settings, err := h.store.SaveTipSettings(c.Context(), k.workspaceID, k.actorID, body.Enabled)
	if err != nil {
		return voiceProblem(c, err)
	}
	return c.OK(settings)
}
