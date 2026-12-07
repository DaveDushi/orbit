#!/usr/bin/env python3
"""S5 Drive bytes check: runs one flow against server A and server B (each on its own copy of the s5-drive-prep.sh
base, sharing the RustFS bucket) and compares the normalized answers. The flow puts real bytes through presigned
URLs: a single-PUT upload, a 3-part multipart upload, downloads, a thumbnail, a video (preview queued), a share
download, purge. Then a real video and a real Word file: with ffmpeg and LibreOffice on both sides, their previews
(bucket objects) must be equal (size and sha256; a PDF's creation date, id and checksum masked).

  ORBIT_APP_KEY=$(cat /tmp/s5/appkey) ORBIT_ENV=development \
    python3 -I s5-drive-e2e.py /tmp/s5/rust-orbit /tmp/s5/go-orbit $(cat /tmp/s5/vars)
"""
import hashlib
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import zipfile


def parse_vars(args):
    out = {}
    for i, arg in enumerate(args):
        if arg == "--var":
            key, value = args[i + 1].split("=", 1)
            out[key] = value
    return out


def request(method, url, token=None, body=None, raw=None, headers=None):
    h = dict(headers or {})
    data = None
    if token:
        h["authorization"] = "Bearer " + token
    if body is not None:
        data = json.dumps(body).encode()
        h["content-type"] = "application/json"
    if raw is not None:
        data = raw
    req = urllib.request.Request(url, data=data, method=method, headers=h)

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *a, **k):
            return None

    opener = urllib.request.build_opener(NoRedirect)
    try:
        with opener.open(req, timeout=120) as response:
            return response.status, {k.lower(): v for k, v in response.headers.items()}, response.read()
    except urllib.error.HTTPError as error:
        return error.code, {k.lower(): v for k, v in error.headers.items()}, error.read()


class Side:
    def __init__(self, name, binary, port, base, v):
        self.name, self.v = name, v
        self.dir = f"/tmp/s5/e2e-{name}"
        shutil.rmtree(self.dir, ignore_errors=True)
        os.makedirs(self.dir)
        subprocess.run(["sqlite3", "-readonly", base, f".backup {self.dir}/orbit.sqlite"], check=True)
        self.url = f"http://127.0.0.1:{port}"
        self.log = open(f"{self.dir}/server.log", "w")
        self.proc = subprocess.Popen([binary, "--database", f"{self.dir}/orbit.sqlite", "--attachments",
                                      f"{self.dir}/att", "--backups", f"{self.dir}/bk", "serve", "--listen",
                                      f"127.0.0.1:{port}"], stdout=self.log, stderr=self.log)
        for _ in range(120):
            try:
                if request("GET", self.url + "/health/ready")[0] == 200:
                    break
            except OSError:
                pass
            time.sleep(0.25)
        self.out = []

    def api(self, method, path, user="owner", body=None, raw=None):
        status, headers, data = request(method, self.url + path.replace("${ws}", self.v["ws"]),
                                        self.v.get("tok_" + user) if user else None, body, raw)
        try:
            parsed = json.loads(data) if data else None
        except ValueError:
            parsed = data.decode(errors="replace")
        self.out.append({"step": f"{method} {path}", "status": status, "location": headers.get("location"),
                         "body": parsed})
        return status, parsed, headers

    def note(self, label, value):
        self.out.append({"step": label, "value": value})

    def stop(self):
        self.proc.terminate()
        self.proc.wait()


def real_files():
    """A 1-second H.264 mp4 (ffmpeg, bit-exact) and a small valid docx, for the preview converters."""
    with tempfile.TemporaryDirectory() as tmp:
        path = os.path.join(tmp, "real.mp4")
        subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=64x48:rate=10", "-t",
                        "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-map_metadata", "-1", "-fflags", "+bitexact",
                        "-flags:v", "+bitexact", path], check=True)
        video = open(path, "rb").read()
    out = io.BytesIO()
    w = "http://schemas.openxmlformats.org"
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in [
            ("[Content_Types].xml", '<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/'
             'content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.'
             'relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/'
             'document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.'
             'main+xml"/></Types>'),
            ("_rels/.rels", '<?xml version="1.0"?><Relationships xmlns="%s/package/2006/relationships"><Relationship '
             'Id="r1" Type="%s/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>'
             '</Relationships>' % (w, w)),
            ("word/document.xml", '<?xml version="1.0"?><w:document xmlns:w="%s/wordprocessingml/2006/main"><w:body>'
             '<w:p><w:r><w:t>Preview of a Word file</w:t></w:r></w:p></w:body></w:document>' % w)]:
            z.writestr(zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0)), text)
    return [("real.mp4", video, "video/mp4"), ("real.docx", out.getvalue(),
             "application/vnd.openxmlformats-officedocument.wordprocessingml.document")]


PDF_VOLATILE = [(re.compile(rb"(/(?:CreationDate|ModDate)\()[^)]*\)"), rb"\1<date>)"),
                (re.compile(rb"/DocChecksum /[0-9A-Fa-f]+"), b"/DocChecksum /<checksum>"),
                (re.compile(rb"/ID\s*\[\s*<[0-9A-Fa-f]*>\s*<[0-9A-Fa-f]*>\s*\]"), b"/ID [ <id> <id> ]")]


def previews(side, files):
    """Uploads each real file to Drive, waits until its preview job has ended, and notes every output object."""
    D = "/api/v1/workspaces/${ws}/drive"
    for name, data, mime in files:
        _, up, _ = side.api("POST", D + "/uploads", body={"name": name, "size": len(data), "mime": mime})
        request("PUT", up["url"], raw=data)
        _, node, _ = side.api("POST", D + f"/uploads/{up['upload']['id']}/complete")
        url = side.url + D.replace("${ws}", side.v["ws"]) + f"/nodes/{node['id']}"
        for _ in range(600):
            _, _, body = request("GET", url, side.v["tok_owner"])
            preview = json.loads(body)["node"].get("preview")
            if not preview or preview["status"] != "pending":
                break
            time.sleep(0.2)
        side.note(name + " preview", preview)
        for role in ("play", "poster", "pdf"):
            status, _, headers = side.api("GET", D + f"/nodes/{node['id']}/preview/{role}")
            if status != 307:
                continue
            status, _, out = request("GET", headers["location"])
            for pattern, repl in PDF_VOLATILE if out.startswith(b"%PDF-") else []:
                out = pattern.sub(repl, out)
            side.note(name + " " + role, [status, len(out), hashlib.sha256(out).hexdigest()])


def flow(side):
    D = "/api/v1/workspaces/${ws}/drive"
    _, folder, _ = side.api("POST", D + "/folders", body={"name": "Bytes"})
    fid = folder["id"]
    # Single PUT.
    text = b"hello drive"
    _, started, _ = side.api("POST", D + "/uploads", body={"parent_id": fid, "name": "hello.txt", "size": len(text),
                                                          "mime": "text/plain"})
    up = started["upload"]["id"]
    side.note("put", request("PUT", started["url"], raw=text)[0])
    side.api("GET", D + f"/uploads/{up}")
    _, node, _ = side.api("POST", D + f"/uploads/{up}/complete")
    side.api("POST", D + f"/uploads/{up}/complete")
    hello = node["id"]
    _, dl, _ = side.api("GET", D + f"/nodes/{hello}/download")
    status, headers, data = request("GET", dl["url"])
    side.note("download", [status, data.decode(), headers.get("content-disposition")])
    _, dl, _ = side.api("GET", D + f"/nodes/{hello}/download?inline=true")
    status, headers, data = request("GET", dl["url"])
    side.note("inline", [status, data.decode(), headers.get("content-disposition")])
    # Same name again: fail at start; replace trashes the old file at the end.
    side.api("POST", D + "/uploads", body={"parent_id": fid, "name": "hello.txt", "size": 3})
    _, again, _ = side.api("POST", D + "/uploads", body={"parent_id": fid, "name": "HELLO.txt", "size": 3,
                                                        "on_conflict": "replace"})
    request("PUT", again["url"], raw=b"new")
    _, replaced, _ = side.api("POST", D + f"/uploads/{again['upload']['id']}/complete")
    side.api("GET", D + "/trash")
    # Multipart: 2 × 16 MiB + 5 bytes.
    part = 16 * 1024 * 1024
    size = 2 * part + 5
    _, multi, _ = side.api("POST", D + "/uploads", body={"parent_id": fid, "name": "big.bin", "size": size,
                                                        "mime": "application/octet-stream"})
    mid = multi["upload"]["id"]
    _, urls, _ = side.api("POST", D + f"/uploads/{mid}/parts", body={"part_numbers": [1, 2, 3]})
    chunks = [b"a" * part, b"b" * part, b"c" * 5]
    side.note("part1", request("PUT", urls["items"][0]["url"], raw=chunks[0])[0])
    side.api("GET", D + f"/uploads/{mid}")
    side.api("POST", D + f"/uploads/{mid}/complete")
    for item, chunk in zip(urls["items"][1:], chunks[1:]):
        side.note("part", request("PUT", item["url"], raw=chunk)[0])
    side.api("GET", D + f"/uploads/{mid}")
    _, big, _ = side.api("POST", D + f"/uploads/{mid}/complete")
    _, dl, _ = side.api("POST", D + "/downloads", body={"node_ids": [big["id"], hello, replaced["id"], fid]})
    status, _, data = request("GET", dl["items"][0]["url"])
    side.note("big", [status, len(data), data[-5:].decode()])
    # Image with a thumbnail; a video gets a pending preview.
    _, img, _ = side.api("POST", D + "/uploads", body={"name": "pic.png", "size": 4, "mime": "image/png"})
    request("PUT", img["url"], raw=b"\x89PNG")
    _, pic, _ = side.api("POST", D + f"/uploads/{img['upload']['id']}/complete")
    _, media, _ = side.api("POST", D + f"/nodes/{pic['id']}/media", body={"width": 640, "height": 480})
    side.note("thumb", request("PUT", media["thumbnail_put_url"], raw=b"thumbbytes")[0])
    side.api("POST", D + f"/nodes/{pic['id']}/media/complete")
    side.api("GET", D + "/nodes")
    side.api("GET", D + "/search?mime=image/")
    _, vid, _ = side.api("POST", D + "/uploads", body={"name": "clip.mov", "size": 2, "mime": "video/quicktime"})
    request("PUT", vid["url"], raw=b"mv")
    side.api("POST", D + f"/uploads/{vid['upload']['id']}/complete")
    _, sheet, _ = side.api("POST", D + "/uploads", body={"name": "old.xlsx", "size": 2})
    request("PUT", sheet["url"], raw=b"pk")
    _, old, _ = side.api("POST", D + f"/uploads/{sheet['upload']['id']}/complete")
    side.api("POST", D + f"/nodes/{old['id']}/preview")
    side.api("GET", D + f"/nodes/{old['id']}/preview/pdf")
    # Share of the folder: public download of a file in it.
    _, share, _ = side.api("POST", D + f"/nodes/{fid}/shares", body={})
    token = share["url"].split("/s/")[1]
    side.out[-1]["body"]["url"] = "<share-url>"
    P = "/api/v1/public/drive/shares/" + token
    status, _, _ = side.api("GET", P + "/folder", user=None)
    _, _, headers = side.api("GET", P + f"/download?node_id={replaced['id']}", user=None)
    status, _, data = request("GET", headers.get("location"))
    side.note("public", [status, data.decode()])
    side.api("GET", D + f"/nodes/{fid}/shares")
    # Purge everything.
    side.api("POST", D + f"/nodes/{fid}/trash")
    side.api("POST", D + "/trash/empty")
    time.sleep(1.5)
    status, _, _ = request("GET", dl["items"][0]["url"])
    side.note("purged object", status)


ID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}")
TIME = re.compile(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z")
AMZ = [(re.compile(r"X-Amz-Date=\d{8}T\d{6}Z"), "X-Amz-Date=<d>"), (re.compile(r"%2F\d{8}%2F"), "%2F<d>%2F"),
       (re.compile(r"X-Amz-Signature=[0-9a-f]{64}"), "X-Amz-Signature=<s>"),
       (re.compile(r"http://127\.0\.0\.1:\d+/api"), "<origin>/api"), (re.compile(r"uploadId=[^&\"]+"), "uploadId=<u>"),
       (re.compile(r"shares/[A-Za-z0-9_-]{43}"), "shares/<token>")]


def normalize(out, keep):
    text = json.dumps(out, indent=1, sort_keys=True)
    ids = {}

    def sub_id(match):
        value = match.group(0)
        if value in keep:
            return value
        ids.setdefault(value, f"<id:{len(ids)}>")
        return ids[value]

    text = ID.sub(sub_id, text)
    text = TIME.sub("<time>", text)
    for pattern, repl in AMZ:
        text = pattern.sub(repl, text)
    return text


def main():
    a_bin, b_bin = sys.argv[1], sys.argv[2]
    v = parse_vars(sys.argv[3:])
    keep = {v["ws"]}
    results = []
    files = real_files()
    for name, binary, port in (("a", a_bin, 4776), ("b", b_bin, 4777)):
        side = Side(name, binary, port, "/tmp/s5/base.sqlite", v)
        try:
            flow(side)
            previews(side, files)
        finally:
            side.stop()
        results.append(normalize(side.out, keep))
    open("/tmp/s5/e2e-a.json", "w").write(results[0])
    open("/tmp/s5/e2e-b.json", "w").write(results[1])
    if results[0] == results[1]:
        print("e2e: same (%d lines)" % results[0].count("\n"))
        return 0
    subprocess.run(["diff", "-u", "/tmp/s5/e2e-a.json", "/tmp/s5/e2e-b.json"])
    return 1


sys.exit(main())
