package app

import "github.com/coollabsio/orbit/server/internal/siri"

// Fork: the iPhone app's Siri extension (.ai/carplay.md): the recipients of a spoken name and the unread messages.
func init() {
	register(func(m *Mount) error {
		siri.Register(m.Router, m.Auth, m.DB)
		return nil
	})
}
