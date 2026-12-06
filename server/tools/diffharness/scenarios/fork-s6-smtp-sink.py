#!/usr/bin/env python3
"""SMTP stand-in for fork-s6-support: accepts every message on 127.0.0.1:PORT, answers DATA like Cloudflare Email
Service (`250 2.0.0 Ok <assigned-HASH@sink.test>`, its own Message-ID from the content), and writes each message to OUT/N.eml. Never
relays anything. Usage: fork-s6-smtp-sink.py PORT OUT"""
import asyncio
import hashlib
import os
import sys

PORT, OUT = int(sys.argv[1]), sys.argv[2]
os.makedirs(OUT, exist_ok=True)
count = 0


async def session(reader, writer):
    global count

    def send(line):
        writer.write((line + "\r\n").encode())

    send("220 sink.test ESMTP stand-in")
    await writer.drain()
    while True:
        line = await reader.readline()
        if not line:
            break
        command = line.decode(errors="replace").strip().upper()
        if command.startswith("EHLO"):
            writer.write(b"250-sink.test\r\n250-8BITMIME\r\n250-SMTPUTF8\r\n250 AUTH PLAIN LOGIN\r\n")
        elif command.startswith("HELO"):
            send("250 sink.test")
        elif command.startswith("AUTH"):
            send("235 2.7.0 Authentication successful")
        elif command.startswith("MAIL") or command.startswith("RCPT") or command.startswith("RSET") or command.startswith("NOOP"):
            send("250 2.0.0 Ok")
        elif command == "DATA":
            send("354 End data with <CR><LF>.<CR><LF>")
            await writer.drain()
            data = b""
            while True:
                chunk = await reader.readline()
                if chunk in (b".\r\n", b".\n", b""):
                    break
                data += chunk
            count += 1
            with open(os.path.join(OUT, f"{count}.eml"), "wb") as out:
                out.write(data)
            # the same reply on both sides gets the same id: a hash of the recipient, subject and body
            keep = [l for l in data.split(b"\r\n") if l.lower().startswith((b"to:", b"subject:"))]
            body = data.split(b"\r\n\r\n", 1)[-1]
            digest = hashlib.sha256(b"\n".join(keep) + body).hexdigest()[:16]
            send(f"250 2.0.0 Ok <assigned-{digest}@sink.test>")
        elif command == "QUIT":
            send("221 2.0.0 Bye")
            await writer.drain()
            break
        else:
            send("502 5.5.2 Command not recognized")
        await writer.drain()
    writer.close()


async def main():
    server = await asyncio.start_server(session, "127.0.0.1", PORT)
    async with server:
        await server.serve_forever()


asyncio.run(main())
