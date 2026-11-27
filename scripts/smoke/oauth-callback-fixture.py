#!/usr/bin/env python3
"""In-box sign-in program stand-in for the option C proof (synthetic data).

Runs in the box's shell session, typed through the attached view, so it
starts the way an agent's tools start. Each key runs one row: it runs the
real session helper with `--callback-port`, waits for the person's choice in
the host view, then (when approved) finishes its setup, records it, and asks
the bridge to proceed. Every listener counts received bytes, which must stay
zero. Events go to a JSONL audit in the shared workdir.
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
import tty

HELPER = os.environ.get("BROWSER") or "/tmp/yoloctl-browser/open-url"
URL = "http://127.0.0.1:9/authorize?state=proof-"
WAIT = 150

# Holds a listener on 127.0.0.1 (port argv[2], or a new one) and reports the
# bytes of the one connection it accepts.
SIBLING = r'''import socket, sys
server = socket.socket()
server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
server.bind(("127.0.0.1", int(sys.argv[2])))
server.listen(4)
server.settimeout(int(sys.argv[1]))
print(server.getsockname()[1], flush=True)
try:
    conn, _ = server.accept()
except OSError:
    print("none", flush=True)
    sys.exit()
conn.settimeout(int(sys.argv[1]))
received = 0
while True:
    data = conn.recv(4096)
    if not data:
        break
    received += len(data)
print(received, flush=True)
'''

# A caller in its own process: listens, runs the helper, reports, then exits
# when told to.
CHILD = r'''import json, socket, subprocess, sys
helper, url = sys.argv[1], sys.argv[2]
server = socket.socket()
server.bind(("127.0.0.1", 0))
server.listen(4)
port = server.getsockname()[1]
print(port, flush=True)
done = subprocess.run([helper, "--callback-port", str(port), url + "exited"], stderr=subprocess.DEVNULL)
print(json.dumps({"pid": __import__("os").getpid(), "helper_exit": done.returncode}), flush=True)
sys.stdin.readline()
'''


def listener(address="127.0.0.1"):
    if address == "::":
        # All addresses the IPv6 way, as Go and Node listen by default; it
        # also accepts IPv4, listed by Linux in tcp6 as IPv4-mapped.
        server = socket.socket(socket.AF_INET6)
        server.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
    else:
        server = socket.socket()
    server.bind((address, 0))
    server.listen(4)
    return server


def drain(server):
    server.settimeout(WAIT)
    try:
        conn, _ = server.accept()
    except OSError:
        return None
    conn.settimeout(WAIT)
    received = 0
    with conn:
        while True:
            data = conn.recv(4096)
            if not data:
                return received
            received += len(data)


def helper(argv):
    run = subprocess.run(argv, capture_output=True, text=True)
    return run.returncode, run.stdout.strip(), run.stderr.strip()[-200:]


def proceed(port):
    return helper([HELPER, "--callback-port", str(port), "--proceed"])


def row(mode, record):
    out = {"mode": mode}
    if mode == "exited":
        child = subprocess.Popen([sys.executable, "-c", CHILD, HELPER, URL], stdin=subprocess.PIPE,
                                 stdout=subprocess.PIPE, text=True)
        out["port"] = int(child.stdout.readline())
        first = json.loads(child.stdout.readline())
        out["caller"], out["helper_exit"] = first["pid"], first["helper_exit"]
        child.stdin.write("exit\n")
        child.stdin.flush()
        child.wait()
        out["caller_exited"] = True  # confirmed: waited for it
        out["proceed_exit"], out["verdict"], out["proceed_error"] = proceed(out["port"])
        out["bytes"] = 0
        return out
    server = sibling = None
    if mode == "dual-stack":
        try:
            server = listener("::")
        except OSError as error:
            # Not applicable rather than failed only when the box has no
            # IPv6; any other setup error (out of descriptors…) fails.
            if error.errno not in (errno.EAFNOSUPPORT, errno.EADDRNOTAVAIL, errno.EPROTONOSUPPORT):
                raise
            return dict(out, not_applicable="no IPv6 in this box")
        out["port"] = server.getsockname()[1]
    elif mode == "sibling":
        sibling = subprocess.Popen([sys.executable, "-c", SIBLING, str(WAIT), "0"], stdout=subprocess.PIPE, text=True)
        out["port"] = int(sibling.stdout.readline())
    else:
        server = listener("0.0.0.0" if mode == "all-address" else "127.0.0.1")
        out["port"] = server.getsockname()[1]
    argv = [HELPER, "--callback-port", str(out["port"]), URL + mode]
    if mode == "launcher":
        argv = ["sh", "-c", '"$@"; status=$?; exit $status', "sh"] + argv
    out["caller"] = os.getpid()
    out["helper_exit"], _, out["helper_error"] = helper(argv)
    if mode == "launcher":
        out["launcher_exited"] = True  # confirmed: sh was waited for before proceeding
    if mode == "replaced":
        # The original listener was checked at Receive; another process now
        # takes the port before the connection.
        server.close()
        server = None
        sibling = subprocess.Popen([sys.executable, "-c", SIBLING, str(WAIT), str(out["port"])],
                                   stdout=subprocess.PIPE, text=True)
        out["replacement_ready"] = int(sibling.stdout.readline()) == out["port"]
    # Like a real CLI, accept while waiting: the holder's verdict needs the
    # accepted side of the bridge's connection.
    counted = []
    accepting = None
    if server is not None:
        server.settimeout(WAIT)
        accepting = threading.Thread(target=lambda: counted.append(drain(server)), daemon=True)
        accepting.start()
    out["proceed_exit"], out["verdict"], out["proceed_error"] = proceed(out["port"])
    if sibling is not None:
        if out["proceed_exit"] != 0:
            sibling.kill()
        line = sibling.stdout.readline().strip()
        out["bytes"] = int(line) if line.isdigit() else None
        sibling.wait()
    elif out["proceed_exit"] == 0:
        accepting.join(WAIT)
        out["bytes"] = counted[0] if counted else None
    else:
        out["bytes"] = 0  # no connection was made
    if server is not None:
        server.close()
    return out


KEYS = {"1": "main", "2": "sibling", "3": "launcher", "4": "replaced", "5": "exited", "6": "all-address",
        "0": "dual-stack", "7": "open-only", "8": "cancel", "9": "unapproved"}


def main():
    audit, token = Path(sys.argv[1]), sys.argv[2]

    def record(event, **values):
        with audit.open("a", encoding="utf-8") as stream:
            stream.write(json.dumps(dict(event=event, **values)) + "\n")

    state = termios.tcgetattr(0)
    tty.setraw(0)
    try:
        os.write(1, ("PROOF_READY_" + token + "\r\n").encode())
        record("ready", helper=HELPER)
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
                        result = row(KEYS[key], record)
                    except Exception as error:  # recorded; the evaluator fails it
                        result = {"mode": KEYS[key], "error": repr(error)[:200]}
                    record("row", **result)
                    os.write(1, ("ROW_DONE_" + KEYS[key] + "\r\n").encode())
    finally:
        termios.tcsetattr(0, termios.TCSADRAIN, state)


main()
