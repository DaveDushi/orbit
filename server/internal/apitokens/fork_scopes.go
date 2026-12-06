package apitokens

import "slices"

// Fork: the Rust fork's extra scopes (ApiTokenScope in apps/server/src/repositories/api_tokens.rs) and their
// rules.
const (
	// TasksManage, with tasks:write: deletes, the project trash and project setup (name, color, statuses). Never
	// part of tasks:write, so a credential from before it does not gain deletes.
	TasksManage Scope = "tasks:manage"
	// DocsManage, with docs:write: doc locks and the deletes of doc comments, and over MCP also moving and
	// trashing docs.
	DocsManage Scope = "docs:manage"
	// DriveRead: list, search, info and file text.
	DriveRead Scope = "drive:read"
	// DriveWrite: folders, text files, move, rename, trash. Never permanent delete.
	DriveWrite Scope = "drive:write"
)

// ManagesWithoutWrite is ApiTokenScope::manages_without_write: tasks:manage or docs:manage without its write
// scope.
func ManagesWithoutWrite(scopes []Scope) bool {
	return (slices.Contains(scopes, TasksManage) && !slices.Contains(scopes, TasksWrite)) ||
		(slices.Contains(scopes, DocsManage) && !slices.Contains(scopes, DocsWrite))
}

// Writes is ApiTokenScope::writes: whether a use of the scope changes the workspace (and so needs a writable
// one).
func (s Scope) Writes() bool {
	switch s {
	case TasksWrite, TasksManage, DocsWrite, DocsManage:
		return true
	}
	return false
}

// serviceAccountRefused: a service account acts as the workspace owner, so it gets no docs, chat or Drive access
// and no deletes or project setup. withWebhooks: the repository also refuses webhooks:manage (create), the
// route does not list it (create_api_token).
func serviceAccountRefused(scopes []Scope, withWebhooks bool) bool {
	for _, scope := range scopes {
		switch scope {
		case TasksManage, DocsRead, DocsWrite, DocsManage, ChatRead, DriveRead, DriveWrite:
			return true
		case WebhooksManage:
			if withWebhooks {
				return true
			}
		}
	}
	return false
}

// ValidRequest is the scope part of create_api_token's 422 check.
func ValidRequest(scopes []Scope, serviceAccount bool) bool {
	return len(scopes) > 0 && !ManagesWithoutWrite(scopes) && !(serviceAccount && serviceAccountRefused(scopes, false))
}
