#!/usr/bin/env python3
"""Writes the S3 push fork scenarios (Fork, F8): the iPhone app's devices and badge, and what its iPhone gets.

Base and run: fork-s3-push-prep.sh (vars: tok_owner, tok_member, ws, project, status, member_id, general).

    python3 fork-s3-push-scenarios.py DIR   # writes DIR/fork-s3-push.json and DIR/fork-s3-push-reads.json

fork-s3-push.json: device routes with every error; the upstream push/apns and push/fcm routes (not served); a chat
mention and a task assignment for the member, whose iPhone also gets the two notices of the base without an Orbit
actor (support email, GitHub review); the badge; test pushes. The APNs host is unreachable (network namespace), so
push_devices.failures is the number of pushes each iPhone got, compared at the end. The owner writes without an
iPhone (a chat write sends the writer a badge push), then registers one for the timed test pushes (about 1 s each:
one retry), which leave the inbox loop time to push the assignment.

fork-s3-push-reads.json: the member reads its notices; a read sends a badge-only push (Rust: task_routes.rs and
chat_routes publish). Differs on Go until S4 calls hooks.PushBadgeChanged.
"""
import json
import os
import sys

ORIGIN = "http://127.0.0.1:8888"
OWNER = {"authorization": "Bearer ${tok_owner}"}
MEMBER = {"authorization": "Bearer ${tok_member}"}
NOBODY = {"origin": ORIGIN}
PUSH = "/api/v1/push"
WS = "/api/v1/workspaces/${ws}"
OWNER_PHONE = "AB" * 32
TIMER_PHONE = "cd" * 32


class Scenario:
    def __init__(self, name, description):
        self.name, self.description, self.steps = name, description, []

    def http(self, method, path, header=OWNER, body=None, text=None, capture=None):
        step = {"kind": "http", "method": method, "path": path}
        if header is not None:
            step["header"] = dict(header)
        if body is not None:
            step["json"] = body
        if text is not None:
            step["text"] = text
            step.setdefault("header", {})["content-type"] = "application/json"
        if capture:
            step["capture"] = capture
        self.steps.append(step)

    def write(self, directory):
        scenario = {"version": 1, "name": self.name, "description": self.description, "origin": ORIGIN,
                    "steps": self.steps}
        with open(os.path.join(directory, self.name + ".json"), "w") as out:
            json.dump(scenario, out, indent=1, ensure_ascii=False)
            out.write("\n")


def main_scenario():
    s = Scenario("fork-s3-push", "S3 push: iPhone devices, badge, and the pushes an iPhone gets (APNs unreachable)")
    s.http("GET", PUSH + "/badge", MEMBER)
    # Upstream's phone routes are not served.
    for method, path in [("GET", "/apns"), ("POST", "/apns"), ("DELETE", "/apns/x"), ("GET", "/fcm"),
                         ("POST", "/fcm"), ("DELETE", "/fcm/x")]:
        s.http(method, PUSH + path, body={} if method == "POST" else None)
    # Device registration and its errors.
    for token in ["abc", "zz" * 32, "a" * 201, "../../3/device/" + "a" * 32]:
        s.http("POST", PUSH + "/devices", body={"token": token, "label": "iPhone"})
    s.http("POST", PUSH + "/devices", body={"token": OWNER_PHONE})
    s.http("POST", PUSH + "/devices", body={"token": OWNER_PHONE, "label": "x", "extra": 1})
    s.http("POST", PUSH + "/devices", text="{")
    s.http("POST", PUSH + "/devices", header=NOBODY, body={"token": OWNER_PHONE, "label": "x"})
    s.http("POST", PUSH + "/devices", header=None, body={"token": OWNER_PHONE, "label": "x"})
    s.http("POST", PUSH + "/devices", body={"token": OWNER_PHONE, "label": "  iPhone of the owner  "},
           capture={"owner_device": "/id"})
    s.http("POST", PUSH + "/devices", body={"token": OWNER_PHONE.lower(), "label": "x" * 130})
    s.http("DELETE", PUSH + "/devices", MEMBER, body={"token": OWNER_PHONE})
    s.http("DELETE", PUSH + "/devices", body={"token": "nothex"})
    s.http("DELETE", PUSH + "/devices", body={})
    s.http("DELETE", PUSH + "/devices/nothex")
    s.http("DELETE", PUSH + "/devices/" + OWNER_PHONE, header=NOBODY)
    s.http("DELETE", PUSH + "/devices/" + OWNER_PHONE)
    s.http("DELETE", PUSH + "/devices", body={"token": OWNER_PHONE})
    s.http("GET", PUSH + "/badge", header=None)
    # Preferences carry followed_tasks; an older app's body without it keeps it on.
    s.http("GET", "/api/v1/notification-preferences", MEMBER)
    s.http("PUT", "/api/v1/notification-preferences", OWNER, body={
        "direct_messages": True, "chat_mentions": True, "thread_replies": True, "channel_messages": True,
        "task_assigned": True, "mentions": True})
    # A chat mention and a task assignment for the member (whose iPhone is in the base).
    s.http("POST", WS + "/chat/conversations/${general}/messages",
           body={"body": "<@${member_id}> please check the push", "nonce": "s3push-1"})
    s.http("POST", WS + "/tasks", body={"project_id": "${project}", "status_id": "${status}",
                                        "title": "Push me", "assignee_ids": ["${member_id}"]})
    s.http("GET", PUSH + "/badge", MEMBER)
    s.http("GET", PUSH + "/badge", OWNER)
    # The owner's iPhone, and test pushes that wait for the inbox loop (each about 1 s: APNs does not answer).
    s.http("POST", PUSH + "/devices", body={"token": TIMER_PHONE, "label": "Timer"})
    for _ in range(4):
        s.http("POST", PUSH + "/test")
    # No test push for the member: its iPhone has 4 failures now (email, GitHub, mention, assignment); a fifth
    # would remove it.
    s.http("GET", PUSH + "/badge", MEMBER)
    return s


def reads_scenario():
    s = Scenario("fork-s3-push-reads", "S3 push: a read sends the reader's iPhones a badge-only push")
    s.http("GET", PUSH + "/badge", MEMBER)
    s.http("POST", WS + "/notifications/read-all", MEMBER)
    s.http("GET", PUSH + "/badge", MEMBER)
    # Time for the badge push (1 s retry) before the database is compared.
    s.http("POST", PUSH + "/devices", body={"token": TIMER_PHONE, "label": "Timer"})
    for _ in range(2):
        s.http("POST", PUSH + "/test")
    return s


if __name__ == "__main__":
    directory = sys.argv[1] if len(sys.argv) > 1 else os.path.dirname(os.path.abspath(__file__))
    main_scenario().write(directory)
    reads_scenario().write(directory)
