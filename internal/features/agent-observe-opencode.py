"""Read one OpenCode prompt envelope and use the shared observation writer."""
import json
import os
import re
from runpy import run_path
import sys
import time


OPENCODE_SESSION = re.compile(r'ses_[0-9a-f]{12}[0-9A-Za-z]{14}')
OPENCODE_PROMPT = re.compile(r'msg_[0-9a-f]{12}[0-9A-Za-z]{14}')
OPENCODE_EVENTS = ('opencode_candidate', 'opencode_foreground')


def main():
    started = time.monotonic()
    shared = run_path(os.path.join(os.path.dirname(__file__), 'agent-observe.py'))
    gen = shared['generation']()
    if gen is None:
        return 0
    try:
        raw = sys.stdin.buffer.read(1025)
        if len(raw) > 1024:
            return 0
        payload = json.loads(raw)
    except (ValueError, OSError):
        return 0
    if not isinstance(payload, dict) or set(payload) != {'event', 'session_id', 'prompt_id', 'created'}:
        return 0
    event, session, prompt, created = (payload[key] for key in ('event', 'session_id', 'prompt_id', 'created'))
    if event not in OPENCODE_EVENTS or not isinstance(session, str) or (session and not OPENCODE_SESSION.fullmatch(session)):
        return 0
    if not isinstance(prompt, str) or not OPENCODE_PROMPT.fullmatch(prompt):
        return 0
    if type(created) is not int or not 0 < created <= 253402300799999:
        return 0
    seconds, millis = divmod(created, 1000)
    ts = time.strftime('%Y-%m-%dT%H:%M:%S', time.gmtime(seconds)) + '.%03dZ' % millis
    out = {'v': 1, 'event': event, 'pid': os.getppid(), 'ts': ts, 'session_id': session, 'prompt_id': prompt}
    shared['write'](gen, out, started)
    return 0


if __name__ == '__main__':
    sys.exit(main())
