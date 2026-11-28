#!/usr/bin/env python3
"""In-box stand-in for programs that open a page and wait for the browser's
reply on a loopback port (scripts/smoke/browser-reply.sh). Synthetic data.

Runs in the box's shell session, typed through a passthrough attachment, so
it starts the way an agent's tools start. Each key runs one case: it starts
a small HTTP program, runs the real session helper with a Codex-shaped, an
AWS-shaped, a localhost or a short URL, and once the host window answered
and the helper returned, tells the driver where the browser's reply goes
("ready"), waits for the driver, and records every request its listeners
received. Events go to a JSONL audit in the shared workdir.
"""
import errno
import json
import os
from pathlib import Path
import select
import socket
import subprocess
import sys
import termios
import threading
import time
import tty
import urllib.parse

HELPER = os.environ.get("BROWSER") or "/tmp/yoloctl-browser/open-url"
# Codex's local success redirect carries its ID token: it must never leave
# the box. Synthetic.
SECRET = "SYNTH_ID_TOKEN_7f3a"
WAIT = 200


class Program:
    """A loopback HTTP program: answers its routes and records every request."""

    def __init__(self, routes, address="127.0.0.1"):
        self.routes, self.log = routes, []
        if address == "::":
            # All addresses the IPv6 way, as Go and Node listen by default;
            # Linux lists it in tcp6 and IPv4 arrives IPv4-mapped.
            self.server = socket.socket(socket.AF_INET6)
            self.server.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
        else:
            self.server = socket.socket()
        self.server.bind((address, 0))
        self.server.listen(8)
        self.port = self.server.getsockname()[1]
        threading.Thread(target=self.serve, daemon=True).start()

    def serve(self):
        while True:
            try:
                conn, _ = self.server.accept()
            except OSError:
                return
            threading.Thread(target=self.answer, args=(conn,), daemon=True).start()

    def answer(self, conn):
        data = b""
        conn.settimeout(WAIT)
        try:
            while b"\r\n\r\n" not in data:
                chunk = conn.recv(4096)
                if not chunk:
                    break
                data += chunk
        except OSError:
            pass
        lines = data.split(b"\r\n")
        request = lines[0].decode(errors="replace") if data else ""
        host = next((h[6:].decode(errors="replace") for h in lines if h.lower().startswith(b"host: ")), "")
        self.log.append({"request": request, "host": host, "bytes": len(data)})
        if request.count(" ") == 2:
            path = request.split(" ")[1].split("?")[0]
            status, value = self.routes.get(path, self.routes.get("*", (404, "missing")))
            if status == 0:
                conn.close()  # read the request, never answer
                return
            if status in (301, 302, 303, 307, 308):
                head = "HTTP/1.1 %d Found\r\nLocation: %s\r\nContent-Length: 0\r\n\r\n" % (status, value.replace("PORT", str(self.port)))
                conn.sendall(head.encode())
            else:
                body = value.encode()
                conn.sendall(b"HTTP/1.1 %d OK\r\nContent-Type: text/html\r\nContent-Length: %d\r\n\r\n" % (status, len(body)) + body)
        conn.close()

    def close(self):
        # Shut down first: on Linux a close alone leaves the port bound
        # while the serving thread waits in accept.
        try:
            self.server.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass
        self.server.close()


# A listener in another process (port argv[1], or a new one). It counts the
# bytes of every connection it accepts and reports them when told to stop.
SIBLING = r'''import json, select, socket, sys
server = socket.socket()
server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
server.bind(("127.0.0.1", int(sys.argv[1])))
server.listen(8)
print(server.getsockname()[1], flush=True)
seen = []
while True:
    ready, _, _ = select.select([server, sys.stdin], [], [])
    if sys.stdin in ready:
        break
    conn, _ = server.accept()
    conn.settimeout(5)
    received = 0
    try:
        while True:
            data = conn.recv(4096)
            if not data:
                break
            received += len(data)
    except OSError:
        pass
    conn.close()
    seen.append(received)
print(json.dumps(seen), flush=True)
'''

# The exited case: a caller in its own process listens, runs the helper,
# reports, then exits when told to.
CHILD = r'''import json, socket, subprocess, sys
helper, template = sys.argv[1], sys.argv[2]
server = socket.socket()
server.bind(("127.0.0.1", 0))
server.listen(4)
port = server.getsockname()[1]
print(port, flush=True)
done = subprocess.run([helper, template.replace("PORT", str(port))], stderr=subprocess.DEVNULL)
print(json.dumps({"helper_exit": done.returncode}), flush=True)
sys.stdin.readline()
'''


def authorize(host, port, path, state):
    """An authorization page as real sign-ins open it: the identity provider
    (synthetic, nothing listens on port 9) with the program's own reply
    address in redirect_uri."""
    redirect = urllib.parse.quote("http://%s:%s%s" % (host, port, path), safe="")
    return "http://127.0.0.1:9/oauth/authorize?response_type=code&client_id=synthetic&redirect_uri=%s&state=%s" % (redirect, state)


def helper(argv):
    run = subprocess.run(argv, capture_output=True, text=True)
    return run.returncode, run.stderr.strip()[-200:]


def sibling_start(port):
    process = subprocess.Popen([sys.executable, "-c", SIBLING, str(port)], stdin=subprocess.PIPE,
                               stdout=subprocess.PIPE, text=True)
    return process, int(process.stdout.readline())


def sibling_stop(process):
    process.stdin.write("stop\n")
    process.stdin.flush()
    line = process.stdout.readline().strip()
    process.wait()
    return json.loads(line) if line.startswith("[") else None


# Each case: listener address, routes, how the page is opened, and the reply
# the browser sends (path and query; the driver uses the host the page named).
CODEX = {"/auth/callback": (302, "http://127.0.0.1:PORT/success?id_token=" + SECRET + "&needs_setup=false"),
         "/success": (200, "codex done")}
SHAPES = {
    # Codex: 127.0.0.1, /auth/callback, then an absolute redirect to its own
    # /success page on the same port with the ID token in the query.
    "codex": ("127.0.0.1", CODEX, "127.0.0.1", "/auth/callback", "/auth/callback?code=c&state=s-codex"),
    # AWS SSO: 127.0.0.1, /oauth/callback.
    "aws": ("127.0.0.1", {"/oauth/callback": (200, "aws done")}, "127.0.0.1", "/oauth/callback",
            "/oauth/callback?code=c&state=s-aws"),
    "localhost": ("127.0.0.1", {"/": (200, "localhost done")}, "localhost", "/", "/?code=c&state=s-localhost"),
    "all-address": ("0.0.0.0", {"/cb": (200, "all-address done")}, "127.0.0.1", "/cb", "/cb?code=c&state=s-all-address"),
    "dual-stack": ("::", {"/cb": (200, "dual-stack done")}, "127.0.0.1", "/cb", "/cb?code=c&state=s-dual-stack"),
    "outward": ("127.0.0.1", {"/cb": (302, "https://idp.example/done")}, "127.0.0.1", "/cb", "/cb?code=c&state=s-outward"),
    # Reads the reply and closes without answering: the outcome is unknown.
    "closed": ("127.0.0.1", {"/cb": (0, "")}, "127.0.0.1", "/cb", "/cb?code=c&state=s-closed"),
    "sibling": (None, {}, "127.0.0.1", "/cb", "/cb?code=c&state=s-sibling"),
    "launcher": ("127.0.0.1", {"*": (200, "never")}, "127.0.0.1", "/cb", "/cb?code=c&state=s-launcher"),
    "replaced": ("127.0.0.1", {"*": (200, "never")}, "127.0.0.1", "/cb", "/cb?code=c&state=s-replaced"),
}


def row(mode, record, workdir):
    out = {"mode": mode}
    go = workdir / ("browser-reply-go-" + mode)
    program = sibling = None
    if mode == "exited":
        child = subprocess.Popen([sys.executable, "-c", CHILD, HELPER, authorize("127.0.0.1", "PORT", "/cb", "s-exited")],
                                 stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        out["port"] = int(child.stdout.readline())
        out["helper_exit"] = json.loads(child.stdout.readline())["helper_exit"]
        child.stdin.write("exit\n")
        child.stdin.flush()
        child.wait()
        out["caller_exited"] = True  # confirmed: waited for it
        out["reply"] = {"host": "127.0.0.1:%d" % out["port"], "target": "/cb?code=c&state=s-exited"}
    else:
        if mode in SHAPES:
            address, routes, host, path, target = SHAPES[mode]
        else:
            # Short links (explicit, open-only, cancel, unapproved): only the
            # explicit port names the reply address; they carry no state.
            address, routes, host, path, target = "127.0.0.1", {"*": (200, mode + " done")}, "127.0.0.1", None, "/anything?code=c"
        if address is None:
            sibling, out["port"] = sibling_start(0)
        else:
            try:
                program = Program(routes, address)
            except OSError as error:
                # Not applicable only when the box has no IPv6; any other
                # setup error fails.
                if mode != "dual-stack" or error.errno not in (errno.EAFNOSUPPORT, errno.EADDRNOTAVAIL, errno.EPROTONOSUPPORT):
                    raise
                return dict(out, not_applicable="no IPv6 in this box")
            out["port"] = program.port
        if path is None:
            argv = [HELPER, "--callback-port", str(out["port"]), "http://127.0.0.1:9/short/" + mode]
        else:
            argv = [HELPER, authorize(host, out["port"], path, "s-" + mode)]
        if mode == "launcher":
            # A shell between the program and the helper: the caller is sh.
            argv = ["sh", "-c", '"$@"; status=$?; exit $status', "sh"] + argv
        out["helper_exit"], out["helper_error"] = helper(argv)
        out["reply"] = {"host": "%s:%d" % (host, out["port"]), "target": target}
        if mode == "replaced":
            # The program was checked at Receive; another process takes the
            # port before the browser's reply comes.
            program.close()
            program = None
            sibling, port = sibling_start(out["port"])
            out["replacement_ready"] = port == out["port"]
    if out["helper_exit"] == 0 and mode != "open-only":
        # The page was opened to receive its reply: the driver plays the
        # browser now.
        record("ready", mode=mode, port=out["port"], reply=out["reply"])
        deadline = time.monotonic() + WAIT
        while not go.exists() and time.monotonic() < deadline:
            time.sleep(0.05)
        out["driver_done"] = go.exists()
    if program is not None:
        time.sleep(0.2)  # a request still being answered
        out["requests"] = list(program.log)
        program.close()
    if sibling is not None:
        out["sibling_bytes"] = sibling_stop(sibling)
    return out


KEYS = {"1": "codex", "2": "aws", "3": "localhost", "4": "explicit", "5": "all-address", "6": "dual-stack",
        "7": "outward", "d": "closed", "8": "sibling", "9": "launcher", "0": "replaced", "a": "exited", "b": "open-only",
        "c": "cancel", "n": "unapproved"}


def main():
    audit, token = Path(sys.argv[1]), sys.argv[2]
    workdir = audit.resolve().parent

    def record(event, **values):
        with audit.open("a", encoding="utf-8") as stream:
            stream.write(json.dumps(dict(event=event, **values)) + "\n")

    state = termios.tcgetattr(0)
    tty.setraw(0)
    try:
        os.write(1, ("REPLY_READY_" + token + "\r\n").encode())
        record("session", helper=HELPER)
        while True:
            ready, _, _ = select.select([0], [], [], 0.05)
            if not ready:
                continue
            data = os.read(0, 64)
            if not data or b"q" in data:
                return
            for key in data.decode(errors="replace"):
                if key in KEYS:
                    try:
                        result = row(KEYS[key], record, workdir)
                    except Exception as error:  # recorded; the evaluator fails it
                        result = {"mode": KEYS[key], "error": repr(error)[:200]}
                    record("row", **result)
    finally:
        termios.tcsetattr(0, termios.TCSADRAIN, state)


main()
