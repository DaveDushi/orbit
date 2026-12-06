package chat

// Fork (merge round 1, S8's need): agents hold no socket; the external agents that can answer show as online in the
// live socket's hello frame (Rust live/socket.rs, agent::presence::online_agents). The agent package sets the
// source with SetOnlineAgents (a setter, so chat does not import agent/external, which imports chat).

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

var onlineAgents func(ctx context.Context, workspaceID id.ID) ([]id.ID, error)

// SetOnlineAgents sets where the hello frame reads the online agents; set once, before the server serves.
func SetOnlineAgents(online func(ctx context.Context, workspaceID id.ID) ([]id.ID, error)) {
	onlineAgents = online
}

// withOnlineAgents is presence plus the workspace's online agents (status "online", nothing else), for a member who
// is not a guest.
func withOnlineAgents(ctx context.Context, workspaceID id.ID, guest bool, presence []live.Shown) ([]live.Shown, error) {
	if guest || onlineAgents == nil {
		return presence, nil
	}
	agents, err := onlineAgents(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for _, agent := range agents {
		presence = append(presence, live.Shown{UserID: agent, Status: "online"})
	}
	return presence, nil
}
