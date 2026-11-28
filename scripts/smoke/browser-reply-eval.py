#!/usr/bin/env python3
"""Evaluate the browser reply relay run (scripts/smoke/browser-reply.sh).

Joins the in-box stand-in's rows (with the driver's browser results) and the
holder's decision, check and relay lines. Every case must appear once with
its exact expected result; anything missing, repeated, foreign or merely an
error fails and is listed. Synthetic data only.
"""
import argparse
import json
from pathlib import Path
import re
import sys

# Codex's local success redirect, ID token included: it may reach only the
# program in the box, never the host.
LEAK = "id_token=SYNTH_ID_TOKEN_7f3a"
CASES = ("codex", "aws", "localhost", "explicit", "all-address", "dual-stack", "outward", "closed", "sibling", "launcher",
         "replaced", "exited", "open-only", "cancel", "no-view", "off")
# The stand-in's own mode for each case: no-view and off both run the same
# unapproved request, in different host states.
MODES = {"no-view": "unapproved", "off": "unapproved"}
DECISION = re.compile(r"browser callback decision: port=(\d+) decision=([a-z-]+)( reads=0| approved| after verify)?")
CHECK = re.compile(r"browser callback check: port=(\d+) (.*?) phase=(listener|connection)")
RELAY = re.compile(r"browser callback relay: port=(\d+) outcome=([a-z-]+)(?: \(([^)]*)\))?")
# Receive keeps a tentative approval while the program is checked; a refusal
# drops it, and the holder records that drop once.
DROPPED = "cancelled (not received: not-opened)"
READS = ("run", "bridge", "helper", "caller", "netns", "table", "files")
OK_READS = {k: "ok" for k in READS}
RECEIVED = [("receive", ""), ("receive", " approved")]
REFUSED = [("receive", ""), ("not-opened", " after verify")]


def request(path, host):
    return {"request": "GET %s HTTP/1.1" % path, "host": host}


def delivered(case, port):
    """(relay outcome, browser answer, requests the program got) for a case
    whose reply reaches the program."""
    here = "127.0.0.1:%d" % port
    if case == "codex":
        # The program's absolute redirect to its own /success page is
        # followed in the box; the browser sees only the final page.
        return "page", (200, "codex done"), [request("/auth/callback?code=c&state=s-codex", here),
                                             request("/success?" + LEAK + "&needs_setup=false", here)]
    if case == "outward":
        return "outward", (302, "https://idp.example/done"), [request("/cb?code=c&state=s-outward", here)]
    target = {"aws": "/oauth/callback?code=c&state=s-aws", "localhost": "/?code=c&state=s-localhost",
              "explicit": "/anything?code=c"}.get(case, "/cb?code=c&state=s-" + case)
    host = "localhost:%d" % port if case == "localhost" else here
    return "page", (200, case + " done"), [request(target, host)]


def judge(row, decided, listener, connections, relays):
    case = row.get("case")
    b = row.get("browser") or {}
    got = [{"request": r.get("request"), "host": r.get("host")} for r in row.get("requests", [])]
    if "error" in row or not isinstance(row.get("helper_exit"), int):
        return False
    one = listener[0] if len(listener) == 1 else {}
    if case in ("codex", "aws", "localhost", "explicit", "all-address", "dual-stack", "outward"):
        outcome, (status, answer), want = delivered(case, row.get("port"))
        ok = decided == RECEIVED and len(listener) == 1 and all(one.get(k) == "ok" for k in READS)
        ok = ok and one.get("listen") == "ok" and one.get("start") == "match"
        ok = ok and len(connections) == len(want) and all(c.get("client") == "ok" and c.get("accepted") == "ok" for c in connections)
        ok = ok and relays == [outcome] and got == want and b.get("status") == status
        if status == 200:
            ok = ok and b.get("body") == answer and b.get("csp", "").startswith("sandbox")
        else:
            ok = ok and b.get("location") == answer
        return ok and row.get("helper_exit") == 0 and row.get("driver_done") is True
    if case in ("sibling", "launcher"):
        # Refused at Receive: the page is never opened, nothing connects, and
        # the tentative approval is dropped once.
        want_l = dict(OK_READS, listen="mismatch") if case == "sibling" else {"caller": "ok", "listen": "mismatch"}
        ok = decided == REFUSED and len(listener) == 1 and all(one.get(k) == v for k, v in want_l.items())
        ok = ok and not connections and relays == [DROPPED] and row.get("helper_exit") != 0 and not b
        if case == "sibling":
            return ok and row.get("sibling_bytes") == []
        return ok and got == []
    if case == "closed":
        # The program read the one request and closed: never shown as not
        # delivered, and never sent again.
        ok = decided == RECEIVED and len(listener) == 1 and all(one.get(k) == "ok" for k in READS) and one.get("listen") == "ok"
        ok = ok and len(connections) == 1 and connections[0].get("accepted") == "ok" and relays == ["unknown"]
        ok = ok and b.get("status") == 502 and "may have received the reply" in b.get("body", "") and "couldn't be delivered" not in b.get("body", "")
        return ok and got == [request("/cb?code=c&state=s-closed", "127.0.0.1:%d" % row.get("port"))] and row.get("helper_exit") == 0
    if case == "replaced":
        # Checked at Receive; another process took the port before the
        # reply: the connection is refused before a byte is written.
        ok = decided == RECEIVED and len(listener) == 1 and all(one.get(k) == "ok" for k in READS) and one.get("listen") == "ok"
        ok = ok and len(connections) == 1 and connections[0].get("client") == "ok" and connections[0].get("accepted") == "mismatch"
        return ok and relays == ["error"] and b.get("status") == 502 and row.get("sibling_bytes") == [0] and \
            row.get("replacement_ready") is True and row.get("helper_exit") == 0
    if case == "exited":
        ok = decided == RECEIVED and len(listener) == 1 and all(one.get(k) == "ok" for k in READS) and one.get("listen") == "ok"
        return ok and not connections and relays == ["error"] and b.get("status") == 502 and row.get("caller_exited") is True
    want = {"open-only": "open-only", "cancel": "not-opened"}.get(case, "no-view")
    ok = decided == [(want, " reads=0")] and not listener and not connections and not relays and got == []
    return ok and (row.get("helper_exit") == 0) == (case == "open-only")


def main():
    parser = argparse.ArgumentParser()
    for name in ("result", "holder-log", "output", "backend", "candidate", "driver", "captures"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--kernel", default="unknown")
    parser.add_argument("--opened", type=int, required=True)
    args = parser.parse_args()

    rows = json.loads(Path(args.result).read_text())["rows"]
    holder = Path(args.holder_log).read_text(errors="replace")
    decisions, checks, relays = {}, {}, {}
    for line in holder.splitlines():
        if m := DECISION.search(line):
            decisions.setdefault(int(m.group(1)), []).append((m.group(2), m.group(3) or ""))
        elif m := CHECK.search(line):
            fields = dict(kv.split("=", 1) for kv in m.group(2).split() if "=" in kv)
            checks.setdefault((int(m.group(1)), m.group(3)), []).append(fields)
        elif m := RELAY.search(line):
            relays.setdefault(int(m.group(1)), []).append(m.group(2) + (" (%s)" % m.group(3) if m.group(3) else ""))

    problems = []
    cases = [r.get("case") for r in rows]
    if len(rows) != len(CASES) or sorted(cases) != sorted(CASES):
        problems.append("%d rows %s, expected one each of %s" % (len(rows), cases, list(CASES)))
    for r in rows:
        if r.get("mode") != MODES.get(r.get("case"), r.get("case")):
            problems.append("case %s ran mode %s" % (r.get("case"), r.get("mode")))
    skipped = {r.get("case") for r in rows if r.get("not_applicable")} & {"dual-stack"}
    ports = [r.get("port") for r in rows if r.get("case") not in skipped]
    if len(set(ports)) != len(ports):
        problems.append("cases share a port")
    for port in set(decisions) | {p for p, _ in checks} | set(relays):
        if port not in ports:
            problems.append("holder lines for port %d belong to no case" % port)
    # Opened: the seven delivered cases, closed, replaced, exited and Open only.
    expected_opened = 11 - len(skipped)
    if args.opened != expected_opened:
        problems.append("the stand-in opener ran %d times, expected %d" % (args.opened, expected_opened))
    shown = [p for p in sorted(Path(args.captures).glob("*.raw")) if LEAK in p.read_text(errors="replace")]
    if LEAK in holder or shown or any(LEAK in json.dumps(r.get("browser") or {}) for r in rows):
        problems.append("Codex's local success address reached the host (%s)" % (", ".join(p.name for p in shown) or "holder log or browser"))

    table = ["| Case | decision | listener | connections | relay | browser | program got | expected |",
             "|---|---|---|---|---|---|---|---|"]
    for row in rows:
        case, port = row.get("case"), row.get("port")
        if case in skipped:
            table.append("| %s | n/a: %s | - | - | - | - | - | n/a |" % (case, row["not_applicable"]))
            continue
        decided = decisions.get(port, [])
        listener = checks.get((port, "listener"), [])
        connections = checks.get((port, "connection"), [])
        relayed = relays.get(port, [])
        ok = judge(row, decided, listener, connections, relayed)
        if not ok:
            problems.append("case %s did not show its expected result" % case)
        b = row.get("browser") or {}
        table.append("| %s | %s | %s | %s | %s | %s | %d | %s |" % (
            case, ",".join(d + s for d, s in decided) or "none", listener[0].get("listen", "-") if listener else "-",
            " ".join(c.get("accepted", "-") for c in connections) or "-", ",".join(relayed) or "-",
            b.get("status", "-"), len(row.get("requests", [])), "yes" if ok else "NO"))
    passed = not problems
    header = ["Browser reply relay: the reply reaches only the program that opened the page", "",
              "- backend: " + args.backend, "- candidate: " + args.candidate,
              "- guest kernel: " + args.kernel, "- driver: " + args.driver,
              "- result: " + ("PASS" if passed else "FAIL")] + ["- problem: " + p for p in problems] + [""]
    text = "\n".join(header + table) + "\n"
    out = Path(args.output)
    (out / "results.md").write_text(text)
    (out / "results.json").write_text(json.dumps({"rows": rows, "problems": problems, "passed": passed,
                                                  "backend": args.backend, "candidate": args.candidate}, indent=1))
    sys.stdout.write(text)
    return 0 if passed else 1


sys.exit(main())
