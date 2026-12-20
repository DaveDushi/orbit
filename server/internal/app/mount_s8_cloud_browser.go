package app

// Fork: the cloud browser (.ai/cloud-browser.md): the owner's routes, Admin → Cloud browser, the live view, and the
// cloud backend of the agent browser tools. ORBIT_CLOUD_BROWSER_SOCKET is the browser host's socket
// (deploy/cloud-browser); without it the routes say "not installed" and agents use the desktop app only. After the
// agent's mount (mount_s7_agent.go), so the agent service exists.

import (
	"os"

	"github.com/coollabsio/orbit/server/internal/cloudbrowser"
)

func init() {
	register(func(m *Mount) error {
		var client *cloudbrowser.Client
		if socket := os.Getenv("ORBIT_CLOUD_BROWSER_SOCKET"); socket != "" {
			client = cloudbrowser.NewClient(socket)
		}
		var appKey *[32]byte
		if m.Config.AppKey != nil {
			appKey = (*[32]byte)(m.Config.AppKey)
		}
		service := cloudbrowser.New(m.DB, m.Auth, client, appKey)
		cloudbrowser.Register(m.Router, service)
		if agentService != nil && client != nil && appKey != nil {
			agentService.SetCloudBrowser(service)
		}
		return nil
	})
}
