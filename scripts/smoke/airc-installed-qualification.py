#!/usr/bin/env python3
"""Exercise the v0.5.0 chat data migration in a fresh, disposable space."""

import argparse
import errno
import fcntl
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import platform
import pty
import re
import runpy
import shlex
import shutil
import signal
import sqlite3
import struct
import subprocess
import tarfile
import tempfile
import termios
import time
import uuid


REPO = Path(__file__).resolve().parents[2]
RELEASE = 'v0.5.0'
ASSET = 'yoloctl-linux-amd64.tar.gz'
RELEASE_URL = f'https://github.com/leogr/yoloctl/releases/download/{RELEASE}'
RELEASE_SHA256 = '4b675f43a1ed4700e2e8bb96fe5fb2285e05d6f0caa86b06882a8ba48f42da41'
RELEASED_AIRC = {
    # Embedded in v0.5.0's internal/features/airc-source/manifest.json.
    'release': 'v0.1.3',
    'revision': '9a7953bb5e417974ae3a9300bda3853666d341c8',
    'assets': {'amd64': {
        'url': 'https://github.com/leogr/airc/releases/download/v0.1.3/airc-linux-amd64.tar.gz',
        'sha256': '479930c013675092fc9f29d96b1a2ac9f0266b8747355b6165c9347188b494f1',
    }},
}
AIRC_SCHEMAS = {
    'v0.1.3': 4,
    'v0.4.0-rc.2': 7,
    'v0.4.0-rc.3': 8,
    'v0.4.0-rc.4': 10,
    'v0.4.0-rc.5': 10,
    'v0.4.0-rc.6': 11,
    'v0.4.0-rc.9': 12,
}
AIRC_DB = 'airc.sqlite3'
LEGACY_MEMBER = '/run/yoloctl/chat/member'
LEGACY_STORE = '/home/sandbox/.local/state/airc'
MEMBER = '/var/lib/yoloctl/box-data/chat-member'
STORE = '/var/lib/yoloctl/box-data/airc'
BOXES = {'qual-claude': 'claude', 'qual-codex': 'codex'}
HISTORY_CHANNEL = '#qualification'
LIMA_STOPPED_BOX = 'qual-codex'
VM_PROMPT = re.compile(rb'Recreate VM [a-z0-9-]+ now(?: to match this build)?\?')
CHAT_PROMPT = b'Move the chat data and replace the listed containers once?'
PROMPT_END = b'[y/N]:'
ANSI = re.compile(rb'\x1b\[[0-?]*[ -/]*[@-~]')


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def note(message):
    print(message, flush=True)


def output(argv, env=None):
    result = subprocess.run(argv, env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True)
    if result.returncode:
        raise RuntimeError(f'{shlex.join(argv[:3])} exited {result.returncode}\n{result.stderr.strip()}')
    return result.stdout.strip()


def archive_file(archive, name, optional=False):
    matching = [member for member in archive.getmembers() if PurePosixPath(member.name) == name]
    if optional and not matching:
        return None
    require(len(matching) == 1 and matching[0].isfile(), f'archive lacks one regular {name}')
    return archive.extractfile(matching[0])


def room_schema(archive_path, base, scratch):
    # Keep committed WAL pages that the daemon has not checkpointed yet.
    # SQLite rebuilds the shared-memory index next to the private copy.
    with tempfile.TemporaryDirectory(dir=scratch) as private:
        directory = Path(private)
        with tarfile.open(archive_path) as archive:
            for name in (AIRC_DB, AIRC_DB + '-wal'):
                body = archive_file(archive, base / name, optional=(name != AIRC_DB))
                if body is not None:
                    with body, (directory / name).open('wb') as copied:
                        shutil.copyfileobj(body, copied)
        uri = (directory / AIRC_DB).as_uri() + '?mode=ro'
        connection = sqlite3.connect(uri, uri=True)
        try:
            return connection.execute('PRAGMA user_version').fetchone()[0]
        finally:
            connection.close()


def drive_upgrade(argv, env, accept):
    """Answer only the two known prompts, after they actually appear on a PTY."""
    master, slave = pty.openpty()
    process = None
    answered = set()
    pending = b''
    try:
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 36, 200, 0, 0))
        process = subprocess.Popen(argv, env=env, stdin=slave, stdout=slave, stderr=slave, start_new_session=True)
    finally:
        os.close(slave)
        if process is None:
            os.close(master)
    try:
        while True:
            try:
                chunk = os.read(master, 8192)
            except OSError as err:
                if err.errno != errno.EIO:  # Linux PTY EOF after the slave closes.
                    raise
                break
            if not chunk:
                break
            print(chunk.decode('utf-8', 'replace'), end='', flush=True)
            pending += chunk
            while PROMPT_END in pending:
                before, pending = pending.split(PROMPT_END, 1)
                question = ANSI.sub(b'', before).split(b'\n')[-1]
                if CHAT_PROMPT in question:
                    kind, answer = 'chat', b'y\n' if accept else b'n\n'
                elif VM_PROMPT.search(question):
                    kind, answer = 'vm', b'y\n'
                else:
                    raise RuntimeError(f'unexpected upgrade prompt: {question.decode(errors="replace")}')
                require(kind not in answered, f'repeated {kind} consent prompt')
                answered.add(kind)
                os.write(master, answer)
            # Keep the unfinished line, including a prompt split across PTY reads.
            pending = pending.rsplit(b'\n', 1)[-1]
        require(process.wait() == 0, 'space upgrade failed; see its terminal transcript')
        require('chat' in answered, 'upgrade never asked for chat data consent')
        return answered
    finally:
        if process.poll() is None:
            try:
                os.killpg(process.pid, signal.SIGINT)
            except ProcessLookupError:
                pass
            process.wait()
        os.close(master)


class Qualification:
    def __init__(self, root, backend='firecracker'):
        self.root = root
        self.backend = backend
        fixture_id = uuid.uuid4().hex[:8]
        # Lima's host Unix sockets include the config root and instance name.
        self.space = 'dmq' if backend == 'lima' else 'dmq-' + fixture_id
        self.marker = 'installed-qualification-' + fixture_id
        self.home = root / 'y'
        self.bootstrap = self.home / 'spaces' / self.space / 'space.yaml'
        self.env = {name: value for name, value in os.environ.items()
                    if name in {'PATH', 'LANG', 'LC_ALL', 'LC_CTYPE', 'TERM', 'HTTP_PROXY', 'HTTPS_PROXY', 'NO_PROXY',
                                'http_proxy', 'https_proxy', 'no_proxy', 'SSL_CERT_FILE', 'SSL_CERT_DIR'}}
        self.env.update(HOME=str(root / 'user'), SHELL='/bin/false', YOLOCTL_HOME=str(self.home), TMPDIR=str(root),
                        XDG_CONFIG_HOME=str(root / 'config'), XDG_CACHE_HOME=str(root / 'cache'),
                        XDG_DATA_HOME=str(root / 'data'), XDG_STATE_HOME=str(root / 'state'),
                        LIMA_HOME=str(self.home / 'lima'), NO_COLOR='1')
        for key in ('HOME', 'XDG_CONFIG_HOME', 'XDG_CACHE_HOME', 'XDG_DATA_HOME', 'XDG_STATE_HOME'):
            Path(self.env[key]).mkdir()
        self.workdir = root / 'project'
        self.workdir.mkdir()
        airc_fixture = runpy.run_path(str(Path(__file__).with_name('airc-runtime.py')))
        self.confirmed = airc_fixture['confirmed']
        self.shared_msgid = airc_fixture['shared_msgid']
        self.baseline = root / 'release-bin' / 'yoloctl'
        self.candidate = None
        self.old_bundle = None
        self.new_bundle = None

    def run(self, binary, *args):
        return output([str(binary), *args], self.env)

    def version(self, binary):
        result = json.loads(self.run(binary, 'version', '--json'))
        require(Path(result['config_root']) == self.home and Path(result['cache_root']) == self.home / 'cache',
                'CLI did not select the owned fixture home and cache')
        require(result.get('bundle'), 'CLI lacks a controller bundle identity')
        return result

    def install_release(self):
        note(f'Installing released yoloctl {RELEASE} into the fixture')
        for filename in (ASSET, 'SHA256SUMS'):
            output(['curl', '--fail', '--silent', '--show-error', '--location', '--output',
                    str(self.root / filename), f'{RELEASE_URL}/{filename}'], self.env)
        sums = (self.root / 'SHA256SUMS').read_text().splitlines()
        expected = [line.split()[0] for line in sums if line.split()[-1:] == [ASSET]]
        require(expected == [RELEASE_SHA256], 'v0.5.0 release checksum manifest differs from the pinned checksum')
        with (self.root / ASSET).open('rb') as archive:
            require(hashlib.file_digest(archive, 'sha256').hexdigest() == RELEASE_SHA256,
                    'v0.5.0 release archive checksum mismatch')
        output(['tar', '-xzf', str(self.root / ASSET), '-C', str(self.root)])
        extracted = self.root / ASSET.removesuffix('.tar.gz') / 'yoloctl'
        self.run(extracted, 'install', '--bin-dir', str(self.baseline.parent), '--yes')
        old = self.version(self.baseline)
        require(old['channel'] == 'release' and old['yoloctl'] == RELEASE, 'installed CLI is not released v0.5.0')
        self.old_bundle = old['bundle']
        note(f'Released controller bundle {self.old_bundle}, archive SHA-256 {RELEASE_SHA256}')

    def build_candidate(self):
        revision = output(['git', '-C', str(REPO), 'rev-parse', 'HEAD'])
        require(not output(['git', '-C', str(REPO), 'status', '--porcelain', '--untracked-files=no']),
                'commit candidate changes before running qualification')
        source = self.root / 'candidate-src'
        source.mkdir()
        archive = self.root / 'candidate.tar'
        output(['git', '-C', str(REPO), 'archive', '--output', str(archive), revision])
        output(['tar', '-xf', str(archive), '-C', str(source)])
        archive.unlink()
        pin = json.loads((source / 'internal/aircrelease/manifest.json').read_text())
        note(f'Candidate checkout {revision}; AIRC {pin["release"]} {pin["revision"]}')
        note('Building candidate and matching Linux companions in the fixture')
        build_env = {name: value for name, value in os.environ.items() if not name.startswith('YOLOCTL_')}
        for name in ('YOLOCTL_HOME', 'XDG_CONFIG_HOME', 'XDG_CACHE_HOME', 'XDG_DATA_HOME', 'XDG_STATE_HOME', 'LIMA_HOME', 'TMPDIR'):
            build_env[name] = self.env[name]
        build_env['GOCACHE'] = str(self.root / 'go-cache')
        subprocess.run(['make', 'build', f'VERSION=qualification-{revision[:12]}'], cwd=source,
                       env=build_env, stdin=subprocess.DEVNULL, check=True)
        self.candidate = source / 'bin/yoloctl'
        self.new_bundle = self.version(self.candidate)['bundle']
        note(f'Candidate controller bundle {self.new_bundle}')
        return pin

    def pinned_daemon(self, pin):
        asset = pin['assets']['amd64']
        path = self.root / f'airc-{pin["release"]}-amd64.tar.gz'
        output(['curl', '--fail', '--silent', '--show-error', '--location', '--output',
                str(path), asset['url']], self.env)
        with path.open('rb') as raw:
            require(hashlib.file_digest(raw, 'sha256').hexdigest() == asset['sha256'],
                    f'{pin["release"]} AIRC archive checksum mismatch')
        with tarfile.open(path) as archive, archive_file(archive, PurePosixPath('bin/aircd')) as executable:
            return hashlib.file_digest(executable, 'sha256').hexdigest()

    def vm_capture(self, binary, path, *args):
        argv = [str(binary), 'space', 'ssh', self.space, '--root', '--', *args]
        with path.open('wb') as captured:
            result = subprocess.run(argv, env=self.env, stdin=subprocess.DEVNULL, stdout=captured, stderr=subprocess.PIPE)
        if result.returncode:
            message = result.stderr.decode(errors='replace').strip()
            raise RuntimeError(f'VM capture of {path.name} exited {result.returncode}\n{message}')

    def check_daemon(self, binary, pin, digest, data, stage):
        # The disposable VM runs one room. Match the live executable,
        # including the VM service's /airc-program bind, and its serve subcommand.
        observed = self.vm(binary, 'sh', '-eu', '-c', r"""
for proc in /proc/[0-9]*; do
    exe=$(readlink "$proc/exe") || continue
    case "$exe" in
        */aircd|*/airc-program|*/aircd' (deleted)'|*/airc-program' (deleted)')
            role=$(tr '\000' '\n' < "$proc/cmdline" | sed -n '2p')
            if [ "$role" = serve ]; then
                sha256sum "$proc/exe"
            fi
            ;;
    esac
done
""")
        require(len(observed.splitlines()) == 1 and observed.split()[0] == digest,
                f'{stage} running daemon does not match the verified {pin["release"]} archive')
        captured = self.capture_database(binary, data, stage)
        schema = room_schema(captured, PurePosixPath('.'), self.root)
        require(schema == AIRC_SCHEMAS[pin['release']],
                f'{stage} room schema {schema} does not match {pin["release"]}')
        note(f'PASS service {stage}: {pin["release"]} {pin["revision"]}; aircd SHA-256 {digest}; schema {schema}')
        return schema

    def capture_database(self, binary, data, stage):
        captured = self.root / f'room-{stage}.tar'
        self.vm_capture(binary, captured, 'sh', '-eu', '-c', """
cd "$1"
set -- airc.sqlite3
if [ -f airc.sqlite3-wal ]; then
    set -- "$@" airc.sqlite3-wal
fi
exec tar -cf - "$@"
""", 'database', str(data))
        return captured

    def box(self, binary, action, box, *args):
        return self.run(binary, 'box', action, box, '--space', self.space, *args)

    def guest(self, binary, box, *args):
        return self.box(binary, 'exec', box, '--', *args)

    def vm(self, binary, *args):
        return self.run(binary, 'space', 'ssh', self.space, '--root', '--', *args)

    def chat(self, binary, *args):
        return self.run(binary, 'chat', *args, '--space', self.space)

    def chat_status(self, binary):
        return json.loads(self.chat(binary, 'status', '--json'))

    def room(self, binary):
        observed = self.chat_status(binary)
        require(observed['server_ready'], 'managed room is not ready')
        return observed['room']

    def members(self, room):
        members = {m['name']: (m['id'], m['box_id']) for m in room['members'] if not m.get('revoked')}
        require(set(members) == set(BOXES), 'unexpected active members in fixture room')
        return members

    def verify_room_identity(self, old_room, new_room):
        require(new_room['id'] == old_room['id'] and new_room['disk_id'] == old_room['disk_id'] and
                self.members(new_room) == self.members(old_room), 'room, disk or immutable membership changed')

    def runtime(self, binary, box, agent, running=True):
        info = json.loads(self.box(binary, 'inspect', box, '--json'))
        state = 'running' if running else 'stopped'
        require(info['identity']['agent'] == agent and info['runtime']['running'] is running,
                f'{box} is not a {state} {agent} box')
        identity = self.vm(binary, 'nerdctl', 'inspect', '--format', '{{.Id}}', box)
        require(re.fullmatch(r'[0-9a-f]{64}', identity), f'{box} has no full container ID')
        binds = info['runtime']['mounts']
        mounts = {m['destination']: (PurePosixPath(m['source']), m['read_only']) for m in binds}
        require(len(mounts) == len(binds), f'{box} has duplicate mount targets')
        return identity, mounts

    def seed_history(self):
        # The release's schema-1 header has a default channel but no catalog
        # for chat export. Creating a managed channel writes a schema-2 room
        # with both channels in its catalog. Both members must be enrolled
        # first so the new channel's ACL includes them.
        channel = json.loads(self.chat(self.baseline, 'channel', 'create', HISTORY_CHANNEL, '--json'))
        require(channel['runtime_applied'] and any(c['name'] == HISTORY_CHANNEL for c in channel['channels']),
                f'{HISTORY_CHANNEL} was not applied in the released room')
        markers, receipts = {}, {}
        for box, agent in BOXES.items():
            self.guest(self.baseline, box, 'airc', 'join', 'space', HISTORY_CHANNEL)
            text = self.marker + ' ' + agent
            sent = self.guest(self.baseline, box, 'airc', 'send', 'space', HISTORY_CHANNEL, text)
            markers[text], receipts[box] = self.confirmed(sent, HISTORY_CHANNEL)
            require(f'send={receipts[box]} ' in self.guest(self.baseline, box, 'airc', 'status', 'space'),
                    f'{box} did not record its baseline send in local state')
        return markers, receipts

    def history(self, binary, markers):
        exported = self.chat(binary, 'export', '--channel', HISTORY_CHANNEL, '--format', 'jsonl', '--output', '-')
        records = [json.loads(line) for line in exported.splitlines()]
        selected = {}
        for text, reference in markers.items():
            match = [row for row in records if row['text'] == text]
            require(len(match) == 1 and match[0]['id'] in (reference, self.shared_msgid(reference)),
                    f'history did not keep the exact reference for {text}')
            selected[text] = match[0]
        return selected

    def upgrade(self, accept):
        note('Accepting migration in the terminal fixture' if accept else 'Declining chat data consent first')
        return drive_upgrade([str(self.candidate), 'space', 'upgrade', self.space], self.env, accept)

    def selected_binary(self):
        selected = re.search(r'^bundle:\s*[\"\']?([^\s\"\']+)', self.bootstrap.read_text(), re.MULTILINE)
        require(selected and selected[1] in (self.old_bundle, self.new_bundle), 'unexpected controller in fixture bootstrap')
        return self.baseline if selected[1] == self.old_bundle else self.candidate

    def qualify(self, pin):
        require(pin['release'] in AIRC_SCHEMAS, f'room schema for {pin["release"]} has no fixture expectation')
        before_daemon = self.pinned_daemon(RELEASED_AIRC)
        after_daemon = self.pinned_daemon(pin)
        require(self.old_bundle != self.new_bundle, 'release and candidate selected the same controller build')
        note('Creating the disposable release space and its managed room')
        self.run(self.baseline, 'space', 'create', self.space, '--backend', self.backend, '--account', 'trial',
                 '--workdir', str(self.workdir), '--memory', '4GiB', '--cpus', '4')
        self.chat(self.baseline, 'ensure', '--human', 'qualification')
        old_boot = self.vm(self.baseline, 'cat', '/proc/sys/kernel/random/boot_id')
        prior = {}
        for box, agent in BOXES.items():
            note(f'Creating and enrolling {box} with the release')
            self.box(self.baseline, 'create', box, '--agent', agent, '--account', 'trial', '--features', 'yolo.chat.skill',
                     '--manifest-only', '--no-attach', '--no-autoupdate')
            self.chat(self.baseline, 'enroll', box, '--recreate', '--connect')
            require(self.guest(self.baseline, box, 'cat', '/usr/local/share/airc/revision') == RELEASED_AIRC['revision'],
                    f'{box} did not install the released AIRC pin')
            identity, mounts = self.runtime(self.baseline, box, agent)
            source, readonly = mounts[LEGACY_MEMBER]
            require(readonly and MEMBER not in mounts and STORE not in mounts, f'{box} lacks its original legacy bind')
            self.guest(self.baseline, box, 'sh', '-eu', '-c', 'test "$YOLOCTL_CHAT_CONFIG" = "$1/client.toml"; '
                       'printf %s "$3" > "$2/qualification-marker"', 'probe', LEGACY_MEMBER, LEGACY_STORE, self.marker)
            prior[box] = (identity, source)
        markers, receipts = self.seed_history()
        old_room = self.room(self.baseline)
        old_members = self.members(old_room)
        before_history = self.history(self.baseline, markers)
        room_dir = next(iter(prior.values()))[1].parents[1]
        data = room_dir / 'server' / 'data'
        old_schema = self.check_daemon(self.baseline, RELEASED_AIRC, before_daemon, data, 'before')
        note('PASS baseline: released boxes, legacy mounts and confirmed chat history')

        prompts = self.upgrade(accept=False)
        require('vm' in prompts, f'{self.backend} upgrade never offered VM replacement')
        declined = self.selected_binary()
        require(self.vm(declined, 'cat', '/proc/sys/kernel/random/boot_id') == old_boot, 'decline replaced the VM')
        for box, agent in BOXES.items():
            identity, mounts = self.runtime(declined, box, agent)
            require((identity, mounts[LEGACY_MEMBER][0]) == prior[box], f'decline replaced {box} or moved its old projection')
            require(self.guest(declined, box, 'cat', LEGACY_STORE + '/qualification-marker') == self.marker,
                    f'decline lost {box} container data')
        require(self.members(self.room(declined)) == old_members, 'decline changed membership')
        note('PASS decline: the VM, both containers, their member projections and local stores survived')

        if self.backend == 'lima':
            self.box(declined, 'stop', LIMA_STOPPED_BOX)
            identity, _ = self.runtime(declined, LIMA_STOPPED_BOX, BOXES[LIMA_STOPPED_BOX], running=False)
            require(identity == prior[LIMA_STOPPED_BOX][0], 'stop replaced the old Lima participant container')
            note(f'PASS Lima pre-upgrade: {LIMA_STOPPED_BOX} is stopped and the other participant stays running')

        prompts = self.upgrade(accept=True)
        require(self.selected_binary() == self.candidate, 'upgrade did not select the candidate controller')
        require('vm' in prompts and self.vm(self.candidate, 'cat', '/proc/sys/kernel/random/boot_id') != old_boot,
                f'{self.backend} qualification did not replace the VM')
        if self.backend == 'lima':
            self.check_lima_replacement(old_room, data, pin, after_daemon, prior, receipts)
        else:
            new_room = self.room(self.candidate)
            self.verify_room_identity(old_room, new_room)
            require(new_room.get('backend') in ('firecracker-service', 'vm-service'),
                    'upgraded Firecracker room did not switch to the VM chat service')
            self.check_daemon(self.candidate, pin, after_daemon, data, 'after')
            backup = self.root / 'pre-service-backup.tar'
            self.vm_capture(self.candidate, backup, 'cat', str(room_dir / backup.name))
            backup_schema = room_schema(backup, PurePosixPath('chat', old_room['id'], 'data'), self.root)
            require(backup_schema == old_schema, f'native backup schema {backup_schema} differs from released schema {old_schema}')
            note(f'PASS backup: native pre-service backup retains schema {backup_schema}')
            for box, agent in BOXES.items():
                self.check_replacement(box, agent, prior[box], pin['revision'], receipts[box])
        require(self.history(self.candidate, markers) == before_history, 'chat history changed across migration')
        note('PASS upgrade: both boxes were recreated, member IDs and message references survived')
        note('PASS stores: fresh client state, exact RO/RW binds and automatic named connections')

    def check_lima_replacement(self, old_room, data, pin, daemon, prior, receipts):
        status = self.chat_status(self.candidate)
        require(status['server_ready'], 'Lima upgrade left the managed room unready')
        restored = status['room']
        self.verify_room_identity(old_room, restored)
        require(not restored.get('backend') and restored['server'] == old_room['server'],
                'Lima upgrade changed the legacy room server')
        mounted = {member['id'] for member in status['members'] if member.get('box_data_projection')}
        require({member['id'] for member in old_room['members']} <= mounted,
                'one or more Lima participant projections did not migrate')
        names = set(self.vm(self.candidate, 'nerdctl', 'ps', '-a', '--format', '{{.Names}}').splitlines())
        require(LIMA_STOPPED_BOX not in names, f'upgrade created stopped participant {LIMA_STOPPED_BOX}')
        self.check_daemon(self.candidate, pin, daemon, data, 'after')

        # Observe the upgrade's automatic connect before starting the stopped
        # participant. No explicit server recovery or client connect runs here.
        for box, agent in BOXES.items():
            if box != LIMA_STOPPED_BOX:
                self.check_replacement(box, agent, prior[box], pin['revision'], receipts[box])
                note(f'PASS Lima running participant: {box} reconnected during upgrade')
        self.box(self.candidate, 'start', LIMA_STOPPED_BOX, '--no-attach', '--no-autoupdate')
        self.check_replacement(LIMA_STOPPED_BOX, BOXES[LIMA_STOPPED_BOX], prior[LIMA_STOPPED_BOX],
                               pin['revision'], receipts[LIMA_STOPPED_BOX])
        note(f'PASS Lima stopped participant: {LIMA_STOPPED_BOX} stayed stopped until explicit start and auto-connected')

    def check_replacement(self, box, agent, before, revision, send_token):
        identity, mounts = self.runtime(self.candidate, box, agent)
        old_identity, old_source = before
        require(identity != old_identity and LEGACY_MEMBER not in mounts, f'{box} did not replace its legacy runtime')
        disk = old_source.parents[3]
        require(mounts.get(MEMBER) == (disk / 'box-data' / box / 'chat-member', True) and
                mounts.get(STORE) == (disk / 'box-data' / box / 'airc', False), f'{box} has incorrect native data binds')
        self.vm(self.candidate, 'test', '!', '-e', str(old_source))
        require(self.guest(self.candidate, box, 'cat', '/usr/local/share/airc/revision') == revision,
                f'{box} did not install the candidate checkout AIRC pin')
        # Probe before sending or connecting any named client on the candidate.
        status = self.guest(self.candidate, box, 'airc', 'status', 'space')
        selected_store = self.guest(self.candidate, box, 'airc', '--managed-state-dir')
        require(re.fullmatch(re.escape(STORE) + r'(?:/\.[A-Za-z0-9_-]{22})?', selected_store),
                f'{box} did not select a fresh membership store')
        mounted_status = self.guest(self.candidate, box, 'airc', '--state-dir', selected_store, 'status', 'space')
        require(status.startswith('connected;') and mounted_status.startswith('connected;') and
                status.split('; unread=', 1)[0] == mounted_status.split('; unread=', 1)[0] and
                f'send={send_token} ' not in status,
                f'{box} is not automatically connected with fresh local state')
        self.guest(self.candidate, box, 'sh', '-eu', '-c', '''
test "$YOLOCTL_CHAT_CONFIG" = "$1/client.toml"
test -r "$YOLOCTL_CHAT_CONFIG"
test -r "$1/token"
test ! -e "$2/qualification-marker"
test ! -e "$3/qualification-marker"
awk -v member="$1" -v store="$2" '
$5 == member && $6 ~ /(^|,)ro(,|$)/ { ro++ }
$5 == store && $6 ~ /(^|,)rw(,|$)/ { rw++ }
END { exit !(ro == 1 && rw == 1) }
' /proc/self/mountinfo
printf '%s' probe > "$2/qualification-write"
test "$(cat "$2/qualification-write")" = probe
''', 'probe', MEMBER, STORE, LEGACY_STORE)

    def cleanup(self):
        # The released create publishes ownership before allocating a disk or
        # booting a VM. A failure before that leaves only owned local files.
        if self.bootstrap.exists():
            # The installer and both companions are still in the owned root.
            # Prefer the build actually selected after the last operation.
            try:
                binary = self.selected_binary()
            except (OSError, RuntimeError):
                binary = self.candidate
            argv = [str(binary), 'space', 'destroy', self.space, '--force']
            try:
                output(argv, self.env)
                require(not self.bootstrap.exists(), 'fixture bootstrap remains')
            except (OSError, RuntimeError) as err:
                overrides = [f'{key}={value}' for key, value in self.env.items()
                             if key in {'HOME', 'YOLOCTL_HOME', 'XDG_CONFIG_HOME', 'XDG_CACHE_HOME',
                                        'XDG_DATA_HOME', 'XDG_STATE_HOME', 'LIMA_HOME', 'TMPDIR', 'PATH'}]
                raise RuntimeError(f'cleanup failed; retained fixture at {self.root}: {err}\n'
                                   f'Retry: {shlex.join(["env", "-i", *overrides, *argv])}') from err
        shutil.rmtree(self.root)
        note('PASS cleanup: disposable fixture removed')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--backend', choices=('firecracker', 'lima'), default='firecracker',
                        help='Lima exercises automatic room restoration with a running and a stopped participant')
    parser.add_argument('--scratch-parent', type=Path, default=Path(tempfile.gettempdir()),
                        help='Existing directory for the disposable fixture (use a short path for VM sockets)')
    args = parser.parse_args()
    require(platform.system() == 'Linux' and platform.machine() == 'x86_64', 'run on the Linux amd64 host')
    require('OPENSHELL_SANDBOX' not in os.environ, 'run on the host outside an OpenShell box')
    if args.backend == 'lima':
        missing = [tool for tool in ('limactl', 'qemu-system-x86_64', 'ssh') if not shutil.which(tool)]
        require(not missing, 'Lima needs these host tools on PATH: ' + ', '.join(missing))
    else:
        require(os.access('/dev/kvm', os.R_OK | os.W_OK), 'Firecracker needs readable and writable /dev/kvm on the host')

    def interrupted(signum, _frame):
        raise SystemExit(128 + signum)

    for signum in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(signum, interrupted)
    started = time.monotonic()
    root = Path(tempfile.mkdtemp(prefix='q', dir=args.scratch_parent.resolve(strict=True))).resolve()
    fixture = None
    try:
        fixture = Qualification(root, args.backend)
        note(f'Owned fixture: {root}, space {fixture.space}, backend {fixture.backend}')
        fixture.install_release()
        fixture.qualify(fixture.build_candidate())
    finally:
        if fixture is None:
            shutil.rmtree(root)
        else:
            fixture.cleanup()
    note(f'PASS installed chat data qualification ({time.monotonic() - started:.0f} seconds including cleanup)')


if __name__ == '__main__':
    try:
        main()
    except (OSError, RuntimeError, subprocess.SubprocessError, sqlite3.Error, tarfile.TarError, ValueError, KeyError) as err:
        raise SystemExit(f'FAIL: {err}') from err
