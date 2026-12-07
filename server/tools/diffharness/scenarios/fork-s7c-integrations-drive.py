#!/usr/bin/env python3
"""fork-s7c-integrations-drive.py BASE_URL STANDIN_URL SECRET_FILE: the steps of fork-s7c-integrations.json, run
through the recording proxy against Orbit with ORBIT_AGENT_INTEGRATION_TEST_HOSTS=127.0.0.1 and
fork-s7c-standin.py on STANDIN_URL. An owner (native sign-in) adds an MCP server (JSON), one that answers as an event
stream, an HTTP API with OAuth client credentials and an MCP server behind OAuth (sign-in: discovery, client
registration, PKCE, the callback); tests them; puts them on the default agent; then an agent session (the sidecar's
internal API) lists the tools and calls them: a read, a write (approval card), HTTP GET and POST, the OAuth one; the driver's "yes", then the writes again.
Then skill installs from the GitHub stand-in. Ends with a disconnect and a delete."""
import http.cookiejar, json, sys, urllib.error, urllib.request

base, standin, secret = sys.argv[1], sys.argv[2], open(sys.argv[3]).read().strip()


def call(method, path, body=None, token=None, ok=True):
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    data = None
    if body is not None:
        data, headers["Content-Type"] = json.dumps(body).encode(), "application/json"
    request = urllib.request.Request(base + path, data=data, method=method, headers=headers)
    try:
        text = urllib.request.urlopen(request).read()
    except urllib.error.HTTPError as error:
        text = error.read()
        if ok:
            raise SystemExit(f"{method} {path}: {error.code} {text[:400]!r}")
    return json.loads(text) if text else None


login = call("POST", "/api/v1/auth/login", {"email": "test@example.com", "password": "password"})
token, me = login["session_token"], login["user"]["id"]
ws = call("GET", "/api/v1/workspaces", token=token)[0]["id"]
bot = call("GET", "/api/v1/agent", token=token)["bot_user_id"]
admin = f"/api/v1/workspaces/{ws}/agent-integrations"
mcp = call("POST", admin, {"name": "Weather", "kind": "mcp", "url": f"{standin}/mcp"}, token)
sse = call("POST", admin, {"name": "Weather Stream", "kind": "mcp", "url": f"{standin}/mcp-sse"}, token)
api = call("POST", admin, {"name": "Shop API", "kind": "http", "url": f"{standin}/api", "test_path": "/ping",
                           "oauth_token_url": f"{standin}/token", "oauth_client_id": "cid",
                           "oauth_client_secret": "csecret", "allowed_methods": ["GET", "POST"]}, token)
oauth = call("POST", admin, {"name": "Weather Login", "kind": "mcp", "url": f"{standin}/mcp-oauth"}, token)
# Bad input: refused.
call("POST", admin, {"name": "Bad", "kind": "ftp", "url": f"{standin}/x"}, token, ok=False)
call("POST", admin, {"name": "Weather", "kind": "mcp", "url": f"{standin}/mcp"}, token, ok=False)
for integration in (mcp, sse, api, oauth):
    call("POST", f"{admin}/{integration['id']}/test", {}, token, ok=False)
# The MCP sign-in, as a browser (the callback belongs to the person's cookie session): Orbit sends the person to
# the stand-in's /authorize, which redirects to Orbit's callback.


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


browser = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()), NoRedirect)
browser.open(urllib.request.Request(base + "/api/v1/auth/login", method="POST", headers={
    "Origin": base, "Content-Type": "application/json"},
    data=json.dumps({"email": "test@example.com", "password": "password"}).encode()))
started = json.loads(browser.open(urllib.request.Request(f"{base}{admin}/{oauth['id']}/oauth", method="POST",
                                                          headers={"Origin": base, "Content-Type": "application/json"},
                                                          data=b"{}")).read())
try:
    urllib.request.build_opener(NoRedirect).open(started["authorize_url"])
    raise SystemExit("the stand-in did not redirect")
except urllib.error.HTTPError as redirect:
    callback = redirect.headers["Location"]
try:
    browser.open(base + callback[callback.index("/api/"):])
except urllib.error.HTTPError as done:
    print("callback:", done.code, done.headers.get("Location"), file=sys.stderr)
call("POST", f"{admin}/{oauth['id']}/test", {}, token, ok=False)
call("GET", admin, token=token)
ids = [i["id"] for i in (mcp, sse, api, oauth)]
call("PATCH", f"/api/v1/workspaces/{ws}/agents/default", {"integration_ids": ids}, token)
call("PATCH", f"{admin}/{mcp['id']}", {"enabled_tools": ["get_weather", "create_ticket"]}, token, ok=False)

# The agent's side: a session for a run in the owner's DM with the agent.
dm = call("POST", f"/api/v1/workspaces/{ws}/chat/dms", {"user_ids": [bot]}, token)
dm = dm.get("id") or dm["result"]["id"]
call("PUT", f"/api/internal/agent/threads/{dm}", {"workspace_id": ws, "conversation_id": dm, "root_message_id": None,
     "status": "running", "driver_user_id": me, "waiting_for_user_id": None, "agent_user_id": None}, secret)
session = call("POST", "/api/internal/agent/sessions", {"user_id": me, "workspace_id": ws, "thread_key": dm}, secret)
agent = session["token"]
tools = call("GET", f"/api/v1/workspaces/{ws}/agent-tools", token=agent)
names = [t["name"] for t in (tools.get("tools", tools) if isinstance(tools, dict) else tools)]
tools_path = f"/api/v1/workspaces/{ws}/agent-tools/call"
for name in names:
    if name.endswith("get_weather"):
        call("POST", tools_path, {"tool": name, "arguments": {"city": "Bern"}, "conversation_id": dm}, agent, ok=False)
    elif name.endswith("create_ticket"):
        call("POST", tools_path, {"tool": name, "arguments": {"title": "Printer"}, "conversation_id": dm}, agent, ok=False)
    else:
        call("POST", tools_path, {"tool": name, "arguments": {"method": "GET", "path": "/items"},
                                  "conversation_id": dm}, agent, ok=False)
        call("POST", tools_path, {"tool": name, "arguments": {"method": "POST", "path": "/items", "body": {"name": "Pot"}},
                                  "conversation_id": dm}, agent, ok=False)
call("POST", tools_path, {"tool": "nope__tool", "arguments": {}, "conversation_id": dm}, agent, ok=False)
# The driver's "yes" in the thread: the same writes run now (once).
call("POST", f"/api/v1/workspaces/{ws}/chat/conversations/{dm}/messages", {"body": "yes", "nonce": "s7c-yes",
     "file_ids": []}, token)
for name in names:
    if name.endswith("create_ticket"):
        for _ in range(2):
            call("POST", tools_path, {"tool": name, "arguments": {"title": "Printer"}, "conversation_id": dm}, agent,
                 ok=False)
    elif name.endswith("api_request"):
        call("POST", tools_path, {"tool": name, "arguments": {"method": "POST", "path": "/items", "body": {"name": "Pot"}},
                                  "conversation_id": dm}, agent, ok=False)
# Skill installs from the GitHub stand-in: a folder link, owner/repo@name, a symbolic link, a missing repository.
skills = f"/api/v1/workspaces/{ws}/agent-skills"
for source in ("https://github.com/acme/skills/tree/main/skills/notes-pro", "acme/skills@notes-pro",
               "https://github.com/acme/skills/tree/main/skills/linked", "https://github.com/acme/missing"):
    call("POST", f"{skills}/install", {"source": source}, token, ok=False)
call("GET", skills, token=token)
call("DELETE", f"{admin}/{oauth['id']}/oauth", token=token, ok=False)
call("DELETE", f"{admin}/{sse['id']}", token=token, ok=False)
call("GET", admin, token=token)
print(json.dumps({"tools": names}))
