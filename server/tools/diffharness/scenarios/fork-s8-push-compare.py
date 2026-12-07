#!/usr/bin/env python3
"""fork-s8-push-compare.py RUST_BIN GO_BIN [BASE_DIR]: external agents' push (S8) to a local stand-in receiver,
Rust fork vs Go. For each receiver mode (200, then 500), each server runs on its own copy of the fork-s8-prep.sh
base (ORBIT_AGENT_PUSH_ALLOW_LOCAL=1, development) for a few seconds; the receiver on 127.0.0.1:4793 records each
push. Compares the bodies byte for byte, the header names, the signatures (Slack v0 with the Pusher's secret,
LogicPair with its pasted secret), and the push state in the database afterwards. Exit 1 on a difference."""
import base64, hashlib, hmac, http.server, json, os, shutil, sqlite3, subprocess, sys, threading, time, urllib.request

rust, go = sys.argv[1], sys.argv[2]
base = sys.argv[3] if len(sys.argv) > 3 else "/tmp/s8/s8base"
vars_ = dict(item.split("=", 1) for item in open(f"{base}/vars").read().split() if item != "--var")
key = open(f"{base}/../appkey").read().strip()
PORT, RECEIVER = 4791, 4793
received, mode = [], {"status": 200}


class Receiver(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        received.append({"path": self.path, "headers": {k.lower(): v for k, v in self.headers.items()}, "body": body})
        self.send_response(mode["status"])
        self.send_header("Content-Length", "0")
        self.end_headers()

    def log_message(self, *args):
        pass


server = http.server.ThreadingHTTPServer(("127.0.0.1", RECEIVER), Receiver)
threading.Thread(target=server.serve_forever, daemon=True).start()


def run(binary, work):
    shutil.rmtree(work, ignore_errors=True)
    os.makedirs(work)
    subprocess.run(["sqlite3", f"{base}/orbit.sqlite", f".backup {work}/orbit.sqlite"], check=True)
    shutil.copytree(f"{base}/att", f"{work}/att")
    env = {k: v for k, v in os.environ.items() if not k.startswith("ORBIT_")}
    env.update(ORBIT_ENV="development", ORBIT_APP_KEY=key, ORBIT_AGENT_PUSH_ALLOW_LOCAL="1",
               ORBIT_AGENT_URL="http://127.0.0.1:4794",
               ORBIT_AGENT_SECRET="s8-test-secret-0123456789abcdef0123456789")
    args = [binary, "serve", "--listen", f"127.0.0.1:{PORT}", "--origin", f"http://127.0.0.1:{PORT}"]
    if binary == go:
        env["ORBIT_UPDATE_CHECK"] = "false"
        args = [binary, "--database", f"{work}/orbit.sqlite", "--attachments", f"{work}/att", "--backups",
                f"{work}/bk"] + args[1:]
    else:
        env.update(ORBIT_DATABASE_PATH=f"{work}/orbit.sqlite", ORBIT_ATTACHMENTS_PATH=f"{work}/att",
                   ORBIT_BACKUPS_PATH=f"{work}/bk")
    received.clear()
    proc = subprocess.Popen(args, env=env, stdout=open(f"{work}/server.log", "w"), stderr=subprocess.STDOUT)
    try:
        for _ in range(150):
            try:
                urllib.request.urlopen(f"http://127.0.0.1:{PORT}/health/ready")
                break
            except Exception:
                time.sleep(0.2)
        time.sleep(7)
    finally:
        proc.terminate()
        proc.wait()
    con = sqlite3.connect(f"{work}/orbit.sqlite")
    inputs = con.execute("SELECT message_id, push_attempts, delivered_at IS NOT NULL, acked_at IS NOT NULL, "
                         "push_next_at IS NOT NULL FROM agent_inputs i JOIN agent_profiles p "
                         "ON p.user_id = i.agent_user_id WHERE p.push_url IS NOT NULL ORDER BY message_id").fetchall()
    deliveries = con.execute("SELECT p.push_format, d.event_id, d.attempt, d.status, d.error FROM agent_push_deliveries d "
                             "JOIN agent_profiles p ON p.id = d.agent_id ORDER BY d.event_id, d.attempt").fetchall()
    return list(received), {"inputs": inputs, "deliveries": deliveries}


def check_signature(push):
    h, body = push["headers"], push["body"].decode()
    if push["path"].startswith("/lp/"):
        head = json.dumps([h["x-lp-timestamp"], "POST", push["path"], h["idempotency-key"]], separators=(",", ":"))
        want = hmac.new(vars_["lp_secret"].encode(), head.encode() + body.encode(), hashlib.sha256).hexdigest()
        return h.get("x-lp-signature") == want
    want = "v0=" + hmac.new(vars_["pusher_secret"].encode(), f"v0:{h['x-slack-request-timestamp']}:{body}".encode(),
                            hashlib.sha256).hexdigest()
    return h.get("x-slack-signature") == want == h.get("x-orbit-signature")


VOLATILE = {"x-slack-request-timestamp", "x-slack-signature", "x-orbit-request-timestamp", "x-orbit-signature",
            "x-lp-timestamp", "x-lp-signature", "host", "user-agent", "accept", "accept-encoding", "connection"}
bad = 0
for status in (200, 500):
    mode["status"] = status
    a_pushes, a_db = run(rust, "/tmp/s8/push-a")
    b_pushes, b_db = run(go, "/tmp/s8/push-b")
    key_of = lambda push: (push["path"], push["body"])
    a_sorted, b_sorted = sorted(a_pushes, key=key_of), sorted(b_pushes, key=key_of)
    print(f"receiver {status}: Rust sent {len(a_pushes)}, Go sent {len(b_pushes)}")
    if [key_of(p) for p in a_sorted] != [key_of(p) for p in b_sorted]:
        bad += 1
        print("  DIFF bodies\n  A:", [key_of(p) for p in a_sorted], "\n  B:", [key_of(p) for p in b_sorted])
    for a, b in zip(a_sorted, b_sorted):
        ah = {k: v for k, v in a["headers"].items() if k not in VOLATILE}
        bh = {k: v for k, v in b["headers"].items() if k not in VOLATILE}
        if sorted(a["headers"]) != sorted(b["headers"]) or ah != bh:
            bad += 1
            print("  DIFF headers", a["path"], "\n  A:", a["headers"], "\n  B:", b["headers"])
        for side, push in (("Rust", a), ("Go", b)):
            if not check_signature(push):
                bad += 1
                print("  BAD signature", side, push["path"])
    if a_db != b_db:
        bad += 1
        print("  DIFF db\n  A:", a_db, "\n  B:", b_db)
    else:
        print("  db equal:", a_db)
    if a_pushes:
        print("  body:", a_sorted[0]["body"].decode()[:300])
server.shutdown()
print("differences:", bad)
sys.exit(1 if bad else 0)
