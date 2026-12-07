#!/usr/bin/env python3
"""fork-s7c-sidecar-drive.py BASE_URL SCENARIO_JSON: the people's side of fork-s7c-sidecar.json. Runs through the
recording proxy while the sidecar (apps/agent, AGENT_MOCK=1) also reaches Orbit through it, so the scenario holds
both the people's requests and the sidecar's internal calls. Each flow waits until the recording is quiet (no new
step for QUIET seconds, a long poll aside), so the replay order is the order of one flow after the other.

Flows: a DM to the agent (create task), memory (team and private: remember, recall), a skill, a mention in a channel, a card with a
button click and a form send, a task run (task assigned to the agent) and a routine test run."""
import json, sys, time, urllib.error, urllib.request, uuid

base, scenario = sys.argv[1], sys.argv[2]
QUIET = 4.0


class Session:
    """A native client (bearer session token, no cookies): replay keeps one cookie jar per side, so two people
    must not both sign in with cookies."""

    def __init__(self, email):
        self.token = None
        self.token = self.call("POST", "/api/v1/auth/login", {"email": email, "password": "password"})["session_token"]

    def call(self, method, path, body=None):
        headers = {"Authorization": f"Bearer {self.token}"} if self.token else {}
        data = None
        if body is not None:
            data, headers["Content-Type"] = json.dumps(body).encode(), "application/json"
        request = urllib.request.Request(base + path, data=data, method=method, headers=headers)
        try:
            text = urllib.request.urlopen(request).read()
        except urllib.error.HTTPError as error:
            raise SystemExit(f"{method} {path}: {error.code} {error.read()[:400]!r}")
        return json.loads(text) if text else None


def steps():
    try:
        with open(scenario) as f:
            return len(json.load(f)["steps"])
    except (OSError, ValueError, KeyError):
        return 0


def quiet(least=2.0, limit=90):
    """Waits until no step was recorded for QUIET seconds (at least `least` seconds in all)."""
    time.sleep(least)
    seen, since, start = steps(), time.time(), time.time()
    while time.time() - start < limit:
        time.sleep(0.5)
        now = steps()
        if now != seen:
            seen, since = now, time.time()
        elif time.time() - since >= QUIET:
            return
    print("warning: still busy after", limit, "s", file=sys.stderr)


owner, member = Session("test@example.com"), Session("member@example.com")
ws = owner.call("GET", "/api/v1/workspaces")[0]["id"]
bot = owner.call("GET", "/api/v1/agent")["bot_user_id"]
members = owner.call("GET", f"/api/v1/workspaces/{ws}/members")
members = members["items"] if isinstance(members, dict) else members
member_id = next(m["user_id"] for m in members if m.get("email") == "member@example.com")
projects = owner.call("GET", f"/api/v1/workspaces/{ws}/projects")
project = (projects["items"] if isinstance(projects, dict) else projects)[0]["id"]


def send(session, conversation, body):
    return session.call("POST", f"/api/v1/workspaces/{ws}/chat/conversations/{conversation}/messages",
                        {"body": body, "nonce": str(uuid.uuid4()), "file_ids": []})


def messages(session, conversation):
    page = session.call("GET", f"/api/v1/workspaces/{ws}/chat/conversations/{conversation}/messages")
    return page["items"] if isinstance(page, dict) else page


dm = owner.call("POST", f"/api/v1/workspaces/{ws}/chat/dms", {"user_ids": [bot]})
dm = dm.get("id") or dm["result"]["id"]
quiet()

# 1. DM: a task, then memory.
send(owner, dm, 'create task "S7c task from a DM"')
quiet()
send(owner, dm, 'remember "The S7c release ships on Friday"')
quiet()
send(owner, dm, 'recall "release"')
quiet()
send(owner, dm, 'remember privately "I prefer short answers"')
quiet()
send(owner, dm, 'recall privately "answers"')
quiet()

# 2. A skill the agent reads.
skill = owner.call("POST", f"/api/v1/workspaces/{ws}/agent-skills",
                   {"name": "s7c-notes", "description": "Write meeting notes. Use for notes.",
                    "body": "# Notes\n\nWrite them."})
owner.call("PATCH", f"/api/v1/workspaces/{ws}/agent-skills/{skill['id']}", {"agents": ["default"]})
send(owner, dm, "use skill s7c-notes")
quiet()

# 3. A mention in a channel, by the member.
channel = owner.call("POST", f"/api/v1/workspaces/{ws}/chat/conversations",
                     {"name": "donna-s7c", "kind": "public", "member_ids": [member_id]})
channel = channel.get("id") or channel["result"]["id"]
send(member, channel, f'<@{bot}> search tasks "S7c"')
quiet()

# 4. A card: a button click and a form send.
send(owner, dm, "show my open tasks as a table")
quiet()
card = next(m for m in reversed(messages(owner, dm))
            if any(b.get("type") == "ui" for b in (m.get("blocks") or [])))
block = next(b for b in card["blocks"] if b.get("type") == "ui")
owner.call("POST", f"/api/v1/workspaces/{ws}/chat/messages/{card['id']}/actions",
           {"block_id": block.get("block_id") or "ui0", "action_id": "plan"})
quiet()
owner.call("POST", f"/api/v1/workspaces/{ws}/chat/messages/{card['id']}/actions",
           {"block_id": block.get("block_id") or "ui0", "action_id": "form", "values": {"title": "S7c task from the card"}})
quiet()

# 5. A task run: a task assigned to the agent.
statuses = owner.call("GET", f"/api/v1/workspaces/{ws}/projects/{project}/statuses")
status = (statuses["items"] if isinstance(statuses, dict) else statuses)[0]["id"]
owner.call("POST", f"/api/v1/workspaces/{ws}/tasks",
           {"project_id": project, "status_id": status, "title": 'create page "S7c run page" with "Written by a task run"',
            "assignee_ids": [bot]})
quiet(least=4)

# 6. A routine's test run. A real tick cannot replay: a routine runs at most every 15 minutes.
routine = owner.call("POST", f"/api/v1/workspaces/{ws}/routines",
                     {"name": "S7c test", "prompt": "list projects", "schedule": "0 9 * * 1-5", "time_zone": "UTC"})
owner.call("POST", f"/api/v1/workspaces/{ws}/routines/{routine['id']}/test", {})
quiet(least=4)
owner.call("GET", f"/api/v1/workspaces/{ws}/routines/{routine['id']}/runs")
owner.call("GET", f"/api/v1/workspaces/{ws}/chat/conversations/{dm}/messages")
quiet()
print(json.dumps({"ws": ws, "bot": bot, "dm": dm, "channel": channel, "steps": steps()}))
