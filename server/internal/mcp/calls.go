package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// calls runs the tools (TaskTools::execute).
type calls struct {
	api    *tokenapi.TokenApi
	agents AgentTools // Fork: external agents (WithAgents).
}

func NewCalls(api *tokenapi.TokenApi) *calls { return &calls{api: api} }

// handler runs one tool. Its error is either an *RPCError (a protocol error, such as bad arguments) or an
// error of tokenapi, which toolError turns into a result.
type handler func(ctx context.Context, api *tokenapi.Authorized, args map[string]json.RawMessage) (any, error)

// handlers is every tool by name; filled by the init functions of the tools_*.go files.
var handlers = map[string]handler{}

func register(name string, h handler) {
	if _, dup := handlers[name]; dup {
		panic("mcp: tool registered twice: " + name)
	}
	handlers[name] = h
}

// execute is TaskTools::execute: pick the workspace, run get_me without a scope, else authorize the tool's scope
// (before its arguments are read) and run it.
func (c *calls) execute(ctx context.Context, principals []*apitokens.Principal, name string,
	args map[string]json.RawMessage) (json.RawMessage, *RPCError) {
	principal, rpcErr := selectWorkspace(principals, name, args)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// Fork: an external agent calls its own tools and the shared tools its card allows.
	if limits := principal.Agent; limits != nil {
		if c.agents == nil {
			return nil, invalidParams("Unknown tool")
		}
		if !c.agents.AllowCall(limits.ProfileID) {
			return toolRefusal("Rate limit: at most 600 calls a minute for this agent. Try again in a minute."), nil
		}
		if isAgentTool(name) {
			return c.agents.Call(ctx, principal, name, args)
		}
		if !agentAllowed(name) {
			return nil, invalidParams("Unknown tool")
		}
		// Say which permission the card lacks, so an admin knows what to turn on.
		if scope := requiredScope(name); scope != nil && !principal.Allows(*scope) {
			return toolRefusal("This agent's card does not allow " + scope.String() +
				". An owner or admin can turn it on in Settings → Agentic → Agents."), nil
		}
	}
	if name == "search" {
		return c.search(ctx, principal, args)
	}
	scope := requiredScope(name)
	if scope == nil {
		var empty struct{}
		if rpcErr := arguments(args, &empty); rpcErr != nil {
			return nil, rpcErr
		}
		me, err := c.api.Me(ctx, principal, principals)
		return result(me, err)
	}
	// Fork (S8c): a manage tool of a token with the manage and the write scope is authorized with the write scope,
	// as the public API does (publicapi forkManage): the token API's doc moves, deletes, locks and database deletes
	// need docs:write and accept tasks:manage/docs:manage on a write handle (manageOnWrite), and a write handle gets
	// the fork's read-only check (`scope.writes()` covers the manage scopes). The fork refuses new tokens with a manage
	// scope but no write scope (manages_without_write).
	authScope := *scope
	if write, ok := manageWrite[authScope]; ok && principal.Allows(authScope) && principal.Allows(write) {
		authScope = write
	}
	api, err := c.api.Authorize(ctx, principal, authScope, "mcp")
	if err != nil {
		return toolError(err)
	}
	run, ok := handlers[name]
	// Fork: a handler of a tool that the fork does not list (mail, upstream-only tools) is never reached.
	if !ok || definition(name) == nil {
		if definition(name) != nil {
			// Listed but not implemented: a server fault, never "Unknown tool" for a listed tool.
			slog.Error("mcp tool is not ported", "tool", name)
			return nil, internalError("Service is unavailable")
		}
		return nil, invalidParams("Unknown tool")
	}
	value, err := run(ctx, api, args)
	out, rpcErr := result(value, err)
	// Fork: an external agent's writes through the shared tools are audited (external::audit_write).
	if principal.Agent != nil && c.agents != nil && agentWrite(name) && rpcErr == nil && err == nil {
		c.agents.AuditWrite(ctx, principal, name, auditDetail(name, args, out))
	}
	return out, rpcErr
}

func result(value any, err error) (json.RawMessage, *RPCError) {
	if err != nil {
		return toolError(err)
	}
	// Fork (S5): a Drive tool's answer is a complete result already (one text block, no structuredContent).
	if drive, ok := value.(driveToolResult); ok {
		return json.RawMessage(drive), nil
	}
	if img, ok := value.(image); ok {
		mimeType, _ := jsonx.Marshal(img.mimeType)
		return json.RawMessage(fmt.Sprintf(`{"content":[{"type":"image","data":"%s","mimeType":%s}],"isError":false}`,
			base64.StdEncoding.EncodeToString(img.data), mimeType)), nil
	}
	out, err := structured(value)
	if err != nil {
		slog.Error("mcp tool result does not encode", "error", err)
		return nil, internalError("Service is unavailable")
	}
	return out, nil
}

// decode reads a tool's arguments; the *RPCError comes back as an error only when there is one.
func decode(args map[string]json.RawMessage, dst any) error {
	if rpcErr := arguments(args, dst); rpcErr != nil {
		return rpcErr
	}
	return nil
}

func id1(raw string) (id.ID, error) {
	parsed, rpcErr := parseID(raw)
	if rpcErr != nil {
		return id.ID{}, rpcErr
	}
	return parsed, nil
}

func optionalID(raw *string) (*id.ID, error) {
	if raw == nil {
		return nil, nil
	}
	parsed, err := id1(*raw)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func ids(raw []string) ([]id.ID, error) {
	parsed, rpcErr := parseIDs(raw)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return parsed, nil
}

// limit is Option<usize>: a uint argument, as an int for tokenapi.
func limit(raw *uint) *int {
	if raw == nil {
		return nil
	}
	n := int(min(*raw, uint(1<<31-1)))
	return &n
}

// parseDue is parse_due: a deadline day at noon UTC, or an RFC 3339 time.
func parseDue(raw *string, field string) (*timestamp.Millis, error) {
	if raw == nil {
		return nil, nil
	}
	at, ok := tokenapi.ParsePlanTime(*raw, tokenapi.NoonMS)
	if !ok {
		return nil, invalidParams(field + " must be YYYY-MM-DD or an RFC 3339 time")
	}
	return &at, nil
}

func bytesReader(data []byte) *bytes.Reader { return bytes.NewReader(data) }

// present checks that a required raw JSON argument was sent; null counts as sent.
func present(args map[string]json.RawMessage, name string) error {
	if _, ok := args[name]; !ok {
		return invalidParams("Invalid tool arguments")
	}
	return nil
}

// rawOrNull is the raw JSON of a nullable argument, null for nil.
func rawOrNull(raw *json.RawMessage) json.RawMessage {
	if raw == nil {
		return json.RawMessage("null")
	}
	return *raw
}

// manageWrite is the write scope a manage scope is authorized with (Fork, S8c).
var manageWrite = map[apitokens.Scope]apitokens.Scope{
	apitokens.TasksManage: apitokens.TasksWrite,
	apitokens.DocsManage:  apitokens.DocsWrite,
}
