package push

// fork_routes.go (Fork, F8): the iPhone app's routes (apps/server/src/auth_routes/push.rs): its device, and the
// number on its icon.

import (
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func registerFork(r *httpx.Router, h *routes) {
	r.Handle("POST /api/v1/push/devices", h.registerPushDevice)
	r.Handle("DELETE /api/v1/push/devices", h.unregisterPushDeviceByBody)
	r.Handle("DELETE /api/v1/push/devices/{token}", h.unregisterPushDevice)
	r.Handle("GET /api/v1/push/badge", h.getPushBadge)
	r.Handle("POST /api/v1/push/notifications/read", h.readPushNotifications)
	r.Handle("POST /api/v1/push/voip-devices", h.registerVoipDevice)
	r.Handle("DELETE /api/v1/push/voip-devices", h.unregisterVoipDevice)
}

func invalidDevice(instance string) error {
	return withInstance(httpx.NewError(http.StatusUnprocessableEntity, "invalid_device", "Invalid device",
		"The token is not an APNs device token."), instance)
}

type pushDeviceBody struct {
	// The iPhone app's APNs device token, hex.
	Token string `json:"token"`
	// What the list of devices shows, e.g. "iPhone".
	Label string `json:"label"`
}

// registerPushDevice registers the iPhone the app runs on for push notifications, for the signed-in user and this
// session: signing out (or the session ending) stops its pushes. A token registered by another user moves to this
// one.
func (h *routes) registerPushDevice(c *httpx.Ctx) error {
	var body pushDeviceBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	s, err := h.session(c, "")
	if err != nil {
		return err
	}
	token, ok := NormalizedToken(body.Token)
	if !ok {
		return invalidDevice("")
	}
	record, err := h.service.RegisterDevice(c.Context(), s.User.ID, s.ID, token, label(body.Label), timestamp.Now())
	if err != nil {
		return internal(err, "")
	}
	return c.OK(record)
}

type pushDeviceTokenBody struct {
	// The iPhone app's APNs device token, hex.
	Token string `json:"token"`
}

// unregisterPushDeviceByBody stops the pushes to one of the user's iPhones (the app calls it before it signs out).
// Nothing happens for a token of another user. The token is in the body, so no access log keeps it.
func (h *routes) unregisterPushDeviceByBody(c *httpx.Ctx) error {
	var body pushDeviceTokenBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	s, err := h.session(c, "")
	if err != nil {
		return err
	}
	token, ok := NormalizedToken(body.Token)
	if !ok {
		return invalidDevice("")
	}
	if err := h.service.UnregisterDevice(c.Context(), s.User.ID, token); err != nil {
		return internal(err, "")
	}
	return c.NoContent()
}

// unregisterPushDevice is unregisterPushDeviceByBody with the token in the path: for the iPhone app builds before
// the body route (TestFlight build 15 and older).
func (h *routes) unregisterPushDevice(c *httpx.Ctx) error {
	const instance = "/api/v1/push/devices/{token}"
	s, err := h.session(c, instance)
	if err != nil {
		return err
	}
	token, ok := NormalizedToken(c.Path("token"))
	if !ok {
		return invalidDevice(instance)
	}
	if err := h.service.UnregisterDevice(c.Context(), s.User.ID, token); err != nil {
		return internal(err, instance)
	}
	return c.NoContent()
}

type pushBadge struct {
	// Unread chat (as the Chat tab counts it) plus unread inbox notifications, in every workspace of the user.
	Count int64 `json:"count"`
}

// getPushBadge is the number the iPhone app shows on its icon. Each APNs push carries it too; the app asks again
// when it opens and when the user reads something.
func (h *routes) getPushBadge(c *httpx.Ctx) error {
	s, err := h.session(c, "")
	if err != nil {
		return err
	}
	count, err := h.service.BadgeCount(c.Context(), s.User.ID)
	if err != nil {
		return internal(err, "")
	}
	return c.OK(pushBadge{Count: count})
}

type pushTagsBody struct {
	// The tags of the notifications the iPhone shows (each push's `tag`), at most 40.
	Tags []string `json:"tags"`
}

type pushReadTags struct {
	// The tags whose notifications are read (or answered, or gone): the app removes them.
	Read []string `json:"read"`
}

// readPushNotifications says which of the iPhone's notifications show something the user has read since: the app
// asks when it opens and after each read, and removes those (fork_cleared.go).
func (h *routes) readPushNotifications(c *httpx.Ctx) error {
	var body pushTagsBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	s, err := h.session(c, "")
	if err != nil {
		return err
	}
	if len(body.Tags) > MaxReadTags {
		return httpx.NewError(http.StatusUnprocessableEntity, "too_many_tags", "Too many tags", "Send at most 40 tags.")
	}
	read, err := h.service.ReadTags(c.Context(), s.User.ID, body.Tags)
	if err != nil {
		return internal(err, "")
	}
	if read == nil {
		read = []string{}
	}
	return c.OK(pushReadTags{Read: read})
}

// registerVoipDevice registers the iPhone's PushKit token for the signed-in user and this session: a huddle's ring
// comes to it as a phone call (CallKit). Signing out (or the session ending) stops it. A token registered by another
// user moves to this one.
func (h *routes) registerVoipDevice(c *httpx.Ctx) error {
	var body pushDeviceTokenBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	s, err := h.session(c, "")
	if err != nil {
		return err
	}
	token, ok := NormalizedToken(body.Token)
	if !ok {
		return invalidDevice("")
	}
	if err := h.service.RegisterVoipDevice(c.Context(), s.User.ID, s.ID, token, timestamp.Now()); err != nil {
		return internal(err, "")
	}
	return c.NoContent()
}

// unregisterVoipDevice stops the calls to one of the user's iPhones (sign-out, or CallKit is off on the phone).
// Nothing happens for a token of another user.
func (h *routes) unregisterVoipDevice(c *httpx.Ctx) error {
	var body pushDeviceTokenBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	s, err := h.session(c, "")
	if err != nil {
		return err
	}
	token, ok := NormalizedToken(body.Token)
	if !ok {
		return invalidDevice("")
	}
	if err := h.service.UnregisterVoipDevice(c.Context(), s.User.ID, token); err != nil {
		return internal(err, "")
	}
	return c.NoContent()
}
