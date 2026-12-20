package app

import (
	"log/slog"

	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// withPublicMail gives the public API the server's mail store, the same store as the
// web mail routes. Without one (no app key), the API has no mail: every mail route answers 404.
// Fork: only MCP uses it (mount_mcp.go); the fork's public API has no mail routes.
func withPublicMail(m *Mount, api *tokenapi.TokenApi) *tokenapi.TokenApi {
	transport, err := MailTransport(m)
	if err != nil {
		slog.Warn("public API mail is off", "error", err.Error())
		return api
	}
	return api.WithMail(transport.Mail)
}
