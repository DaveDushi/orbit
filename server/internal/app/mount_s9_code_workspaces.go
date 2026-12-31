package app

// Fork: Project VMs (.ai/project-vms.md): Admin → Code workspaces, each project's switch, the VMs' model proxy, the
// code tools of agents and the code-vms loop. After the agent's mount (mount_s7_agent.go), so the agent service
// exists. Off until an installation admin saves an exe.dev key and turns it on.

import (
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/codevm"
	"github.com/coollabsio/orbit/server/internal/github"
	"github.com/coollabsio/orbit/server/internal/identity"
)

func init() {
	register(func(m *Mount) error {
		var appKey *[32]byte
		if m.Config.AppKey != nil {
			appKey = (*[32]byte)(m.Config.AppKey)
		}
		// VMs reach Orbit outside a login gateway: the app origin when there is one.
		origin := m.Config.HTTP.AppOrigin()
		if origin == "" {
			origin = m.Config.HTTP.PublicOrigin
		}
		service := codevm.New(codevm.Options{DB: m.DB, Auth: m.Auth, Identity: identity.NewStore(m.DB), AppKey: appKey,
			Github: github.NewClient(github.Production()), Chat: chat.NewAgentChat(chat.NewStore(m.DB)),
			Agent: agentService, Origin: origin})
		codevm.Register(m.Router, service)
		if agentService != nil {
			agentService.SetCodeWorkspaces(service)
		}
		m.Service("code-vms", service.Run)
		return nil
	})
}
