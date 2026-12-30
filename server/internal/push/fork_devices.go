package push

// fork_devices.go (Fork, F8): the iPhone app's pushes.
// One table, push_devices, for the app's APNs tokens; one APNs host for every device (ORBIT_APNS_SANDBOX picks the
// development one); each push carries the app icon's badge (fork_badge.go), and a push without a notice changes
// the badge only. Upstream's apns_devices and fcm_devices are not used.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// badgeCollapseID is the apns-collapse-id of a badge-only push: a newer one replaces one that still waits.
const badgeCollapseID = "badge"

// DeviceSender sends a device's push: the notice and the app icon's badge, to the device token. A push without a
// notice changes the badge only: nothing shows and nothing sounds.
type DeviceSender interface {
	Send(ctx context.Context, token string, userID id.ID, notice *Notice, badge int64) error
	// SendCleared sends a background push that names the tags of notifications that are read (fork_cleared.go).
	SendCleared(ctx context.Context, token string, userID id.ID, tags []string) error
}

// PushDeviceRecord is a phone the user gets pushes on.
type PushDeviceRecord struct {
	ID        id.ID            `json:"id"`
	Label     string           `json:"label"`
	CreatedAt timestamp.Millis `json:"created_at"`
}

// NormalizedToken is the token in the form APNs takes (lowercase hex); ok is false when it is not a device token.
func NormalizedToken(token string) (string, bool) {
	token = strings.TrimSpace(token)
	if len(token) < 32 || len(token) > 200 {
		return "", false
	}
	for i := 0; i < len(token); i++ {
		if !isHexDigit(token[i]) {
			return "", false
		}
	}
	return strings.ToLower(token), true
}

// RingSound is the sound file of a huddle's ring in the iPhone app's bundle (apps/mobile/assets/sounds).
const RingSound = "huddle-ring.wav"

// DevicePayload is the APNs body of a notice: the alert, the app icon's badge, and the page to open (url) for the
// app. Without a notice, the badge only. The app's expo-notifications reads a remote push's data from its body
// object only, so url and tag are there too (at the top level for an app that reads the whole payload). user_id is
// the recipient: an app with several accounts opens the one the notice is for, and drops it for an account it does
// not have.
func DevicePayload(userID id.ID, notice *Notice, badge int64) []byte {
	badge = max(badge, 0)
	if notice == nil {
		payload, _ := jsonx.Marshal(map[string]any{"aps": map[string]any{"badge": badge}})
		return payload
	}
	aps := map[string]any{
		"alert":     map[string]any{"title": notice.Title, "body": notice.Body},
		"sound":     "default",
		"thread-id": notice.Tag,
		"badge":     badge,
	}
	if notice.Ring {
		// A huddle rings: the app's ring sound (a build without the file plays the default sound), and a
		// time-sensitive notice, which also shows in a Focus (a build without the entitlement gets a normal one).
		aps["sound"], aps["interruption-level"] = RingSound, "time-sensitive"
	}
	payload := map[string]any{
		"aps":     aps,
		"url":     notice.URL,
		"tag":     notice.Tag,
		"user_id": userID.String(),
		"body":    map[string]any{"url": notice.URL, "tag": notice.Tag, "user_id": userID.String()},
	}
	if notice.Chat != nil {
		// A chat message goes through the app's notification extension, which shows it as a message from the sender
		// with their picture (icon); a build without the extension shows the alert as it is.
		aps["mutable-content"] = 1
		chat := map[string]any{"sender_id": notice.Chat.SenderID, "sender_name": notice.Chat.SenderName,
			"conversation_id": notice.Chat.ConversationID}
		if notice.Chat.GroupName != "" {
			chat["group_name"] = notice.Chat.GroupName
		}
		if notice.Icon != nil {
			chat["avatar"] = *notice.Icon
		}
		payload["chat"] = chat
	}
	body, _ := jsonx.Marshal(payload)
	return body
}

// apnsOutcome is what an APNs answer means for the device.
func apnsOutcome(status int, reason string) error {
	refused := fmt.Sprintf("APNs %d %s", status, reason)
	switch {
	case status == http.StatusOK:
		return nil
	// The app was removed, or the token is not one of this app (or of this APNs environment).
	case status == 410 || status == 400 && (reason == "BadDeviceToken" || reason == "DeviceTokenNotForTopic"):
		return gone()
	case status == 403 && reason == "ExpiredProviderToken", status == 429, status >= 500 && status <= 599:
		return busy(refused)
	}
	return failed(refused)
}

// DeviceClient sends to APNs over HTTP/2 with the team's key, to the production host or (ORBIT_APNS_SANDBOX) the
// development one.
type DeviceClient struct {
	client      *http.Client
	credentials *apnsCredentials
	host        string
}

// NewDeviceClient is the sender of the ORBIT_APNS_* settings; an error when the key is not a .p8 key.
func NewDeviceClient(cfg *config.APNSConfig) (*DeviceClient, error) {
	apns, err := NewApnsClient(cfg)
	if err != nil {
		return nil, err
	}
	host := apnsProductionHost
	if cfg.Sandbox {
		host = apnsSandboxHost
	}
	return &DeviceClient{client: apns.client, credentials: apns.credentials, host: host}, nil
}

func (d *DeviceClient) Send(ctx context.Context, token string, userID id.ID, notice *Notice, badge int64) error {
	body := DevicePayload(userID, notice, badge)
	if len(body) > ApnsMaxPayloadBytes {
		return failed("the notice is too large")
	}
	// Apple: the alert type is for an alert, a sound or a badge. A badge-only push goes at the priority that saves
	// the phone's power, and a newer one replaces it. An alert has no collapse id: one with the tag of a notification
	// still in the iPhone's list (a conversation's earlier message) replaced it there without a banner or a sound,
	// so a second answer in a DM went unseen. thread-id still groups a conversation's notifications.
	if notice == nil {
		return d.post(ctx, token, body, "alert", "5", badgeCollapseID, "badge")
	}
	return d.post(ctx, token, body, "alert", "10", "", "alert")
}

// clearedCollapseID is the apns-collapse-id of a background push with read tags: a newer one replaces one that waits.
const clearedCollapseID = "cleared"

// SendCleared: Apple wants a background push with only content-available in aps, the background type and priority 5.
func (d *DeviceClient) SendCleared(ctx context.Context, token string, userID id.ID, tags []string) error {
	body := ClearedPayload(userID, tags)
	if len(body) > ApnsMaxPayloadBytes {
		return failed("the push is too large")
	}
	return d.post(ctx, token, body, "background", "5", clearedCollapseID, "cleared")
}

// post sends one push to APNs; what names the push in the log.
func (d *DeviceClient) post(ctx context.Context, token string, body []byte, pushType, priority, collapseID,
	what string) error {
	credentials := d.credentials
	bearer := credentials.currentToken()
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, d.host+"/3/device/"+token, bytes.NewReader(body))
	if err != nil {
		return failed("APNs request: " + err.Error())
	}
	request.Header.Set("authorization", "bearer "+bearer)
	request.Header.Set("apns-topic", credentials.topic)
	request.Header.Set("apns-push-type", pushType)
	request.Header.Set("apns-priority", priority)
	request.Header.Set("apns-expiration", strconv.FormatInt(timestamp.Now().Int64()/1000+ttlSeconds, 10))
	request.Header.Set("content-type", "application/json")
	if collapseID != "" {
		request.Header.Set("apns-collapse-id", collapseID)
	}
	response, err := d.client.Do(request)
	if err != nil {
		return busy("APNs did not answer")
	}
	defer response.Body.Close()
	// APNs' id of the push: what Apple's Push Notifications Console finds it by.
	apnsID := response.Header.Get("apns-id")
	if response.StatusCode == http.StatusOK {
		slog.Info("APNs took the iPhone push", "apns_id", apnsID, "push", what)
		return nil
	}
	var refusal struct {
		Reason string `json:"reason"`
	}
	raw, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	_ = json.Unmarshal(raw, &refusal)
	slog.Info("APNs refused the iPhone push", "apns_id", apnsID, "push", what,
		"status", response.StatusCode, "reason", refusal.Reason)
	if refusal.Reason == "ExpiredProviderToken" {
		// The next send makes a new token.
		credentials.expired(bearer)
	}
	return apnsOutcome(response.StatusCode, refusal.Reason)
}

// SetDeviceSender sends the iPhone app's pushes through this sender from now on; the first one set stays.
func (s *Service) SetDeviceSender(sender DeviceSender) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.devices == nil {
		s.devices = sender
	}
}

func (s *Service) deviceSender() DeviceSender {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.devices
}

// RegisterDevice stores the device for the user and the session. A token has one row: it moves to whoever
// registers it last. A user keeps the newest MaxSubscriptions only. Callers check the token (NormalizedToken).
func (s *Service) RegisterDevice(ctx context.Context, userID, sessionID id.ID, token, label string,
	now timestamp.Millis) (PushDeviceRecord, error) {
	record := PushDeviceRecord{Label: label}
	err := s.upsertNewest(ctx, "push_devices", userID, &record.ID, &record.CreatedAt,
		"INSERT INTO push_devices (id, user_id, session_id, token, label, created_at) "+
			"VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (token) DO UPDATE SET "+
			"user_id = excluded.user_id, session_id = excluded.session_id, label = excluded.label, "+
			"failures = 0 RETURNING id, created_at",
		id.New(), userID, sessionID, token, label, now)
	return record, err
}

// UnregisterDevice removes the user's device with this token; nothing happens when it is not theirs.
func (s *Service) UnregisterDevice(ctx context.Context, userID id.ID, token string) error {
	_, err := s.database.Pool().ExecContext(ctx, "DELETE FROM push_devices WHERE token = $1 AND user_id = $2",
		token, userID)
	return err
}

// deliverDevices pushes to every device of the user whose session is still good, but the sessions in called; it
// returns how many took it. A device that APNs no longer knows is removed, and one that fails again and again too.
// Without a notice, the badge goes only when it is not the one the devices got last.
func (s *Service) deliverDevices(ctx context.Context, userID id.ID, notice *Notice, called []id.ID) (int, error) {
	sender := s.deviceSender()
	if sender == nil {
		return 0, nil
	}
	devices, err := s.iphones(ctx, userID, called)
	if err != nil || len(devices) == 0 {
		return 0, err
	}
	badge, err := s.BadgeCount(ctx, userID)
	if err != nil {
		return 0, err
	}
	if last, known := s.sentBadge(userID, badge); notice == nil && known && last == badge {
		return 0, nil
	}
	results := sendAll(len(devices), func(i int) error {
		// A busy APNs gets the push once more.
		return sendTwice(ctx, func() error { return sender.Send(ctx, devices[i].token, userID, notice, badge) })
	})
	pool := s.database.Pool()
	sent := 0
	for i, result := range results {
		rowID := devices[i].id
		if result == nil {
			sent++
			if _, err := pool.ExecContext(ctx, "UPDATE push_devices SET failures = 0 WHERE id = $1 AND failures > 0",
				rowID); err != nil {
				return 0, err
			}
			continue
		}
		kind, reason := sendKind(result)
		if kind == Gone {
			slog.Info("iPhone push not sent: APNs no longer knows the device, removed", "user_id", userID.String())
			if _, err := pool.ExecContext(ctx, "DELETE FROM push_devices WHERE id = $1", rowID); err != nil {
				return 0, err
			}
			continue
		}
		slog.Warn("iPhone push not sent", "reason", reason)
		if _, err := pool.ExecContext(ctx, "UPDATE push_devices SET failures = failures + 1 WHERE id = $1",
			rowID); err != nil {
			return 0, err
		}
		if _, err := pool.ExecContext(ctx, "DELETE FROM push_devices WHERE id = $1 AND failures >= $2",
			rowID, int64(maxFailures)); err != nil {
			return 0, err
		}
	}
	if notice != nil && sent > 0 {
		s.rememberShown(userID, notice.Tag)
	}
	return sent, nil
}

// badgeCheckTimeout bounds a badge-only push that runs after a response went out.
const badgeCheckTimeout = time.Minute
