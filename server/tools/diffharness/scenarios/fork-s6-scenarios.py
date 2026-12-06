#!/usr/bin/env python3
"""Writes the S6 fork scenarios (label rules, support desk, apps + OIDC, issuers on 3 hosts, GitHub comment sync).
Base: the Rust dev seed (`orbit seed`, development mode): test@example.com / member@example.com, password
`password`, workspace "Orbit Development", project "Foundation". Run: python3 fork-s6-scenarios.py"""
import hashlib
import hmac
import json

ORIGIN = "http://127.0.0.1:8888"
H = {"origin": "${origin}"}


def http(method, path, body=None, capture=None, header=None, text=None, content_type=None):
    step = {"kind": "http", "method": method, "path": path, "header": dict(H if header is None else header)}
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


def common():
    return [
        login(),
        http("GET", "/api/v1/workspaces", capture={"ws": "/0/id"}),
        http("GET", "/api/v1/workspaces/${ws}/projects", capture={"project": "/items/0/id"}),
        http("GET", "/api/v1/workspaces/${ws}/projects/${project}/statuses", capture={"status": "/items/0/id"}),
        http("GET", "/api/v1/workspaces/${ws}/members", capture={"member": "/items/1/user_id", "owner": "/items/0/user_id"}),
    ]


def scenario(name, description, steps, extra_vars=None):
    vars_ = {"email": "test@example.com", "password": "password", "member_email": "member@example.com"}
    vars_.update(extra_vars or {})
    return {"version": 1, "name": name, "description": description, "origin": ORIGIN, "vars": vars_, "steps": steps}


def label_rules():
    p = "/api/v1/workspaces/${ws}/projects/${project}"
    steps = common() + [
        http("POST", p + "/labels", {"name": "bug", "color": "#ff0000"}, capture={"bug": "/id"}),
        http("POST", p + "/labels", {"name": "owner:orbit-member", "color": "#00ff00"}, capture={"ownerlabel": "/id"}),
        http("POST", p + "/labels", {"name": "owner:nobody", "color": "#0000ff"}),
        http("GET", p + "/label-rules"),
        # invalid label, invalid user, unknown field
        http("POST", p + "/label-rules", {"label_id": "x", "user_id": "${member}"}),
        http("POST", p + "/label-rules", {"label_id": "${bug}", "user_id": "x"}),
        http("POST", p + "/label-rules", {"label_id": "${bug}", "user_id": "${member}", "extra": 1}),
        http("POST", p + "/label-rules", {"label_id": "${bug}", "user_id": "${member}"}, capture={"rule": "/id"}),
        http("POST", p + "/label-rules", {"label_id": "${bug}", "user_id": "${member}"}),
        # a task with the label gets the member as assignee (rule), a notification and history
        http("POST", "/api/v1/workspaces/${ws}/tasks", {"project_id": "${project}", "status_id": "${status}",
             "title": "Crash on start", "label_ids": ["${bug}"]}, capture={"task": "/id"}),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${task}"),
        # the owner switch assigns `owner:<name>` labels
        http("PUT", p + "/label-rule-settings", {"owner_labels": True}),
        http("POST", "/api/v1/workspaces/${ws}/tasks", {"project_id": "${project}", "status_id": "${status}",
             "title": "Owner label", "label_ids": ["${ownerlabel}"]}, capture={"task2": "/id"}),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${task2}"),
        # a task updated with the label later
        http("POST", "/api/v1/workspaces/${ws}/tasks", {"project_id": "${project}", "status_id": "${status}",
             "title": "Later"}, capture={"task3": "/id"}),
        http("PATCH", "/api/v1/workspaces/${ws}/tasks/${task3}", {"label_ids": ["${bug}"], "expected_version": 0}),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${task3}"),
        http("PATCH", p + "/label-rules/${rule}", {"enabled": False}),
        http("PATCH", p + "/label-rules/${rule}", {"label_id": "${ownerlabel}"}),
        http("GET", p + "/label-rules"),
        http("DELETE", p + "/label-rules/${rule}"),
        http("DELETE", p + "/label-rules/${rule}"),
        http("PUT", p + "/label-rule-settings", {"owner_labels": False}),
        http("GET", p + "/label-rules"),
        # a member may not manage rules
        http("POST", "/api/v1/auth/logout", {}),
        login("${member_email}"),
        http("GET", p + "/label-rules"),
        http("GET", "/api/v1/workspaces/${ws}/notifications"),
    ]
    return scenario("fork-s6-label-rules", "Hand-written: project label rules and the owner switch (label_rule_routes.rs), "
                    "applied on task create and update. Base: Rust dev seed.", steps)


def email(headers, body):
    return "\r\n".join(headers) + "\r\n\r\n" + body


def support():
    mb = "/api/v1/workspaces/${ws}/projects/${project}/support-mailbox"
    hook = "/api/v1/hooks/support/${hook}"
    raw = lambda *a: {"content_type": "message/rfc822"}
    first = email(["From: Ada Lovelace <ada@customer.test>", "To: support@acme.test", "Subject: Login broken",
                   "Message-ID: <first@customer.test>", "Date: Mon, 07 Dec 2026 10:00:00 +0000"],
                  "Hello,\r\nI cannot log in.\r\n")
    reply_by_id = email(["From: Ada Lovelace <ada@customer.test>", "To: support@acme.test", "Subject: Re: Login broken",
                         "Message-ID: <second@customer.test>", "In-Reply-To: <first@customer.test>",
                         "References: <first@customer.test>"], "Still broken.\r\n")
    reply_by_tag = email(["From: ada@customer.test", "To: support@acme.test", "Subject: Re: Login broken [#GEN-1]",
                          "Message-ID: <third@customer.test>"], "Any news?\r\n")
    stranger_tag = email(["From: eve@attacker.test", "To: support@acme.test", "Subject: Re: Login broken [#GEN-1]",
                          "Message-ID: <fourth@attacker.test>"], "Let me in\r\n")
    html = email(["From: Bob <bob@client.test>", "To: support@acme.test", "Subject: Files",
                  "Message-ID: <html@client.test>", "MIME-Version: 1.0",
                  "Content-Type: multipart/mixed; boundary=\"outer\""],
                 "--outer\r\nContent-Type: multipart/related; boundary=\"rel\"\r\n\r\n--rel\r\n"
                 "Content-Type: text/html; charset=utf-8\r\n\r\n<p onclick=\"x()\">HTML <img src=\"cid:logo@x\">"
                 "<script>alert(1)</script><a href=\"https://example.com\">link</a></p>\r\n"
                 "--rel\r\nContent-Type: image/png\r\nContent-ID: <logo@x>\r\nContent-Disposition: inline; "
                 "filename=\"logo.png\"\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n--rel--\r\n"
                 "--outer\r\nContent-Type: application/pdf; name=\"../a.pdf\"\r\nContent-Disposition: attachment; "
                 "filename=\"../a.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nJVBERi0xLjQ=\r\n--outer--\r\n")
    bounce = email(["From: MAILER-DAEMON@customer.test", "To: support@acme.test", "Subject: Undeliverable",
                    "Message-ID: <bounce@customer.test>"], "x")
    steps = common() + [
        http("GET", mb),
        # smtp_security none and a local host are development only; the stand-in listens on ${smtp_port}
        http("POST", mb, {"address": "x", "display_name": "Acme"}),
        http("POST", mb, {"address": "Support@Acme.test", "display_name": "Acme Support", "smtp_host": "127.0.0.1",
                          "smtp_port": 4781, "smtp_security": "none", "smtp_password": "pw",
                          "default_assignee_id": "${member}"},
             capture={"hook": "/inbound_url|after:/api/v1/hooks/support/"}),
        http("POST", mb, {"address": "support@acme.test"}),
        http("GET", mb),
        http("PUT", mb, {"address": "support@acme.test", "display_name": "Acme Help", "smtp_host": "127.0.0.1",
                         "smtp_port": 4781, "smtp_security": "none", "move_to_pending": True,
                         "default_assignee_id": "${member}"}),
        http("POST", mb + "/test"),
        http("GET", "/api/v1/workspaces/${ws}/projects/${project}/statuses"),
        # inbound: unknown mailbox, wrong secret, not an email, a bounce, the first email, a redelivery
        http("POST", "/api/v1/hooks/support/01a24d6d-0000-7000-8000-000000000000/nope", text=first,
             content_type="message/rfc822"),
        http("POST", "/api/v1/hooks/support/${hook}x", text=first, content_type="message/rfc822"),
        http("POST", hook, text="not an email", content_type="message/rfc822"),
        http("POST", hook, text=bounce, content_type="message/rfc822"),
        http("POST", hook, text=first, content_type="message/rfc822"),
        http("POST", hook, text=first, content_type="message/rfc822"),
        http("GET", "/api/v1/workspaces/${ws}/tasks?project_id=${project}&assignee_id=${member}", capture={"ticket": "/items/0/id"}),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${ticket}/support"),
        # a reply: queued, sent by the support.send job to the stand-in, the ticket moves to Pending
        {"kind": "ws_open", "conn": "wait", "path": "/api/v1/workspaces/${ws}/events", "header": dict(H)},
        http("POST", "/api/v1/workspaces/${ws}/tasks/${ticket}/support/replies", {"body": ""}),
        http("POST", "/api/v1/workspaces/${ws}/tasks/${ticket}/support/replies", {"body": "Hello Ada,\nfixed."},
             capture={"reply": "/id"}),
        {"kind": "ws_recv", "conn": "wait"},
        {"kind": "ws_recv", "conn": "wait"},
        {"kind": "ws_recv", "conn": "wait"},
        {"kind": "ws_close", "conn": "wait"},
        http("GET", "/api/v1/workspaces/${ws}/tasks/${ticket}/support"),
        http("POST", "/api/v1/workspaces/${ws}/support/messages/${reply}/retry"),
        # threading: In-Reply-To of an earlier email, the subject tag from the customer, the tag from a stranger
        http("POST", hook, text=reply_by_id, content_type="message/rfc822"),
        http("POST", hook, text=reply_by_tag, content_type="message/rfc822"),
        http("POST", hook, text=stranger_tag, content_type="message/rfc822"),
        http("POST", hook, text=html, content_type="message/rfc822"),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${ticket}/support"),
        http("GET", "/api/v1/workspaces/${ws}/tasks?project_id=${project}"),
        http("GET", "/api/v1/workspaces/${ws}/notifications"),
        http("POST", mb + "/rotate", capture={"hook2": "/inbound_url|after:/api/v1/hooks/support/"}),
        http("POST", hook, text=first, content_type="message/rfc822"),
        # a member: no mailbox settings, but the ticket (a task) is theirs to read
        http("POST", "/api/v1/auth/logout", {}),
        login("${member_email}"),
        http("GET", mb),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${ticket}/support"),
        http("GET", "/api/v1/workspaces/${ws}/notifications"),
        http("POST", "/api/v1/auth/logout", {}),
        login(),
        http("DELETE", mb),
        http("GET", "/api/v1/workspaces/${ws}/tasks/${ticket}/support"),
    ]
    return scenario("fork-s6-support", "Hand-written: the support desk (support_routes.rs): mailbox, inbound hook "
                    "(secret URL, threading by Message-ID and subject tag, HTML clean, attachments, bounces), reply "
                    "through the SMTP stand-in fork-s6-smtp-sink.py on 127.0.0.1:4781 (start it first). Base: Rust "
                    "dev seed.", steps)


def apps():
    admin = "/api/v1/workspaces/${ws}/workspace-apps"
    mcp = {"origin": "${origin}", "host": "mcp.orbit.test"}
    app_host = {"origin": "${origin}", "host": "app.orbit.test"}
    hooks = {"host": "hooks.orbit.test"}
    redirect = "http://app.example.test/cb"
    authorize = ("/oauth/authorize?response_type=code&client_id=${client}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb"
                 "&scope=openid+email+profile+offline&state=s1&nonce=n1")
    form = "content-type"
    steps = [
        # the issuers: the public origin, the MCP host (its own issuer), the app and hooks hosts
        http("GET", "/.well-known/openid-configuration", header={}),
        http("GET", "/.well-known/openid-configuration", header=app_host),
        http("GET", "/.well-known/openid-configuration", header=hooks),
        http("OPTIONS", "/.well-known/openid-configuration", header={}),
        http("GET", "/.well-known/oauth-authorization-server", header={}),
        http("GET", "/.well-known/oauth-authorization-server", header=mcp),
        http("GET", "/.well-known/oauth-protected-resource/mcp", header=mcp),
        http("GET", "/.well-known/oauth-protected-resource", header=app_host),
        http("GET", "/oauth/jwks", header={}),
        http("GET", "/oauth/userinfo", header={}),
        http("GET", "/oauth/userinfo", header={"authorization": "Bearer nope"}),
    ] + common() + [
        http("GET", "/api/v1/workspaces/${ws}/apps"),
        http("GET", admin),
        http("POST", admin, {"url": "https://shop.example.test"}),
        http("POST", admin, {"name": "Shop", "url": "javascript:alert(1)"}),
        http("POST", admin, {"name": "Shop", "url": "${origin}/x"}),
        http("POST", admin, {"name": "Shop", "url": "https://shop.example.test", "icon": "nope"}),
        http("POST", admin, {"name": "Shop", "url": "https://shop.example.test", "redirect_uris": ["https://shop.example.test"]}),
        http("POST", admin, {"name": "Shop  App!", "url": "HTTPS://Shop.Example.test:443/a?x=\"y", "icon": "shop",
                             "allowed_roles": ["member", "owner"], "redirect_uris": [redirect]},
             capture={"app": "/id", "client": "/sign_in/client_id", "secret": "/client_secret"}),
        http("POST", admin, {"name": "Docs", "url": "https://docs.example.test", "open_mode": "new_tab",
                             "allowed_roles": ["owner"]}, capture={"app2": "/id"}),
        http("POST", admin, {"name": "Docs", "slug": "shop-app", "url": "https://docs.example.test"}),
        http("GET", admin),
        http("GET", "/api/v1/workspaces/${ws}/apps"),
        http("GET", "/api/v1/workspaces/${ws}/apps/shop-app/frame"),
        http("GET", "/api/v1/workspaces/${ws}/apps/docs/frame"),
        http("GET", "/oauth/jwks", header={}, capture={"kid": "/keys/0/kid", "n": "/keys/0/n"}),
        # Sign in with Orbit: authorize (errors back to the client, then a code), token, userinfo
        http("GET", "/oauth/authorize?response_type=code&client_id=orbit-app-nope&redirect_uri=x&scope=openid"),
        http("GET", "/oauth/authorize?response_type=code&client_id=${client}&redirect_uri=http%3A%2F%2Fother.test%2Fcb&scope=openid"),
        http("GET", "/oauth/authorize?response_type=token&client_id=${client}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb&scope=openid&state=s"),
        http("GET", "/oauth/authorize?response_type=code&client_id=${client}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb&scope=email"),
        http("GET", authorize + "&prompt=login"),
        http("GET", authorize, header={"origin": "${origin}", "sec-fetch-dest": "iframe"},
             capture={"code0": "header:location|after:code=|before:&"}),
        http("GET", authorize, capture={"code": "header:location|after:code=|before:&"}),
        http("POST", "/oauth/token", header={form: "application/x-www-form-urlencoded"},
             text="grant_type=authorization_code&code=${code}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb&client_id=${client}&client_secret=wrong"),
        http("POST", "/oauth/token", header={form: "application/x-www-form-urlencoded"},
             text="grant_type=authorization_code&code=${code}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb&client_id=${client}&client_secret=${secret}",
             capture={"access": "/access_token", "id_token": "/id_token"}),
        http("GET", "/oauth/userinfo", header={"authorization": "Bearer ${access}"}),
        http("POST", "/oauth/userinfo", header={"authorization": "Bearer ${access}"}),
        # a second use of the code ends what the first gave
        http("POST", "/oauth/token", header={form: "application/x-www-form-urlencoded"},
             text="grant_type=authorization_code&code=${code}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb&client_id=${client}&client_secret=${secret}"),
        http("GET", "/oauth/userinfo", header={"authorization": "Bearer ${access}"}),
        # client_secret_basic of the iframe's code
        http("POST", "/oauth/token", header={form: "application/x-www-form-urlencoded", "authorization": "Basic nope"},
             text="grant_type=authorization_code&code=${code0}&redirect_uri=http%3A%2F%2Fapp.example.test%2Fcb"),
        # without a session: login on the public origin, or on the app host for the app host
        http("POST", "/api/v1/auth/logout", {}),
        http("GET", authorize),
        http("GET", authorize, header=app_host),
        http("GET", authorize + "&prompt=none"),
        http("GET", authorize, header={"origin": "${origin}", "host": "app.orbit.test", "sec-fetch-dest": "iframe"}),
        login(),
        # rotate the secret: the old one and its token stop working
        http("POST", admin + "/${app}/rotate-secret", capture={"secret2": "/client_secret"}),
        http("GET", "/oauth/userinfo", header={"authorization": "Bearer ${access}"}),
        http("POST", admin + "/${app2}/rotate-secret"),
        http("PATCH", admin + "/${app}", {"name": "Shop 2", "allowed_roles": ["guest"]}),
        http("PATCH", admin + "/${app}", {"name": "Shop 2", "redirect_uris": []}),
        http("GET", admin),
        http("POST", "/api/v1/auth/logout", {}),
        login("${member_email}"),
        http("GET", "/api/v1/workspaces/${ws}/apps"),
        http("GET", admin),
        http("GET", "/api/v1/workspaces/${ws}/apps/docs/frame"),
        http("POST", "/api/v1/auth/logout", {}),
        login(),
        http("DELETE", admin + "/${app}"),
        http("DELETE", admin + "/${app}"),
        http("GET", "/api/v1/oauth/grants"),
    ]
    return scenario("fork-s6-apps", "Hand-written: workspace apps (apps/mod.rs), Sign in with Orbit (apps/oidc.rs) and "
                    "the OAuth issuers on the public, MCP, app and hooks hosts. Run with ORBIT_PUBLIC_MCP_URL="
                    "http://mcp.orbit.test ORBIT_PUBLIC_APP_URL=http://app.orbit.test ORBIT_PUBLIC_HOOKS_URL="
                    "http://hooks.orbit.test. Base: Rust dev seed.", steps)


def github_delivery(event, delivery, payload):
    body = json.dumps(payload, separators=(",", ":"))
    signature = "sha256=" + hmac.new(b"demo-webhook-secret", body.encode(), hashlib.sha256).hexdigest()
    return http("POST", "/api/v1/integrations/github/webhook", text=body, content_type="application/json", header={
        "x-github-event": event, "x-github-delivery": delivery, "x-hub-signature-256": signature,
        "x-github-hook-installation-target-type": "integration", "x-github-hook-installation-target-id": "999001"})


def github_comments():
    def comment(action, comment_id, body, login="octo-cat", via_app=None, number=482):
        c = {"id": comment_id, "body": body, "user": {"login": login,
             "avatar_url": "https://avatars.githubusercontent.com/u/1?v=4"}}
        if via_app:
            c["performed_via_github_app"] = {"id": via_app}
        return {"action": action, "comment": c, "issue": {"number": number, "pull_request": {"url": "x"}},
                "repository": {"full_name": "acme/orbit"}, "installation": {"id": 999001}}
    task = "/api/v1/workspaces/${ws}/tasks/${task}"
    steps = [
        login(),
        http("GET", "/api/v1/workspaces", capture={"ws": "/0/id"}),
        http("GET", "/api/v1/workspaces/${ws}/members", capture={"member": "/items/1/user_id"}),
        # the seed's only task is the one linked to acme/orbit#482
        http("GET", "/api/v1/workspaces/${ws}/tasks", capture={"task": "/items/0/id"}),
        http("GET", "/api/v1/workspaces/${ws}/github"),
        github_delivery("issue_comment", "c1", comment("created", 7001, "Looks good, **ship it**")),
        github_delivery("issue_comment", "c1", comment("created", 7001, "Looks good, **ship it**")),
        github_delivery("issue_comment", "c2", comment("created", 7002, "Orbit's own copy", via_app=999001)),
        github_delivery("issue_comment", "c3", comment("created", 7003, "bot copy", login="orbit-demo[bot]")),
        github_delivery("issue_comment", "c4", comment("created", 7004, "on another PR", number=9999)),
        github_delivery("issue_comment", "c5", comment("created", 7005, "   ")),
        github_delivery("issue_comment", "c6", comment("edited", 7001, "Looks good, ship it now")),
        github_delivery("issue_comment", "c7", comment("edited", 7001, "Looks good, ship it now")),
        github_delivery("issue_comment", "c8", comment("pinned", 7001, "x")),
        http("GET", task + "/comments"),
        http("GET", "/api/v1/workspaces/${ws}/notifications"),
        # a member's note on the synced task is queued for GitHub (github.comment; no network here)
        http("POST", task + "/comments", {"body_json": [{"type": "paragraph", "content": [
            {"type": "text", "text": "Thanks", "styles": {}}]}]}, capture={"note": "/id"}),
        github_delivery("issue_comment", "c9", comment("deleted", 7001, "")),
        http("GET", task + "/comments"),
        http("POST", "/api/v1/auth/logout", {}),
        login("${member_email}"),
        http("GET", "/api/v1/workspaces/${ws}/notifications"),
    ]
    return scenario("fork-s6-github-comments", "Hand-written: GitHub comment sync (github_comments.rs): issue_comment "
                    "deliveries become notes of the synced task; Orbit's own copies are skipped. Base: Rust dev seed "
                    "with ORBIT_DEV_DEMO_GITHUB=1 (app 999001, PR acme/orbit#482). Run inside unshare -n: the "
                    "github.comment job of a release binary calls api.github.com.", steps)


if __name__ == "__main__":
    for build in [label_rules, support, apps, github_comments]:
        data = build()
        with open(data["name"] + ".json", "w") as out:
            json.dump(data, out, indent=1)
            out.write("\n")
        print(data["name"], len(data["steps"]), "steps")
