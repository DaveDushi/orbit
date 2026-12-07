/**
 * MCP Apps in chat (`/api/v1/workspaces/{id}/mcp-apps/{view}`): an integration's tool that the team agent called
 * showed an app (`mcp_app` block). Not in the OpenAPI contract, like the other agent routes; see
 * `.ai/agent-design.md`, "MCP Apps", and `apps/server/src/agent/mcp_apps.rs`.
 */
import type { Client } from './generated/client/index'

/** The CSP domains Orbit kept from the app's resource (`_meta.ui.csp`). */
export interface McpAppCsp {
  connectDomains?: string[]
  resourceDomains?: string[]
  frameDomains?: string[]
  baseUriDomains?: string[]
}

export interface McpAppView {
  id: string
  integration: { name: string }
  /** The tool that showed the app: `name`, `title`, `description`, `inputSchema`. */
  tool: { name: string; title?: string | null; description?: string; inputSchema?: unknown }
  /** The tool's arguments and its MCP `CallToolResult`, as the agent's call had them. */
  input: Record<string, unknown>
  result: Record<string, unknown>
  csp: McpAppCsp
  /** Only `clipboardWrite` is ever granted. */
  permissions: { clipboardWrite?: Record<string, never> }
  prefers_border: boolean | null
  /** The app's document, on Orbit, with its own CSP (`sandbox allow-scripts`). */
  frame_url: string
}

/** The answer to an app's `tools/call`. */
export type McpAppCall =
  | { status: 'ok'; result: Record<string, unknown> }
  /** A write: the caller allows it once in Orbit's dialog, then calls again with `approval_id`. */
  | { status: 'approval_required'; approval_id: string; action: string; expires_at: number }
  | { status: 'refused' | 'failed'; detail: string }

const base = (workspaceId: string, viewId: string) => `/api/v1/workspaces/${workspaceId}/mcp-apps/${viewId}`

export async function readMcpApp(client: Client, workspaceId: string, viewId: string): Promise<McpAppView> {
  const { data } = await client.get({ url: base(workspaceId, viewId), throwOnError: true })
  return data as McpAppView
}

export async function callMcpAppTool(
  client: Client,
  workspaceId: string,
  viewId: string,
  call: { name: string; arguments: Record<string, unknown>; approval_id?: string },
): Promise<McpAppCall> {
  const { data } = await client.post({
    url: `${base(workspaceId, viewId)}/call`,
    body: call,
    headers: { 'Content-Type': 'application/json' },
    throwOnError: true,
  })
  return data as McpAppCall
}
