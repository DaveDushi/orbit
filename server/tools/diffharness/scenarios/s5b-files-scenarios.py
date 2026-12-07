#!/usr/bin/env python3
"""Writes the S5b scenario s5b-files.json (hand-written, base from s5-drive-prep.sh): chat files (upload, preview
rows, Range downloads, content of csv/xlsx/docx/text, preview routes, Drive attach refusals, forward copies, file
list), page file content (read in parts, save text / rows / xlsx cell edits, conflicts, refusals) and Drive node
content; at the end, two real videos (needs ffmpeg to write the file).

Replay with the converters off on both sides (both answer `skipped`), or with ffmpeg and LibreOffice installed on
both (the preview steps wait for the jobs, `until`):
  ORBIT_MEDIA_SOFFICE=/nonexistent ORBIT_MEDIA_FFMPEG=/nonexistent ORBIT_MEDIA_FFPROBE=/nonexistent \
  ORBIT_APP_KEY=$(cat /tmp/s5/appkey) ORBIT_ENV=development /tmp/s5/diffh replay -v --snapshot /tmp/s5/base.sqlite \
  --a-bin /tmp/s5/rust-orbit --b-bin <go> $(cat /tmp/s5/vars.txt) s5b-files.json
"""
import base64
import io
import json
import os
import subprocess
import tempfile
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
W = "/api/v1/workspaces/${ws}"


def bearer(user):
    return {"authorization": "Bearer ${tok_%s}" % user}


def step(method, path, user="owner", body=None, capture=None, header=None):
    s = {"kind": "http", "method": method, "path": path}
    h = {}
    if user:
        h.update(bearer(user))
    if header:
        h.update(header)
    if body is not None:
        s["json"] = body
    if h:
        s["header"] = h
    if capture:
        s["capture"] = capture
    return s


def upload(path, name, content_type, data, capture, user="owner"):
    part = {"name": "file", "filename": name, "content_type": content_type}
    if isinstance(data, bytes):
        part["binary"] = base64.b64encode(data).decode()
    else:
        part["text"] = data
    return {"kind": "http", "method": "POST", "path": path, "header": bearer(user), "multipart": [part],
            "capture": capture}


def zip_of(entries):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in entries:
            info = zipfile.ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(info, text)
    return out.getvalue()


def workbook():
    sheet = ('<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">'
             '<dimension ref="A1:E5"/><sheetData>'
             '<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1"><v>12.5</v></c>'
             '<c r="D1" t="b"><v>1</v></c><c r="E1" t="inlineStr"><is><t>inline</t></is></c></row>'
             '<row r="3"><c r="A3" s="1"><v>46000</v></c><c r="B3" s="2"><v>46000.5</v></c><c r="C3"><f>C1*2</f><v>25</v></c>'
             '<c r="D3" t="e"><v>#DIV/0!</v></c><c r="E3"><v>100</v></c></row>'
             '<row r="5"><c r="B5"><v>-0.25</v></c><c r="C5"><v>1e21</v></c></row>'
             '</sheetData></worksheet>')
    return zip_of([
        ("[Content_Types].xml", '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>'),
        ("_rels/.rels", '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>'),
        ("xl/workbook.xml", '<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Plan" sheetId="1" r:id="rId1"/><sheet name="Other" sheetId="2" r:id="rId2"/></sheets></workbook>'),
        ("xl/_rels/workbook.xml.rels", '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet2.xml"/><Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/><Relationship Id="rId4" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/sharedStrings" Target="sharedStrings.xml"/></Relationships>'),
        ("xl/styles.xml", '<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><numFmts count="1"><numFmt numFmtId="164" formatCode="yyyy-mm-dd hh:mm"/></numFmts><cellXfs count="3"><xf numFmtId="0"/><xf numFmtId="14"/><xf numFmtId="164"/></cellXfs></styleSheet>'),
        ("xl/sharedStrings.xml", '<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>Name</t></si><si><r><t>Ri</t></r><r><t>ch</t></r></si></sst>'),
        ("xl/worksheets/sheet1.xml", sheet),
        ("xl/worksheets/sheet2.xml", '<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>other</t></is></c></row></sheetData></worksheet>'),
    ])


def document():
    return zip_of([("word/document.xml", '<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Fish &amp; chips</w:t></w:r></w:p>'
                    '<w:p><w:r><w:t xml:space="preserve">Second </w:t><w:tab/><w:t>line</w:t><w:br/><w:t>&#65;</w:t></w:r></w:p></w:body></w:document>')])


def ffmpeg_clip(name, codec_args):
    """A 1-second 64×48 test video made by ffmpeg (bit-exact flags, no metadata), for the real-converter steps."""
    with tempfile.TemporaryDirectory() as tmp:
        path = os.path.join(tmp, name)
        subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=64x48:rate=10", "-t",
                        "1", *codec_args, "-map_metadata", "-1", "-fflags", "+bitexact", "-flags:v", "+bitexact", path],
                       check=True)
        return open(path, "rb").read()


def real_videos():
    """Chat videos that a real ffmpeg converts: an H.264 mp4 (remuxed) and an MPEG-4 Part 2 avi (encoded to H.264).
    With the converters off both previews are `skipped`; with ffmpeg on both sides, play and poster must be equal."""
    s = []
    files = W + "/chat/files"
    s.append(upload(files, "real.mp4", "video/mp4",
                    ffmpeg_clip("real.mp4", ["-c:v", "libx264", "-pix_fmt", "yuv420p", "-movflags", "+faststart"]),
                    {"rmp4": "/id"}))
    s.append(upload(files, "real.avi", "video/x-msvideo", ffmpeg_clip("real.avi", ["-c:v", "mpeg4"]), {"ravi": "/id"}))
    for name in ["rmp4", "ravi"]:
        s.append(dict(step("GET", files + "/${%s}/preview" % name), until={"pointer": "/status", "not": "pending"}))
        s.append(step("GET", files + "/${%s}/preview/play" % name))
        s.append(step("GET", files + "/${%s}/preview/poster" % name))
    return s


def chat():
    s = []
    files = W + "/chat/files"
    s.append(upload(files, "Plan.csv", "text/csv", "name;note\r\n\"a;b\";x\r\nplain;\"two\nlines\"\r\n", {"csv": "/id"}))
    s.append(upload(files, "Book.xlsx", "application/octet-stream", workbook(), {"xlsx": "/id"}))
    s.append(upload(files, "Letter.docx", "application/octet-stream", document(), {"docx": "/id"}))
    s.append(upload(files, "notes.txt", "text/plain", "hello wörld, a text file", {"txt": "/id"}))
    s.append(upload(files, "clip.mp4", "video/mp4", b"\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom" + b"\x00" * 64,
                    {"mp4": "/id"}))
    # The preview jobs run in the background: wait until each one has ended (ready, failed or skipped), so the two
    # servers compare the result, not how soon their job runners started.
    for name in ["csv", "xlsx", "docx", "txt", "mp4"]:
        s.append(dict(step("GET", files + "/${%s}/preview" % name), until={"pointer": "/status", "not": "pending"}))
    # Ranges.
    s.append(step("GET", files + "/${txt}", header={"range": "bytes=0-4"}))
    s.append(step("GET", files + "/${txt}", header={"range": "bytes=-5"}))
    s.append(step("GET", files + "/${txt}", header={"range": "bytes=6-"}))
    s.append(step("GET", files + "/${txt}", header={"range": "bytes=99-"}))
    s.append(step("GET", files + "/${txt}", header={"range": "bytes=0-1,3-4"}))
    s.append(step("GET", files + "/${txt}?inline=true"))
    s.append(step("GET", files + "/${txt}?inline=maybe"))
    s.append(step("GET", files + "/${txt}", user="member"))
    # Content before the message: not found.
    s.append(step("GET", files + "/${csv}/content"))
    msgs = W + "/chat/conversations/${conv_public}/messages"
    s.append(step("POST", msgs, body={"body": "files", "nonce": "s5b-1",
                                      "file_ids": ["${csv}", "${xlsx}", "${docx}", "${txt}", "${mp4}"]},
                  capture={"msg": "/result/id"}))
    s.append(step("GET", W + "/chat/conversations/${conv_public}/files", user="member"))
    for name in ["csv", "xlsx", "docx", "txt"]:
        s.append(step("GET", files + "/${%s}/content" % name, user="member"))
    s.append(step("GET", files + "/${csv}/content?offset=1&limit=1", user="member"))
    s.append(step("GET", files + "/${csv}/content?offset=9", user="member"))
    s.append(step("GET", files + "/${xlsx}/content?sheet=Other", user="member"))
    s.append(step("GET", files + "/${xlsx}/content?sheet=None", user="member"))
    s.append(step("GET", files + "/${xlsx}/content?limit=1&offset=1", user="member"))
    s.append(step("GET", files + "/${txt}/content?offset=6&limit=3", user="member"))
    s.append(step("GET", files + "/${txt}/content?limit=0", user="member"))
    s.append(step("GET", files + "/${txt}/content?extract=yes", user="member"))
    s.append(step("GET", files + "/${txt}/content?offset=-1", user="member"))
    s.append(step("GET", files + "/${txt}/content?other=1", user="member"))
    s.append(step("GET", files + "/${mp4}/content", user="member"))
    s.append(step("GET", files + "/${txt}/content", user="guest"))
    s.append(step("GET", files + "/${txt}/content", user="outsider"))
    s.append(step("GET", files + "/${txt}/content", user=None))
    s.append(step("GET", files + "/bad/content"))
    # Previews.
    s.append(step("POST", files + "/${txt}/preview"))
    s.append(step("POST", files + "/${csv}/preview"))
    s.append(step("GET", files + "/${mp4}/preview/play"))
    s.append(step("GET", files + "/${mp4}/preview/poster", user="member"))
    s.append(step("GET", files + "/${csv}/preview/pdf"))
    s.append(step("GET", files + "/${csv}/preview/other"))
    s.append(step("GET", files + "/bad/preview"))
    s.append(step("GET", files + "/${txt}/preview", user="outsider"))
    # Drive attach: only the uploader's own live file in a chat folder.
    s.append(step("POST", files + "/drive", body={"node_id": "01a23dc1-0000-7000-8000-00000000d5e2"}))
    s.append(step("POST", files + "/drive", body={"node_id": "bad"}))
    s.append(step("POST", files + "/drive", body={"node_id": "01a23dc1-0000-7000-8000-00000000d5e2", "x": 1}))
    s.append(step("POST", files + "/drive", body={}))
    s.append(step("POST", files + "/drive", user=None, body={"node_id": "01a23dc1-0000-7000-8000-00000000d5e2"}))
    # A forward copies the files.
    s.append(step("POST", W + "/chat/messages/${msg}/forward", body={"conversation_id": "${conv_private}",
                                                                      "nonce": "s5b-2"}))
    s.append(step("GET", W + "/chat/conversations/${conv_private}/files"))
    # Drive node content (the seed file has no object in the bucket).
    s.append(step("GET", W + "/drive/nodes/01a23dc1-0000-7000-8000-00000000d5e2/content"))
    s.append(step("GET", W + "/drive/nodes/01a23dc1-0000-7000-8000-00000000d5e2/content", user="guest"))
    s.append(step("GET", W + "/drive/nodes/bad/content"))
    s.append(step("GET", W + "/drive/nodes/01a23dc1-0000-7000-8000-00000000d5e2/content?offset=x"))
    return s


def pages():
    s = []
    s.append(step("POST", W + "/pages", body={"title": "Files content"}, capture={"page": "/id"}))
    P = W + "/pages/${page}/files"
    s.append(upload(P, "list.csv", "text/csv", "a,b\n1,2\n", {"pcsv": "/id"}))
    s.append(upload(P, "sheet.xlsx", "application/octet-stream", workbook(), {"pxlsx": "/id"}))
    s.append(upload(P, "readme.md", "text/markdown", "# Title\n\nbody text", {"pmd": "/id"}))
    s.append(upload(P, "letter.docx", "application/octet-stream", document(), {"pdocx": "/id"}))
    for name in ["pcsv", "pxlsx", "pmd", "pdocx"]:
        s.append(step("GET", P + "/${%s}/content" % name))
    s.append(step("GET", P + "/${pmd}/content", user="member"))
    s.append(step("GET", P + "/${pmd}/content", user="outsider"))
    s.append(step("GET", P + "/${pmd}", header={"range": "bytes=2-6"}))
    # Saves.
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 1, "text": "# New\n"}))
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 1, "text": "stale"}))
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 2, "text": "# New\n"}))
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 2, "rows": [["a"]]}))
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 2, "text": "nul\u0000"}))
    s.append(step("PUT", P + "/${pmd}/content", body={"text": "no version"}))
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 2, "text": "x", "unknown": 1}))
    s.append(step("PUT", P + "/${pcsv}/content", body={"expected_version": 1, "rows": [["a", "b;c"], ["q\"", "line\nend"], [""]]}))
    s.append(step("GET", P + "/${pcsv}/content"))
    s.append(step("GET", P + "/${pcsv}"))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 1, "edits": [
        {"cell": "B1", "value": "Changed"}, {"cell": "A3", "value": "2026-11-05"}, {"cell": "F2", "value": "42"}]}))
    s.append(step("GET", P + "/${pxlsx}/content"))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 2, "edits": [{"cell": "C3", "value": "1"}]}))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 2, "edits": [{"cell": "b1", "value": "1"}]}))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 2, "sheet": "None",
                                                         "edits": [{"cell": "A1", "value": "1"}]}))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 2, "sheet": "Other",
                                                         "edits": [{"cell": "A1", "value": "x"}]}))
    s.append(step("GET", P + "/${pxlsx}/content?sheet=Other"))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 9, "edits": []}))
    s.append(step("PUT", P + "/${pxlsx}/content", body={"expected_version": 3, "text": "x"}))
    s.append(step("PUT", P + "/${pdocx}/content", body={"expected_version": 1, "text": "x"}))
    s.append(step("PUT", P + "/${pmd}/content", user="member", body={"expected_version": 3, "text": "member"}))
    s.append(step("GET", P + "/${pmd}/versions"))
    s.append(step("POST", W + "/pages/${page}/lock", body={"locked": True}))
    s.append(step("GET", P + "/${pmd}/content"))
    s.append(step("PUT", P + "/${pmd}/content", body={"expected_version": 4, "text": "locked"}))
    return s


scenario = {"version": 1, "name": "s5b-files", "origin": "http://127.0.0.1:8888", "vars": {},
            "steps": chat() + pages() + real_videos()}
with open(os.path.join(HERE, "s5b-files.json"), "w") as out:
    json.dump(scenario, out, indent=1)
    out.write("\n")
