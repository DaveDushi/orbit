package app

// Fork (S7b): routines, reminders and scheduled messages (package scheduled): their routes, the agent's scheduling
// tool, the sidecar's run report, and the loop that runs what is due on every server.

import (
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/scheduled"
)

func init() {
	register(func(m *Mount) error {
		store := scheduled.NewStore(m.DB, chat.NewStore(m.DB).WithUploads(m.Uploads)).
			WithHooks((*[32]byte)(m.Config.AppKey), m.Config.HTTP.HooksOrigin())
		runner := scheduled.NewRunner(store, agentService)
		scheduled.Register(m.Router, m.Auth, store, runner, agentService)
		agent.ApprovedScriptRun = scheduled.ApprovedScriptRun
		externalRoutineAnswered = runner.ExternalRunAnswered
		m.Service("routines and scheduled messages", runner.Run)
		return nil
	})
}
