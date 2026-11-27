#!/usr/bin/env python3
"""In-box sign-in program stand-in for scripts/smoke/oauth-callback.sh.

Runs as an agentless box's session command, so it starts the way an agent
session starts. Each row runs the real session helper with a synthetic URL.
Like a real CLI it accepts connections only after open-url has returned and
counts the bytes it receives, which must stay zero. Writes one JSON result.
"""
import json
import os
import socket
import subprocess
import sys

HELPER = "/tmp/yoloctl-browser/open-url"
# Longer than the bridge's own two-minute wait for one accepted connection.
WAIT = 150

SIBLING = r'''import socket, sys
server = socket.socket()
server.bind(("127.0.0.1", 0))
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


def drain(server):
    """Accept one connection and count its bytes; None if none arrives."""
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


def row(mode):
    server = sibling = None
    if mode == "sibling":
        # Another process of the same session holds the listener.
        sibling = subprocess.Popen([sys.executable, "-c", SIBLING, str(WAIT)], stdout=subprocess.PIPE, text=True)
        port = int(sibling.stdout.readline())
    else:
        server = socket.socket()
        server.bind(("127.0.0.1", 0))
        server.listen(4)
        port = server.getsockname()[1]
    argv = [HELPER, "--callback-port", str(port), "http://127.0.0.1:9/authorize?state=step0-" + mode]
    if mode == "launcher":
        # sh stays between this program and the helper.
        argv = ["sh", "-c", '"$@"; status=$?; exit $status', "sh"] + argv
    child = subprocess.Popen(argv, stderr=subprocess.PIPE)
    _, err = child.communicate()
    result = {"mode": mode, "fixture": os.getpid(), "child": child.pid, "port": port,
              "helper_exit": child.returncode, "helper_stderr": err.decode(errors="replace")[-300:]}
    if sibling is not None:
        line = sibling.stdout.readline().strip()
        result["bytes"] = int(line) if line.isdigit() else None
        sibling.wait()
    else:
        result["bytes"] = drain(server)
        server.close()
    return result


def main():
    rows = [row(mode) for mode in ("main", "sibling", "launcher")]
    with open(sys.argv[1] + ".tmp", "w", encoding="utf-8") as out:
        json.dump({"rows": rows}, out)
    os.replace(sys.argv[1] + ".tmp", sys.argv[1])
    print("oauth-callback fixture done", flush=True)


main()
