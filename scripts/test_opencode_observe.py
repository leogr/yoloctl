"""OpenCode's image-local adapter runs with the production isolated interpreter."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


FEATURES = Path(__file__).resolve().parents[1] / 'internal/features'
PROMPT = {
    'event': 'opencode_foreground',
    'session_id': 'ses_0123456789abCdEf0123456789',
    'prompt_id': 'msg_0123456789abCdEf0123456789',
    'created': 1764633600123,
}


class OpenCodeWriterTests(unittest.TestCase):
    def setUp(self):
        fixture = tempfile.TemporaryDirectory()
        self.addCleanup(fixture.cleanup)
        directory = Path(fixture.name)
        self.writer = directory / 'agent-observe-opencode.py'
        shutil.copyfile(FEATURES / self.writer.name, self.writer)
        self.root = directory / 'agent'
        self.generation = self.root / 'gen-3'
        self.generation.mkdir(parents=True, mode=0o700)
        common = FEATURES / 'agent-observe.py'
        (directory / common.name).write_text(
            common.read_text().replace("ROOT = '/run/yoloctl/agent'", f'ROOT = {str(self.root)!r}'))
        self.events = self.generation / 'events.0.jsonl'

    def run_writer(self, payload, generation='3'):
        raw = payload if isinstance(payload, bytes) else json.dumps(payload).encode()
        result = subprocess.run(
            [sys.executable, '-I', '-S', str(self.writer)],
            input=raw, capture_output=True, env={**os.environ, 'YOLOCTL_AGENT_GEN': generation},
            check=True,
        )
        self.assertEqual((result.stdout, result.stderr), (b'', b''))

    def test_writes_only_prompt_evidence(self):
        self.run_writer(PROMPT)
        self.run_writer(dict(PROMPT, session_id='', event='opencode_candidate'))
        a, b = [json.loads(line) for line in self.events.read_text().splitlines()]
        self.assertEqual(set(a), {'v', 'event', 'session_id', 'prompt_id', 'ts', 'pid', 'dur_ms'})
        self.assertEqual((a['event'], a['session_id'], a['prompt_id'], a['ts'], a['pid']), (
            PROMPT['event'], PROMPT['session_id'], PROMPT['prompt_id'], '2025-12-02T00:00:00.123Z', os.getpid(),
        ))
        self.assertEqual((b['event'], b['session_id']), ('opencode_candidate', ''))

    def test_drops_invalid_input_and_absent_generation(self):
        for payload in [
            dict(PROMPT, session_id='imported-id'),
            dict(PROMPT, parts=['must never appear']),
            dict(PROMPT, created=True),
            dict(PROMPT, event='opencode_explicit'),
            dict(PROMPT, event='opencode_delivery'),
            json.dumps(PROMPT).encode().ljust(1025, b' '),
        ]:
            with self.subTest(payload=payload):
                self.run_writer(payload)
        self.run_writer(PROMPT, generation='4')
        self.assertFalse((self.root / 'gen-4').exists())
        self.assertFalse(self.events.exists())
