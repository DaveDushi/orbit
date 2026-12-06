package hooks

import "github.com/coollabsio/orbit/server/internal/platform/id"

// Fork (S3 push): PushBadgeChanged sends the user's iPhones the app icon's badge after something changed it
// without a push: a chat write of the user (a read, a reply) and a notification read. The push mount sets it with
// SetPushBadgeChanged. It is a function with a setter, not a settable variable, so the hook can land before its
// callers (S4: chat publish, the notification read routes).
func PushBadgeChanged(userID id.ID) { pushBadgeChanged(userID) }

// SetPushBadgeChanged sets PushBadgeChanged; set once, before the server serves.
func SetPushBadgeChanged(changed func(userID id.ID)) { pushBadgeChanged = changed }

var pushBadgeChanged = func(id.ID) {}
