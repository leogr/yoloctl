"""Box-local browser helper, served by one live holder through OpenShell SSH.

Only bounded URL requests and their results cross this pipe. No host paths,
clipboard reads, shell commands, or administrative services are exposed.
"""
import fcntl
import json
import os
import select
import socket
import stat
import struct
import sys
import tempfile
import threading
import time

MAX_LINE = 2 * 8192 + 1024

HELPER = r'''#!/usr/bin/env python3
import json, os, socket, sys
try:
    args = sys.argv[1:]
    request = {}
    # A listening sign-in program may name its callback port explicitly.
    if len(args) == 3 and args[0] == "--callback-port":
        if not args[1].isdigit() or not 1 <= int(args[1]) <= 65535:
            raise ValueError("--callback-port needs a port from 1 to 65535")
        request["callback_port"] = int(args[1])
        args = args[2:]
    if len(args) != 1 or len(args[0].encode()) > 8192:
        raise ValueError("expected one HTTP(S) URL")
    request["url"] = args[0]
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.settimeout(120)
    sock.connect(os.path.join(os.path.dirname(os.path.realpath(__file__)), "browser.sock"))
    sock.sendall(json.dumps(request, ensure_ascii=False).encode() + b"\n")
    with sock.makefile("rb") as stream:
        line = stream.readline(2048)
    if not line:
        raise ValueError("browser request interrupted; no retry was made")
    result = json.loads(line)
    if result.get("error"):
        raise ValueError(result["error"])
except (FileNotFoundError, ConnectionRefusedError):
    print("yoloctl browser: no active managed session for this box", file=sys.stderr)
    sys.exit(1)
except Exception as e:
    print("yoloctl browser: " + str(e), file=sys.stderr)
    sys.exit(1)
'''


EMIT_LOCK = threading.Lock()
# One caller check waits at most this long for the sign-in program to accept.
CALLER_WAIT = 120


def emit(value):
    with EMIT_LOCK:
        sys.stdout.write(json.dumps(value, ensure_ascii=False) + "\n")
        sys.stdout.flush()


def read_stat(dir_fd):
    """Return (ppid, start time) from an open /proc/<pid> directory."""
    fd = os.open("stat", os.O_RDONLY, dir_fd=dir_fd)
    try:
        data = os.read(fd, 4096).decode()
    finally:
        os.close(fd)
    fields = data[data.rindex(")") + 2:].split()
    return int(fields[1]), int(fields[19])


def socket_inodes(port, remote_port=None):
    """Inodes of IPv4 sockets on exactly 127.0.0.1:port in this network namespace.

    Without remote_port: LISTEN sockets. With it: the ESTABLISHED server side of
    the connection from 127.0.0.1:remote_port.
    """
    local = "0100007F:%04X" % port
    inodes = []
    with open("/proc/self/net/tcp", encoding="ascii") as table:
        next(table)
        for line in table:
            fields = line.split()
            if fields[1] != local:
                continue
            if remote_port is None and fields[3] == "0A":
                inodes.append(int(fields[9]))
            elif remote_port is not None and fields[3] == "01" and fields[2] == "0100007F:%04X" % remote_port:
                inodes.append(int(fields[9]))
    return inodes


def caller_holds(caller_fd, inodes):
    """'ok' when one inode is a descriptor of the pinned caller, else 'mismatch'.

    PermissionError ('refused') propagates: the confinement hides the caller's
    descriptors from this bridge.
    """
    wanted = {"socket:[%d]" % inode for inode in inodes if inode}
    fd_dir = os.open("fd", os.O_RDONLY | os.O_DIRECTORY, dir_fd=caller_fd)
    try:
        for name in os.listdir(fd_dir):
            try:
                if os.readlink(name, dir_fd=fd_dir) in wanted:
                    return "ok"
            except FileNotFoundError:
                continue
    finally:
        os.close(fd_dir)
    return "mismatch"


def outcome(check):
    try:
        return check()
    except PermissionError:
        return "refused"
    except (OSError, ValueError, IndexError):
        return "error"


class Caller:
    """The program that launched open-url, pinned while the helper is alive.

    Kernel peer credentials name the helper. Its live parent is the candidate
    sign-in program; an open /proc directory plus its start time keeps that
    identity across the request even if the PID is reused.
    """

    def __init__(self, conn, port):
        self.port, self.fd = port, None
        self.peer = self.parent = 0
        self.listen = self.accepted = "error"
        try:
            creds = conn.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, struct.calcsize("3i"))
            self.peer = struct.unpack("3i", creds)[0]
            peer_fd = os.open("/proc/%d" % self.peer, os.O_RDONLY | os.O_DIRECTORY)
            try:
                ppid, peer_start = read_stat(peer_fd)
                self.fd = os.open("/proc/%d" % ppid, os.O_RDONLY | os.O_DIRECTORY)
                self.start = read_stat(self.fd)[1]
                # The helper is still waiting on this socket: an unchanged
                # parent proves the pinned directory is that same process.
                if read_stat(peer_fd) != (ppid, peer_start):
                    raise ValueError("browser helper changed while pinning its caller")
                self.parent = ppid
            finally:
                os.close(peer_fd)
        except (OSError, ValueError, IndexError):
            self.close()
            return
        self.listen = outcome(lambda: caller_holds(self.fd, socket_inodes(port)))

    def alive(self):
        try:
            return read_stat(self.fd)[1] == self.start
        except (OSError, ValueError, IndexError):
            return False

    def check_accepted(self):
        """Connect without sending bytes; the caller must own the accepted socket.

        The program may accept only after open-url returns, so this runs after
        the helper's acknowledgment and keeps rechecking until it accepts,
        exits, or the single-wait fail-safe ends.
        """
        if self.fd is None:
            return
        deadline = time.monotonic() + CALLER_WAIT
        sock = socket.create_connection(("127.0.0.1", self.port), timeout=CALLER_WAIT)
        try:
            remote = sock.getsockname()[1]
            while True:
                inodes = [i for i in socket_inodes(self.port, remote) if i]
                if inodes:
                    self.accepted = caller_holds(self.fd, inodes)
                    return
                if not self.alive():
                    self.accepted = "gone"
                    return
                if time.monotonic() >= deadline:
                    self.accepted = "timeout"
                    return
                time.sleep(0.05)
        finally:
            sock.close()

    def report(self):
        try:
            self.check_accepted()
        except PermissionError:
            self.accepted = "refused"
        except (OSError, ValueError, IndexError):
            self.accepted = "error"
        emit({"caller": {"port": self.port, "peer": self.peer, "parent": self.parent,
                         "listen": self.listen, "accepted": self.accepted}})
        self.close()

    def close(self):
        if self.fd is not None:
            os.close(self.fd)
            self.fd = None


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
    caller = None
    bound = False
    try:
        publish_helper("open-url")
        publish_helper("xdg-open")
        remove_socket()
        server.bind("browser.sock")
        bound = True
        server.listen(4)
        emit({"directory": directory})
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
                if b"\n" in incoming:
                    line, _, incoming = incoming.partition(b"\n")
                    result = json.loads(line)
                    if active is not None:
                        try:
                            active.sendall(json.dumps(result).encode() + b"\n")
                        except OSError:
                            pass
                        active.close()
                        active = None
                        if caller is not None:
                            # Only after the acknowledgment: the program may
                            # accept connections once open-url has returned.
                            threading.Thread(target=caller.report, daemon=True).start()
                            caller = None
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
                    if (set(request) not in ({"url"}, {"url", "callback_port"}) or not isinstance(request["url"], str) or
                            ("callback_port" in request and (type(port) is not int or not 1 <= port <= 65535))):
                        raise ValueError("invalid request")
                    if port is not None:
                        # Pin the caller while its helper still waits here.
                        caller = Caller(conn, port)
                    emit(request)
                    active = conn
                except (OSError, ValueError, TypeError):
                    if caller is not None:
                        caller.close()
                        caller = None
                    conn.close()
    finally:
        if active is not None:
            active.close()
        if caller is not None:
            caller.close()
        server.close()
        if bound:
            remove_socket()
        os.close(lock)


serve(sys.argv[1])
