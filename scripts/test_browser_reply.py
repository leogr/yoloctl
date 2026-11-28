"""Verdicts of scripts/smoke/browser-reply-eval.py on synthetic inputs."""
import copy
import importlib.util
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

EVALUATOR = Path(__file__).with_name("smoke") / "browser-reply-eval.py"
OK = "run=ok bridge=ok helper=ok caller=ok netns=ok table=ok files=ok"
LEAK = "id_token=SYNTH_ID_TOKEN_7f3a"
CSP = "sandbox; default-src 'none'"


def check(port, listen, phase, connection="client=- accepted=-", reads=OK):
    return "browser callback check: port=%d %s listen=%s %s start=match nspid_levels=2 phase=%s" % (
        port, reads, listen, connection, phase)


def good():
    rows, log, port = [], [], 5000

    def add(case, **row):
        nonlocal port
        port += 1
        rows.append(dict({"case": case, "mode": case, "port": port}, **row))
        return port

    def received(p, connections, relay):
        log.append("browser callback decision: port=%d decision=receive" % p)
        log.append(check(p, "ok", "listener"))
        log.append("browser callback decision: port=%d decision=receive approved" % p)
        for c in connections:
            log.append(check(p, "ok", "connection", c) + " conn=1")
        if relay:
            log.append("browser callback relay: port=%d outcome=%s" % (p, relay))

    def page(case, path, host=None, body=None, hops=None):
        p = port + 1
        here = host or "127.0.0.1:%d" % p
        requests = [{"request": "GET %s HTTP/1.1" % h, "host": here, "bytes": 90} for h in (hops or [path])]
        add(case, helper_exit=0, helper_error="", driver_done=True, requests=requests,
            browser={"status": 200, "location": "", "body": body or case + " done", "csp": CSP})
        received(p, ["client=ok accepted=ok"] * len(requests), "page")

    page("codex", None, hops=["/auth/callback?code=c&state=s-codex", "/success?" + LEAK + "&needs_setup=false"])
    page("aws", "/oauth/callback?code=c&state=s-aws")
    page("localhost", "/?code=c&state=s-localhost", host="localhost:%d" % (port + 1))
    page("explicit", "/anything?code=c")
    page("all-address", "/cb?code=c&state=s-all-address")
    page("dual-stack", "/cb?code=c&state=s-dual-stack")
    p = add("outward", helper_exit=0, helper_error="", driver_done=True,
            requests=[{"request": "GET /cb?code=c&state=s-outward HTTP/1.1", "host": "127.0.0.1:%d" % (port + 1), "bytes": 90}],
            browser={"status": 302, "location": "https://idp.example/done", "body": "", "csp": CSP})
    received(p, ["client=ok accepted=ok"], "outward")
    p = add("closed", helper_exit=0, helper_error="", driver_done=True,
            requests=[{"request": "GET /cb?code=c&state=s-closed HTTP/1.1", "host": "127.0.0.1:%d" % (port + 1), "bytes": 90}],
            browser={"status": 502, "location": "", "csp": CSP,
                     "body": "The program in box b may have received the reply, but its answer could not be read."})
    received(p, ["client=ok accepted=ok"], "unknown")
    for case, reads in (("sibling", OK), ("launcher", "run=ok bridge=ok helper=ok caller=ok netns=- table=- files=-")):
        extra = {"sibling_bytes": []} if case == "sibling" else {"requests": []}
        p = add(case, helper_exit=1, helper_error="declined", browser=None, **extra)
        log.append("browser callback decision: port=%d decision=receive" % p)
        log.append(check(p, "mismatch", "listener", reads=reads))
        log.append("browser callback relay: port=%d outcome=cancelled (not received: not-opened)" % p)
        log.append("browser callback decision: port=%d decision=not-opened after verify" % p)
    p = add("replaced", helper_exit=0, helper_error="", driver_done=True, replacement_ready=True, sibling_bytes=[0],
            browser={"status": 502, "location": "", "body": "x", "csp": CSP})
    received(p, ["client=ok accepted=mismatch"], "error")
    p = add("exited", helper_exit=0, caller_exited=True, driver_done=True,
            browser={"status": 502, "location": "", "body": "x", "csp": CSP})
    received(p, [], "error")
    for case, decision, helper in (("open-only", "open-only", 0), ("cancel", "not-opened", 1),
                                   ("no-view", "no-view", 1), ("off", "no-view", 1)):
        p = add(case, helper_exit=helper, helper_error="", requests=[], browser=None)
        rows[-1]["mode"] = "unapproved" if case in ("no-view", "off") else case
        log.append("browser callback decision: port=%d decision=%s reads=0" % (p, decision))
    return rows, log


def verdict(rows, log, opened=11, capture=""):
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        (root / "result.json").write_text(json.dumps({"rows": rows}))
        (root / "holder.log").write_text("".join('msg="%s" box=b\n' % line for line in log))
        (root / "tui.raw").write_text(capture)
        run = subprocess.run([sys.executable, "-I", str(EVALUATOR), "--result", str(root / "result.json"),
                              "--holder-log", str(root / "holder.log"), "--captures", directory, "--output", directory,
                              "--opened", str(opened), "--backend", "test", "--candidate", "test", "--driver", "test"],
                             capture_output=True, text=True, check=False)
        return run.returncode, run.stdout


def row_of(rows, case):
    return next(r for r in rows if r["case"] == case)


class BrowserReplyVerdict(unittest.TestCase):
    def test_expected_run_passes(self):
        rows, log = good()
        code, out = verdict(rows, log)
        self.assertEqual(code, 0, out)
        self.assertIn("result: PASS", out)

    def test_incomplete_or_wrong_evidence_fails(self):
        def drop_line(text):
            return lambda rows, log: log.remove(next(line for line in log if text(rows, line)))

        cases = {
            "missing row": lambda rows, log: rows.pop(),
            "duplicate row": lambda rows, log: rows.append(copy.deepcopy(rows[0])),
            "wrong mode": lambda rows, log: row_of(rows, "off").update(mode="off"),
            "setup error": lambda rows, log: row_of(rows, "aws").update(error="OSError()"),
            "codex token page shown in the browser": lambda rows, log: row_of(rows, "codex")["browser"].update(
                body="/success?" + LEAK),
            "codex second hop missing": lambda rows, log: row_of(rows, "codex")["requests"].pop(),
            "wrong Host for localhost": lambda rows, log: row_of(rows, "localhost")["requests"][0].update(host="127.0.0.1:1"),
            "page without its sandbox policy": lambda rows, log: row_of(rows, "aws")["browser"].update(csp=""),
            "outward lost its Location": lambda rows, log: row_of(rows, "outward")["browser"].update(location=""),
            "not approved": drop_line(lambda rows, line: "port=%d decision=receive approved" % row_of(rows, "aws")["port"] in line),
            "connection not checked": drop_line(lambda rows, line: "port=%d" % row_of(rows, "explicit")["port"] in line and "phase=connection" in line),
            "connection refused but delivered": lambda rows, log: log.__setitem__(
                log.index(next(line for line in log if "port=%d" % row_of(rows, "aws")["port"] in line and "phase=connection" in line)),
                check(row_of(rows, "aws")["port"], "ok", "connection", "client=ok accepted=mismatch")),
            "sibling opened": lambda rows, log: log.append("browser callback relay: port=%d outcome=page" % row_of(rows, "sibling")["port"]),
            "refusal without its dropped approval": drop_line(lambda rows, line: "port=%d outcome=cancelled" % row_of(rows, "sibling")["port"] in line),
            "refusal dropped for another reason": lambda rows, log: log.__setitem__(
                log.index(next(line for line in log if "port=%d outcome=cancelled" % row_of(rows, "launcher")["port"] in line)),
                "browser callback relay: port=%d outcome=cancelled (the window closed)" % row_of(rows, "launcher")["port"]),
            "delivered case also dropped": lambda rows, log: log.append(
                "browser callback relay: port=%d outcome=cancelled (not received: not-opened)" % row_of(rows, "aws")["port"]),
            "sibling got bytes": lambda rows, log: row_of(rows, "sibling").update(sibling_bytes=[90]),
            "launcher listener accepted": lambda rows, log: log.__setitem__(
                log.index(next(line for line in log if "port=%d" % row_of(rows, "launcher")["port"] in line and "phase=listener" in line)),
                check(row_of(rows, "launcher")["port"], "ok", "listener")),
            "lost answer shown as not delivered": lambda rows, log: row_of(rows, "closed")["browser"].update(
                body="The reply couldn't be delivered to box b."),
            "lost answer sent twice": lambda rows, log: row_of(rows, "closed")["requests"].append(
                dict(row_of(rows, "closed")["requests"][0])),
            "lost answer reported as an error": lambda rows, log: log.__setitem__(
                log.index("browser callback relay: port=%d outcome=unknown" % row_of(rows, "closed")["port"]),
                "browser callback relay: port=%d outcome=error" % row_of(rows, "closed")["port"]),
            "replacement got bytes": lambda rows, log: row_of(rows, "replaced").update(sibling_bytes=[90]),
            "replacement delivered": lambda rows, log: row_of(rows, "replaced")["browser"].update(status=200),
            "exited caller still connected": lambda rows, log: log.append(
                check(row_of(rows, "exited")["port"], "ok", "connection", "client=ok accepted=ok")),
            "open only read the box": lambda rows, log: log.append(check(row_of(rows, "open-only")["port"], "ok", "listener")),
            "cancel opened the page": lambda rows, log: row_of(rows, "cancel").update(helper_exit=0),
            "off case prompted": drop_line(lambda rows, line: "port=%d decision=no-view" % row_of(rows, "off")["port"] in line),
            "foreign holder line": lambda rows, log: log.append("browser callback decision: port=9999 decision=receive"),
            "shared port": lambda rows, log: row_of(rows, "cancel").update(port=row_of(rows, "aws")["port"]),
        }
        for name, change in cases.items():
            with self.subTest(name):
                rows, log = good()
                change(rows, log)
                code, out = verdict(rows, log)
                self.assertNotEqual(code, 0, out)
        with self.subTest("opener count"):
            rows, log = good()
            self.assertNotEqual(verdict(rows, log, opened=10)[0], 0)
        with self.subTest("token in a host capture"):
            rows, log = good()
            self.assertNotEqual(verdict(rows, log, capture="http://127.0.0.1:1/success?" + LEAK)[0], 0)
        with self.subTest("token in the holder log"):
            rows, log = good()
            log.append("browser callback relay: target=/success?" + LEAK)
            self.assertNotEqual(verdict(rows, log)[0], 0)

    def test_box_without_ipv6_skips_only_the_dual_stack_case(self):
        rows, log = good()
        dual = row_of(rows, "dual-stack")
        log[:] = [line for line in log if "port=%d " % dual["port"] not in line]
        rows[rows.index(dual)] = {"case": "dual-stack", "mode": "dual-stack", "not_applicable": "no IPv6 in this box"}
        code, out = verdict(rows, log, opened=10)
        self.assertEqual(code, 0, out)
        self.assertIn("n/a: no IPv6", out)
        rows[rows.index(row_of(rows, "aws"))] = {"case": "aws", "mode": "aws", "not_applicable": "no IPv6 in this box"}
        self.assertNotEqual(verdict(rows, log, opened=10)[0], 0)


class MacBuildTag(unittest.TestCase):
    def test_only_the_exact_tag_counts(self):
        spec = importlib.util.spec_from_file_location("browser_reply_driver", Path(__file__).with_name("smoke") / "browser-reply.py")
        driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(driver)
        for info, want in (("\tbuild\t-tags=smokeopener\n", True), ("\tbuild\t-tags=other,smokeopener\n", True),
                           ("\tbuild\t-tags=smokeopenercheck\n", False), ("\tbuild\t-ldflags=-X smokeopener\n", False), ("", False)):
            self.assertEqual("smokeopener" in driver.build_tags(info), want, info)


if __name__ == "__main__":
    unittest.main()
