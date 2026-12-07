#!/usr/bin/env python3
"""fork-s7c-standin.py PORT: local stand-ins for the agent integrations of fork-s7c-integrations.json. Every answer is
fixed (no random ids, codes or tokens), so a replay sends the recorded values again and gets the same answers.

- POST /mcp, /mcp-sse: an MCP Streamable HTTP server (JSON answers; /mcp-sse answers as an event stream) with a read
  tool (get_weather) and a write tool (create_ticket).
- POST /mcp-oauth: the same server behind OAuth (401 + resource_metadata until Bearer at-1), with RFC 9728 and RFC 8414
  metadata, dynamic client registration (/register), /authorize (redirects with code-1) and /token (code, refresh and
  client credentials all give at-1).
- /api/*: an HTTP API behind client credentials (Bearer at-1): GET /api/ping, GET/POST /api/items.
- /gh-api, /gh-raw: GitHub for skill installs (ORBIT_AGENT_SKILLS_GITHUB_API/_RAW): repository acme/skills with the
  skills notes-pro (SKILL.md and a template) and linked (a symbolic link); other repositories are 404."""
import json, sys, urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

port = int(sys.argv[1])
base = f"http://127.0.0.1:{port}"
SKILL_MD = b"---\nname: notes-pro\ndescription: Writes meeting notes from a call. Use for notes.\n---\n# Notes pro\n\nUse templates/notes.md.\n"
FILES = {"skills/notes-pro/SKILL.md": SKILL_MD, "skills/notes-pro/templates/notes.md": b"# Notes\n\n- Who\n- What\n",
         "skills/linked/SKILL.md": b"---\nname: linked\ndescription: d\n---\nx\n", "README.md": b"# Skills\n"}
TREE = [{"path": "skills", "type": "tree", "mode": "040000"}, {"path": "skills/notes-pro", "type": "tree", "mode": "040000"},
        {"path": "skills/notes-pro/templates", "type": "tree", "mode": "040000"},
        {"path": "skills/linked", "type": "tree", "mode": "040000"},
        {"path": "skills/linked/data", "type": "blob", "mode": "120000", "size": 9}] + [
    {"path": path, "type": "blob", "mode": "100644", "size": len(content)} for path, content in FILES.items()]
TOOLS = [
    {"name": "get_weather", "description": "The weather in a city.", "annotations": {"readOnlyHint": True},
     "inputSchema": {"type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"]}},
    {"name": "create_ticket", "description": "Opens a support ticket.", "annotations": {"readOnlyHint": False},
     "inputSchema": {"type": "object", "properties": {"title": {"type": "string"}}, "required": ["title"]}},
]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        sys.stderr.write("standin: " + (args[0] % args[1:]) + "\n")

    def send(self, status, body=None, headers=None, ctype="application/json"):
        raw = b"" if body is None else (body if isinstance(body, bytes) else json.dumps(body).encode())
        self.send_response(status)
        for key, value in (headers or {}).items():
            self.send_header(key, value)
        if raw:
            self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def body(self):
        length = int(self.headers.get("Content-Length") or 0)
        return self.rfile.read(length) if length else b""

    def authorized(self):
        return self.headers.get("Authorization") == "Bearer at-1"

    def do_GET(self):
        path, _, query = self.path.partition("?")
        if path.startswith("/.well-known/oauth-protected-resource"):
            return self.send(200, {"resource": f"{base}/mcp-oauth", "authorization_servers": [base]})
        if path in ("/.well-known/oauth-authorization-server", "/.well-known/openid-configuration"):
            return self.send(200, {"issuer": base, "authorization_endpoint": f"{base}/authorize",
                                   "token_endpoint": f"{base}/token", "registration_endpoint": f"{base}/register",
                                   "response_types_supported": ["code"], "code_challenge_methods_supported": ["S256"],
                                   "grant_types_supported": ["authorization_code", "refresh_token"],
                                   "token_endpoint_auth_methods_supported": ["none"]})
        if path == "/authorize":
            params = urllib.parse.parse_qs(query)
            target = params["redirect_uri"][0] + "?" + urllib.parse.urlencode(
                {"code": "code-1", "state": params["state"][0]})
            return self.send(302, headers={"Location": target})
        if path.startswith("/gh-api/repos/acme/skills/git/trees/"):
            return self.send(200, {"sha": "t1", "tree": TREE, "truncated": False})
        if path.startswith("/gh-raw/acme/skills/"):
            relative = path.split("/", 5)[5] if path.count("/") >= 5 else ""
            if relative in FILES:
                return self.send(200, FILES[relative], ctype="text/plain")
        if path.startswith("/api/"):
            if not self.authorized():
                return self.send(401, {"error": "unauthorized"})
            if path == "/api/ping":
                return self.send(200, {"ok": True})
            if path == "/api/items":
                return self.send(200, {"items": [{"id": 1, "name": "Kettle"}, {"id": 2, "name": "Mug"}]})
        self.send(404, {"error": "not found"})

    def do_DELETE(self):
        self.send(204 if self.path.startswith("/mcp") else 404)

    def do_POST(self):
        path = self.path.partition("?")[0]
        raw = self.body()
        if path == "/register":
            client = json.loads(raw or b"{}")
            return self.send(201, {"client_id": "client-1", "redirect_uris": client.get("redirect_uris", []),
                                   "token_endpoint_auth_method": "none"})
        if path == "/token":
            return self.send(200, {"access_token": "at-1", "token_type": "Bearer", "expires_in": 3600,
                                   "refresh_token": "rt-1"})
        if path == "/api/items":
            if not self.authorized():
                return self.send(401, {"error": "unauthorized"})
            return self.send(201, {"id": 3, "created": json.loads(raw or b"null")})
        if path in ("/mcp", "/mcp-sse", "/mcp-oauth"):
            if path == "/mcp-oauth" and not self.authorized():
                return self.send(401, {"error": "unauthorized"}, {"WWW-Authenticate":
                                 f'Bearer resource_metadata="{base}/.well-known/oauth-protected-resource/mcp-oauth"'})
            message = json.loads(raw)
            if "id" not in message:
                return self.send(202)
            method, params = message.get("method"), message.get("params") or {}
            headers = {}
            if method == "initialize":
                result = {"protocolVersion": params.get("protocolVersion", "2025-06-18"),
                          "capabilities": {"tools": {}}, "serverInfo": {"name": "standin", "version": "1.0"}}
                headers["Mcp-Session-Id"] = "session-1"
            elif method == "tools/list":
                result = {"tools": TOOLS}
            elif method == "tools/call":
                args = params.get("arguments") or {}
                text = (f"Sunny in {args.get('city')}" if params.get("name") == "get_weather"
                        else f"Ticket opened: {args.get('title')}")
                result = {"content": [{"type": "text", "text": text}], "isError": False}
            else:
                return self.send(200, {"jsonrpc": "2.0", "id": message["id"],
                                       "error": {"code": -32601, "message": "Method not found"}})
            answer = {"jsonrpc": "2.0", "id": message["id"], "result": result}
            if path == "/mcp-sse":
                return self.send(200, f"event: message\ndata: {json.dumps(answer)}\n\n".encode(), headers,
                                 "text/event-stream")
            return self.send(200, answer, headers)
        self.send(404, {"error": "not found"})


ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
