package app

import (
	"log/slog"

	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// withPublicMail gives the public API the server's mail store, the same store as the
// web mail routes. Without one (no app key), the API has no mail: every mail route answers 404.
func withPublicMail(m *Mount, api *tokenapi.TokenApi) *tokenapi.TokenApi {
	if forkMailOff {
		return api // Fork: mail is off (fork_upstream_only.go).
	}
	transport, err := MailTransport(m)
	if err != nil {
		slog.Warn("public API mail is off", "error", err.Error())
		return api
	}
	return api.WithMail(transport.Mail)
}
