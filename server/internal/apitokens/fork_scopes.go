package apitokens

// Fork: the Rust fork's extra scopes (ApiTokenScope in apps/server/src/repositories/api_tokens.rs). Constants
// only: parsing, AllScopes, Allows and the token and OAuth rules for them are the S8 area's work
// (.ai/go-port.md, "Parallel briefs"); other areas may already refer to them.
const (
	TasksManage Scope = "tasks:manage"
	DocsManage  Scope = "docs:manage"
	DriveRead   Scope = "drive:read"
	DriveWrite  Scope = "drive:write"
)
