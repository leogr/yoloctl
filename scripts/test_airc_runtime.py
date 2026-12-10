"""Local checks for the AIRC runtime smoke driver's read waits, without aircd."""

import asyncio
import importlib.util
import json
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location(
    "airc_runtime_smoke", Path(__file__).parent / "smoke" / "airc-runtime.py"
)
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


def privmsg(text):
    return {"command": "PRIVMSG", "params": ["#work", text], "tags": {}}


class FakeReads:
    """Answers read requests from scripted batches and records each request."""

    def __init__(self, batches):
        self.batches = list(batches)
        self.requests = []

    async def __call__(self, client, value):
        self.requests.append(dict(value))
        assert value["op"] == "read", value
        if not self.batches:
            await asyncio.sleep(0.01)
            return {"events": [], "next": value["after"]}
        return self.batches.pop(0)


class Client:
    cursor = 0


class UntilAllTests(unittest.TestCase):
    def run_with(self, batches, coroutine):
        reads = FakeReads(batches)
        original = smoke.request
        smoke.request = reads
        try:
            return asyncio.run(coroutine), reads
        finally:
            smoke.request = original

    def test_markers_in_one_read_need_no_second_read(self):
        client = Client()
        batch = {"events": [privmsg("agent-0-visible-marker"), privmsg("agent-1-visible-marker")], "next": 2}
        found, reads = self.run_with([batch], smoke.until_all(client, ["agent-0-visible-marker", "agent-1-visible-marker"]))
        self.assertEqual(sorted(found), ["agent-0-visible-marker", "agent-1-visible-marker"])
        self.assertEqual(len(reads.requests), 1)
        self.assertEqual(client.cursor, 2)

    def test_markers_in_separate_reads_advance_the_cursor(self):
        client = Client()
        batches = [
            {"events": [{"command": "JOIN", "params": ["agent-1-visible-marker"], "tags": {}}, privmsg("agent-0-visible-marker")], "next": 2},
            {"events": [privmsg("agent-1-visible-marker")], "next": 3},
        ]
        found, reads = self.run_with(batches, smoke.until_all(client, ["agent-0-visible-marker", "agent-1-visible-marker"]))
        self.assertEqual(found["agent-1-visible-marker"]["command"], "PRIVMSG")
        self.assertEqual([r["after"] for r in reads.requests], [0, 2])
        self.assertEqual(client.cursor, 3)

    def test_single_marker_returns_its_event(self):
        client = Client()
        batch = {"events": [privmsg("other"), privmsg("human-steering-marker")], "next": 2}
        event, reads = self.run_with([batch], smoke.until(client, "human-steering-marker"))
        self.assertEqual(event["params"][-1], "human-steering-marker")
        self.assertEqual(len(reads.requests), 1)

    def test_missing_marker_fails_within_its_bound(self):
        client = Client()
        batch = {"events": [privmsg("agent-0-visible-marker")], "next": 1}
        with self.assertRaisesRegex(AssertionError, "agent-1-visible-marker"):
            self.run_with([batch], smoke.until_all(client, ["agent-0-visible-marker", "agent-1-visible-marker"], timeout=0.2))


VECTORS = json.loads((Path(__file__).parents[1] / "internal" / "chatui" / "testdata" / "message-references.json").read_text())


class SharedReferenceTests(unittest.TestCase):
    def test_the_driver_decodes_the_shared_vectors(self):
        for entry in VECTORS["valid"]:
            self.assertEqual(smoke.shared_msgid(entry["reference"]), entry["msgid"])
        for reference in [*VECTORS["invalid"], "@12"]:
            with self.assertRaises(AssertionError, msg=reference):
                smoke.shared_msgid(reference)

    def test_a_confirmed_send_yields_its_reference_and_token(self):
        output = "confirmed #work m:Ej5FZ-ibQtOkVkJmFBdAAA; send=5d5a\n"
        self.assertEqual(smoke.confirmed(output, "#work"), ("m:Ej5FZ-ibQtOkVkJmFBdAAA", "5d5a"))
        for output in ["confirmed #work @3; send=5d5a\n", "confirmed #other m:Ej5FZ-ibQtOkVkJmFBdAAA; send=5d5a", "uncertain #work; send=5d5a"]:
            with self.assertRaises(AssertionError, msg=output):
                smoke.confirmed(output, "#work")


class QualificationHistoryTests(unittest.TestCase):
    def setUp(self):
        spec = importlib.util.spec_from_file_location(
            "airc_installed_smoke", Path(__file__).parent / "smoke" / "airc-installed-qualification.py"
        )
        self.driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.driver)
        self.fixture = object.__new__(self.driver.Qualification)
        self.fixture.baseline = "release"
        self.fixture.marker = "fixture"
        self.fixture.confirmed = smoke.confirmed
        self.fixture.shared_msgid = smoke.shared_msgid
        self.fixture.chat = self.chat
        self.fixture.guest = self.guest
        self.calls = []
        self.rows = []
        self.applied = True

    def chat(self, binary, *args):
        self.calls.append(args)
        channel = self.driver.HISTORY_CHANNEL
        if args == ("channel", "create", channel, "--json"):
            return json.dumps({"runtime_applied": self.applied, "channels": [{"name": channel}]})
        self.assertEqual(args, ("export", "--channel", channel, "--format", "jsonl", "--output", "-"))
        return "\n".join(json.dumps(row) for row in self.rows)

    def guest(self, binary, box, command, action, session, *args):
        self.assertEqual((binary, command, session), ("release", "airc", "space"))
        self.calls.append((action, box, *args))
        token = f"receipt-{box}"
        reference = "m:Ej5FZ-ibQtOkVkJmFBdAAA"
        if action == "send":
            channel, message = args
            self.assertEqual(self.calls[-2], ("join", box, channel))
            self.rows.append({"id": reference, "text": message})
            return f"confirmed {channel} {reference}; send={token}"
        if action == "status":
            return f"connected; send={token} state"
        self.assertEqual(action, "join")

    def test_seed_and_export_use_the_applied_channel(self):
        markers, receipts = self.fixture.seed_history()
        self.assertEqual(self.calls[0], ("channel", "create", self.driver.HISTORY_CHANNEL, "--json"))
        self.assertEqual(set(receipts), set(self.driver.BOXES))
        self.assertEqual(self.fixture.history("release", markers), {row["text"]: row for row in self.rows})
        self.assertEqual(self.fixture.history("candidate", markers), {row["text"]: row for row in self.rows})

    def test_pending_acl_prevents_joins_and_sends(self):
        self.applied = False
        with self.assertRaisesRegex(RuntimeError, "was not applied"):
            self.fixture.seed_history()
        self.assertEqual(len(self.calls), 1)


class LimaQualificationTests(unittest.TestCase):
    def setUp(self):
        spec = importlib.util.spec_from_file_location(
            "airc_installed_smoke", Path(__file__).parent / "smoke" / "airc-installed-qualification.py"
        )
        self.driver = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.driver)
        self.old_room = {
            "id": "room", "disk_id": "disk", "server": {"name": "chat-server"},
            "members": [
                {"id": f"member-{box}", "box_id": f"id-{box}", "name": box}
                for box in self.driver.BOXES
            ],
        }
        self.mapped = [{"id": member["id"], "box_data_projection": True} for member in self.old_room["members"]]
        self.fixture = object.__new__(self.driver.Qualification)
        self.fixture.candidate = "candidate"
        self.calls = []
        self.ready = True
        self.fixture.chat_status = self.chat_status
        self.fixture.vm = lambda *_: "chat-server"
        self.fixture.check_daemon = self.check_daemon
        self.fixture.check_replacement = self.check_replacement
        self.fixture.box = self.box
        self.stopped = self.driver.LIMA_STOPPED_BOX
        self.running = next(box for box in self.driver.BOXES if box != self.stopped)

    def chat_status(self, binary):
        self.calls.append("room-observed")
        return {"room": self.old_room, "members": self.mapped, "server_ready": self.ready}

    def check_daemon(self, *args):
        self.calls.append("verified-pin")

    def check_replacement(self, box, *_):
        self.calls.append(f"connected {box}")

    def box(self, binary, action, box, *args):
        self.assertEqual(action, "start")
        self.assertEqual(args, ("--no-attach", "--no-autoupdate"))
        self.calls.append(f"start {box}")

    def check_upgrade(self):
        captured = {box: object() for box in self.driver.BOXES}
        self.fixture.check_lima_replacement(self.old_room, Path("/vm/room/data"), {"revision": "rc.3"},
                                            "sha", captured, captured)

    def test_running_participant_is_checked_before_explicit_stopped_start(self):
        self.check_upgrade()
        self.assertEqual(self.calls, [
            "room-observed", "verified-pin", f"connected {self.running}",
            f"start {self.stopped}", f"connected {self.stopped}",
        ])

    def test_unready_room_never_starts_stopped_participant(self):
        self.ready = False
        with self.assertRaisesRegex(RuntimeError, "managed room unready"):
            self.check_upgrade()
        self.assertEqual(self.calls, ["room-observed"])

    def test_upgrade_must_leave_stopped_participant_absent(self):
        self.fixture.vm = lambda *_: self.stopped
        with self.assertRaisesRegex(RuntimeError, "upgrade created stopped participant"):
            self.check_upgrade()
        self.assertEqual(self.calls, ["room-observed"])

if __name__ == "__main__":
    unittest.main()
