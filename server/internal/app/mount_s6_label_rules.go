package app

import "github.com/coollabsio/orbit/server/internal/tasks"

// Fork (S6): project label rules and the owner switch.
func init() {
	register(func(m *Mount) error {
		tasks.RegisterLabelRules(m.Router, m.Auth, tasks.NewStore(m.DB))
		return nil
	})
}
