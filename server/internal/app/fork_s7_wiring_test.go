package app

// Fork (S7): the team agent's hooks for TestEverythingIsWired (settable and inProgress live in wiring_test.go, S2).

import (
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/hooks"
)

func init() {
	for key, get := range map[string]func() any{
		"chat.RecordAgentInput":     func() any { return chat.RecordAgentInput },
		"chat.AnswerApproval":       func() any { return chat.AnswerApproval },
		"chat.VoiceAgentMentions":   func() any { return chat.VoiceAgentMentions },
		"chat.AgentCardOwner":       func() any { return chat.AgentCardOwner },
		"chat.AgentCardThreadKey":   func() any { return chat.AgentCardThreadKey },
		"hooks.AgentTaskAssigned":   func() any { return hooks.AgentTaskAssigned },
		"hooks.AgentTaskCommented":  func() any { return hooks.AgentTaskCommented },
		"hooks.AgentTaskDeleted":    func() any { return hooks.AgentTaskDeleted },
		"hooks.AgentPageCommented":  func() any { return hooks.AgentPageCommented },
		"hooks.AgentProjectDeleted": func() any { return hooks.AgentProjectDeleted },
		"hooks.AgentMayUse":         func() any { return hooks.AgentMayUse },
		"hooks.AgentUnusableSQL":    func() any { return hooks.AgentUnusableSQL },
		"hooks.AgentViewer":         func() any { return hooks.AgentViewer },
		"agent.ExternalCardView":    func() any { return agent.ExternalCardView },
		"agent.AnnouncePresence":    func() any { return agent.AnnouncePresence },
		"agent.ApprovedScriptRun":   func() any { return agent.ApprovedScriptRun },
	} {
		settable[key] = get
	}
	// agent.ExternalCardView is set in app/mount_mcp.go.
}
