"""fork-s8-tools-eq.py AGENT_TOKEN...: tools/list and initialize byte for byte, Rust fork on 4790 vs Go on 4791
(both on copies of the fork-s8-prep.sh base), for each token of fork-s8-tokens.py and the agent tokens given."""
import sys; sys.path.insert(0, "/root/ops/go-port/s8-scripts")  # client.py: mcp(base, token, method, params, raw)
from client import mcp
SCOPES = ["tasks:read", "tasks:write", "tasks:manage", "docs:read", "docs:write", "docs:manage", "chat:read",
          "drive:read", "drive:write", "webhooks:manage"]
tokens = ["orb_s8_" + s.replace(":", "_") for s in SCOPES] + ["orb_s8_all", "orb_s8_tw_manage"] + sys.argv[1:]
bad = 0
for t in tokens:
    for method, params in [("tools/list", None), ("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t", "version": "1"}})]:
        a = mcp("http://127.0.0.1:4790", t, method, params, raw=True)
        b = mcp("http://127.0.0.1:4791", t, method, params, raw=True)
        ok = a == b
        bad += not ok
        print("OK  " if ok else "DIFF", t[:24], method, a[0], len(a[1]), b[0], len(b[1]))
        if not ok:
            x, y = a[1].decode(), b[1].decode()
            i = next((i for i in range(min(len(x), len(y))) if x[i] != y[i]), min(len(x), len(y)))
            print("   A:", x[max(0, i-150):i+150]); print("   B:", y[max(0, i-150):i+150])
print("differences:", bad)
