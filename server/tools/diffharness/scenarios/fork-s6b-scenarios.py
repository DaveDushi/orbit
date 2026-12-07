#!/usr/bin/env python3
"""Writes the S6b fork scenarios: OAuth connections "as agent" and the GitHub deltas of round 2 (pull audits, branch
name check path, disconnect with token revocation, GitHub link fields). Base: the Rust dev seed with
ORBIT_DEV_DEMO_GITHUB=1 (test@example.com = demo user orbit-dev, member@example.com = mia-chen, PR acme/orbit#482),
plus one external agent (kind external, card on the project) whose id is the scenario variable `agent`.
Run: python3 fork-s6b-scenarios.py"""
import json

ORIGIN = "http://127.0.0.1:8888"
H = {"origin": "${origin}"}
CALLBACK = "http%3A%2F%2F127.0.0.1%3A33418%2Fcallback"
VERIFIER = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
CHALLENGE = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
# The external agent the base gets (agent_profiles.id, kind external; see .ai/go-port/s6-support-apps-github.md).
AGENT = "01a24ddb-db99-7ebd-830e-3336711245c8"
# The task the demo seed links to acme/orbit#482 (github_issue_links). Both ids depend on the base: pass
# `--var agent=<id> --var linked=<id>` to replay on another base.
LINKED = "01a24ddb-b7ad-7306-9f72-672d27c7ab84"


def http(method, path, body=None, capture=None, header=None, text=None, content_type=None, name=None):
    step = {"kind": "http", "method": method, "path": path, "header": dict(H if header is None else header)}
    if name:
        step["name"] = name
    if body is not None:
        step["json"] = body
    if text is not None:
        step["text"] = text
        if content_type:
            step["header"]["content-type"] = content_type
    if capture:
        step["capture"] = capture
    return step


def login(email="${email}"):
    return http("POST", "/api/v1/auth/login", {"email": email, "password": "${password}"})


def scenario(name, description, steps, extra_vars=None):
    vars_ = {"email": "test@example.com", "password": "password", "member_email": "member@example.com"}
    vars_.update(extra_vars or {})
    return {"version": 1, "name": name, "description": description, "origin": ORIGIN, "vars": vars_, "steps": steps}


def authorize(capture):
    return http("GET", "/oauth/authorize?response_type=code&client_id=${client}&redirect_uri=" + CALLBACK +
                "&code_challenge=" + CHALLENGE + "&code_challenge_method=S256&state=st&scope=tasks%3Aread+chat%3Aread"
                "&resource=${origin}%2Fmcp", header={}, capture={capture: "header:location|after:request="})


def oauth_agent():
    approve = lambda request, csrf, body, name, capture=None: http(
        "POST", "/api/v1/oauth/consent/${%s}" % request, dict({"csrf_token": "${%s}" % csrf, "approved": True}, **body),
        name=name, capture=capture)
    steps = [
        login(),
        http("POST", "/oauth/register", {"redirect_uris": ["http://127.0.0.1:33418/callback"], "client_name": "Agent client",
                                         "token_endpoint_auth_method": "none"}, header={}, capture={"client": "/client_id"}),
        authorize("request"),
        http("GET", "/api/v1/oauth/consent/${request}", name="consent lists the agent card", capture={"csrf": "/csrf_token"}),
        approve("request", "csrf", {"agent_id": "01a24ddb-db99-7ebd-830e-3336711245c9"}, "an unknown agent"),
        approve("request", "csrf", {"agent_id": "not-an-id"}, "an agent id that is no id"),
        approve("request", "csrf", {"agent_id": None, "workspaces": []}, "agent_id null is a normal approval"),
        approve("request", "csrf", {"agent_id": "${agent}"}, "approve as agent", capture={"code": "/redirect_uri|after:code=|before:&"}),
        http("POST", "/oauth/token", header={}, content_type="application/x-www-form-urlencoded",
             text="grant_type=authorization_code&client_id=${client}&code=${code}&redirect_uri=" + CALLBACK +
                  "&code_verifier=" + VERIFIER, name="token of the agent connection",
             capture={"access": "/access_token", "refresh": "/refresh_token"}),
        http("POST", "/mcp", {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {
            "name": "list_projects", "arguments": {}}}, header={"authorization": "Bearer ${access}",
                                                         "accept": "application/json, text/event-stream"},
             name="the agent connection acts as the agent's card (MCP)"),
        http("GET", "/api/v1/oauth/grants", name="the owner's own grants do not list the agent's"),
        http("POST", "/api/v1/auth/logout", {}),
        login("${member_email}"),
        authorize("request2"),
        http("GET", "/api/v1/oauth/consent/${request2}", name="a member sees no agents", capture={"csrf2": "/csrf_token"}),
        approve("request2", "csrf2", {"agent_id": "${agent}"}, "a member may not connect as an agent"),
    ]
    return scenario("fork-s6b-oauth-agent",
                    "Hand-written: OAuth consent \"as agent\" (oauth.rs approve_agent, external.rs consent_agents/"
                    "approvable). Base: Rust dev seed + one external agent (id = var agent).", steps,
                    {"agent": AGENT})


def github():
    pulls = "/api/v1/workspaces/${ws}/github/pulls/acme/orbit"
    steps = [
        login(),
        http("GET", "/api/v1/workspaces", capture={"ws": "/0/id"}),
        http("GET", pulls + "/482", capture={"head": "/head_sha"}),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${linked}/github-links", name="links name their source"),
        http("DELETE", pulls + "/482/branch", name="an open pull's branch stays"),
        http("DELETE", pulls + "/470/branch", name="a merged pull's branch goes (audited)"),
        http("POST", pulls + "/482/merge", {"method": "squash", "expected_head_sha": "${head}"}, name="merge (audited)"),
        http("GET", "/api/v1/workspaces/${ws}/github/me"),
        http("DELETE", "/api/v1/workspaces/${ws}/github/me", name="disconnect revokes the token"),
        http("GET", "/api/v1/workspaces/${ws}/github/me"),
        http("GET", pulls + "/482", name="no token after the disconnect"),
    ]
    return scenario("fork-s6b-github",
                    "Hand-written: GitHub round 2 deltas (audit github.pull.merged/branch_deleted, member token "
                    "revocation at disconnect, github-links fields). Base: Rust dev seed with ORBIT_DEV_DEMO_GITHUB=1; "
                    "both servers need ORBIT_DEV_DEMO_GITHUB=1 (wrappers). Run inside unshare -n.", steps,
                    {"linked": LINKED})


for s in (oauth_agent(), github()):
    with open(s["name"] + ".json", "w") as out:
        json.dump(s, out, indent=2)
        out.write("\n")
