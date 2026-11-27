#!/usr/bin/env python3
"""Evaluate the sign-in callback ownership check (design step 0).

Joins the in-box fixture's own identities with the holder's caller-check log
lines and records the four observations separately per row. Synthetic data
only: no real authorization URL is involved or captured.
"""
import argparse
import json
from pathlib import Path
import re
import sys

MODES = ("main", "sibling", "launcher")
LINE = re.compile(r"browser caller check: port=(\d+) peer=(\d+) parent=(\d+) listen=(\w+) accepted=(\w+)")


def checks(row, seen):
    """Observation values for one row and whether they match its expectation."""
    if seen is None:
        return {"peer": "no report", "parent": "no report", "listen": "no report", "accepted": "no report"}, False
    peer, parent, listen, accepted = seen
    values = {
        "peer": "n/a (helper under sh)" if row["mode"] == "launcher" else "ok" if peer == row["child"] else "mismatch (%d)" % peer,
        "parent": ("ok" if parent == row["fixture"] else "mismatch (%d)" % parent) if row["mode"] != "launcher"
        else ("launcher" if parent == row["child"] else "other (%d)" % parent),
        "listen": listen,
        "accepted": accepted,
    }
    if row["mode"] == "main":
        expected = values["peer"] == values["parent"] == listen == accepted == "ok"
    elif row["mode"] == "sibling":
        expected = values["peer"] == values["parent"] == "ok" and listen == accepted == "mismatch"
    else:
        expected = values["parent"] == "launcher" and listen == "mismatch" and accepted != "ok"
    return values, expected and row["bytes"] == 0


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--result", required=True)
    parser.add_argument("--holder-log", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--backend", required=True)
    parser.add_argument("--candidate", required=True)
    parser.add_argument("--kernel", default="unknown")
    parser.add_argument("--driver", required=True)
    args = parser.parse_args()

    rows = json.loads(Path(args.result).read_text())["rows"]
    reports = {}
    for line in Path(args.holder_log).read_text(errors="replace").splitlines():
        match = LINE.search(line)
        if match:
            port, peer, parent = (int(match.group(i)) for i in (1, 2, 3))
            reports.setdefault(port, []).append((peer, parent, match.group(4), match.group(5)))
    # The verdict needs exactly the three expected rows, each with its own port
    # and exactly one report; a missing, repeated or extra row or report fails.
    problems = []
    modes = [row.get("mode") for row in rows]
    if sorted(modes) != sorted(MODES):
        problems.append("rows %s, expected one each of %s" % (modes, list(MODES)))
    ports = [row.get("port") for row in rows]
    if len(set(ports)) != len(ports):
        problems.append("rows share a port")
    for port, seen in sorted(reports.items()):
        if port not in ports:
            problems.append("report for port %d belongs to no row" % port)
        elif len(seen) != 1:
            problems.append("%d reports for port %d" % (len(seen), port))

    table = ["| Row | 1 peer = helper | 2 parent = caller | 3 caller holds listener | 4 caller holds accepted connection | bytes at receiver | expected |",
             "|---|---|---|---|---|---|---|"]
    passed = not problems
    for row in rows:
        seen = reports.get(row["port"], [])
        values, ok = checks(row, seen[0] if len(seen) == 1 else None)
        passed = passed and ok
        table.append("| %s | %s | %s | %s | %s | %s | %s |" % (
            row["mode"], values["peer"], values["parent"], values["listen"], values["accepted"],
            row["bytes"], "yes" if ok else "NO"))
    header = ["Sign-in callback ownership check (step 0)", "",
              "- backend: " + args.backend, "- candidate: " + args.candidate,
              "- guest kernel: " + args.kernel, "- driver: " + args.driver,
              "- expected: main all ok; sibling listener and accepted mismatch; launcher parent is sh, listener mismatch; zero bytes everywhere",
              "- result: " + ("PASS" if passed else "FAIL")] + ["- problem: " + p for p in problems] + [""]
    text = "\n".join(header + table) + "\n"
    out = Path(args.output)
    (out / "results.md").write_text(text)
    (out / "results.json").write_text(json.dumps({"rows": rows, "reports": {str(k): v for k, v in reports.items()}, "problems": problems,
                                                  "backend": args.backend, "candidate": args.candidate,
                                                  "kernel": args.kernel, "driver": args.driver, "passed": passed}, indent=1))
    sys.stdout.write(text)
    return 0 if passed else 1


sys.exit(main())
