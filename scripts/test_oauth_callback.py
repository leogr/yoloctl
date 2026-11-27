"""Verdicts of scripts/smoke/oauth-callback-eval.py on synthetic inputs."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

EVALUATOR = Path(__file__).with_name("smoke") / "oauth-callback-eval.py"
OK = "run=ok bridge=ok helper=ok caller=ok netns=ok table=ok files=ok"


def good():
    rows, log = [], []
    receive = {"main": ("listen=ok", "client=ok accepted=ok", {"verdict": "ok"}),
               "sibling": ("listen=mismatch", "client=ok accepted=mismatch", {}),
               "launcher": ("listen=mismatch", "client=ok accepted=gone", {"launcher_exited": True}),
               "replaced": ("listen=ok", "client=ok accepted=mismatch", {"replacement_ready": True}),
               "exited": ("listen=ok", "client=absent accepted=gone", {"caller_exited": True}),
               "all-address": ("listen=ok", "client=ok accepted=ok", {"verdict": "ok"}),
               "dual-stack": ("listen=ok", "client=ok accepted=ok", {"verdict": "ok"})}
    port = 5000
    for case, (listen, connection, extra) in receive.items():
        port += 1
        verdict = connection.split("accepted=")[1]
        rows.append(dict(dict(case=case, mode=case, port=port, bytes=0, helper_exit=0, proceed_exit=0, verdict=verdict), **extra))
        log.append("browser callback decision: port=%d decision=receive" % port)
        log.append("browser callback check: port=%d %s %s client=- accepted=- start=match nspid_levels=2 phase=listener" % (port, OK, listen))
        log.append("browser callback check: port=%d %s %s %s start=match nspid_levels=2 phase=connection" % (port, OK, listen, connection))
    for case, decision, helper in (("open-only", "open-only", 0), ("cancel", "not-opened", 1),
                                   ("no-view", "no-view", 1), ("off", "no-view", 1)):
        port += 1
        rows.append(dict(case=case, mode="unapproved" if case in ("no-view", "off") else case, port=port, bytes=0,
                         helper_exit=helper, proceed_exit=1))
        log.append("browser callback decision: port=%d decision=%s reads=0" % (port, decision))
    return rows, log


def verdict(rows, log, opened=8):
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        (root / "result.json").write_text(json.dumps({"rows": rows}))
        (root / "holder.log").write_text("".join('msg="%s" box=b\n' % line for line in log))
        run = subprocess.run([sys.executable, "-I", str(EVALUATOR), "--result", str(root / "result.json"),
                              "--holder-log", str(root / "holder.log"), "--output", directory, "--opened", str(opened),
                              "--backend", "test", "--candidate", "test", "--driver", "test"],
                             capture_output=True, text=True, check=False)
        return run.returncode, run.stdout


class OptionCProofVerdict(unittest.TestCase):
    def test_expected_run_passes(self):
        rows, log = good()
        code, out = verdict(rows, log)
        self.assertEqual(code, 0, out)
        self.assertIn("port table: allowed, open-file names: allowed", out)

    def test_incomplete_or_wrong_evidence_fails(self):
        def mutate(fn):
            rows, log = good()
            fn(rows, log)
            return rows, log
        cases = {
            "no rows": ([], []),
            "main missing": mutate(lambda r, l: r.pop(0)),
            "main refused": mutate(lambda r, l: l.__setitem__(1, l[1].replace("table=ok", "table=refused"))),
            "read after open only": mutate(lambda r, l: l.append(
                "browser callback check: port=5008 %s listen=ok client=- accepted=- start=match nspid_levels=2 phase=listener" % OK)),
            "decision repeated": mutate(lambda r, l: l.append(l[0])),
            "foreign port": mutate(lambda r, l: l.append("browser callback decision: port=6000 decision=receive")),
            "exit not confirmed": mutate(lambda r, l: r[4].__setitem__("caller_exited", False)),
            "generic error on exit": mutate(lambda r, l: l.__setitem__(14, l[14].replace("accepted=gone", "accepted=error"))),
            "bytes received": mutate(lambda r, l: r[0].__setitem__("bytes", 5)),
            "cancel opened the page": mutate(lambda r, l: r[8].__setitem__("helper_exit", 0)),
            "start times differ": mutate(lambda r, l: l.__setitem__(1, l[1].replace("start=match", "start=differ"))),
            "launcher accepted": mutate(lambda r, l: (l.__setitem__(8, l[8].replace("accepted=gone", "accepted=ok")),
                                                      r[2].__setitem__("verdict", "ok"))),
            "replaced: ends disagree": mutate(lambda r, l: r[3].__setitem__("verdict", "ok")),
            "off without its exit status": mutate(lambda r, l: r[10].pop("proceed_exit")),
            "extra row": mutate(lambda r, l: r.append(dict(r[0], case="unexpected-11"))),
            "wrong mode": mutate(lambda r, l: r[0].__setitem__("mode", "sibling")),
            "launcher results missing": mutate(lambda r, l: (l.__setitem__(8, l[8].replace(" accepted=gone", "")),
                                                             r[2].pop("verdict"))),
            "launcher inconclusive both ends": mutate(lambda r, l: (l.__setitem__(8, l[8].replace("accepted=gone", "accepted=inconclusive")),
                                                                    r[2].__setitem__("verdict", "inconclusive"))),
            "launcher timeout both ends": mutate(lambda r, l: (l.__setitem__(8, l[8].replace("accepted=gone", "accepted=timeout")),
                                                               r[2].__setitem__("verdict", "timeout"))),
            "launcher unknown both ends": mutate(lambda r, l: (l.__setitem__(8, l[8].replace("accepted=gone", "accepted=whatever")),
                                                               r[2].__setitem__("verdict", "whatever"))),
            "setup error": mutate(lambda r, l: r.__setitem__(6, {"case": "dual-stack", "mode": "dual-stack",
                                                                  "error": "OSError(24, 'Too many open files')"})),
            "dual-stack never accepted": mutate(lambda r, l: l.__setitem__(20, l[20].replace("accepted=ok", "accepted=timeout"))),
        }
        for name, (rows, log) in cases.items():
            with self.subTest(name):
                code, out = verdict(rows, log)
                self.assertEqual(code, 1, out)
                self.assertIn("result: FAIL", out)
        rows, log = good()
        code, out = verdict(rows, log, opened=9)
        self.assertEqual(code, 1, out)

    def test_box_without_ipv6_skips_only_the_dual_stack_case(self):
        rows, log = good()
        rows[6] = {"case": "dual-stack", "mode": "dual-stack", "not_applicable": "no IPv6 in this box"}
        del log[18:21]
        code, out = verdict(rows, log, opened=7)
        self.assertEqual(code, 0, out)
        self.assertIn("n/a: no IPv6 in this box", out)
        # Only that case may be skipped.
        rows[0] = {"case": "main", "mode": "main", "not_applicable": "no IPv6 in this box"}
        del log[0:3]
        code, out = verdict(rows, log, opened=6)
        self.assertEqual(code, 1, out)


if __name__ == "__main__":
    unittest.main()
