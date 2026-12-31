package mcp

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// Fork: tools.json is the fork's tools/list (all scopes), tools_agent.json the external agents' own tools
// (agent/external), which only an agent credential lists.
//
//go:embed tools.json
var toolsJSON []byte

//go:embed tools_agent.json
var agentToolsJSON []byte

// toolDef is one tool of tools.json: its definition as the 0.5.1 server listed it, and the scope it needs (nil: get_me,
// which every connection may call).
type toolDef struct {
	name   string
	scope  *apitokens.Scope
	raw    json.RawMessage // the tools/list item
	schema json.RawMessage // its inputSchema
	// wide is raw with the workspace_id argument (with_workspace_argument), for a connection that covers several
	// workspaces.
	wide json.RawMessage
}

// workspaceArgument is the tool argument that picks the workspace of a connection that covers several.
const workspaceArgument = "workspace_id"

var definitions = loadDefinitions()

func loadDefinitions() []toolDef {
	var items []struct {
		Scope *apitokens.Scope `json:"scope"`
		Tool  json.RawMessage  `json:"tool"`
	}
	if err := json.Unmarshal(toolsJSON, &items); err != nil {
		panic("mcp: tools.json: " + err.Error())
	}
	defs := make([]toolDef, 0, len(items))
	for _, item := range items {
		var head struct {
			Name        string          `json:"name"`
			InputSchema json.RawMessage `json:"inputSchema"`
		}
		if err := json.Unmarshal(item.Tool, &head); err != nil {
			panic("mcp: tools.json: " + err.Error())
		}
		defs = append(defs, toolDef{name: head.Name, scope: item.Scope, raw: item.Tool, schema: head.InputSchema,
			wide: withWorkspaceArgument(item.Tool, head.InputSchema)})
	}
	return defs
}

// withWorkspaceArgument adds the workspace_id property to the tool's schema. The schema is a JSON map, so
// its keys are sorted; a Go map encodes the same way.
func withWorkspaceArgument(tool, schema json.RawMessage) json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(schema))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		panic("mcp: tools.json schema: " + err.Error())
	}
	properties, _ := object["properties"].(map[string]any)
	if properties == nil {
		properties = map[string]any{}
		object["properties"] = properties
	}
	properties[workspaceArgument] = map[string]any{"type": "string",
		"description": "The workspace to use, from get_me. This connection covers several."}
	encoded, err := jsonx.Marshal(object)
	if err != nil {
		panic(err)
	}
	// The tool object's own keys keep the order of the 0.5.1 server: replace the inputSchema value in place.
	at := bytes.Index(tool, []byte(`"inputSchema":`)) + len(`"inputSchema":`)
	out := append([]byte{}, tool[:at]...)
	out = append(out, encoded...)
	return append(out, tool[at+len(schema):]...)
}

// agentDefinitions are the external agents' tools in the contract's order:
// wait_for_messages, get_message_file, send_message, upload_file, set_status.
var agentDefinitions = loadAgentDefinitions()

func loadAgentDefinitions() []toolDef {
	var items []json.RawMessage
	if err := json.Unmarshal(agentToolsJSON, &items); err != nil {
		panic("mcp: tools_agent.json: " + err.Error())
	}
	defs := make([]toolDef, 0, len(items))
	for _, item := range items {
		var head struct {
			Name        string          `json:"name"`
			InputSchema json.RawMessage `json:"inputSchema"`
		}
		if err := json.Unmarshal(item, &head); err != nil {
			panic("mcp: tools_agent.json: " + err.Error())
		}
		defs = append(defs, toolDef{name: head.Name, raw: item, schema: head.InputSchema,
			wide: withWorkspaceArgument(item, head.InputSchema)})
	}
	return defs
}

func definition(name string) *toolDef {
	for i := range definitions {
		if definitions[i].name == name {
			return &definitions[i]
		}
	}
	return nil
}

// listed says whether a connection of p may call def: search needs one of tokenapi.SearchScopes.
func listed(def *toolDef, p *apitokens.Principal) bool {
	if def.scope != nil {
		return p.Allows(*def.scope)
	}
	if def.name == "search" {
		return slices.ContainsFunc(tokenapi.SearchScopes, p.Allows)
	}
	return true
}

// requiredScope is the scope a tool needs: nil for get_me and search (which needs one of tokenapi.SearchScopes
// and searches what they cover); an unknown name needs tasks:read.
func requiredScope(name string) *apitokens.Scope {
	if def := definition(name); def != nil {
		return def.scope
	}
	scope := apitokens.TasksRead
	return &scope
}

// Tools serves tools/list and tools/call.
type Tools struct {
	calls *calls
}

func NewTools(c *calls) *Tools { return &Tools{calls: c} }

// ListTools is list_tools: the tools that some workspace of the connection may call, with the workspace_id
// argument when it covers several. Fork: an external agent's credential lists only the shared tools its card
// may use (agentAllowed), then its own tools.
func (t *Tools) ListTools(principals []*apitokens.Principal) []json.RawMessage {
	var agent *apitokens.AgentLimits
	for _, p := range principals {
		if p.Agent != nil {
			agent = p.Agent
			break
		}
	}
	out := []json.RawMessage{}
	add := func(def *toolDef) {
		if len(principals) > 1 {
			out = append(out, def.wide)
		} else {
			out = append(out, def.raw)
		}
	}
	for i := range definitions {
		def := &definitions[i]
		if agent != nil && !agentAllowed(def.name) {
			continue
		}
		allowed := false
		for _, p := range principals {
			if listed(def, p) {
				allowed = true
				break
			}
		}
		if allowed {
			add(def)
		}
	}
	if agent != nil && t.calls.agents != nil {
		chatRead := false
		for _, p := range principals {
			chatRead = chatRead || p.Allows(apitokens.ChatRead)
		}
		for i := range agentDefinitions {
			def := &agentDefinitions[i]
			switch def.name {
			case "wait_for_messages":
			case "get_message_file":
				if !chatRead {
					continue
				}
			// The powers: only with their scope on the card (agent/external/powers.go).
			case "mail":
				if !agent.Has("mail:read") {
					continue
				}
			case "browser", "routines", "code":
				if !agent.Has(def.name) {
					continue
				}
			default:
				if !agent.ChatWrite {
					continue
				}
			}
			add(def)
		}
	}
	return out
}

func (t *Tools) Schema(name string) json.RawMessage {
	if def := definition(name); def != nil {
		return def.schema
	}
	// Fork: get_tool also finds the agents' tools.
	for i := range agentDefinitions {
		if agentDefinitions[i].name == name {
			return agentDefinitions[i].schema
		}
	}
	return nil
}

// selectWorkspace is select_workspace. With one workspace, that one; the argument is not part of the tools then,
// so a call that sends it fails like any unknown argument. With several, it takes workspace_id out of the
// arguments: get_me falls back to the first, every other tool asks for it.
func selectWorkspace(principals []*apitokens.Principal, name string, arguments map[string]json.RawMessage) (*apitokens.Principal, *RPCError) {
	if len(principals) == 1 {
		return principals[0], nil
	}
	chosen, ok := arguments[workspaceArgument]
	if !ok {
		if name == "get_me" {
			return principals[0], nil
		}
		return nil, invalidParams("This connection covers several workspaces: pass workspace_id (get_me lists them)")
	}
	delete(arguments, workspaceArgument)
	var raw string
	if err := json.Unmarshal(chosen, &raw); err != nil {
		return nil, invalidParams("Invalid workspace_id")
	}
	workspaceID, rpcErr := parseID(raw)
	if rpcErr != nil {
		return nil, rpcErr
	}
	for _, p := range principals {
		if p.WorkspaceID == workspaceID {
			return p, nil
		}
	}
	return nil, invalidParams("Unknown workspace_id; get_me lists the workspaces of this connection")
}

// arguments decodes a tool's arguments and refuses unknown fields; any failure is the same protocol
// error. Field rules follow httpx.DecodeJSON (PORTING.md "Request decoding").
func arguments(raw map[string]json.RawMessage, dst any) *RPCError {
	if raw == nil {
		raw = map[string]json.RawMessage{}
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return invalidParams("Invalid tool arguments")
	}
	if err := httpx.DecodeStrict(body, dst); err != nil {
		return invalidParams("Invalid tool arguments")
	}
	return nil
}

func parseID(raw string) (id.ID, *RPCError) {
	parsed, err := id.Parse(raw)
	if err != nil {
		return id.ID{}, invalidParams("Invalid identifier")
	}
	return parsed, nil
}

func parseIDs(raw []string) ([]id.ID, *RPCError) {
	ids := make([]id.ID, 0, len(raw))
	for _, value := range raw {
		parsed, err := parseID(value)
		if err != nil {
			return nil, err
		}
		ids = append(ids, parsed)
	}
	return ids, nil
}

// structured is the structured tool result: the value with keys sorted, as text and as
// structuredContent.
func structured(value any) (json.RawMessage, error) {
	sorted, err := sortedJSON(value)
	if err != nil {
		return nil, err
	}
	text, err := jsonx.Marshal(string(sorted))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(fmt.Sprintf(`{"content":[{"type":"text","text":%s}],"structuredContent":%s,"isError":false}`,
		text, sorted)), nil
}

// toolRefusal is CallToolResult::error with one text block.
func toolRefusal(message string) json.RawMessage {
	text, _ := jsonx.Marshal(message)
	return json.RawMessage(fmt.Sprintf(`{"content":[{"type":"text","text":%s}],"isError":true}`, text))
}

// sortedJSON encodes value with object keys sorted, numbers kept as written.
func sortedJSON(value any) ([]byte, error) {
	encoded, err := jsonx.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var generic any
	if err := decoder.Decode(&generic); err != nil {
		return nil, err
	}
	return jsonx.Marshal(generic)
}

// CallTool is call_tool.
func (t *Tools) CallTool(ctx context.Context, principals []*apitokens.Principal, name string,
	args map[string]json.RawMessage) (json.RawMessage, *RPCError) {
	return t.calls.execute(ctx, principals, name, args)
}
