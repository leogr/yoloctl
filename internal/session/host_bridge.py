"""Box-local browser helper, served by one live holder through OpenShell SSH.

Only bounded URL requests and their results cross this pipe. No host paths,
clipboard reads, shell commands, or administrative services are exposed.
"""
import base64
import fcntl
import http.client
import json
import os
import queue
import select
import socket
import stat
import struct
import sys
import tempfile
import threading
import time
import urllib.parse

MAX_LINE = 2 * 8192 + 1024

HELPER = r'''#!/usr/bin/env python3
import json, os, socket, sys
try:
    args = sys.argv[1:]
    request = {}
    # A listening program that opened the page may name its callback port explicitly.
    if len(args) >= 2 and args[0] == "--callback-port":
        if not args[1].isdigit() or not 1 <= int(args[1]) <= 65535:
            raise ValueError("--callback-port needs a port from 1 to 65535")
        request["callback_port"] = int(args[1])
        args = args[2:]
        if args == ["--proceed"]:
            # Proof stage: the program is ready for the approved reply check.
            request["proceed"] = True
            args = []
    if not request.get("proceed"):
        if len(args) != 1 or len(args[0].encode()) > 8192:
            raise ValueError("expected one HTTP(S) URL")
        request["url"] = args[0]
    elif args:
        raise ValueError("--proceed takes no URL")
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.settimeout(180)
    sock.connect(os.path.join(os.path.dirname(os.path.realpath(__file__)), "browser.sock"))
    sock.sendall(json.dumps(request, ensure_ascii=False).encode() + b"\n")
    with sock.makefile("rb") as stream:
        line = stream.readline(2048)
    if not line:
        raise ValueError("browser request interrupted; no retry was made")
    result = json.loads(line)
    if result.get("error"):
        raise ValueError(result["error"])
    if result.get("verdict"):
        print(result["verdict"])
except (FileNotFoundError, ConnectionRefusedError):
    print("yoloctl browser: no active managed session for this box", file=sys.stderr)
    sys.exit(1)
except Exception as e:
    print("yoloctl browser: " + str(e), file=sys.stderr)
    sys.exit(1)
'''


EMIT_LOCK = threading.Lock()


def emit(value):
    with EMIT_LOCK:
        sys.stdout.write(json.dumps(value, ensure_ascii=False) + "\n")
        sys.stdout.flush()


def start_tick(pid):
    """A process's start time in clock ticks, from its stat."""
    with open("/proc/%d/stat" % pid, encoding="ascii", errors="replace") as stat:
        data = stat.read(4096)
    return int(data[data.rindex(")") + 2:].split()[19])


def helper_identity(conn):
    """The open-url helper behind this connection, as this box sees it.

    The holder finds the same process from the VM and checks its parent
    there; this bridge reads no other process's files.
    """
    try:
        creds = conn.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, struct.calcsize("3i"))
        pid = struct.unpack("3i", creds)[0]
        return {"pid": pid, "start": start_tick(pid)}
    except (OSError, ValueError, IndexError):
        return None


# The program's answer is buffered in the bridge, the holder and the view:
# one page of at most 1 MiB; a larger one is reported, not relayed.
ANSWER_LIMIT = 1 << 20
CHUNK = 8192
# One single wait (a verdict, the program's answer) ends after two minutes
# when nothing else ends it.
WAIT = 120
REDIRECTS = (301, 302, 303, 307, 308)
MAX_LOCAL_HOPS = 10


def request_token(value):
    """Printable ASCII without spaces: safe in an HTTP request line."""
    return isinstance(value, str) and 0 < len(value) <= 8192 and all("!" <= c <= "~" for c in value)


class Refused(Exception):
    """The holder did not verify this connection; nothing was sent on it."""


class Delivery(threading.Thread):
    """One approved browser reply, delivered to the program in the box.

    Every connection is opened without sending a byte and reported to the
    holder, which checks from the VM that the original program holds its
    accepted side; only on a verified connection is the GET written.
    Redirects to the same literal 127.0.0.1:port are followed here, so a
    local redirect URL never leaves the box; anything else goes back to the
    browser unchanged.
    """

    def __init__(self, request):
        super().__init__(daemon=True)
        self.id, self.port = request["id"], request["port"]
        self.target, self.authority = request["target"], request["authority"]
        self.verdicts = queue.Queue()
        self.cancelled = threading.Event()
        self.sock = None
        self.conn = 0

    def cancel(self):
        self.cancelled.set()
        sock = self.sock
        if sock is not None:
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass

    def local(self, url):
        """Only plain HTTP on exactly 127.0.0.1:port is the same program: no
        program in a box holds a certificate that verifies for 127.0.0.1, so
        an https target goes back to the browser unchanged."""
        parts = urllib.parse.urlsplit(url)
        try:
            port = parts.port or 80
        except ValueError:
            return False
        return parts.scheme == "http" and parts.hostname == "127.0.0.1" and port == self.port

    @staticmethod
    def key(url):
        parts = urllib.parse.urlsplit(url)
        return (parts.scheme, parts.netloc, parts.path, parts.query)

    def connect(self):
        if self.cancelled.is_set():
            raise Refused()
        sock = socket.create_connection(("127.0.0.1", self.port), timeout=WAIT)
        self.sock = sock
        self.conn += 1
        emit({"op": "connect", "id": self.id, "conn": self.conn, "port": self.port,
              "local": sock.getsockname()[1]})
        deadline = time.monotonic() + WAIT
        while True:
            if self.cancelled.is_set() or time.monotonic() >= deadline:
                sock.close()
                raise Refused()
            try:
                conn, ok = self.verdicts.get(timeout=1)
            except queue.Empty:
                continue
            if conn == self.conn:
                break
        if not ok:
            sock.close()
            raise Refused()
        return sock

    def get(self, url, authority):
        parts = urllib.parse.urlsplit(url)
        target = (parts.path or "/") + ("?" + parts.query if parts.query else "")
        # The request line is built from these: no space or control
        # character may split or extend it.
        if not request_token(target) or not target.startswith("/") or not request_token(authority):
            raise ValueError("unsafe request target or Host")
        sock = self.connect()
        try:
            sock.sendall(("GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n" % (target, authority)).encode())
            answer = http.client.HTTPResponse(sock, method="GET")
            answer.begin()
            location = answer.getheader("Location")
            body = b"" if answer.status in REDIRECTS and location else answer.read(ANSWER_LIMIT + 1)
            return answer.status, location, answer.getheader("Content-Type") or "", body
        finally:
            sock.close()
            self.sock = None

    def exchange(self):
        if not request_token(self.target) or not self.target.startswith("/") or not request_token(self.authority):
            raise ValueError("unsafe request target or Host")
        current = "http://127.0.0.1:%d%s" % (self.port, self.target)
        authority, visited, hops = self.authority, {self.key(current)}, 0
        while True:
            status, location, content_type, body = self.get(current, authority)
            if status in REDIRECTS and location:
                following = urllib.parse.urljoin(current, location)
                if not self.local(following):
                    return {"kind": "outward", "status": status, "location": location}
                if self.key(following) in visited:
                    return {"kind": "error", "reason": "the program redirected in a loop"}
                if hops == MAX_LOCAL_HOPS:
                    return {"kind": "error", "reason": "the program redirected more than ten times"}
                hops += 1
                visited.add(self.key(following))
                if urllib.parse.urlsplit(location).netloc:
                    authority = urllib.parse.urlsplit(following).netloc
                current = following
                continue
            if len(body) > ANSWER_LIMIT:
                # The reply reached the program; only its page is withheld.
                return {"kind": "page", "status": status, "content_type": "", "too_large": True}
            for i in range(0, len(body), CHUNK):
                emit({"op": "body", "id": self.id, "data": base64.b64encode(body[i:i + CHUNK]).decode()})
            return {"kind": "page", "status": status, "content_type": content_type[:256]}

    def run(self):
        try:
            result = self.exchange()
        except Refused:
            result = {"kind": "error", "reason": "cancelled" if self.cancelled.is_set() else "not verified"}
        except (OSError, http.client.HTTPException, ValueError):
            result = {"kind": "error", "reason": "the program's answer could not be read"}
        emit(dict(op="done", id=self.id, **result))


def publish_helper(name):
    fd, temporary = tempfile.mkstemp(prefix=".helper-", dir=".")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as output:
            output.write(HELPER)
            os.fchmod(output.fileno(), 0o500)
        # Replace the entry, never follow a pre-existing helper symlink.
        os.replace(temporary, name)
    finally:
        if os.path.lexists(temporary):
            os.unlink(temporary)


def remove_socket():
    try:
        info = os.lstat("browser.sock")
    except FileNotFoundError:
        return
    if not stat.S_ISSOCK(info.st_mode) or info.st_uid != os.getuid():
        raise ValueError("unsafe browser socket")
    os.unlink("browser.sock")


def serve(directory):
    # The holder supplies a constant box-local path. Tests supply a private
    # directory so they never touch a running session's endpoint. Keep the
    # directory, entry points and lock inode across holders: daemons may retain
    # BROWSER/PATH after the launching session has gone away.
    try:
        os.mkdir(directory, 0o700)
    except FileExistsError:
        pass
    directory_fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        info = os.fstat(directory_fd)
        if info.st_uid != os.getuid() or stat.S_IMODE(info.st_mode) != 0o700:
            raise ValueError("unsafe browser directory")
        os.fchdir(directory_fd)
    finally:
        os.close(directory_fd)
    lock = os.open("bridge.lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW | os.O_NONBLOCK, 0o600)
    info = os.fstat(lock)
    if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or
            stat.S_IMODE(info.st_mode) != 0o600 or info.st_nlink != 1):
        raise ValueError("unsafe browser lock")
    # An old SSH channel may still be closing. Bound the wait within the
    # holder's startup timeout. A competing bridge must never unlink its socket.
    deadline = time.monotonic() + 3
    while True:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            break
        except BlockingIOError:
            if time.monotonic() >= deadline:
                raise ValueError("another browser bridge is still active")
            time.sleep(0.02)
    server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    active = None
    pending = None  # (port, request) awaiting the person's choice
    approved = None  # port approved for one reply check
    probe = None  # the zero-byte connection kept open through the verdict
    delivery = None  # the one approved reply being delivered
    bound = False
    try:
        publish_helper("open-url")
        publish_helper("xdg-open")
        remove_socket()
        server.bind("browser.sock")
        bound = True
        server.listen(4)
        emit({"directory": directory, "pid": os.getpid(), "start": start_tick(os.getpid())})
        # Unbuffered binary stdin avoids select missing an already-buffered line.
        incoming = bytearray()
        while True:
            ready, _, _ = select.select([server, sys.stdin.buffer.raw], [], [])
            if sys.stdin.buffer.raw in ready:
                chunk = os.read(0, MAX_LINE + 1)
                if not chunk:
                    return
                incoming.extend(chunk)
                if len(incoming) > MAX_LINE:
                    return
                # Handle every complete line: a deliver and its first verdict
                # may arrive in one read.
                while b"\n" in incoming:
                    line, _, incoming = incoming.partition(b"\n")
                    result = json.loads(line)
                    op = result.get("op")
                    if op == "deliver":
                        if approved != result.get("port") or (delivery is not None and delivery.is_alive()):
                            emit({"op": "done", "id": result.get("id"), "kind": "error", "reason": "not approved"})
                        else:
                            approved = None  # one approval, one delivery
                            delivery = Delivery(result)
                            delivery.start()
                    elif op in ("verdict", "cancel"):
                        if delivery is not None and delivery.id == result.get("id"):
                            if op == "verdict":
                                delivery.verdicts.put((result.get("conn"), result.get("ok") is True))
                            else:
                                delivery.cancel()
                    else:
                        if probe is not None:
                            # The holder's verdict on the very connection:
                            # close it without writing a byte.
                            probe.close()
                            probe = None
                        else:
                            # The holder decides what is a page that asks for a browser reply and
                            # which port it approved; plain pages leave the
                            # current approval alone.
                            decided = result.pop("callback", None)
                            port = result.pop("port", None)
                            if decided == "approved":
                                approved = port
                            elif decided is not None:
                                approved = None
                            pending = None
                        if active is not None:
                            try:
                                active.sendall(json.dumps(result).encode() + b"\n")
                            except OSError:
                                pass
                            active.close()
                            active = None
            if server in ready:
                conn, _ = server.accept()
                if active is not None:
                    conn.sendall(b'{"error":"another browser request is pending"}\n')
                    conn.close()
                    continue
                conn.settimeout(2)
                try:
                    with conn.makefile("rb") as stream:
                        line = stream.readline(MAX_LINE + 1)
                    if len(line) > MAX_LINE or not line.endswith(b"\n"):
                        raise ValueError("invalid request size")
                    request = json.loads(line)
                    port = request.get("callback_port")
                    if ("callback_port" in request and (type(port) is not int or not 1 <= port <= 65535)):
                        raise ValueError("invalid request")
                    if set(request) == {"callback_port", "proceed"} and request["proceed"] is True:
                        if approved != port:
                            conn.sendall(b'{"error":"no approved browser reply for this port"}\n')
                            conn.close()
                            continue
                        approved = None
                        # Zero bytes are sent; the holder checks this very
                        # connection from the VM before anything could be.
                        try:
                            probe = socket.create_connection(("127.0.0.1", port), timeout=120)
                            local = probe.getsockname()[1]
                        except OSError:
                            probe, local = None, 0  # nothing listens; the holder says why
                        emit({"connect": {"port": port, "local": local}})
                        active = conn
                        continue
                    if set(request) not in ({"url"}, {"url", "callback_port"}) or not isinstance(request["url"], str):
                        raise ValueError("invalid request")
                    # Any page may be a page that asks for a browser reply with its own loopback
                    # redirect: the holder needs the helper behind every one.
                    helper = helper_identity(conn)
                    if helper is not None:
                        request["helper"] = helper
                    pending = port
                    emit(request)
                    active = conn
                except (OSError, ValueError, TypeError):
                    conn.close()
    finally:
        if active is not None:
            active.close()
        if probe is not None:
            probe.close()
        if delivery is not None:
            delivery.cancel()
        server.close()
        if bound:
            remove_socket()
        os.close(lock)


serve(sys.argv[1])
