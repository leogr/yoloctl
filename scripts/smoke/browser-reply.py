#!/usr/bin/env python3
"""Browser reply relay driver (scripts/smoke/browser-reply.sh).

Real host frontends, controller, holder, bridge and OpenShell transport. The
host view is the real TUI in a PTY; this driver presses its keys (Ctrl+O
receive, Ctrl+N open only, Esc) and plays the browser: once the page was
opened it sends the reply to the host's loopback port with the Host the
page named, and records the answer. Only the final desktop opener is a
stand-in (Linux PATH `xdg-open`, or the macOS smoke-only build), so no
browser opens and every URL is synthetic. The in-box stand-in is
browser-reply-fixture.py.
"""
import argparse
import http.client
import importlib.util
import json
import os
from pathlib import Path
import signal
import subprocess
import sys

sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("attach_mixed", Path(__file__).with_name("attach-mixed.py"))
mixed = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mixed)

PROMPT = b"Receive the browser's reply?"
CANNOT = b"The browser's reply cannot be received"
TOO_SMALL = b"enlarge the window"
RECEIVE, OPEN_ONLY, CANCEL = b"\x0f", b"\x0e", b"\x1b[27u"
SYNTHETIC = "http://127.0.0.1:9/"  # every page the stand-in opens
# (key, case, what the person does in the prompt)
CASES = [("1", "codex", "receive"), ("2", "aws", "receive"), ("3", "localhost", "receive"),
         ("4", "explicit", "receive"), ("5", "all-address", "receive"), ("6", "dual-stack", "receive"),
         ("7", "outward", "receive"), ("d", "closed", "receive"), ("8", "sibling", "refused"), ("9", "launcher", "refused"),
         ("0", "replaced", "receive"), ("a", "exited", "receive"), ("b", "open-only", "open-only"),
         ("c", "cancel", "cancel")]
LABELS = [c for _, c, _ in CASES] + ["no-view", "off"]


def build_tags(info):
    """The exact -tags values of a `go version -m` report (one per comma)."""
    for line in info.splitlines():
        fields = line.split()
        if len(fields) == 2 and fields[0] == "build" and fields[1].startswith("-tags="):
            return set(fields[1][len("-tags="):].split(","))
    return set()


def events(path):
    if not path.exists():
        return []
    return [json.loads(line) for line in path.read_bytes().split(b"\n")[:-1]]


def browser(port, host, target):
    """One GET as the browser sends it: to 127.0.0.1:port, Host as named."""
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=200)
    try:
        conn.request("GET", target, headers={"Host": host})
        resp = conn.getresponse()
        body = resp.read(1 << 20).decode(errors="replace")
        return {"status": resp.status, "location": resp.getheader("Location") or "", "body": body[:400],
                "csp": resp.getheader("Content-Security-Policy") or ""}
    except (OSError, http.client.HTTPException) as error:
        return {"status": 0, "error": type(error).__name__}
    finally:
        conn.close()


def run(driver, workdir):
    root = driver.output
    opened = root / "opened.jsonl"
    os.environ.update(YOLOCTL_SMOKE_OPENED=str(opened), YOLOCTL_SMOKE_EXPECTED_URL_PREFIX=SYNTHETIC)
    if sys.platform == "linux":
        # The desktop opener is found on PATH: a stand-in records the call.
        desktop = root / "desktop"
        desktop.mkdir()
        opener = desktop / "xdg-open"
        opener.write_text(f"#!{sys.executable}\nimport os,sys,json\n"
                          "url=sys.argv[-1] if len(sys.argv)>1 else ''\n"
                          "with open(os.environ['YOLOCTL_SMOKE_OPENED'],'a') as f: "
                          "f.write(json.dumps({'match': url.startswith(os.environ['YOLOCTL_SMOKE_EXPECTED_URL_PREFIX'])})+'\\n')\n")
        opener.chmod(0o700)
        os.environ["PATH"] = str(desktop) + os.pathsep + os.environ["PATH"]
    elif sys.platform == "darwin":
        # macOS opens /usr/bin/open directly; only the smoke-only build,
        # whose opener never runs a desktop program, may be used here.
        info = subprocess.run(["go", "version", "-m", driver.yoloctl], capture_output=True, text=True).stdout
        if "smokeopener" not in build_tags(info):
            raise mixed.Failure("macOS needs the smoke-only opener build: make smoke-browser-reply-mac")
    else:
        raise mixed.Failure("unsupported host for this smoke")
    os.environ["YOLOCTL_HOME"] = str(Path(os.environ["SMOKE_ROOT"]) / "home")
    config = Path(json.loads(subprocess.check_output([driver.yoloctl, "version", "--json"]))["config_root"]) / "tui.yaml"
    config.write_text("seams:\n  browser: on\n")
    audit = workdir / "browser-reply-audit.jsonl"
    source = Path(__file__).with_name("browser-reply-fixture.py").read_bytes()
    command = driver.prepare_probe(source, "browser-reply-audit.jsonl", driver.token)
    # Type into the stand-in through a passthrough attachment: it answers no
    # browser request, so the TUI is the only view that can, and the no-view
    # case really has none once the TUI is gone. (A standalone managed
    # attachment answers browser requests like a TUI tab.)
    control = driver.start("passthrough", driver.attach + ["--passthrough"])
    driver.wait("shell", lambda: b"sandbox@" in control.tail, timeout=60)
    driver.send(control, command)
    driver.wait("stand-in ready", lambda: any(e["event"] == "session" for e in events(audit)))
    browsed = {}

    def rows():
        return [e for e in events(audit) if e["event"] == "row"]

    def readies():
        return [e for e in events(audit) if e["event"] == "ready"]

    def attach_tui(name):
        tui = driver.start(name, [driver.yoloctl])
        tui.resize(40, 120)  # room for the whole prompt, warnings included
        driver.wait("palette", lambda: b"yoloctl" in tui.tail)
        driver.send(tui, f"box attach {driver.box} --space {driver.space} --no-autoupdate\r".encode())
        driver.wait("TUI managed snapshot", lambda: b"REPLY_READY_" + driver.token.encode() in tui.tail)
        return tui

    def case(view, key, answer, label):
        count, waiting = len(rows()), len(readies())
        view.tail = b""
        print(f">>> browser reply: {label}", flush=True)
        driver.send(view, key.encode())
        if answer is not None:
            # The stand-in may record a row without asking (dual-stack in a
            # box without IPv6, or a setup error); the evaluator judges it.
            driver.wait(f"{label} prompt", lambda: PROMPT in view.tail or len(rows()) > count)
            if len(rows()) > count:
                return
            if answer in ("receive", "refused") and TOO_SMALL in view.tail:
                raise mixed.Failure(f"{label}: the prompt did not fit, so Receive was not offered")
            if answer == "refused":
                view.tail = b""
                driver.send(view, RECEIVE)
                driver.wait(f"{label} cannot be received", lambda: CANNOT in view.tail or len(rows()) > count)
                driver.send(view, CANCEL)
            else:
                driver.send(view, {"receive": RECEIVE, "open-only": OPEN_ONLY, "cancel": CANCEL}[answer])
        if answer == "receive":
            driver.wait(f"{label} page opened", lambda: len(readies()) > waiting or len(rows()) > count, timeout=200)
            if len(readies()) > waiting:
                ready = readies()[-1]
                browsed[label] = browser(ready["port"], ready["reply"]["host"], ready["reply"]["target"])
                (workdir / ("browser-reply-go-" + ready["mode"])).write_text("done\n")
        driver.wait(f"{label} row", lambda: len(rows()) > count, timeout=220)
        if answer is None and PROMPT in view.tail:
            raise mixed.Failure(f"{label}: a prompt appeared without a browser-capable view")

    tui = attach_tui("tui")
    for key, label, answer in CASES:
        case(tui, key, answer, label)
    tui.terminate()
    driver.wait("TUI detached", lambda: tui.status is not None)
    case(control, "n", None, "no-view")
    config.write_text("seams:\n  browser: off\n")
    off = attach_tui("tui-off")
    case(off, "n", None, "off")
    driver.send(control, b"q")
    off.terminate()
    # Keep every row the stand-in wrote, in order: an extra or missing one is
    # the evaluator's to report, never dropped here.
    found = rows()
    out = []
    for i, r in enumerate(found):
        label = LABELS[i] if i < len(LABELS) else "unexpected-%d" % i
        out.append(dict(r, case=label, browser=browsed.get(label)))
    (root / "fixture-result.json").write_text(json.dumps({"rows": out}))
    calls = [json.loads(line) for line in opened.read_text().splitlines()] if opened.exists() else []
    if any(not isinstance(c, dict) or c.get("match") is not True for c in calls):
        raise mixed.Failure("the host opener saw a URL other than the stand-in's")
    (root / "opened-count.txt").write_text(f"{len(calls)}\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("yoloctl", "space", "box", "output", "workdir"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    driver = mixed.Driver(str(Path(args.yoloctl).resolve()), args.space, args.box, args.output)

    def stop(signum, _frame):
        raise mixed.Failure(f"interrupted by signal {signum}")
    for signum in (signal.SIGINT, signal.SIGTERM):
        signal.signal(signum, stop)
    try:
        run(driver, Path(args.workdir))
        return 0
    except (mixed.Failure, OSError, ValueError) as error:
        # Synthetic data only; the tails hold no real authorization URL.
        print(f"FAIL: {error}; captures: {driver.output}", file=sys.stderr)
        for view in driver.views:
            print(f"{Path(view.capture.name).name}: {view.status}, tail={view.tail[-500:]!r}", file=sys.stderr)
        return 1
    finally:
        driver.close()


if __name__ == "__main__":
    sys.exit(main())
