package hooks

// Fork (S7): the team agent's hooks. Tasks, chat and workspaces (S4) call them in their write transactions; the
// agent package sets them in its mount (app/mount_s7_agent.go). The defaults do nothing, so a package test without
// the agent still runs.

import (
	"context"
	"database/sql"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// AgentTaskAssigned runs in the transaction that changes a task's assignees:
// removed agents' runs stop; added agents get a run driven by actorID. automated: the write came through an agent
// session or a service-account token.
var AgentTaskAssigned = func(ctx context.Context, tx *sql.Tx, workspaceID, taskID, actorID id.ID, added, removed []id.ID,
	automated bool, now timestamp.Millis) error {
	return nil
}

// AgentTaskCommented runs in the transaction that writes a task comment.
var AgentTaskCommented = func(ctx context.Context, tx *sql.Tx, workspaceID, taskID, authorID, commentID id.ID,
	mentioned []id.ID, automated bool, now timestamp.Millis) error {
	return nil
}

// AgentPageCommented runs in the transaction that writes a doc comment (a new thread or a reply): the agents it
// mentions, or the thread's agent, get a run driven by its author. mentioned is every user id the body mentions.
var AgentPageCommented = func(ctx context.Context, tx *sql.Tx, workspaceID, pageID, threadID, authorID, commentID id.ID,
	mentioned []id.ID, automated bool, now timestamp.Millis) error {
	return nil
}

// AgentTaskDeleted cancels the agent runs on a task that is deleted.
var AgentTaskDeleted = func(ctx context.Context, tx *sql.Tx, taskID id.ID, now timestamp.Millis) error { return nil }

// AgentProjectDeleted cancels the agent runs on every task of a project that goes to the trash.
var AgentProjectDeleted = func(ctx context.Context, tx *sql.Tx, projectID id.ID, now timestamp.Millis) error {
	return nil
}

// AgentMayUse: userID may use the agent with the bot user agentID: DM it, mention
// it, assign it a task. True for a person and the default agent.
var AgentMayUse = func(ctx context.Context, q db.Querier, agentID, userID id.ID) (bool, error) { return true, nil }

// AgentUnusableSQL is the SQL condition that the user in userColumn is an agent that viewer may not use; "FALSE"
// without the agent.
var AgentUnusableSQL = func(userColumn string, viewer id.ID) string { return "FALSE" }

// AgentViewer is whose agent access a DM rule checks for actorID: the driver when an agent's bot user sends a direct
// message for its driver (agent send_direct_message), else actorID.
var AgentViewer = func(ctx context.Context, actorID id.ID) id.ID { return actorID }

// A removed member's private agent memory is deleted by workspaces/fork.go forkRemoveMemberInTx, not by a hook.
