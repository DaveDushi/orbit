package app

import "github.com/coollabsio/orbit/server/internal/improvements"

// Fork (S4): "Suggest a change" (improvements::router), outside the OpenAPI contract.
func init() {
	register(func(m *Mount) error {
		improvements.Register(m.Router, m.DB, m.Auth, m.Uploads)
		return nil
	})
}
