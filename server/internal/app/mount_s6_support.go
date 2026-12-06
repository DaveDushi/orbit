package app

import (
	"github.com/coollabsio/orbit/server/internal/platform/config"
	"github.com/coollabsio/orbit/server/internal/support"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// Fork (S6): the support desk: mailbox, ticket and reply routes, the inbound hook and the support.send job.
func init() {
	register(func(m *Mount) error {
		development := m.Config.Environment == config.EnvironmentDevelopment
		appKey := (*[32]byte)(m.Config.AppKey)
		support.Register(m.Router, support.Options{DB: m.DB, Auth: m.Auth, Uploads: m.Uploads, AppKey: appKey,
			HooksOrigin: m.Config.HTTP.HooksOrigin(), Development: development})
		return m.Job(tasks.SupportSendKind(), support.NewSender(m.DB, appKey, development).Run)
	})
}
