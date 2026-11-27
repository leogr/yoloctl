"""Verdicts of scripts/smoke/oauth-callback.py on synthetic inputs."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

EVALUATOR = Path(__file__).with_name("smoke") / "oauth-callback.py"

ROWS = [
    {"mode": "main", "fixture": 40, "child": 41, "port": 5001, "bytes": 0},
    {"mode": "sibling", "fixture": 40, "child": 43, "port": 5002, "bytes": 0},
    {"mode": "launcher", "fixture": 40, "child": 44, "port": 5003, "bytes": 0},
]
REPORTS = [
    "browser caller check: port=5001 peer=41 parent=40 listen=ok accepted=ok",
    "browser caller check: port=5002 peer=43 parent=40 listen=mismatch accepted=mismatch",
    "browser caller check: port=5003 peer=45 parent=44 listen=mismatch accepted=gone",
]


def verdict(rows, reports):
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        (root / "result.json").write_text(json.dumps({"rows": rows}))
        (root / "holder.log").write_text("".join('msg="%s"\n' % line for line in reports))
        run = subprocess.run([sys.executable, "-I", str(EVALUATOR), "--result", str(root / "result.json"),
                              "--holder-log", str(root / "holder.log"), "--output", directory,
                              "--backend", "test", "--candidate", "test", "--driver", "test"],
                             capture_output=True, text=True, check=False)
        return run.returncode, run.stdout


class OAuthCallbackVerdict(unittest.TestCase):
    def test_expected_rows_pass(self):
        code, out = verdict(ROWS, REPORTS)
        self.assertEqual(code, 0, out)
        self.assertIn("result: PASS", out)

    def test_incomplete_or_ambiguous_evidence_fails(self):
        cases = {
            "no rows": ([], []),
            "main missing": (ROWS[1:], REPORTS[1:]),
            "main report missing": (ROWS, REPORTS[1:]),
            "refusal then a later positive": (ROWS, [REPORTS[0].replace("listen=ok accepted=ok", "listen=refused accepted=refused")] + REPORTS),
            "report for no row": (ROWS, REPORTS + ["browser caller check: port=5009 peer=1 parent=1 listen=ok accepted=ok"]),
            "row repeated": (ROWS + [ROWS[0]], REPORTS),
            "bytes received": ([dict(ROWS[0], bytes=3)] + ROWS[1:], REPORTS),
            "main refused": (ROWS, [REPORTS[0].replace("listen=ok accepted=ok", "listen=refused accepted=refused")] + REPORTS[1:]),
        }
        for name, (rows, reports) in cases.items():
            with self.subTest(name):
                code, out = verdict(rows, reports)
                self.assertEqual(code, 1, out)
                self.assertIn("result: FAIL", out)


if __name__ == "__main__":
    unittest.main()
