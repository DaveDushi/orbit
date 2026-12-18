package huddles

// notes_routes.go: the routes of huddle notes (.ai/huddle-notes.md, section 4).

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func registerNotes(r *httpx.Router, h *routes) {
	const chat = "/api/v1/workspaces/{workspace_id}/chat"
	const huddle = chat + "/huddles/{huddle_id}"
	r.Handle("POST "+huddle+"/notes", h.startNotes)
	r.Handle("POST "+huddle+"/notes/stop", h.stopNotes)
	r.Handle("POST "+huddle+"/notes/audio", h.notesAudio)
	r.Handle("POST "+huddle+"/notes/segments", h.notesSegments)
	r.Handle("GET "+chat+"/huddle-notes", h.listNotes)
	r.Handle("GET "+chat+"/huddle-notes/{notes_id}", h.getNotes)
	r.Handle("GET "+chat+"/huddle-notes/{notes_id}/draft", h.getDraft)
	r.Handle("PUT "+chat+"/huddle-notes/{notes_id}/draft", h.saveDraft)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/settings/huddle-notes", h.getNotesSettings)
	r.Handle("PUT /api/v1/workspaces/{workspace_id}/settings/huddle-notes", h.saveNotesSettings)
}

// notesProblem maps the notes' errors, then the huddles' ones.
func notesProblem(c *httpx.Ctx, err error) error {
	var off *NotesOffError
	switch {
	case errors.Is(err, ErrNotesNotFound):
		return httpx.NewError(http.StatusNotFound, "huddle_notes_not_found", "Not found", "These notes are not available.")
	case errors.As(err, &off):
		return httpx.NewError(http.StatusConflict, "huddle_notes_off", "Notes are off", off.Detail)
	case errors.Is(err, ErrNotesBusy):
		return httpx.NewError(http.StatusServiceUnavailable, "huddle_notes_busy", "Transcription busy",
			"The server is transcribing other pieces. Try again in a moment.")
	case errors.Is(err, ErrAudioTooLarge):
		return httpx.NewError(http.StatusRequestEntityTooLarge, "request_too_large", "Request too large",
			"An audio piece may be at most 1 MB.")
	}
	return problem(c, err, false)
}

func (h *routes) startNotes(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	on, err := h.store.StartNotes(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, c.RequestID())
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(map[string]any{"notes": on})
}

func (h *routes) stopNotes(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string `json:"participant_id"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	if err := h.store.StopNotes(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, c.RequestID()); err != nil {
		return notesProblem(c, err)
	}
	return c.NoContent()
}

// notesAudio takes one audio piece as the raw body; the participant and the times are in the query.
func (h *routes) notesAudio(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	huddleID, err := pathID(c, "huddle_id")
	if err != nil {
		return err
	}
	query := c.R.URL.Query()
	participantID, err := id.Parse(query.Get("participant_id"))
	if err != nil {
		return problem(c, ErrNotFound, false)
	}
	started, errS := strconv.ParseInt(query.Get("started_at"), 10, 64)
	ended, errE := strconv.ParseInt(query.Get("ended_at"), 10, 64)
	if errS != nil || errE != nil {
		return httpx.Validation("started_at")
	}
	segment, err := h.store.AddAudio(c.Context(), k.workspaceID, k.actorID, huddleID, participantID,
		SegmentInput{StartedAt: timestamp.Millis(started), EndedAt: timestamp.Millis(ended)},
		c.R.Header.Get("Content-Type"), c.R.Body)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(map[string]any{"segment": segment})
}

func (h *routes) notesSegments(c *httpx.Ctx) error {
	var body struct {
		ParticipantID string         `json:"participant_id"`
		Segments      []SegmentInput `json:"segments"`
	}
	k, err := h.enterHuddle(c, &body, &body.ParticipantID)
	if err != nil {
		return err
	}
	segments, err := h.store.AddSegments(c.Context(), k.workspaceID, k.actorID, k.huddleID, k.participantID, body.Segments)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(map[string]any{"segments": segments})
}

// notesID is the notes id of the path; one that does not parse names nothing.
func notesID(c *httpx.Ctx) (id.ID, error) {
	parsed, err := id.Parse(c.Path("notes_id"))
	if err != nil {
		return id.ID{}, notesProblem(c, ErrNotesNotFound)
	}
	return parsed, nil
}

func (h *routes) listNotes(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	query := c.R.URL.Query()
	var conversationID *id.ID
	if text := query.Get("conversation_id"); text != "" {
		parsed, err := id.Parse(text)
		if err != nil {
			return c.OK(map[string]any{"items": []NotesView{}})
		}
		conversationID = &parsed
	}
	limit := 20
	if text := query.Get("limit"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > 100 {
			return httpx.Validation("limit")
		}
		limit = n
	}
	list, err := h.store.ListNotes(c.Context(), k.workspaceID, k.actorID, conversationID, limit)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(map[string]any{"items": list})
}

func (h *routes) getNotes(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	notes, err := notesID(c)
	if err != nil {
		return err
	}
	view, err := h.store.GetNotes(c.Context(), k.workspaceID, k.actorID, notes)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(view)
}

func (h *routes) getDraft(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	notes, err := notesID(c)
	if err != nil {
		return err
	}
	draft, err := h.store.GetDraft(c.Context(), k.workspaceID, k.actorID, notes)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(draft)
}

func (h *routes) saveDraft(c *httpx.Ctx) error {
	var body struct {
		Body string `json:"body"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	notes, err := notesID(c)
	if err != nil {
		return err
	}
	draft, err := h.store.SaveDraft(c.Context(), k.workspaceID, k.actorID, notes, body.Body)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(draft)
}

func (h *routes) getNotesSettings(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	settings, err := h.store.GetNotesSettings(c.Context(), k.workspaceID, k.actorID)
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(settings)
}

func (h *routes) saveNotesSettings(c *httpx.Ctx) error {
	var body struct {
		Enabled       bool   `json:"enabled"`
		RetentionDays *int64 `json:"retention_days"`
		SaveToDrive   *bool  `json:"save_to_drive"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	settings, err := h.store.SaveNotesSettings(c.Context(), k.workspaceID, k.actorID, body.Enabled, body.RetentionDays,
		body.SaveToDrive, c.RequestID())
	if err != nil {
		return notesProblem(c, err)
	}
	return c.OK(settings)
}
