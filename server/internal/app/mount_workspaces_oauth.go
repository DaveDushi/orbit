package app

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/apps"
	"github.com/coollabsio/orbit/server/internal/oauth"
	"github.com/coollabsio/orbit/server/internal/platform/config"
)

// OAuth for MCP clients (D1b). The file name sorts after mount_workspaces.go, so the client pruning
// step runs after the workspace retention step in the workspace.retention job.
func init() {
	register(func(m *Mount) error {
		state := oauth.New(m.DB, m.Config.HTTP.PublicOrigin)
		// Fork (S6): the MCP public origin is a second issuer; workspace app clients sign in through the same
		// endpoints ("Sign in with Orbit", package apps).
		appsState := apps.New(m.DB, m.Auth, m.Config.HTTP.PublicOrigin, (*[32]byte)(m.Config.AppKey),
			m.Config.Environment == config.EnvironmentDevelopment).WithAppOrigin(m.Config.HTTP.AppOrigin())
		state.WithMCPOrigin(m.Config.HTTP.MCPOrigin()).WithApps(appsState)
		apps.Register(m.Router, appsState)
		oauth.Register(m.Router, state, m.Auth)
		m.MaintenanceStep(WorkspaceRetention, "OAuth client pruning failed", func(ctx context.Context) error {
			_, err := state.PruneClients(ctx)
			return err
		})
		return nil
	})
}
