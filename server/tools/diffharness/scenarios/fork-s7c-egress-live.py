#!/usr/bin/env python3
"""fork-s7c-egress-live.py ORBIT_URL PROXY_ADDR SANDBOX_KEY_FILE AGENT_SECRET_FILE CALLS_DIR [BROKER_PY]: a live check of
`orbit egress-proxy` against a running Orbit (dev seed, ORBIT_AGENT_SANDBOX_KEY_FILE set; Rust or Go). It plays the
broker: a custom agent with the sandbox tool and two egress rules (example.com allowed, example.org denied), a
running thread in the owner's DM with it, one sandbox call (its ticket unsealed for the proxy password, its call file
in CALLS_DIR), then a client through the proxy: allowed (a real HTTPS GET of https://example.com), denied, asked
(an egress request card), a non-host, orbit.internal with the call token, a wrong password and plain HTTP. Prints
the answers as JSON (no ids or times), for a diff between two runs. With BROKER_PY (deploy/agent-sandbox/broker.py)
the real broker code is the stand-in: it verifies the ticket and reports the call end; then the proxy must refuse the
ended call. Needs outbound HTTPS to example.com."""
import base64, hashlib, hmac, json, os, socket, ssl, sys, urllib.error, urllib.request, uuid

orbit, proxy, key_file, secret_file, calls_dir = sys.argv[1:6]
key = open(key_file).read().strip().encode()
secret = open(secret_file).read().strip()
host, port = proxy.rsplit(":", 1)


def call(method, path, body=None, token=None):
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    data = None
    if body is not None:
        data, headers["Content-Type"] = json.dumps(body).encode(), "application/json"
    request = urllib.request.Request(orbit + path, data=data, method=method, headers=headers)
    try:
        text = urllib.request.urlopen(request).read()
    except urllib.error.HTTPError as error:
        raise SystemExit(f"{method} {path}: {error.code} {error.read()[:400]!r}")
    return json.loads(text) if text else None


owner = call("POST", "/api/v1/auth/login", {"email": "test@example.com", "password": "password"})
token, me = owner["session_token"], owner["user"]["id"]
ws = call("GET", "/api/v1/workspaces", token=token)[0]["id"]
agent = call("POST", f"/api/v1/workspaces/{ws}/agents", {"name": "Sandboxer"}, token)
tools = [t["name"] for t in call("GET", f"/api/v1/workspaces/{ws}/agents", token=token)["tools"]]
call("PATCH", f"/api/v1/workspaces/{ws}/agents/{agent['id']}", {"tools": tools}, token)
settings = call("GET", f"/api/v1/workspaces/{ws}/agents/{agent['id']}/sandbox", token=token)
limits = settings.get("settings", settings)
call("PUT", f"/api/v1/workspaces/{ws}/agents/{agent['id']}/sandbox",
     {k: limits[k] for k in ("idle_minutes", "cpu_minutes_month", "egress_bytes_month", "model_tokens_month")}
     | {"enabled": True}, token)
call("POST", f"/api/v1/workspaces/{ws}/agents/{agent['id']}/egress-rules", {"host": "example.com", "action": "allow"}, token)
call("POST", f"/api/v1/workspaces/{ws}/agents/{agent['id']}/egress-rules", {"host": "example.org", "action": "deny"}, token)
bot = agent["user_id"]
dm = call("POST", f"/api/v1/workspaces/{ws}/chat/dms", {"user_ids": [bot]}, token)
dm = dm.get("id") or dm["result"]["id"]
digest = bytearray(hashlib.sha256(f"orbit-agent-thread:{bot}:{dm}".encode()).digest()[:16])
digest[6], digest[8] = digest[6] & 0x0F | 0x70, digest[8] & 0x3F | 0x80
thread = str(uuid.UUID(bytes=bytes(digest)))
call("PUT", f"/api/internal/agent/threads/{thread}", {"workspace_id": ws, "conversation_id": dm, "root_message_id": None,
     "status": "running", "driver_user_id": me, "waiting_for_user_id": None, "agent_user_id": bot}, secret)
issued = call("POST", "/api/internal/agent/sandbox/calls", {"workspace_id": ws, "user_id": me, "agent_user_id": bot,
              "thread_key": thread, "timeout_seconds": 120, "script_sha256": "0" * 64}, secret)
call_id = issued["call_id"]


def unseal(text):
    sealed = base64.urlsafe_b64decode(text + "=" * (-len(text) % 4))
    seal = hmac.new(key, b"orbit-sandbox/seal", hashlib.sha256).digest()
    nonce, body, plain = sealed[:16], sealed[16:], bytearray()
    for index in range(0, len(body), 32):
        block = hmac.new(seal, nonce + (index // 32).to_bytes(4, "big"), hashlib.sha256).digest()
        plain += bytes(a ^ b for a, b in zip(body[index:index + 32], block))
    return json.loads(plain)


claims = json.loads(base64.urlsafe_b64decode(issued["ticket"].split(".")[1] + "=="))
sealed = unseal(claims["sealed"])
password, call_token = sealed["proxy_password"], sealed["token"]
with open(os.path.join(calls_dir, call_id), "w") as f:
    json.dump({"addr": "127.0.0.1", "password_sha256": hashlib.sha256(password.encode()).hexdigest()}, f)


def raw(request_text, password_=password):
    auth = base64.b64encode(f"{call_id}:{password_}".encode()).decode()
    s = socket.create_connection((host, int(port)), timeout=20)
    s.sendall(request_text.replace("AUTH", f"Proxy-Authorization: Basic {auth}").encode())
    return s


def answer(s):
    data = b""
    while b"\r\n\r\n" not in data:
        chunk = s.recv(4096)
        if not chunk:
            break
        data += chunk
    head, _, body = data.partition(b"\r\n\r\n")
    status = head.split(b"\r\n")[0].decode()
    if not status.startswith("HTTP/1.1 200 Connection"):
        while chunk := s.recv(4096):
            body += chunk
    s.close() if not status.startswith("HTTP/1.1 200 Connection") else None
    return status, body.decode(errors="replace")


results = {}
for name, target in [("denied", "example.org:443"), ("asked", "ask.example.net:443"), ("ip", "1.1.1.1:443"),
                     ("orbit_tunnel", "orbit.internal:443")]:
    results[name] = answer(raw(f"CONNECT {target} HTTP/1.1\r\nHost: {target}\r\nAUTH\r\n\r\n"))
results["wrong_password"] = answer(raw("CONNECT example.com:443 HTTP/1.1\r\nAUTH\r\n\r\n", "nope"))
results["plain_http"] = answer(raw("GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\nAUTH\r\n\r\n"))
s = raw("CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\nAUTH\r\n\r\n")
status, _ = answer(s)
if status.startswith("HTTP/1.1 200"):
    tls = ssl.create_default_context().wrap_socket(s, server_hostname="example.com")
    tls.sendall(b"GET / HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n")
    page = b""
    while chunk := tls.recv(65536):
        page += chunk
    tls.close()
    results["allowed"] = (status, page.split(b"\r\n")[0].decode() + (" <title> seen" if b"<title>" in page else ""))
else:
    results["allowed"] = (status, "")
s = raw(f"GET http://orbit.internal/api/v1/workspaces/{ws}/agent-tools HTTP/1.1\r\nHost: orbit.internal\r\nAUTH\r\n"
        f"Authorization: Bearer {call_token}\r\nContent-Length: 0\r\n\r\n")
status, body = answer(s)
results["orbit_internal"] = (status, "tools" in body)
results["orbit_internal_no_token"] = answer(raw("GET http://orbit.internal/api/v1/me HTTP/1.1\r\nAUTH\r\n\r\n"))
if len(sys.argv) > 6:
    os.environ.update({"SBX_KEY_FILE": key_file, "SBX_ORBIT_URL": orbit})
    sys.path.insert(0, os.path.dirname(os.path.abspath(sys.argv[6])))
    import broker  # noqa: E402 (the real broker's ticket and report code)
    verified = broker.verify_ticket(issued["ticket"])
    results["broker_ticket"] = {"call": verified["call"] == call_id, "token": verified["token"] == call_token,
                                "password": verified["proxy_password"] == password, "limits": verified["limits"],
                                "service_token": broker.service_token() == hmac.new(
                                    key, b"orbit-sandbox/service", hashlib.sha256).hexdigest()}
    end = {"exit": 0, "signal": None, "timed_out": False, "interrupted": None, "cpu_ms": 1234}
    results["broker_end"] = broker.report_end(call_id, end)
    results["broker_end_again"] = broker.report_end(call_id, end)
    results["after_end"] = answer(raw("CONNECT example.com:443 HTTP/1.1\r\nAUTH\r\n\r\n"))
print(json.dumps({"call_id": call_id, "results": results}, indent=1))
