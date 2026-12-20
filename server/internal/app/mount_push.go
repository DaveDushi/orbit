package app

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/push"
)

// Push notifications (D6): the push routes, the chat hook, the APNs sender and the inbox loop.
//
// Fork (F8): the iPhone app's push_devices and badge, one APNs host (ORBIT_APNS_SANDBOX); no FCM. A wrong APNs
// key turns iPhone push off with an error in the log; the server still starts.
func init() {
	register(func(m *Mount) error {
		service := push.Of(m.DB)
		service.SetOrigin(m.Config.HTTP.PublicOrigin)
		if m.Config.APNSError != "" { // Fork (S2b): wrong ORBIT_APNS_* settings, see config.APNSError.
			slog.Error("iPhone push (APNs) is off", "error", m.Config.APNSError)
		}
		if m.Config.APNS != nil {
			client, err := push.NewDeviceClient(m.Config.APNS)
			if err != nil {
				slog.Error("iPhone push (APNs) is off", "error", err.Error())
			} else {
				slog.Info("iPhone push (APNs) is on", "topic", m.Config.APNS.Topic, "sandbox", m.Config.APNS.Sandbox)
				service.SetDeviceSender(client)
			}
		}
		push.Register(m.Router, m.Auth, service)
		chat.PushChatMessage = func(database *db.Database, message *chat.MessageRecord) {
			push.Of(database).ChatMessage(message)
		}
		chat.PushHeld = func(database *db.Database, userID, sessionID id.ID, events []json.RawMessage) {
			go func() {
				if err := push.Of(database).Held(context.Background(), userID, sessionID, events); err != nil {
					slog.Warn("held push", "error", err.Error())
				}
			}()
		}
		hooks.SetPushBadgeChanged(service.BadgeChanged)
		m.Service("push inbox", service.RunInboxService)
		return nil
	})
}
