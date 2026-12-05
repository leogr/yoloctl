#!/usr/bin/env python3
"""Exercise the stock OpenCode TUI with the installed resume plugins.

Requires Python with PTYs and a disposable box or Linux host. The fixture
uses a private home, one shared SQLite account and a synthetic local model.
In a composed disposable box, pass the active controller-issued --generation.
Pass --binary, --source and --reporter to exercise the checkout's plugins with
a stock binary and a writable fixture root; --reporter is the reporter's test
build (make test-agent-observe builds it as bin/agent-observe-target/release/
agent-observe-harness), which writes under the fixture's own directories.
"""

import argparse
import contextlib
import fcntl
import http.server
import json
import os
from pathlib import Path
import pty
import select
import stat
import struct
import subprocess
import tempfile
import termios
import threading
import time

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
    if any(path.iterdir()):
        raise SystemExit(f"{path} already contains evidence. Use an untouched generation in the disposable box.")
    return path


class TUI:
    def __init__(self, binary, env, project, gen_dir, args):
        self.events = gen_dir / "events.0.jsonl"
        self.previous_lines = len(report_lines(self.events))
        self.output = bytearray()
        self.master, slave = pty.openpty()
        try:
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 100, 0, 0))
            self.proc = subprocess.Popen(
                [binary, "--model", "fixture/smoke", *args],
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
            self.proc.kill()
        self.proc.wait()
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
            tail = self.output[-2000:].decode(errors="replace")
            raise AssertionError(f"{description}: exit {self.proc.poll()}\n{tail}")

    def see(self, text):
        self.wait(lambda: text.encode() in self.output, f"waiting for {text!r}")

    def type(self, text):
        os.write(self.master, text.encode() + b"\r")

    def reports(self):
        rows = (json.loads(line) for line in report_lines(self.events)[self.previous_lines:])
        return [row for row in rows if row["pid"] == self.proc.pid]

    def confirmed(self, events=None):
        expected = events or {"opencode_candidate", "opencode_foreground"}
        self.wait(lambda: len(self.reports()) >= len(expected), "waiting for prompt evidence")
        records = self.reports()
        assert {rec["event"] for rec in records} == expected, records
        assert {rec["pid"] for rec in records} == {self.proc.pid}, records
        assert len({rec["prompt_id"] for rec in records}) == 1, records
        assert len({rec["session_id"] for rec in records}) == 1, records
        return records[0]["session_id"]


def stage_plugins(source, fixture, observations, reporter):
    dest = fixture / "plugins"
    dest.mkdir()
    writer = dest / "observe"
    for name in ("server", "tui", "foreground", "writer"):
        text = (source / f"internal/features/opencode-resume-{name}.mjs").read_text()
        (dest / f"resume-{name}.mjs").write_text(text.replace(WRITER, str(writer)))
    # The test build picks the OpenCode mode by its name, as the image's link.
    mode = dest / "agent-observe-opencode"
    mode.symlink_to(reporter.resolve())
    writer.write_text("#!/bin/sh\n"
                      f'AGENT_OBSERVE_TEST_ROOT="{observations}" AGENT_OBSERVE_TEST_TMP="{fixture}" \\\n'
                      f'AGENT_OBSERVE_TEST_DAEMON_DIR="{fixture}/codex-daemon-%d" exec "{mode}"\n')
    writer.chmod(0o700)
    (dest / "tui.json").write_text(json.dumps({"plugin": [(dest / "resume-tui.mjs").as_uri()]}))
    return dest


def add_explicit_id_fixture(root, support):
    """Submit a real SDK request with an explicit user-message ID."""
    fixture = root / "explicit-id.mjs"
    tui_uri = (support / "resume-tui.mjs").as_uri()
    fixture.write_text('''export default {
  id: "yoloctl-smoke-explicit-id",
  tui: async (api) => {
    const sessionID = api.route.current.params?.sessionID;
    if (!sessionID) return;
    const time = ((BigInt(Date.now()) << 12n) & 0xffffffffffffn).toString(16).padStart(12, "0");
    const messageID = "msg_" + time + "fixture1234567";
    void api.client.session.prompt({
      sessionID, messageID,
      model: { providerID: "fixture", modelID: "smoke" },
      parts: [{ type: "text", text: "explicit ID from the test plugin" }],
    }, { throwOnError: true });
  },
};
''')
    config = root / "combined-tui.json"
    config.write_text(json.dumps({"plugin": [tui_uri, fixture.as_uri()]}))
    return str(config)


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
            "plugin": [(support / "resume-server.mjs").as_uri()],
            "compaction": {"auto": False},
            "provider": {
                "fixture": {
                    "npm": "@ai-sdk/openai-compatible",
                    "name": "Local model",
                    "options": {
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
            "OPENCODE_TUI_CONFIG": str(support / "tui.json"),
            "OPENCODE_DISABLE_AUTOUPDATE": "true", "OPENCODE_DISABLE_MODELS_FETCH": "true",
            "OPENCODE_DISABLE_LSP_DOWNLOAD": "true", "NO_PROXY": "localhost,127.0.0.1",
            "NPM_CONFIG_OFFLINE": "true",
        }
        generation = 0

        @contextlib.contextmanager
        def launch(*options):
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
            tui = TUI(binary, dict(env, YOLOCTL_AGENT_GEN=str(number)), project, gen_dir, options)
            try:
                yield tui
            finally:
                tui.close()

        marker_a = "first marker from A"
        marker_b = "first marker from B"
        with launch("--prompt", marker_a) as a:
            a.see(marker_a)
            a.type("")
            id_a = a.confirmed()
            a.see("response from the local fixture")
            with launch("--prompt", marker_b) as b:
                b.see(marker_b)
                b.type("")
                id_b = b.confirmed()
                b.see("response from the local fixture")
                assert id_a and id_b and id_a != id_b
                assert len(a.reports()) == 2, a.reports()
        for sid, own, other in [(id_a, marker_a, marker_b), (id_b, marker_b, marker_a)]:
            with launch("--session", sid) as tui:
                tui.see(own)
                assert other.encode() not in tui.output
                assert tui.reports() == [], "a bare resume must wait for an accepted prompt"
                tui.type("follow-up")
                assert tui.confirmed() == sid
                tui.wait(
                    lambda: any("follow-up" in str(r["messages"]) and own in str(r["messages"])
                                and other not in str(r["messages"]) for r in provider.requests),
                    "waiting for the model request with the exact previous history",
                )
        print("PASS: two private OpenCode workers learned separate roots in one account and resumed only their own history")
        env["OPENCODE_TUI_CONFIG"] = add_explicit_id_fixture(root, support)
        with launch("--session", id_b) as tui:
            assert tui.confirmed({"opencode_foreground"}) == id_b
            tui.wait(
                lambda: any("explicit ID from the test plugin" in str(r["messages"]) for r in provider.requests),
                "waiting for OpenCode to process the explicit-ID prompt",
            )
            assert [record["event"] for record in tui.reports()] == ["opencode_foreground"]
        print("PASS: the explicit-ID prompt reached the model and produced only the foreground half")


if __name__ == "__main__":
    main()
