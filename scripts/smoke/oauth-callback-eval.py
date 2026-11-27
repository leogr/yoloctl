#!/usr/bin/env python3
"""Evaluate the option C proof: holder reads from the VM, only after Receive.

Joins the in-box stand-in's rows with the holder's decision and check lines.
The verdict needs every case exactly once, exactly one decision line per
port, one listener and one connection line for each Receive case, none for
the others, and the specific expected result in each row; anything missing,
repeated, foreign or merely an error fails and is listed. Synthetic data.
"""
import argparse
import json
from pathlib import Path
import re
import sys

CASES = ("main", "sibling", "launcher", "replaced", "exited", "all-address", "dual-stack", "open-only", "cancel",
         "no-view", "off")
RECEIVE = CASES[:7]
DECISION = re.compile(r"browser callback decision: port=(\d+) decision=([a-z-]+)( reads=0)?")
CHECK = re.compile(r"browser callback check: port=(\d+) (.*?) phase=(listener|connection)")
READS = ("run", "bridge", "helper", "caller", "netns", "table", "files")
OK_READS = {k: "ok" for k in READS}


# The stand-in's own mode for each case: no-view and off both run the same
# unapproved request, in different host states.
MODES = {"no-view": "unapproved", "off": "unapproved"}


def expectations(case):
    """(listener fields, connection fields, row conditions) for a Receive case."""
    if case in ("main", "all-address", "dual-stack"):
        return dict(OK_READS, listen="ok"), {"client": "ok", "accepted": "ok"}, {"verdict": "ok"}
    if case == "sibling":
        return dict(OK_READS, listen="mismatch"), {"client": "ok", "accepted": "mismatch"}, {}
    if case == "launcher":
        return {"caller": "ok", "listen": "mismatch"}, {}, {}  # and accepted not ok
    if case == "replaced":
        return dict(OK_READS, listen="ok"), {"client": "ok", "accepted": "mismatch"}, {"replacement_ready": True}
    return dict(OK_READS, listen="ok"), {"accepted": "gone"}, {"caller_exited": True}


def main():
    parser = argparse.ArgumentParser()
    for name in ("result", "holder-log", "output", "backend", "candidate", "driver"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--kernel", default="unknown")
    parser.add_argument("--opened", type=int, required=True)
    args = parser.parse_args()

    rows = json.loads(Path(args.result).read_text())["rows"]
    decisions, checks = {}, {}
    for line in Path(args.holder_log).read_text(errors="replace").splitlines():
        if m := DECISION.search(line):
            decisions.setdefault(int(m.group(1)), []).append((m.group(2), bool(m.group(3))))
        elif m := CHECK.search(line):
            fields = dict(kv.split("=", 1) for kv in m.group(2).split() if "=" in kv)
            checks.setdefault((int(m.group(1)), m.group(3)), []).append(fields)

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
    for port in set(decisions) | {p for p, _ in checks}:
        if port not in ports:
            problems.append("holder lines for port %d belong to no case" % port)
    expected_opened = len(RECEIVE) - len(skipped) + 1  # Receive cases run and Open only
    if args.opened != expected_opened:
        problems.append("the stand-in opener ran %d times, expected %d" % (args.opened, expected_opened))

    table = ["| Case | decision | run bridge helper caller netns table files | listen | client | accepted | start | NSpid levels | bytes | expected |",
             "|---|---|---|---|---|---|---|---|---|---|"]
    vm_reads = {}
    for row in rows:
        case, port = row.get("case"), row.get("port")
        if case in skipped:
            table.append("| %s | n/a: %s | - | - | - | - | - | - | - | n/a |" % (case, row["not_applicable"]))
            continue
        decided = decisions.get(port, [])
        listener = checks.get((port, "listener"), [])
        connection = checks.get((port, "connection"), [])
        exits = isinstance(row.get("helper_exit"), int) and isinstance(row.get("proceed_exit"), int)
        ok = exits and len(decided) == 1 and row.get("bytes") == 0
        if case in RECEIVE:
            want_l, want_c, want_row = expectations(case)
            ok = ok and decided[0][0] == "receive" and len(listener) == 1 and len(connection) == 1
            if ok:
                l, c = listener[0], connection[0]
                ok = all(l.get(k) == v for k, v in want_l.items()) and \
                     all(c.get(k) == v for k, v in want_c.items()) and \
                     all(row.get(k) == v for k, v in want_row.items()) and row.get("proceed_exit") == 0 and \
                     row.get("helper_exit") == 0 and l.get("start") == "match" and \
                     row.get("verdict") is not None and row.get("verdict") == c.get("accepted")  # both ends agree
                if case == "launcher":
                    # An explicit negative result on both ends, never a
                    # missing one.
                    ok = ok and c.get("accepted") not in (None, "", "-", "ok") and \
                        row.get("verdict") not in (None, "", "ok")
        else:
            want = "open-only" if case == "open-only" else "not-opened" if case == "cancel" else "no-view"
            ok = ok and decided[0] == (want, True) and not listener and not connection and row.get("proceed_exit") != 0
            ok = ok and (row.get("helper_exit") == 0) == (case == "open-only")
        l = listener[0] if len(listener) == 1 else {}
        c = connection[0] if len(connection) == 1 else {}
        if case == "main" and l:
            vm_reads = {"port table": l.get("table"), "open-file names": l.get("files")}
        table.append("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |" % (
            case, ",".join(d for d, _ in decided) or "none", " ".join(l.get(k, "-") for k in READS) if l else "-",
            l.get("listen", "-"), c.get("client", "-"), c.get("accepted", "-"), l.get("start", "-"),
            l.get("nspid_levels", "-"), row.get("bytes"), "yes" if ok else "NO"))
        if not ok:
            problems.append("case %s did not show its expected result" % case)
    passed = not problems
    reads = ", ".join("%s: %s" % (k, "allowed" if v == "ok" else v or "not reached") for k, v in vm_reads.items()) or "not reached"
    header = ["Option C proof: the holder checks a callback port's owner from the VM", "",
              "- backend: " + args.backend, "- candidate: " + args.candidate,
              "- guest kernel: " + args.kernel, "- driver: " + args.driver,
              "- root in the VM read the caller's " + reads,
              "- result: " + ("PASS" if passed else "FAIL")] + ["- problem: " + p for p in problems] + [""]
    text = "\n".join(header + table) + "\n"
    out = Path(args.output)
    (out / "results.md").write_text(text)
    (out / "results.json").write_text(json.dumps({"rows": rows, "problems": problems, "passed": passed,
                                                  "backend": args.backend, "candidate": args.candidate}, indent=1))
    sys.stdout.write(text)
    return 0 if passed else 1


sys.exit(main())
