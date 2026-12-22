#!/usr/bin/env python3
"""Exercise the stock OpenCode TUI with the installed resume plugins.

Requires Python with PTYs and a disposable box or Linux host. The fixture
uses a private home, one shared SQLite account and a synthetic local model.
In a composed disposable box, pass the active controller-issued --generation.
Pass --binary, --source and --reporter to exercise the checkout's plugins with
a stock binary and a writable fixture root. With the default build directory,
make test-agent-observe builds the reporter's test executable at
bin/agent-observe-target/$(uname -m)-unknown-linux-musl/release/agent-observe-harness.
It writes under the fixture's own directories.
"""

import argparse
import contextlib
import fcntl
import http.server
import json
import os
from pathlib import Path
import pty
import re
import select
import signal
import stat
import struct
import subprocess
import tempfile
import termios
import threading
import time

PROMPT_EVENTS = {"opencode_candidate", "opencode_foreground"}
SUPPORT = Path("/usr/local/share/yoloctl/opencode")
OBSERVATION = Path("/run/yoloctl/agent")
WRITER = "/usr/local/libexec/yoloctl/agent-observe-opencode"


class Provider(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        request = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.requests.append(request)
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for delta, finish in [({"role": "assistant", "content": "response from the local fixture"}, None), ({}, "stop")]:
            body = {
                "id": "fixture",
                "object": "chat.completion.chunk",
                "created": 1,
                "model": "smoke",
                "choices": [{"index": 0, "delta": delta, "finish_reason": finish}],
            }
            self.wfile.write(f"data: {json.dumps(body)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")

    def log_message(self, *_):
        pass


@contextlib.contextmanager
def local_provider():
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Provider) as server:
        server.requests = []
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            yield server
        finally:
            server.shutdown()
            thread.join()


def report_lines(path):
    try:
        # The writer appends complete lines. Leave an in-progress tail for
        # the next read.
        return path.read_bytes().split(b"\n")[:-1]
    except FileNotFoundError:
        return []


def prepared_generation(number):
    if not 0 < number < 1 << 64:
        raise SystemExit("--generation must name a positive controller-issued generation")
    path = OBSERVATION / f"gen-{number}"
    try:
        info = path.lstat()
    except FileNotFoundError:
        raise SystemExit(f"{path} is missing. Launch the managed OpenCode session in the disposable box first.") from None
    if not stat.S_ISDIR(info.st_mode) or stat.S_IMODE(info.st_mode) != 0o700 or (
        info.st_uid, info.st_gid
    ) != (os.geteuid(), os.getegid()):
        raise SystemExit(f"{path} is not the sandbox's private controller-prepared generation")
    # Home can already have runtime samples. Never reuse a generation
    # in which someone has actually sent a prompt.
    if any(json.loads(line)["event"] in PROMPT_EVENTS for line in report_lines(path / "events.0.jsonl")):
        raise SystemExit(f"{path} already contains prompt evidence. Use a fresh disposable generation.")
    return path


class TUI:
    def __init__(self, binary, env, project, gen_dir, args, size):
        self.events = gen_dir / "events.0.jsonl"
        self.previous_lines = len(report_lines(self.events))
        self.output = bytearray()
        self.master, slave = pty.openpty()
        try:
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", *size, 0, 0))
            self.proc = subprocess.Popen(
                [binary, *args, "--standalone", "--auto"],
                env=env, cwd=project, stdin=slave, stdout=slave, stderr=slave,
                start_new_session=True,
            )
        except BaseException:
            os.close(self.master)
            raise
        finally:
            os.close(slave)

    def close(self):
        if self.proc.poll() is None:
            self.proc.terminate()
        try:
            self.proc.wait(timeout=120)
        except subprocess.TimeoutExpired:
            os.killpg(self.proc.pid, signal.SIGKILL)
            self.proc.wait()
            raise
        finally:
            os.close(self.master)

    def wait(self, ready, description):
        deadline = time.monotonic() + 120
        while not ready() and time.monotonic() < deadline and self.proc.poll() is None:
            if select.select([self.master], [], [], 0.1)[0]:
                try:
                    self.output.extend(os.read(self.master, 65536))
                except OSError:
                    break
        if not ready():
            raise AssertionError(f"{description}: exit {self.proc.poll()}")

    def see(self, text):
        self.wait(lambda: text.encode() in self.transcript(), f"waiting for {text!r}")

    def transcript(self):
        return re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", self.output)

    def type(self, text):
        os.write(self.master, text.encode() + b"\r")

    def reports(self):
        rows = (json.loads(line) for line in report_lines(self.events)[self.previous_lines:])
        return [row for row in rows if row["pid"] == self.proc.pid and row["event"] in PROMPT_EVENTS]

    def confirmed(self):
        self.wait(lambda: len(self.reports()) >= 2, "waiting for prompt evidence")
        records = self.reports()
        assert len(records) == 2 and {rec["event"] for rec in records} == PROMPT_EVENTS, records
        assert len({rec["prompt_id"] for rec in records}) == 1, records
        assert len({rec["session_id"] for rec in records}) == 1, records
        assert len({rec["ts"] for rec in records}) == 1, records
        return records[0]["session_id"], records[0]["prompt_id"]


def stage_plugins(source, fixture, observations, reporter):
    dest = fixture / "plugins"
    dest.mkdir()
    writer = dest / "observe"
    for name in ("server", "tui", "foreground", "runtime", "writer"):
        text = (source / f"internal/features/opencode-resume-{name}.mjs").read_text()
        installed = f"{name}.js" if name in ("server", "tui") else f"resume-{name}.mjs"
        (dest / installed).write_text(text.replace(WRITER, str(writer)))
    # The test build picks the OpenCode mode by its name, as the image's link.
    mode = dest / "agent-observe-opencode"
    mode.symlink_to(reporter.resolve())
    writer.write_text("#!/bin/sh\n"
                      f'AGENT_OBSERVE_TEST_ROOT="{observations}" AGENT_OBSERVE_TEST_TMP="{fixture}" \\\n'
                      f'AGENT_OBSERVE_TEST_DAEMON_DIR="{fixture}/codex-daemon-%d" exec "{mode}"\n')
    writer.chmod(0o700)
    return dest


def exported_users(binary, env, project, sid):
    # Ordinary V2 input already has a message ID. Compare both reports
    # with the committed user messages, independently of plugin state.
    data = subprocess.check_output(
        [binary, "session", "--standalone", "export", sid], env=env, cwd=project, timeout=120
    )
    history = json.loads(data)
    assert history["info"]["id"] == sid
    return [(message["id"], message["text"]) for message in history["messages"] if message["type"] == "user"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", default="opencode")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--source", type=Path)
    mode.add_argument("--generation", type=int)
    parser.add_argument("--reporter", type=Path, help="the reporter's test build, with --source")
    args = parser.parse_args()
    if args.source and args.reporter is None:
        parser.error("--source needs --reporter")
    binary = args.binary
    if "/" in binary:
        binary = str(Path(binary).resolve())
    prepared = prepared_generation(args.generation) if args.generation is not None else None
    with tempfile.TemporaryDirectory(prefix="opencode-session-") as directory, local_provider() as provider:
        root = Path(directory)
        if args.source:
            observations = root / "observations"
            observations.mkdir()
        support = stage_plugins(args.source, root, observations, args.reporter) if args.source else SUPPORT
        home, project = root / "home", root / "project"
        home.mkdir()
        project.mkdir()
        config = {
            "share": "disabled",
            "plugins": [support.as_uri()],
            "model": {"providerID": "fixture", "model": "smoke"},
            "policies": [
                {"action": "provider.use", "resource": "*", "effect": "deny"},
                {"action": "provider.use", "resource": "fixture", "effect": "allow"},
            ],
            "providers": {
                "fixture": {
                    "package": "@opencode/ai/providers/openai-compatible",
                    "name": "Local model",
                    "settings": {
                        "baseURL": f"http://127.0.0.1:{provider.server_port}/v1",
                        "apiKey": "synthetic",
                    },
                    "models": {"smoke": {"name": "Fixture", "limit": {"context": 32000, "output": 4096}}},
                },
            },
        }
        env = {
            "PATH": os.environ["PATH"], "HOME": str(home), "TERM": "xterm-256color",
            "XDG_DATA_HOME": str(home / "data"), "XDG_STATE_HOME": str(home / "state"),
            "XDG_CONFIG_HOME": str(home / "config"), "XDG_CACHE_HOME": str(home / "cache"),
            "OPENCODE_CONFIG_CONTENT": json.dumps(config),
            "OPENCODE_DISABLE_AUTOUPDATE": "true", "OPENCODE_DISABLE_MODELS_FETCH": "true",
            "NO_PROXY": "localhost,127.0.0.1",
            "NPM_CONFIG_OFFLINE": "true",
        }
        generation = 0

        @contextlib.contextmanager
        def launch(*options, size=(32, 100)):
            nonlocal generation
            if prepared is None:
                generation += 1
                gen_dir = observations / f"gen-{generation}"
                gen_dir.mkdir(mode=0o700)
                number = generation
            else:
                # The managed launcher owns generation creation and cleanup.
                # All fixture workers can append here and are separated by PID.
                gen_dir, number = prepared, args.generation
            tui = TUI(binary, dict(env, YOLOCTL_AGENT_GEN=str(number)), project, gen_dir, options, size)
            try:
                yield tui
            finally:
                tui.close()

        marker_a = "yolo-first-A"
        marker_b = "yolo-first-B"
        # OpenCode 2 submits --prompt itself. Never send a second Enter.
        with launch("--prompt", marker_a) as a:
            id_a, first_a = a.confirmed()
            a.see("response from the local fixture")
            with launch("--prompt", marker_b, size=(24, 80)) as b:
                id_b, first_b = b.confirmed()
                b.see("response from the local fixture")
                assert id_a and id_b and id_a != id_b
                assert first_a and first_b and first_a != first_b
                assert len(a.reports()) == len(b.reports()) == 2
        for sid, first, own, other in [(id_a, first_a, marker_a, marker_b), (id_b, first_b, marker_b, marker_a)]:
            follow_up = "follow-" + first
            with launch("--session", sid) as tui:
                tui.see(own)
                assert other.encode() not in tui.transcript()
                assert tui.reports() == [], "a bare resume must wait for an accepted prompt"
                tui.type(follow_up)
                resumed, second = tui.confirmed()
                assert resumed == sid and second != first
                tui.wait(
                    lambda: any(follow_up in str(r["messages"]) and own in str(r["messages"])
                                and other not in str(r["messages"]) for r in provider.requests),
                    "waiting for the model request with the exact previous history",
                )
            assert exported_users(binary, env, project, sid) == [(first, own), (second, follow_up)]
        print("PASS: two private OpenCode 2 workers, exact foreground and message IDs, separate histories on one account")


if __name__ == "__main__":
    main()
