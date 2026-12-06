#!/usr/bin/env python3
"""Writes the S5 Drive scenarios (hand-written, base from s5-drive-prep.sh):

  s5-drive-core.json    tree, names, moves, trash, restore, purge, search, uploads (no bytes), downloads, media,
                        previews, errors and roles
  s5-drive-shares.json  share links: create, list, revoke, public open/folder/download/unlock, errors

Replay: ORBIT_APP_KEY=$(cat /tmp/s5/appkey) ORBIT_ENV=development /tmp/s5/diffh replay -v --snapshot
/tmp/s5/base.sqlite --a-bin /tmp/s5/rust-orbit --b-bin <go> $(vars from the prep) s5-drive-core.json
The bytes (presigned PUT, multipart, complete, download) are checked by s5-drive-e2e.py.
"""
import json
import os

HERE = os.path.dirname(os.path.abspath(__file__))
D = "/api/v1/workspaces/${ws}/drive"


def bearer(user):
    return {"authorization": "Bearer ${tok_%s}" % user}


def step(method, path, user="owner", body=None, capture=None, header=None, raw=None):
    s = {"kind": "http", "method": method, "path": path}
    h = {}
    if user:
        h.update(bearer(user))
    elif method != "GET":
        h["origin"] = "${origin}"
    if header:
        h.update(header)
    if body is not None:
        s["json"] = body
    if raw is not None:
        h["content-type"] = "application/json"
        s["text"] = raw
    if h:
        s["header"] = h
    if capture:
        s["capture"] = capture
    return s


def core():
    s = []
    s.append(step("GET", D + "/nodes"))
    s.append(step("GET", D + "/nodes", user=None))
    s.append(step("GET", D + "/nodes", user="outsider"))
    s.append(step("GET", D + "/nodes", user="guest"))
    s.append(step("GET", D + "/nodes?sort=bogus"))
    s.append(step("GET", D + "/nodes?unknown=1"))
    s.append(step("GET", "/api/v1/workspaces/not-an-id/drive/nodes"))
    s.append(step("POST", D + "/folders", body={"name": "Docs"}, capture={"f1": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "docs"}))
    s.append(step("POST", D + "/folders", body={"name": "Docs", "on_conflict": "rename"}, capture={"f2": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "Docs", "on_conflict": "rename"}, capture={"f3": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "a/b"}))
    s.append(step("POST", D + "/folders", body={"name": "  "}))
    s.append(step("POST", D + "/folders", body={"name": ".."}))
    s.append(step("POST", D + "/folders", body={"name": "x" * 256}))
    s.append(step("POST", D + "/folders", body={"name": "ok", "extra": 1}))
    s.append(step("POST", D + "/folders", body={"name": "ok", "on_conflict": "bogus"}))
    s.append(step("POST", D + "/folders", body={"name": "ok", "on_conflict": None}))
    s.append(step("POST", D + "/folders", body={}))
    s.append(step("POST", D + "/folders", raw="not json"))
    s.append(step("POST", D + "/folders", user=None, body={"name": "x"}))
    s.append(step("POST", D + "/folders", user="outsider", body={"name": "x"}))
    s.append(step("POST", D + "/folders", body={"name": "Sub", "parent_id": "${f1}"}, capture={"sub": "/id"}))
    s.append(step("POST", D + "/folders", user="member", body={"name": "Member folder", "parent_id": "${sub}"},
                  capture={"mf": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "x", "parent_id": "not-an-id"}))
    s.append(step("POST", D + "/folders", body={"name": "x", "parent_id": "01a23dc1-0000-7000-8000-0000000000ff"}))
    s.append(step("GET", D + "/nodes?parent_id=${f1}"))
    s.append(step("GET", D + "/nodes?sort=updated_at&order=desc"))
    s.append(step("GET", D + "/nodes?sort=size&order=asc&limit=1"))
    s.append(step("GET", D + "/nodes?limit=1&offset=1"))
    s.append(step("GET", D + "/nodes?limit=0&offset=-5"))
    s.append(step("GET", D + "/nodes/${sub}"))
    s.append(step("GET", D + "/nodes/${mf}"))
    s.append(step("GET", D + "/nodes/${mf}", user="outsider"))
    s.append(step("GET", D + "/nodes/not-an-id"))
    s.append(step("POST", D + "/nodes/${sub}/rename", body={"name": "Sub renamed"}))
    s.append(step("POST", D + "/nodes/${sub}/rename", body={"name": "Sub renamed"}))
    s.append(step("POST", D + "/nodes/${f2}/rename", body={"name": "DOCS"}))
    s.append(step("POST", D + "/nodes/${f2}/rename", body={"name": ""}))
    s.append(step("POST", D + "/nodes/${f1}/move", body={"parent_id": "${sub}"}))
    s.append(step("POST", D + "/nodes/${f1}/move", body={"parent_id": "${f1}"}))
    s.append(step("POST", D + "/nodes/${f2}/move", body={"parent_id": "${f1}"}))
    s.append(step("POST", D + "/nodes/${f3}/move", body={"parent_id": "${mf}"}))
    s.append(step("POST", D + "/folders", body={"name": "Docs (3)", "parent_id": "${f1}"}, capture={"dup": "/id"}))
    s.append(step("POST", D + "/nodes/${dup}/move", body={"parent_id": None}))
    s.append(step("POST", D + "/nodes/${f3}/move", body={"parent_id": None}))
    s.append(step("POST", D + "/nodes/${f3}/move", body={}))
    s.append(step("GET", D + "/nodes/${mf}"))
    s.append(step("GET", D + "/nodes/${f1}/files"))
    s.append(step("GET", D + "/nodes/${f1}/files?limit=1"))
    s.append(step("GET", D + "/search?q=doc"))
    s.append(step("GET", D + "/search?q=DOC&kind=folder&limit=2"))
    s.append(step("GET", D + "/search?q=%25"))
    s.append(step("GET", D + "/search?q=_"))
    s.append(step("GET", D + "/search?kind=file"))
    s.append(step("GET", D + "/search?kind=bogus"))
    s.append(step("GET", D + "/search?mime=image/"))
    s.append(step("GET", D + "/search?updated_after=2020-01-01T00:00:00Z&updated_before=2999-01-01T00:00:00.000Z"))
    s.append(step("GET", D + "/search?updated_after=yesterday"))
    # Uploads without bytes: start, status, part URLs, incomplete, cancel.
    s.append(step("POST", D + "/uploads", body={"name": "notes.txt", "size": 11, "mime": " Text/Plain ",
                                                "parent_id": "${f1}"}, capture={"up1": "/upload/id"}))
    s.append(step("POST", D + "/uploads", body={"name": "notes.txt", "size": 11, "parent_id": "${f1}",
                                                "mime": "bad mime"}, capture={"up2": "/upload/id"}))
    s.append(step("POST", D + "/uploads", body={"name": "big.bin", "size": 100 * 1024 * 1024,
                                                "on_conflict": "rename"}, capture={"up3": "/upload/id"}))
    s.append(step("POST", D + "/uploads", body={"name": "Docs", "size": 1}))
    s.append(step("POST", D + "/uploads", body={"name": "Docs", "size": 1, "on_conflict": "replace"}))
    s.append(step("POST", D + "/uploads", body={"name": "Docs", "size": 1, "on_conflict": "rename"},
                  capture={"up4": "/upload/id"}))
    s.append(step("POST", D + "/uploads", body={"name": "huge", "size": 5 * 1024 ** 4}))
    s.append(step("POST", D + "/uploads", body={"name": "neg", "size": -1}))
    s.append(step("POST", D + "/uploads", body={"name": "x", "size": 1.5}))
    s.append(step("POST", D + "/uploads", body={"name": "x"}))
    s.append(step("POST", D + "/uploads", body={"name": "x", "size": 1, "parent_id": "${mf}"},
                  capture={"up5": "/upload/id"}))
    s.append(step("GET", D + "/uploads"))
    s.append(step("GET", D + "/uploads", user="member"))
    s.append(step("GET", D + "/uploads/${up1}"))
    s.append(step("GET", D + "/uploads/${up3}"))
    s.append(step("GET", D + "/uploads/${up1}", user="member"))
    s.append(step("POST", D + "/uploads/${up1}/parts", body={"part_numbers": [1]}))
    s.append(step("POST", D + "/uploads/${up3}/parts", body={"part_numbers": [1, 2, 7]}))
    s.append(step("POST", D + "/uploads/${up3}/parts", body={"part_numbers": [0]}))
    s.append(step("POST", D + "/uploads/${up3}/parts", body={"part_numbers": [8]}))
    s.append(step("POST", D + "/uploads/${up3}/parts", body={"part_numbers": []}))
    s.append(step("POST", D + "/uploads/${up3}/parts", body={"part_numbers": list(range(1, 102))}))
    s.append(step("POST", D + "/uploads/${up3}/parts", body={"part_numbers": [-1]}))
    s.append(step("POST", D + "/uploads/${up1}/complete"))
    s.append(step("POST", D + "/uploads/${up3}/complete"))
    s.append(step("DELETE", D + "/uploads/${up2}"))
    s.append(step("DELETE", D + "/uploads/${up2}"))
    s.append(step("DELETE", D + "/uploads/${up3}", user="member"))
    s.append(step("DELETE", D + "/uploads/${up3}"))
    s.append(step("GET", D + "/uploads/not-an-id"))
    # Downloads and media of folders and missing files.
    s.append(step("GET", D + "/nodes/${f1}/download"))
    s.append(step("GET", D + "/nodes/${f1}/download?inline=true"))
    s.append(step("GET", D + "/nodes/${f1}/download?inline=1"))
    s.append(step("POST", D + "/downloads", body={"node_ids": ["${f1}", "nope", "${sub}"]}))
    s.append(step("POST", D + "/downloads", body={"node_ids": ["x"] * 101}))
    s.append(step("POST", D + "/downloads", body={"node_ids": None}))
    s.append(step("POST", D + "/nodes/${f1}/media", body={"width": 10}))
    s.append(step("POST", D + "/nodes/${f1}/media", body={"failed": True}))
    s.append(step("POST", D + "/nodes/${f1}/media/complete"))
    s.append(step("POST", D + "/nodes/${f1}/preview"))
    s.append(step("GET", D + "/nodes/${f1}/preview/play"))
    s.append(step("GET", D + "/nodes/${f1}/preview/bogus"))
    # Trash, restore, purge.
    s.append(step("POST", D + "/nodes/${sub}/trash"))
    s.append(step("POST", D + "/nodes/${sub}/trash"))
    s.append(step("GET", D + "/nodes/${mf}"))
    s.append(step("GET", D + "/nodes/${f1}/files"))
    s.append(step("GET", D + "/trash"))
    s.append(step("POST", D + "/folders", body={"name": "Sub renamed", "parent_id": "${f1}"}, capture={"sub2": "/id"}))
    s.append(step("POST", D + "/nodes/${sub}/restore"))
    s.append(step("POST", D + "/nodes/${sub}/restore"))
    s.append(step("POST", D + "/nodes/${f1}/trash"))
    s.append(step("POST", D + "/nodes/${mf}/trash"))
    s.append(step("POST", D + "/nodes/${mf}/restore"))
    s.append(step("POST", D + "/nodes/${f1}/restore"))
    s.append(step("GET", D + "/nodes?parent_id=${sub}"))
    s.append(step("DELETE", D + "/nodes/${sub2}"))
    s.append(step("POST", D + "/nodes/${sub2}/trash"))
    s.append(step("DELETE", D + "/nodes/${sub2}", user="member"))
    s.append(step("DELETE", D + "/nodes/${sub2}"))
    s.append(step("DELETE", D + "/nodes/${sub2}"))
    s.append(step("POST", D + "/nodes/${dup}/trash"))
    s.append(step("POST", D + "/trash/empty", user="member"))
    s.append(step("POST", D + "/trash/empty"))
    s.append(step("POST", D + "/trash/empty"))
    s.append(step("GET", D + "/trash?limit=1"))
    s.append(step("GET", D + "/nodes"))
    return s


def shares():
    s = []
    P = "/api/v1/public/drive/shares"
    s.append(step("POST", D + "/folders", body={"name": "Shared"}, capture={"sf": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "Inner", "parent_id": "${sf}"}, capture={"inner": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "Deeper", "parent_id": "${inner}"}, capture={"deeper": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "Outside"}, capture={"out": "/id"}))
    s.append(step("GET", D + "/nodes/${sf}/shares"))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={}, capture={"tok1": "/url|after:/s/", "sh1": "/share/id"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", user="member", body={"expires_at": "2999-01-01T00:00:00.000Z"},
                  capture={"tok2": "/url|after:/s/", "sh2": "/share/id"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"password": "short"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"password": "password1234"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"password": "correct horse battery staple"},
                  capture={"tok3": "/url|after:/s/", "sh3": "/share/id"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"password": ""}, capture={"tok4": "/url|after:/s/",
                                                                                     "sh4": "/share/id"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"expires_at": "2001-01-01T00:00:00Z"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"expires_at": "soon"}))
    s.append(step("POST", D + "/nodes/${sf}/shares", body={"bogus": 1}))
    s.append(step("POST", D + "/nodes/${sf}/shares", user="outsider", body={}))
    s.append(step("POST", D + "/nodes/${sf}/shares", user=None, body={}))
    s.append(step("GET", D + "/nodes/${sf}/shares"))
    s.append(step("GET", D + "/nodes/${sf}/shares", user="member"))
    s.append(step("GET", D + "/nodes/${sf}/shares", user="guest"))
    s.append(step("POST", D + "/shares/${sh1}/revoke", user="member"))
    s.append(step("POST", D + "/shares/${sh2}/revoke", user="member"))
    s.append(step("POST", D + "/shares/${sh2}/revoke", user="member"))
    s.append(step("POST", D + "/shares/not-an-id/revoke"))
    s.append(step("POST", D + "/shares/01a23dc1-0000-7000-8000-0000000000ff/revoke"))
    s.append(step("GET", P + "/${tok1}", user=None))
    s.append(step("GET", P + "/${tok2}", user=None))
    s.append(step("GET", P + "/short", user=None))
    s.append(step("GET", P + "/" + "A" * 43, user=None))
    s.append(step("GET", P + "/" + "A" * 42 + "!", user=None))
    s.append(step("GET", P + "/${tok1}/folder", user=None))
    s.append(step("GET", P + "/${tok1}/folder?folder_id=${inner}", user=None))
    s.append(step("GET", P + "/${tok1}/folder?folder_id=${deeper}&limit=1", user=None))
    s.append(step("GET", P + "/${tok1}/folder?folder_id=${out}", user=None))
    s.append(step("GET", P + "/${tok1}/folder?folder_id=bad", user=None))
    s.append(step("GET", P + "/${tok1}/folder?bogus=1", user=None))
    s.append(step("GET", P + "/${tok1}/download", user=None))
    s.append(step("GET", P + "/${tok1}/download?node_id=${out}", user=None))
    s.append(step("GET", P + "/${tok1}/download?node_id=bad&inline=true", user=None))
    # Password link: locked until unlocked.
    s.append(step("GET", P + "/${tok3}", user=None))
    s.append(step("GET", P + "/${tok3}/folder", user=None))
    s.append(step("GET", P + "/${tok3}/download", user=None))
    s.append(step("POST", P + "/${tok3}/unlock", user=None, body={"password": "wrong password here"}))
    s.append(step("POST", P + "/${tok3}/unlock", user=None, body={}))
    s.append(step("POST", P + "/${tok3}/unlock", user=None, body={"password": "correct horse battery staple"},
                  capture={"pass3": "/pass"}))
    s.append(step("GET", P + "/${tok3}", user=None, header={"x-orbit-share-pass": "${pass3}"}))
    s.append(step("GET", P + "/${tok3}", user=None, header={"x-orbit-share-pass": "forged"}))
    s.append(step("GET", P + "/${tok3}/folder", user=None, header={"x-orbit-share-pass": "${pass3}"}))
    s.append(step("GET", P + "/${tok3}/download?pass=${pass3}", user=None))
    s.append(step("POST", P + "/${tok4}/unlock", user=None, body={"password": "anything"}, capture={"pass4": "/pass"}))
    s.append(step("POST", P + "/${tok1}/unlock", user=None, body={"password": "anything"}, capture={"pass1": "/pass"}))
    # Revoked, trashed, deleted.
    s.append(step("POST", D + "/nodes/${sf}/trash"))
    s.append(step("GET", P + "/${tok4}", user=None))
    s.append(step("GET", D + "/nodes/${sf}/shares"))
    s.append(step("POST", D + "/nodes/${sf}/restore"))
    s.append(step("GET", P + "/${tok4}", user=None))
    s.append(step("POST", D + "/nodes/${inner}/shares", body={}, capture={"tok5": "/url|after:/s/"}))
    s.append(step("GET", P + "/${tok5}/folder?folder_id=${sf}", user=None))
    s.append(step("GET", P + "/${tok5}/folder?folder_id=${deeper}", user=None))
    s.append(step("GET", D + "/nodes/${sf}/shares"))
    return s


def pages():
    s = []
    W = "/api/v1/workspaces/${ws}"
    s.append(step("POST", W + "/pages", body={"title": "Drive refs"}, capture={"page": "/id"}))
    s.append(step("POST", W + "/pages", body={"title": "Private refs", "private": True}, capture={"priv": "/id"}))
    s.append(step("POST", D + "/folders", body={"name": "Refs"}, capture={"rf": "/id"}))
    s.append(step("POST", D + "/uploads", body={"name": "a.txt", "size": 1, "parent_id": "${rf}"}))
    s.append(step("GET", W + "/pages/${page}/drive-files"))
    s.append(step("GET", W + "/pages/${page}/drive-files", user="outsider"))
    s.append(step("GET", W + "/pages/${page}/drive-files", user=None))
    s.append(step("GET", W + "/pages/not-an-id/drive-files"))
    s.append(step("GET", W + "/pages/${priv}/drive-files", user="member"))
    # Only files: a folder is not a Drive file.
    s.append(step("POST", W + "/pages/${page}/drive-files", body={"node_id": "${rf}"}))
    s.append(step("POST", W + "/pages/${page}/drive-files", body={"node_id": "bad"}))
    s.append(step("POST", W + "/pages/${page}/drive-files", body={"node_id": "${rf}", "extra": 1}))
    s.append(step("POST", W + "/pages/${page}/drive-files/resolve", body={"references": [
        {"workspace_id": "${ws}", "node_id": "${rf}"}, {"workspace_id": "bad", "node_id": "bad"},
        {"workspace_id": "01a23dc1-0000-7000-8000-0000000000ff", "node_id": "${rf}"},
        {"workspace_id": "${ws}", "node_id": "${rf}"}]}))
    s.append(step("POST", W + "/pages/${page}/drive-files/resolve", user="outsider", body={"references": []}))
    s.append(step("POST", W + "/pages/${page}/drive-files/resolve", body={"references": [
        {"workspace_id": "${ws}", "node_id": "${rf}"}] * 101}))
    SEED = "01a23dc1-0000-7000-8000-00000000d5e2"
    s.append(step("POST", W + "/pages/${page}/drive-files", body={"node_id": SEED}, capture={"blk": "/block_id"}))
    s.append(step("POST", W + "/pages/${page}/drive-files", body={"node_id": SEED, "position": 0},
                  capture={"blk2": "/block_id"}))
    s.append(step("POST", W + "/pages/${page}/drive-files", user="member", body={"node_id": SEED, "position": 99}))
    s.append(step("POST", W + "/pages/${page}/drive-files", user="outsider", body={"node_id": SEED}))
    s.append(step("POST", W + "/pages/${priv}/drive-files", user="member", body={"node_id": SEED}))
    s.append(step("GET", W + "/pages/${page}/drive-files"))
    s.append(step("GET", W + "/pages/${page}/drive-files", user="member"))
    s.append(step("GET", W + "/pages/drive-file-uses/" + SEED))
    s.append(step("GET", W + "/pages/${page}"))
    s.append(step("POST", W + "/pages/${page}/drive-files/resolve", body={"references": [
        {"workspace_id": "${ws}", "node_id": SEED}]}))
    s.append(step("PUT", W + "/pages/${page}/drive-files/${blk}", body={"node_id": SEED}))
    s.append(step("PUT", W + "/pages/${page}/drive-files/${blk}", body={"node_id": "${rf}"}))
    s.append(step("DELETE", W + "/pages/${page}/drive-files/${blk2}"))
    s.append(step("DELETE", W + "/pages/${page}/drive-files/${blk2}"))
    s.append(step("POST", D + "/nodes/" + SEED + "/trash"))
    s.append(step("GET", W + "/pages/${page}/drive-files"))
    s.append(step("POST", W + "/pages/${page}/drive-files", body={"node_id": SEED}))
    s.append(step("POST", D + "/nodes/" + SEED + "/restore"))
    s.append(step("PUT", W + "/pages/${page}/drive-files/nope", body={"node_id": "${rf}"}))
    s.append(step("DELETE", W + "/pages/${page}/drive-files/nope"))
    s.append(step("GET", W + "/pages/drive-file-uses/${rf}"))
    s.append(step("GET", W + "/pages/drive-file-uses/bad"))
    s.append(step("GET", W + "/pages/drive-file-uses/${rf}", user="outsider"))
    # Page files and versions.
    s.append({"kind": "http", "method": "POST", "path": W + "/pages/${page}/files", "header": bearer("owner"),
              "multipart": [{"name": "file", "filename": "notes.txt", "content_type": "text/plain",
                             "text": "hello versions"}], "capture": {"pf": "/id"}})
    s.append({"kind": "http", "method": "POST", "path": W + "/pages/${page}/files", "header": bearer("owner"),
              "multipart": [{"name": "file", "filename": "pic.png", "content_type": "image/png",
                             "binary": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="}],
              "capture": {"png": "/id"}})
    s.append(step("GET", W + "/pages/${page}/files"))
    s.append(step("GET", W + "/pages/${page}/files", user="outsider"))
    s.append(step("GET", W + "/pages/${page}/files/${pf}/versions"))
    s.append(step("GET", W + "/pages/${page}/files/${pf}/versions/1"))
    s.append(step("GET", W + "/pages/${page}/files/${pf}/versions/2"))
    s.append(step("POST", W + "/pages/${page}/files/${pf}/versions/1/restore", body={"expected_version": 1}))
    s.append(step("POST", W + "/pages/${page}/files/${pf}/versions/1/restore", body={"expected_version": 3}))
    s.append(step("POST", W + "/pages/${page}/files/${png}/versions/1/restore", body={"expected_version": 1}))
    s.append(step("POST", W + "/pages/${page}/lock", body={"locked": True}))
    s.append(step("GET", W + "/pages/${page}/files"))
    s.append(step("POST", W + "/pages/${page}/files/${pf}/versions/1/restore", body={"expected_version": 1}))
    # Chat: upload limit and the Drive folder of a conversation.
    s.append(step("GET", W + "/chat/upload-limit"))
    s.append(step("GET", W + "/chat/upload-limit", user="guest"))
    s.append(step("GET", W + "/chat/upload-limit", user="outsider"))
    s.append(step("POST", W + "/chat/conversations/${conv_public}/drive-folder"))
    s.append(step("POST", W + "/chat/conversations/${conv_public}/drive-folder"))
    s.append(step("POST", W + "/chat/conversations/${conv_public}/drive-folder", user="member"))
    s.append(step("POST", W + "/chat/conversations/${conv_dm}/drive-folder", user="member", capture={"dmf": "/id"}))
    s.append(step("POST", W + "/chat/conversations/${conv_private}/drive-folder", user="member"))
    s.append(step("POST", W + "/chat/conversations/${conv_private}/drive-folder"))
    s.append(step("POST", W + "/chat/conversations/bad/drive-folder"))
    s.append(step("GET", D + "/nodes"))
    s.append(step("GET", D + "/search?q=uploads", user="member"))
    s.append(step("GET", D + "/nodes/${dmf}"))
    s.append(step("POST", D + "/nodes/${dmf}/shares", body={}, capture={"tokdm": "/url|after:/s/"}))
    return s


def write(name, steps):
    scenario = {"version": 1, "name": name, "origin": "http://127.0.0.1:8888", "vars": {}, "steps": steps}
    with open(os.path.join(HERE, name + ".json"), "w") as out:
        json.dump(scenario, out, indent=1)
        out.write("\n")


write("s5-drive-core", core())
write("s5-drive-shares", shares())
write("s5-drive-pages", pages())
