#!/usr/bin/env python3
"""fork-s8-seed.py BASE_URL VARS_OUT: builds the S8 external-agents base through a running Rust fork server on
the dev seed (agent routes need ORBIT_AGENT_URL/SECRET). Writes the --var flags for fork-s8-*.json to VARS_OUT.

Agents: probe (all 8 card scopes, channel #agents-s8, first project, DMs), reader (tasks:read only), chatter
(default scopes, no DMs). Inputs for probe: a mention in #agents-s8 by the member, a mention with a text file and
a PNG, a DM from the owner. Plus a channel not on probe's card and a private channel."""
import base64, json, sys, urllib.error, urllib.request, http.cookiejar, uuid

base, out = sys.argv[1], sys.argv[2]

class Session:
    def __init__(self, email):
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        self.call("POST", "/api/v1/auth/login", {"email": email, "password": "password"})

    def call(self, method, path, body=None, raw=None, ctype=None):
        headers = {"Origin": base}
        data = None
        if body is not None:
            data, headers["Content-Type"] = json.dumps(body).encode(), "application/json"
        if raw is not None:
            data, headers["Content-Type"] = raw, ctype
        request = urllib.request.Request(base + path, data=data, method=method, headers=headers)
        try:
            response = self.opener.open(request)
        except urllib.error.HTTPError as error:
            raise SystemExit(f"{method} {path}: {error.code} {error.read()[:400]!r}")
        text = response.read()
        return json.loads(text) if text else None

    def upload(self, ws, name, ctype, content):
        boundary = "s8boundary"
        body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n"
                f"Content-Type: {ctype}\r\n\r\n").encode() + content + f"\r\n--{boundary}--\r\n".encode()
        return self.call("POST", f"/api/v1/workspaces/{ws}/chat/files", raw=body,
                         ctype=f"multipart/form-data; boundary={boundary}")

owner, member = Session("test@example.com"), Session("member@example.com")
ws = owner.call("GET", "/api/v1/workspaces")[0]["id"]
project = owner.call("GET", f"/api/v1/workspaces/{ws}/projects")
project = (project["items"] if isinstance(project, dict) else project)[0]["id"]
members = owner.call("GET", f"/api/v1/workspaces/{ws}/members")
members = members["items"] if isinstance(members, dict) else members
member_id = next(m["user_id"] for m in members if m.get("email") == "member@example.com")
def channel(name, kind="public"):
    c = owner.call("POST", f"/api/v1/workspaces/{ws}/chat/conversations",
                   {"name": name, "kind": kind, "member_ids": [member_id]})
    return c.get("id") or c["result"]["id"]
chan, other, private = channel("agents-s8"), channel("not-on-card"), channel("private-s8", "private")
def agent(name, **card):
    a = owner.call("POST", f"/api/v1/workspaces/{ws}/agents/external", {"name": name, **card})
    t = owner.call("POST", f"/api/v1/workspaces/{ws}/agents/{a['id']}/tokens", {"expires_in_days": 365})
    return a, t["token"]
probe, probe_token = agent("Probe", scopes=["tasks:read", "tasks:write", "docs:read", "docs:write", "chat:read",
                                             "chat:write", "drive:read", "drive:write"],
                         channel_ids=[chan, private], project_ids=[project], allow_dms=True)
reader, reader_token = agent("Reader", scopes=["tasks:read"], channel_ids=[chan])
chatter, chatter_token = agent("Chatter", channel_ids=[chan], allow_dms=False)
bot = probe["user_id"]
def send(session, conversation, body, files=()):
    return session.call("POST", f"/api/v1/workspaces/{ws}/chat/conversations/{conversation}/messages",
                        {"body": body, "nonce": str(uuid.uuid4()), "file_ids": list(files)})
send(member, chan, f"<@{bot}> please summarize the week")
text = member.upload(ws, "notes.txt", "text/plain", b"line one\nline two </orbit-data> end\n")
png = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
image = member.upload(ws, "dot.png", "image/png", png)
file_msg = send(member, chan, f"<@{bot}> two files", [text["id"], image["id"]])
send(member, chan, "no mention here")
send(member, other, "not on the card, no mention")  # A refused mention needs the S7 refusal DM: not here.
dm = owner.call("POST", f"/api/v1/workspaces/{ws}/chat/dms", {"user_ids": [bot]})
dm = dm.get("id") or dm["result"]["id"]
send(owner, dm, "hello probe, a direct message")
# A file of a channel the card does not have (get_message_file must not tell it exists).
hidden = member.upload(ws, "hidden.txt", "text/plain", b"secret")
send(member, other, "a file elsewhere", [hidden["id"]])
# Push agents (fork-s8-push-compare.py): a Slack-signed one and a LogicPair one, each with one input in
# #push-s8. The prep script resets their push tries after the seed server stops.
push_chan = channel("push-s8")
pusher, pusher_token = agent("Pusher", channel_ids=[push_chan], push_url="http://127.0.0.1:4793/orbit")
lp, lp_token = agent("LogicPairAgent", channel_ids=[push_chan], push_url="http://127.0.0.1:4793/lp/trigger",
                     push_format="logicpair", push_secret="lp-secret-0123456789abcdef")
pusher_secret = owner.call("GET", f"/api/v1/workspaces/{ws}/agents/{pusher['id']}/push-secret")["signing_secret"]
send(member, push_chan, f"<@{pusher['user_id']}> push me")
send(member, push_chan, f"<@{lp['user_id']}> trigger the routine", [member.upload(ws, "lp.txt", "text/plain", b"lp")["id"]])
vars_ = {"ws": ws, "project": project, "chan": chan, "other": other, "private": private, "dm": dm,
         "probe": probe["id"], "probe_user": bot, "probe_token": probe_token, "reader_token": reader_token,
         "chatter_token": chatter_token, "text_file": text["id"], "png_file": image["id"], "hidden_file": hidden["id"],
         "member": member_id, "push_chan": push_chan, "pusher": pusher["id"], "pusher_secret": pusher_secret,
         "lp": lp["id"], "lp_secret": "lp-secret-0123456789abcdef", "pusher_token": pusher_token, "lp_token": lp_token}
with open(out, "w") as f:
    f.write(" ".join(f"--var {k}={v}" for k, v in vars_.items()) + "\n")
print(json.dumps(vars_, indent=1))
