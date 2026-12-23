package app

// Fork (S7): the team agent (package agent): the sidecar's internal API, the agent routes, the scope layer of agent
// sessions, the hooks that chat and tasks call, and the job agent.sign_in_notices.

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/mailer"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const agentSignInNotices = "agent.sign_in_notices"

func init() {
	register(func(m *Mount) error {
		cfg, err := agent.ConfigFromEnv()
		if err != nil {
			return err
		}
		options := agent.Options{Config: cfg, Auth: m.Auth, Chat: chat.NewStore(m.DB).WithUploads(m.Uploads),
			PublicOrigin: m.Config.HTTP.PublicOrigin, Uploads: m.Uploads,
			API: func() http.Handler { return m.inner }}
		if m.Config.AppKey != nil {
			options.AppKey = (*[32]byte)(m.Config.AppKey)
		}
		if options.SandboxKeys, err = agent.SandboxKeysFromEnv(); err != nil {
			return err
		}
		if m.ObjectStorage != nil {
			options.Drive = drive.NewService(m.DB, m.ObjectStorage.Storage())
		}
		if transport, err := MailTransport(m); err == nil {
			options.Mail = transport.Mail
		}
		service := agent.New(m.DB, options)
		agentService = service
		agent.AnnouncePresence = external.Announce
		agent.Register(m.Router, service)
		m.Wrap(agent.ScopeLayer(m.DB))
		setAgentHooks()
		chat.SuggestThreadMessages = service.SuggestThreadMessages
		if cfg != nil {
			m.Startup("agent bot", func(ctx context.Context) error {
				bot, err := agent.EnsureBot(ctx, m.DB)
				if err != nil {
					return err
				}
				_, err = agent.JoinWorkspaces(ctx, m.DB, bot)
				return err
			})
		}
		// agents made before @handles get one; a failure leaves their old handle and Orbit starts
		m.Startup("agent handles", func(ctx context.Context) error {
			if changed, err := agent.BackfillHandles(ctx, m.DB); err != nil {
				slog.Warn("agent @handle backfill failed", "error", err.Error())
			} else if changed > 0 {
				slog.Info("agent bot users got an @handle from their name", "changed", changed)
			}
			return nil
		})
		mail := mailer.New(m.DB, m.Config.AppKey, m.Config.HTTP.PublicOrigin, m.Config.Instance.SMTP)
		return m.Job(maintenanceKind(agentSignInNotices), func(ctx context.Context, _ jobs.JobContext) error {
			if err := agent.SendSignInNotices(ctx, m.DB, mail); err != nil {
				slog.Warn("agent sign-in notices", "error", err.Error())
				return jobs.Retryable("agent sign-in notices failed")
			}
			return nil
		})
	})
}

// setAgentHooks points the hooks of chat and tasks at the agent. They hold no state, so every App sets the same.
func setAgentHooks() {
	chat.RecordAgentInput = agent.RecordInput
	chat.VoiceAgentMentions = agent.VoiceMentions
	chat.AnswerApproval = agent.AnswerApproval
	chat.AgentCardOwner = agent.CardOwner
	chat.AgentCardThreadKey = agent.AgentThreadKey
	hooks.AgentTaskAssigned = func(ctx context.Context, tx *sql.Tx, workspaceID, taskID, actorID id.ID, added,
		removed []id.ID, automated bool, now timestamp.Millis) error {
		return agent.TaskAssigned(ctx, tx, workspaceID, taskID, actorID, added, removed, automated, now)
	}
	hooks.AgentTaskCommented = func(ctx context.Context, tx *sql.Tx, workspaceID, taskID, authorID, commentID id.ID,
		mentioned []id.ID, automated bool, now timestamp.Millis) error {
		return agent.TaskCommented(ctx, tx, workspaceID, taskID, authorID, commentID, mentioned, automated, now)
	}
	hooks.AgentPageCommented = func(ctx context.Context, tx *sql.Tx, workspaceID, pageID, threadID, authorID,
		commentID id.ID, mentioned []id.ID, automated bool, now timestamp.Millis) error {
		return agent.PageCommented(ctx, tx, workspaceID, pageID, threadID, authorID, commentID, mentioned, automated, now)
	}
	hooks.AgentTaskDeleted = func(ctx context.Context, tx *sql.Tx, taskID id.ID, now timestamp.Millis) error {
		return agent.CancelTaskRuns(ctx, tx, taskID, nil, "the task was deleted", now)
	}
	hooks.AgentProjectDeleted = func(ctx context.Context, tx *sql.Tx, projectID id.ID, now timestamp.Millis) error {
		return agent.CancelProjectTaskRuns(ctx, tx, projectID, now)
	}
	hooks.AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) {
		return agent.MayUse(ctx, q, agentID, userID)
	}
	hooks.AgentUnusableSQL = agent.UnusableAgentSQL
	hooks.AgentViewer = agent.Viewer
}
