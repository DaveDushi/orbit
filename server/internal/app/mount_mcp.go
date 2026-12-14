package app

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/oauth"
	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

func init() {
	register(func(m *Mount) error {
		version := ""
		if m.Backups != nil {
			version = m.Backups.AppVersion()
		}
		server := mcp.NewServer(apitokens.NewStore(m.DB), oauth.New(m.DB, m.Config.HTTP.PublicOrigin).WithMCPOrigin(m.Config.HTTP.MCPOrigin()),
			mcp.NewTools(mcp.NewCalls(withPublicMail(m, tokenapi.New(m.DB, m.Config.HTTP.PublicOrigin).WithUploads(m.Uploads).WithSearch(SearchService(m))))),
			m.Config.HTTP.PublicOrigin, version)
		// Fork (S8): external agents: orb_agent_ tokens, their tools and /mcp/files, and their push loop.
		agents := external.New(m.DB, chat.NewStore(m.DB).WithUploads(m.Uploads))
		// Merge round 2: get_message_file reads PDF, Word, workbooks and CSV with S5's parser (Rust file_content),
		// and the agent core calls of the external tools come from S7 (fork_s7b_external_hooks.go).
		agents.Reader = external.ParserReader{}
		agents.Hooks = externalAgentHooks()
		// A closure here, so the wiring test sees the hook set by a mount (a function of package agent counts as
		// its default).
		agent.ExternalCardView = func(ctx context.Context, q db.Querier, profileID string) (*agent.ExternalCard, error) {
			return agent.ExternalCardOf(ctx, q, profileID)
		}
		// Fork (merge round 1): the live socket's hello frame shows the online external agents.
		chat.SetOnlineAgents(func(ctx context.Context, workspaceID id.ID) ([]id.ID, error) {
			return external.OnlineAgents(ctx, m.DB, workspaceID)
		})
		server.WithAgents(agents).WithMCPOrigin(m.Config.HTTP.MCPOrigin())
		allowLocal, err := external.AllowLocalFromEnv(m.Config.Environment == config.EnvironmentDevelopment)
		if err != nil {
			return err
		}
		m.Service("external agent push", agents.NewPusher((*[32]byte)(m.Config.AppKey), allowLocal).Run)
		mcp.Register(m.Router, server)
		mcp.RegisterAgentFiles(m.Router, server)
		return nil
	})
}
