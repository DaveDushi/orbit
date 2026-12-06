# S8 external agents, MCP, tokens (`go-port-s8-external`)

## Step 1 (tool list switch): commit `441a0a611`
Other areas rebase on this for `mcp/*`:
- `mcp/tools.json` = the Rust fork's `tools/list` (130 tools, was `tools_fork.json`); `mcp/tools_agent.json` = the 5
  agent tools (Rust bytes, dumped from `orbit:b1933fe` with an `orb_agent_` token).
- A handler for a tool that is not in `tools.json` is never reached ("Unknown tool" after the scope check, as Rust).
- `mcp/fork_agents.go` `pendingTools`: the 9 `drive_*` tools answer "Resource is not available" (Rust without a
  Drive service). **S5: delete your names from `pendingTools` when you `register` them** (`register` panics on a
  name that is both). The "every listed tool has a handler" test stays green.
- `apitokens.AllScopes` = our 10 scopes in our order; upstream-only scopes (mail, import, export) cannot be parsed.
