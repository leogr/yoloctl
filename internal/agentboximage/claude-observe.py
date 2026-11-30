"""Record Claude's permission notices and typed final failures."""
from contextlib import ExitStack
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import stat
import sys
import time

QUESTION = 'AskUserQuestion'
QUESTION_END = ('PermissionDenied', 'PostToolUse', 'PostToolUseFailure')
TURN_END = ('Stop', 'StopFailure', 'SessionEnd')
PROMPT_EVENTS = ('UserPromptSubmit', 'Stop', 'StopFailure', 'Notification')
# Only these documented symbolic codes are needed by the failure profile.
FAILURE_CODES = ('rate_limit', 'authentication_failed', 'oauth_org_not_allowed',
                 'cloud_credential_error', 'server_error')
LAUNCHER = '/usr/local/libexec/yoloctl/agent-observe'
SETTINGS = '/etc/claude-code/managed-settings.d/40-yoloctl-agent.json'


def configure(path):
    settings = json.loads(path.read_text())
    hooks = settings['hooks']
    for event in ('PermissionRequest', *QUESTION_END):
        entry = {'hooks': [{'type': 'command', 'command': LAUNCHER, 'async': True}]}
        if event in QUESTION_END:
            entry['matcher'] = '^AskUserQuestion$'
        group = hooks.setdefault(event, [])
        if entry not in group:
            group.append(entry)
    path.write_text(json.dumps(settings) + '\n')


def prompt_key(writer, payload, out):
    if not isinstance(payload, dict) or 'agent_id' in payload or 'agent_type' in payload:
        return None
    event = payload.get('hook_event_name')
    if event == 'Notification':
        if out is None or out.get('state') != 'waiting_permission':
            return None
    elif event in QUESTION_END:
        if payload.get('tool_name') != QUESTION:
            return None
    elif event not in ('PermissionRequest', *TURN_END):
        return None
    session, prompt = payload.get('session_id'), payload.get('prompt_id')
    if not all(isinstance(value, str) and writer.UUID.fullmatch(value.lower()) for value in (session, prompt)):
        return None
    return hashlib.sha256((session.lower() + '\x00' + prompt.lower()).encode('ascii')).digest()


def correlate(directory, held, key, payload, out):
    # The shared writer opens events.lock write-only. Read the same inode
    # through a second descriptor while its flock is held.
    info = os.fstat(held)
    if not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid() or info.st_nlink != 1:
        return
    fd = os.open('events.lock', os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK, dir_fd=directory)
    try:
        if not os.path.samestat(info, os.fstat(fd)):
            return
        same = os.read(fd, len(key) + 1) == key
    finally:
        os.close(fd)
    event = payload['hook_event_name']
    if event == 'PermissionRequest' and payload.get('tool_name') == QUESTION:
        if not same:
            os.ftruncate(held, 0)
            os.write(held, key)
    elif same:
        if event == 'Notification':
            out['state'] = 'waiting_input'
        else:
            os.ftruncate(held, 0)


def write_correlated(writer, gen, started, key, payload, out):
    with ExitStack() as opened:
        root = os.open(writer.ROOT, writer.DIR_FLAGS)
        opened.callback(os.close, root)
        directory = os.open(f'gen-{gen}', writer.DIR_FLAGS, dir_fd=root)
        opened.callback(os.close, directory)
        held = writer.lock(directory)
        if held is None:
            return
        opened.callback(os.close, held)
        try:
            correlate(directory, held, key, payload, out)
        except OSError:
            pass  # An unavailable marker leaves the ordinary notification state.
        if out is not None:
            out['dur_ms'] = round((time.monotonic() - started) * 1000, 3)
            line = writer.encode(out)
            if line is not None:
                writer.append(directory, line)


def record_prompt(writer, payload, out):
    if out is None or out.get('subagent') or out.get('event') not in PROMPT_EVENTS:
        return
    prompt, session = payload.get('prompt_id'), out.get('session_id')
    if not all(isinstance(value, str) and writer.UUID.fullmatch(value) for value in (prompt, session)):
        return
    out['prompt_id'] = prompt
    code = payload.get('error')
    if out['event'] == 'StopFailure' and code in FAILURE_CODES:
        out['error_code'] = code


def hook(writer, started):
    seconds, nanos = divmod(time.time_ns(), 10 ** 9)
    stamp = time.strftime('%Y-%m-%dT%H:%M:%S', time.gmtime(seconds)) + f'.{nanos:09d}Z'
    gen = writer.generation()
    if gen is None:
        return 0
    try:
        payload = json.loads(sys.stdin.buffer.read(writer.PAYLOAD_BYTES + 1)[:writer.PAYLOAD_BYTES])
    except (ValueError, OSError):
        return 0
    out = writer.record(payload, stamp, os.getppid())
    record_prompt(writer, payload, out)
    key = prompt_key(writer, payload, out)
    if key is not None:
        try:
            write_correlated(writer, gen, started, key, payload, out)
        except OSError:
            pass
    elif out is not None:
        writer.write(gen, out, started)
    return 0


if __name__ == '__main__':
    if sys.argv[1:] == ['--configure']:
        configure(Path(SETTINGS))
    else:
        started = time.monotonic()
        spec = importlib.util.spec_from_file_location('agent_observe', Path(__file__).with_name('agent-observe.py'))
        writer = importlib.util.module_from_spec(spec)
        # The writer is an image input. Its import need not create box files.
        sys.dont_write_bytecode = True
        spec.loader.exec_module(writer)
        sys.exit(hook(writer, started))
