package push

// fork_voip.go (Fork): a huddle's ring as a phone call on the iPhone (.ai/huddles.md, "CallKit"). The app registers
// its PushKit token (push_voip_devices, apart from its alert token in push_devices); a ring goes to it as a VoIP push
// (topic <bundle id>.voip, apns-push-type voip), and the app shows the call with CallKit at once. Apple ends an app
// that gets a VoIP push and reports no call, and stops its VoIP pushes after that happens again and again, so a VoIP
// push goes only for a real call: the ring, and the end of a ring that still rings on the phone (answered or declined
// on another device, the caller left). A ring that nobody answers ends on the phone by itself (ring_seconds).

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// VoipSender sends a VoIP push (PushKit) to a token. DeviceClient is one.
type VoipSender interface {
	SendVoip(ctx context.Context, token string, payload []byte, expires time.Time) error
}

// Why a ring ends on the phone. The app shows "answered elsewhere", "declined elsewhere" or "ended".
const (
	RingAnswered = "answered"
	RingDeclined = "declined"
	RingEnded    = "ended"
)

// VoipCall is the app's call in a VoIP push: a ring, or the end of one.
type VoipCall struct {
	// "ring" or "end".
	Type           string `json:"type"`
	HuddleID       id.ID  `json:"huddle_id"`
	WorkspaceID    id.ID  `json:"workspace_id"`
	ConversationID id.ID  `json:"conversation_id"`
	// The recipient: an app with several accounts opens the one the call is for.
	UserID id.ID `json:"user_id"`
	// A ring: who calls, and how long the phone rings without an answer.
	Caller      string `json:"caller,omitempty"`
	RingSeconds int64  `json:"ring_seconds,omitempty"`
	// An end: RingAnswered, RingDeclined or RingEnded.
	Reason string `json:"reason,omitempty"`
}

// VoipPayload is the APNs body of a VoIP push. No aps dictionary: a VoIP push shows nothing by itself.
func VoipPayload(call VoipCall) []byte {
	payload, _ := jsonx.Marshal(map[string]any{"orbit_call": call})
	return payload
}

// SendVoip sends a VoIP push. expires is when APNs drops it for a phone it cannot reach: a ring is worth nothing
// after its end.
func (d *DeviceClient) SendVoip(ctx context.Context, token string, payload []byte, expires time.Time) error {
	credentials := d.credentials
	bearer := credentials.currentToken()
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, d.host+"/3/device/"+token, bytes.NewReader(payload))
	if err != nil {
		return failed("APNs request: " + err.Error())
	}
	request.Header.Set("authorization", "bearer "+bearer)
	request.Header.Set("apns-topic", credentials.topic+".voip")
	request.Header.Set("apns-push-type", "voip")
	request.Header.Set("apns-priority", "10")
	request.Header.Set("apns-expiration", strconv.FormatInt(expires.Unix(), 10))
	request.Header.Set("content-type", "application/json")
	response, err := d.client.Do(request)
	if err != nil {
		return busy("APNs did not answer")
	}
	defer response.Body.Close()
	apnsID := response.Header.Get("apns-id")
	if response.StatusCode == http.StatusOK {
		slog.Info("APNs took the iPhone VoIP push", "apns_id", apnsID)
		return nil
	}
	var refusal struct {
		Reason string `json:"reason"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	_ = json.Unmarshal(raw, &refusal)
	slog.Info("APNs refused the iPhone VoIP push", "apns_id", apnsID, "status", response.StatusCode, "reason", refusal.Reason)
	if refusal.Reason == "ExpiredProviderToken" {
		credentials.expired(bearer)
	}
	return apnsOutcome(response.StatusCode, refusal.Reason)
}

func (s *Service) voipSender() VoipSender {
	sender, _ := s.deviceSender().(VoipSender)
	return sender
}

// RegisterVoipDevice stores the PushKit token for the user and the session. A token has one row: it moves to whoever
// registers it last. A user keeps the newest MaxSubscriptions only. Callers check the token (NormalizedToken).
func (s *Service) RegisterVoipDevice(ctx context.Context, userID, sessionID id.ID, token string, now timestamp.Millis) error {
	var rowID id.ID
	var createdAt timestamp.Millis
	return s.upsertNewest(ctx, "push_voip_devices", userID, &rowID, &createdAt,
		"INSERT INTO push_voip_devices (id, user_id, session_id, token, created_at) VALUES ($1, $2, $3, $4, $5) "+
			"ON CONFLICT (token) DO UPDATE SET user_id = excluded.user_id, session_id = excluded.session_id, "+
			"failures = 0 RETURNING id, created_at",
		id.New(), userID, sessionID, token, now)
}

// UnregisterVoipDevice removes the user's PushKit token; nothing happens when it is not theirs.
func (s *Service) UnregisterVoipDevice(ctx context.Context, userID id.ID, token string) error {
	_, err := s.database.Pool().ExecContext(ctx, "DELETE FROM push_voip_devices WHERE token = $1 AND user_id = $2",
		token, userID)
	return err
}

// voipDevice is a push_voip_devices row of a live session.
type voipDevice struct {
	id, token string
	session   id.ID
}

func (s *Service) voipDevices(ctx context.Context, userID id.ID) ([]voipDevice, error) {
	var devices []voipDevice
	err := s.liveDevices(ctx, "SELECT devices.id, devices.token, devices.session_id FROM push_voip_devices AS devices "+
		"JOIN sessions ON sessions.id = devices.session_id "+
		"WHERE devices.user_id = $1 AND sessions.revoked_at IS NULL "+
		"AND sessions.idle_expires_at > $2 AND sessions.absolute_expires_at > $3", userID,
		func(rows *sql.Rows) error {
			var d voipDevice
			if err := rows.Scan(&d.id, &d.token, &d.session); err != nil {
				return err
			}
			devices = append(devices, d)
			return nil
		})
	return devices, err
}

// deliverVoip sends the call to every PushKit token of the user whose session is still good, but the one named
// except; it returns the sessions of the phones that took it. A token APNs no longer knows is removed, and one that
// fails again and again too.
func (s *Service) deliverVoip(ctx context.Context, userID id.ID, call VoipCall, expires time.Time, except string) ([]id.ID, error) {
	sender := s.voipSender()
	if sender == nil {
		return nil, nil
	}
	devices, err := s.voipDevices(ctx, userID)
	if err != nil {
		return nil, err
	}
	devices = slices.DeleteFunc(devices, func(d voipDevice) bool { return d.token == except })
	if len(devices) == 0 {
		return nil, nil
	}
	payload := VoipPayload(call)
	results := sendAll(len(devices), func(i int) error {
		return sendTwice(ctx, func() error { return sender.SendVoip(ctx, devices[i].token, payload, expires) })
	})
	pool := s.database.Pool()
	var took []id.ID
	for i, result := range results {
		rowID := devices[i].id
		if result == nil {
			took = append(took, devices[i].session)
			if _, err := pool.ExecContext(ctx, "UPDATE push_voip_devices SET failures = 0 WHERE id = $1 AND failures > 0",
				rowID); err != nil {
				return nil, err
			}
			continue
		}
		kind, reason := sendKind(result)
		if kind == Gone {
			slog.Info("iPhone VoIP push not sent: APNs no longer knows the token, removed", "user_id", userID.String())
			if _, err := pool.ExecContext(ctx, "DELETE FROM push_voip_devices WHERE id = $1", rowID); err != nil {
				return nil, err
			}
			continue
		}
		slog.Warn("iPhone VoIP push not sent", "reason", reason)
		if _, err := pool.ExecContext(ctx, "UPDATE push_voip_devices SET failures = failures + 1 WHERE id = $1",
			rowID); err != nil {
			return nil, err
		}
		if _, err := pool.ExecContext(ctx, "DELETE FROM push_voip_devices WHERE id = $1 AND failures >= $2",
			rowID, int64(maxFailures)); err != nil {
			return nil, err
		}
	}
	return took, nil
}
