package app

// Fork (S7b): the agent core calls of the external agents (external.Hooks). The agent service is made by
// mount_s7_agent.go; mount_mcp.go (S8) sets `agents.Hooks = externalAgentHooks()`. The hooks read the service when
// they run, so the mount order does not matter.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// agentService is this App's agent service (set by the S7 mount).
var agentService *agent.Service

// externalRoutineAnswered ends an external agent's routine run (scheduled.Runner, set by the S7b mount).
var externalRoutineAnswered func(ctx context.Context, runID id.ID)

func externalAgentHooks() external.Hooks {
	return external.Hooks{
		StartQueuedTaskRuns: func(ctx context.Context, agentUserID id.ID) error {
			if agentService == nil {
				return nil
			}
			return agentService.StartQueuedTaskRuns(ctx, agentUserID)
		},
		ThreadReported: func(ctx context.Context, threadKey id.ID) error {
			if agentService == nil {
				return nil
			}
			return agentService.ThreadReportedIdle(ctx, threadKey)
		},
		RefuseMention: func(ctx context.Context, workspaceID, author, messageID, agentUserID id.ID, channel string) {
			if agentService != nil {
				agentService.RefuseMention(ctx, workspaceID, author, messageID, agentUserID, channel)
			}
		},
		Power: func(ctx context.Context, request external.PowerRequest) (*external.PowerAnswer, error) {
			if agentService == nil {
				return &external.PowerAnswer{Answer: map[string]any{"status": "refused",
					"detail": "This server does not run the agent tools."}}, nil
			}
			return agentService.ExternalPower(ctx, request)
		},
		RoutineAcked: func(ctx context.Context, runID id.ID) {
			if externalRoutineAnswered != nil {
				externalRoutineAnswered(ctx, runID)
			}
		},
	}
}
