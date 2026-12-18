//! `yolo-team facts --hook AGENT` through the real binary.

use std::fs;
use std::io::Write;
use std::os::unix::fs::PermissionsExt;
use std::path::PathBuf;
use std::process::{Command, Output, Stdio};

const ALL: &str = "<reminder source=\"yolo-team\">\n\
Read the changed team files before the next action.\n\
- .yolo-team/TEAM.md\n\
- .yolo-team/DIRECTIVES.md\n\
- .yolo-team/STANDING.md\n\n\
DIRECTIVES.md is the largest team file at 1 KB.\n\
Follow “Keep the team files short and current” in coordinator.md.\n\
</reminder>";

// Conversation IDs in the formats the agent profiles declare.
const ONE: &str = "0f8fad5b-d9cb-469f-a165-70867728950e";
const TWO: &str = "7c9e6679-7425-40de-944b-e07fc1f90ae7";
const S: &str = "16fd2706-8baf-433b-82eb-8c7fada847da";
const OPENCODE_ONE: &str = "ses_0123456789abABCDEFGHIJ0123";
const OPENCODE_TWO: &str = "ses_fedcba987654ZYXWVUTSRQ9876";

fn sessions(agent: &str) -> (&'static str, &'static str) {
    match agent {
        "opencode" => (OPENCODE_ONE, OPENCODE_TWO),
        _ => (ONE, TWO),
    }
}

const DIRECTIVES: &str = "<reminder source=\"yolo-team\">\n\
Read the changed team files before the next action.\n\
- .yolo-team/DIRECTIVES.md\n\
</reminder>";

struct Fixture {
    project: tempfile::TempDir,
    home: tempfile::TempDir,
    selector: PathBuf,
}

impl Fixture {
    /// A project with all three team files and a selector for `adapter`.
    fn new(adapter: &str, role: &str) -> Self {
        let project = tempfile::tempdir().unwrap();
        let team = project.path().join(".yolo-team");
        fs::create_dir(&team).unwrap();
        for name in ["TEAM.md", "DIRECTIVES.md", "STANDING.md", "BOARD.md"] {
            fs::write(team.join(name), format!("# {name}\n")).unwrap();
        }
        let home = tempfile::tempdir().unwrap();
        let selector = home.path().join("selector").join("facts.json");
        fs::create_dir(selector.parent().unwrap()).unwrap();
        let fixture = Self {
            project,
            home,
            selector,
        };
        fixture.select(adapter, role);
        fixture
    }

    fn select(&self, adapter: &str, role: &str) {
        let selector = serde_json::json!({
            "box": "lead-one",
            "root": self.project.path(),
            "role": role,
            "adapter": adapter,
        });
        fs::write(&self.selector, selector.to_string()).unwrap();
    }

    fn team(&self, name: &str) -> PathBuf {
        self.project.path().join(".yolo-team").join(name)
    }

    fn memory(&self) -> PathBuf {
        self.home.path().join(".yoloctl-team-facts")
    }

    fn command(&self, agent: &str) -> Command {
        let mut command = Command::new(env!("CARGO_BIN_EXE_yolo-team"));
        command
            .args(["facts", "--hook", agent])
            // A hook can run in any folder; the selector names the project.
            .current_dir(self.home.path())
            .env_clear()
            .env("HOME", self.home.path())
            .env("YOLOCTL_TEAM_SELECTOR", &self.selector)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        command
    }

    fn call(&self, agent: &str, input: &[u8]) -> Output {
        let mut child = self.command(agent).spawn().unwrap();
        // The reader may exit before it reads its input.
        let _ = child.stdin.take().unwrap().write_all(input);
        child.wait_with_output().unwrap()
    }

    fn event(&self, agent: &str, event: &str, session: Option<&str>) -> Output {
        let mut payload = serde_json::json!({
            "hook_event_name": event,
            "prompt": "private user text",
            "source": "startup",
        });
        if let Some(session) = session {
            payload["session_id"] = session.into();
        }
        self.call(agent, payload.to_string().as_bytes())
    }

    /// The reminder a Claude or Codex prompt receives, or None.
    fn prompt(&self, agent: &str, session: &str) -> Option<String> {
        let out = self.event(agent, "UserPromptSubmit", Some(session));
        assert!(out.status.success(), "{}", stderr(&out));
        if out.stdout.is_empty() {
            return None;
        }
        let event: serde_json::Value = serde_json::from_slice(&out.stdout).unwrap();
        assert_eq!(event.as_object().unwrap().len(), 1);
        let hook = &event["hookSpecificOutput"];
        assert_eq!(hook["hookEventName"], "UserPromptSubmit");
        assert_eq!(hook.as_object().unwrap().len(), 2);
        Some(hook["additionalContext"].as_str().unwrap().to_owned())
    }

    fn reset(&self, agent: &str, session: &str) {
        let out = self.event(agent, "SessionStart", Some(session));
        assert!(out.status.success(), "{}", stderr(&out));
        assert!(out.stdout.is_empty());
    }

    /// One agy hook call; the reminder it injects, or None.
    fn agy(&self, payload: serde_json::Value) -> Option<String> {
        let out = self.call("agy", payload.to_string().as_bytes());
        assert!(out.status.success(), "{}", stderr(&out));
        if out.stdout.is_empty() {
            return None;
        }
        let event: serde_json::Value = serde_json::from_slice(&out.stdout).unwrap();
        assert_eq!(
            event,
            serde_json::json!({"injectSteps": [{"systemMessage": {
                "systemMessage": event["injectSteps"][0]["systemMessage"]["systemMessage"],
            }}]})
        );
        Some(
            event["injectSteps"][0]["systemMessage"]["systemMessage"]
                .as_str()
                .unwrap()
                .to_owned(),
        )
    }

    /// One shim exchange: the returned memory and text.
    fn shim(&self, agent: &str, request: serde_json::Value) -> (serde_json::Value, String) {
        let out = self.call(agent, request.to_string().as_bytes());
        assert!(out.status.success(), "{}", stderr(&out));
        let reply: serde_json::Value = serde_json::from_slice(&out.stdout).unwrap();
        assert_eq!(reply.as_object().unwrap().len(), 2);
        (
            reply["memory"].clone(),
            reply["text"].as_str().unwrap().to_owned(),
        )
    }
}

fn submit(session: &str) -> String {
    serde_json::json!({"hook_event_name": "UserPromptSubmit", "session_id": session}).to_string()
}

fn stderr(out: &Output) -> String {
    String::from_utf8_lossy(&out.stderr).into_owned()
}

#[test]
fn claude_and_codex_list_all_files_once_per_conversation() {
    for agent in ["claude", "codex"] {
        let f = Fixture::new(agent, "manager");
        assert_eq!(f.prompt(agent, ONE).as_deref(), Some(ALL));
        assert_eq!(f.prompt(agent, ONE), None);
        // Another conversation has its own memory.
        assert_eq!(f.prompt(agent, TWO).as_deref(), Some(ALL));
        assert_eq!(f.prompt(agent, TWO), None);
        // Start, resume, clear and compaction reset only that conversation,
        // with the files unchanged.
        f.reset(agent, ONE);
        f.reset(agent, ONE);
        assert_eq!(f.prompt(agent, ONE).as_deref(), Some(ALL));
        assert_eq!(f.prompt(agent, ONE), None);
        assert_eq!(f.prompt(agent, TWO), None);
        // The same ID in upper case is the same conversation.
        assert_eq!(f.prompt(agent, &ONE.to_ascii_uppercase()), None);
    }
}

#[test]
fn a_change_names_only_the_files_whose_bytes_changed() {
    let f = Fixture::new("claude", "coordinator");
    assert_eq!(f.prompt("claude", S).as_deref(), Some(ALL));
    // A touch without new bytes stays silent.
    let later = std::time::SystemTime::now() + std::time::Duration::from_secs(3);
    fs::File::options()
        .write(true)
        .open(f.team("TEAM.md"))
        .unwrap()
        .set_modified(later)
        .unwrap();
    assert_eq!(f.prompt("claude", S), None);
    fs::write(f.team("DIRECTIVES.md"), "# DIRECTIVES.md\nnew directive\n").unwrap();
    assert_eq!(f.prompt("claude", S).as_deref(), Some(DIRECTIVES));
    assert_eq!(f.prompt("claude", S), None);
    fs::write(f.team("STANDING.md"), "changed").unwrap();
    fs::write(f.team("TEAM.md"), "changed").unwrap();
    assert_eq!(
        f.prompt("claude", S).as_deref(),
        Some(
            "<reminder source=\"yolo-team\">\n\
             Read the changed team files before the next action.\n\
             - .yolo-team/TEAM.md\n\
             - .yolo-team/STANDING.md\n\
             </reminder>"
        )
    );
    // The board and other files are not team files for the reminder.
    fs::write(f.team("BOARD.md"), "changed").unwrap();
    fs::write(f.team("ARCHIVED.md"), "new").unwrap();
    assert_eq!(f.prompt("claude", S), None);
}

#[test]
fn missing_files_are_never_requested_and_a_new_one_is_listed() {
    let f = Fixture::new("codex", "manager");
    fs::remove_file(f.team("STANDING.md")).unwrap();
    fs::remove_file(f.team("TEAM.md")).unwrap();
    assert_eq!(
        f.prompt("codex", S).as_deref(),
        Some(
            "<reminder source=\"yolo-team\">\nRead the changed team files before the next action.\n- .yolo-team/DIRECTIVES.md\n\nDIRECTIVES.md is the largest team file at 1 KB.\nFollow “Keep the team files short and current” in coordinator.md.\n</reminder>"
        )
    );
    assert_eq!(f.prompt("codex", S), None);
    fs::write(f.team("STANDING.md"), "").unwrap();
    let listed = f.prompt("codex", S).unwrap();
    assert!(listed.contains("- .yolo-team/STANDING.md\n"));
    assert!(!listed.contains("TEAM.md") && !listed.contains("DIRECTIVES.md"));
    // A link or a FIFO in a file's place is never read.
    fs::remove_file(f.team("TEAM.md")).ok();
    std::os::unix::fs::symlink(f.team("BOARD.md"), f.team("TEAM.md")).unwrap();
    assert_eq!(f.prompt("codex", S), None);
    // Without a .yolo-team folder there is nothing to list.
    fs::remove_dir_all(f.project.path().join(".yolo-team")).unwrap();
    assert_eq!(f.prompt("codex", TWO), None);
}

#[test]
fn other_roles_and_adapters_exit_before_reading_anything() {
    for (adapter, role) in [
        ("claude", "dev"),
        ("claude", "architect"),
        (
            "claude",
            "/usr/local/share/yoloctl/skills/yolo-team/roles/manager",
        ),
        ("claude", "my/manager"),
        ("claude", ""),
        ("codex", "manager"),
    ] {
        let f = Fixture::new(adapter, role);
        // Not JSON: an eligible call would fail on it.
        let out = f.call("claude", b"not json");
        assert!(out.status.success(), "{role}: {}", stderr(&out));
        assert!(out.stdout.is_empty() && out.stderr.is_empty());
        assert!(!f.memory().exists());
    }
    // Without a selector, or with its file gone, the hook is inert.
    let f = Fixture::new("claude", "manager");
    let out = f
        .command("claude")
        .env_remove("YOLOCTL_TEAM_SELECTOR")
        .spawn()
        .unwrap()
        .wait_with_output()
        .unwrap();
    assert!(out.status.success() && out.stdout.is_empty());
    fs::remove_file(&f.selector).unwrap();
    let out = f.call("claude", b"not json");
    assert!(out.status.success() && out.stdout.is_empty() && out.stderr.is_empty());
    fs::remove_dir(f.selector.parent().unwrap()).unwrap();
    let out = f.call("claude", b"not json");
    assert!(out.status.success() && out.stdout.is_empty() && out.stderr.is_empty());
    assert!(!f.memory().exists());
}

#[test]
fn bad_input_fails_without_repeating_it_and_keeps_the_change_due() {
    let f = Fixture::new("claude", "manager");
    let out = f.call("claude", b"{\"prompt\": \"private user text\"");
    assert_eq!(out.status.code(), Some(1));
    assert!(out.stdout.is_empty() && out.stderr.is_empty());
    fs::write(&f.selector, "{\"box\": \"private selector text\"").unwrap();
    let out = f.event("claude", "UserPromptSubmit", Some(S));
    assert_eq!(out.status.code(), Some(1));
    assert!(out.stdout.is_empty() && out.stderr.is_empty());
    f.select("claude", "manager");
    assert_eq!(f.prompt("claude", S).as_deref(), Some(ALL));
}

#[test]
fn a_failed_delivery_leaves_the_files_due() {
    let f = Fixture::new("claude", "manager");
    let mut child = f.command("claude").spawn().unwrap();
    drop(child.stdout.take());
    child
        .stdin
        .take()
        .unwrap()
        .write_all(submit(S).as_bytes())
        .unwrap();
    assert!(!child.wait().unwrap().success());
    assert_eq!(f.prompt("claude", S).as_deref(), Some(ALL));
    // A reset whose reminder was not delivered stays pending too.
    f.reset("claude", S);
    let mut child = f.command("claude").spawn().unwrap();
    drop(child.stdout.take());
    let _ = child.stdin.take().unwrap().write_all(submit(S).as_bytes());
    assert!(!child.wait().unwrap().success());
    assert_eq!(f.prompt("claude", S).as_deref(), Some(ALL));
}

#[test]
fn an_unknown_conversation_never_uses_or_advances_memory() {
    let f = Fixture::new("claude", "manager");
    for _ in 0..2 {
        let out = f.event("claude", "UserPromptSubmit", None);
        assert!(out.status.success());
        assert!(!out.stdout.is_empty());
    }
    assert!(!f.memory().exists());
    assert_eq!(f.prompt("claude", "").as_deref(), Some(ALL));
    assert!(!f.memory().exists());
}

#[test]
fn memory_is_private_to_the_box_user() {
    let f = Fixture::new("codex", "coordinator");
    f.prompt("codex", S).unwrap();
    let directory = fs::metadata(f.memory()).unwrap();
    assert_eq!(directory.permissions().mode() & 0o777, 0o700);
    let entries: Vec<_> = fs::read_dir(f.memory()).unwrap().collect();
    assert_eq!(entries.len(), 1);
    let entry = entries.into_iter().next().unwrap().unwrap();
    assert_eq!(
        entry.metadata().unwrap().permissions().mode() & 0o777,
        0o600
    );
    let name = entry.file_name().into_string().unwrap();
    assert!(name.len() == 64 + 5 && name.ends_with(".json"));
    // A damaged record counts as none and is replaced.
    fs::write(entry.path(), "garbage").unwrap();
    assert_eq!(f.prompt("codex", S).as_deref(), Some(ALL));
    assert_eq!(f.prompt("codex", S), None);
    // Other events change nothing.
    let out = f.event("codex", "Stop", Some(S));
    assert!(out.status.success() && out.stdout.is_empty());
    assert_eq!(f.prompt("codex", S), None);
}

fn agy(event: &str, conversation: &str, invocation: Option<u64>) -> serde_json::Value {
    let mut payload = serde_json::json!({
        "hookEventName": event,
        "conversationId": conversation,
        "prompt": "private user text",
    });
    if let Some(number) = invocation {
        payload["invocationNum"] = number.into();
    }
    payload
}

#[test]
fn agy_checks_only_an_explicit_first_invocation() {
    let f = Fixture::new("agy", "manager");
    // A later call or a missing number reads nothing and consumes nothing.
    assert_eq!(f.agy(agy("PreInvocation", ONE, Some(1))), None);
    assert_eq!(f.agy(agy("PreInvocation", ONE, None)), None);
    assert!(!f.memory().exists());
    assert_eq!(
        f.agy(agy("PreInvocation", ONE, Some(0))).as_deref(),
        Some(ALL)
    );
    assert_eq!(f.agy(agy("PreInvocation", ONE, Some(0))), None);
    fs::write(f.team("DIRECTIVES.md"), "changed").unwrap();
    assert_eq!(f.agy(agy("PreInvocation", ONE, Some(2))), None);
    assert_eq!(f.agy(agy("PreInvocation", ONE, None)), None);
    assert_eq!(
        f.agy(agy("PreInvocation", ONE, Some(0))).as_deref(),
        Some(DIRECTIVES)
    );
    // SessionStart, where agy sends it, resets that conversation only.
    let changed_all = ALL.replace("DIRECTIVES.md is the largest", "STANDING.md is the largest");
    assert_eq!(
        f.agy(agy("PreInvocation", TWO, Some(0))).as_deref(),
        Some(changed_all.as_str())
    );
    assert_eq!(f.agy(agy("SessionStart", ONE, None)), None);
    assert_eq!(
        f.agy(agy("PreInvocation", ONE, Some(0))).as_deref(),
        Some(changed_all.as_str())
    );
    assert_eq!(f.agy(agy("PreInvocation", TWO, Some(0))), None);
}

#[test]
fn agy_refreshes_after_a_new_checkpoint_and_ignores_unreadable_signals() {
    let f = Fixture::new("agy", "coordinator");
    let transcript = f.home.path().join("transcript.jsonl");
    let call = |path: &str| {
        let mut payload = agy("PreInvocation", ONE, Some(0));
        payload["transcriptPath"] = path.into();
        f.agy(payload)
    };
    let path = transcript.to_str().unwrap();
    // No transcript yet: a new conversation.
    assert_eq!(call(path).as_deref(), Some(ALL));
    fs::write(&transcript, "{\"type\":\"USER\",\"text\":\"CHECKPOINT\"}\n").unwrap();
    assert_eq!(call(path), None);
    let mut file = fs::OpenOptions::new()
        .append(true)
        .open(&transcript)
        .unwrap();
    file.write_all(b"{\"type\":\"CHECKPOINT\"}\n").unwrap();
    assert_eq!(call(path).as_deref(), Some(ALL));
    assert_eq!(call(path), None);
    // The home-relative form agy documents.
    assert_eq!(call("~/transcript.jsonl"), None);
    // An unreadable transcript is not a reset and adds no text.
    assert_eq!(call(f.home.path().to_str().unwrap()), None);
    assert_eq!(call(""), None);
    fs::write(f.team("TEAM.md"), "changed").unwrap();
    let text = call(f.home.path().to_str().unwrap()).unwrap();
    assert!(text.contains("- .yolo-team/TEAM.md\n") && !text.contains("DIRECTIVES"));
    // A new agy process is a resume.
    let mut child = Command::new("timeout")
        .arg("60")
        .arg(env!("CARGO_BIN_EXE_yolo-team"))
        .args(["facts", "--hook", "agy"])
        .current_dir(f.home.path())
        .env_clear()
        .env("HOME", f.home.path())
        .env("YOLOCTL_TEAM_SELECTOR", &f.selector)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut payload = agy("PreInvocation", ONE, Some(0));
    payload["transcriptPath"] = path.into();
    child
        .stdin
        .take()
        .unwrap()
        .write_all(payload.to_string().as_bytes())
        .unwrap();
    let out = child.wait_with_output().unwrap();
    assert!(String::from_utf8_lossy(&out.stdout).contains("STANDING.md"));
}

#[test]
fn shims_exchange_an_opaque_memory_per_session() {
    for agent in ["opencode", "pi"] {
        let f = Fixture::new(agent, "manager");
        let (s, t) = sessions(agent);
        let first = serde_json::json!({"session": s, "memory": null});
        let (memory, text) = f.shim(agent, first.clone());
        assert_eq!(text, ALL);
        assert!(memory.is_object());
        let (same, text) = f.shim(agent, serde_json::json!({"session": s, "memory": memory}));
        assert_eq!(text, "");
        assert_eq!(same, memory);
        // Another session's memory is not applied.
        let (_, text) = f.shim(agent, serde_json::json!({"session": t, "memory": memory}));
        assert_eq!(text, ALL);
        // A reset is the shim dropping its memory.
        let (_, text) = f.shim(agent, first);
        assert_eq!(text, ALL);
        fs::write(f.team("DIRECTIVES.md"), "changed").unwrap();
        let (changed, text) = f.shim(agent, serde_json::json!({"session": s, "memory": memory}));
        assert_eq!(text, DIRECTIVES);
        // Not adopting the returned memory keeps the change due.
        let (_, text) = f.shim(agent, serde_json::json!({"session": s, "memory": memory}));
        assert_eq!(text, DIRECTIVES);
        let (_, text) = f.shim(agent, serde_json::json!({"session": s, "memory": changed}));
        assert_eq!(text, "");
        // Without a session no memory is returned.
        let (none, text) = f.shim(agent, serde_json::json!({"memory": memory}));
        assert_eq!(none, serde_json::Value::Null);
        assert_eq!(
            text,
            ALL.replace("DIRECTIVES.md is the largest", "STANDING.md is the largest")
        );
        assert!(!f.memory().exists());
    }
}

#[test]
fn the_hook_writes_no_diagnostics() {
    let f = Fixture::new("claude", "manager");
    let silent_failure = |out: Output| {
        assert_eq!(out.status.code(), Some(1));
        assert!(
            out.stdout.is_empty() && out.stderr.is_empty(),
            "{}",
            stderr(&out)
        );
    };
    // Argument errors, before and after the selector.
    for args in [
        &[][..],
        &["--hook"][..],
        &["--hook", "emacs"][..],
        &["--hook=claude", "x"][..],
        &["--help"][..],
    ] {
        let out = Command::new(env!("CARGO_BIN_EXE_yolo-team"))
            .arg("facts")
            .args(args)
            .env_clear()
            .env("HOME", f.home.path())
            .env("YOLOCTL_TEAM_SELECTOR", &f.selector)
            .output()
            .unwrap();
        silent_failure(out);
    }
    // Malformed events and a bad selector.
    silent_failure(f.call("claude", b"not json"));
    silent_failure(f.call("claude", b"{\"hook_event_name\": "));
    fs::write(&f.selector, "{\"box\": \"lead-one\"}").unwrap();
    silent_failure(f.event("claude", "UserPromptSubmit", Some(S)));
    f.select("claude", "manager");
    // An unavailable memory still delivers, without a warning.
    fs::write(f.memory(), "not a directory").unwrap();
    for _ in 0..2 {
        let out = f.event("claude", "UserPromptSubmit", Some(S));
        assert!(
            out.status.success() && out.stderr.is_empty(),
            "{}",
            stderr(&out)
        );
        assert!(!out.stdout.is_empty());
    }
}

#[test]
fn invalid_conversation_ids_never_share_memory() {
    for agent in ["claude", "codex"] {
        let f = Fixture::new(agent, "manager");
        assert_eq!(f.prompt(agent, ONE).as_deref(), Some(ALL));
        for _ in 0..2 {
            assert_eq!(f.prompt(agent, "invalid-id").as_deref(), Some(ALL));
        }
        // An invalid reset leaves the valid record alone.
        f.reset(agent, "invalid-id");
        assert_eq!(f.prompt(agent, ONE), None);
        assert_eq!(fs::read_dir(f.memory()).unwrap().count(), 1);
    }
    let f = Fixture::new("agy", "manager");
    for _ in 0..2 {
        assert_eq!(
            f.agy(agy("PreInvocation", "invalid-id", Some(0)))
                .as_deref(),
            Some(ALL)
        );
    }
    assert!(!f.memory().exists());
    for agent in ["opencode", "pi"] {
        let f = Fixture::new(agent, "manager");
        let (valid, _) = sessions(agent);
        let (memory, _) = f.shim(agent, serde_json::json!({"session": valid, "memory": null}));
        // A malformed ID gets no reusable memory, even with a record.
        for bad in ["invalid-id", if agent == "pi" { OPENCODE_ONE } else { ONE }] {
            let (none, text) = f.shim(agent, serde_json::json!({"session": bad, "memory": memory}));
            assert_eq!(
                (none, text.as_str()),
                (serde_json::Value::Null, ALL),
                "{bad}"
            );
        }
    }
}

#[test]
fn agy_keeps_a_known_checkpoint_while_the_transcript_is_missing() {
    let f = Fixture::new("agy", "coordinator");
    let transcript = f.home.path().join("transcript.jsonl");
    let call = || {
        let mut payload = agy("PreInvocation", ONE, Some(0));
        payload["transcriptPath"] = transcript.to_str().unwrap().into();
        f.agy(payload)
    };
    fs::write(
        &transcript,
        "{\"type\":\"USER\"}\n{\"type\":\"CHECKPOINT\"}\n",
    )
    .unwrap();
    assert_eq!(call().as_deref(), Some(ALL));
    // Missing for one prompt, then restored unchanged: no reset either time.
    fs::rename(&transcript, f.home.path().join("aside")).unwrap();
    assert_eq!(call(), None);
    fs::rename(f.home.path().join("aside"), &transcript).unwrap();
    assert_eq!(call(), None);
    // A team file changed while it is missing is still named alone.
    fs::rename(&transcript, f.home.path().join("aside")).unwrap();
    fs::write(f.team("DIRECTIVES.md"), "changed").unwrap();
    assert_eq!(call().as_deref(), Some(DIRECTIVES));
    fs::rename(f.home.path().join("aside"), &transcript).unwrap();
    assert_eq!(call(), None);
    // A later checkpoint is a compaction.
    let mut file = fs::OpenOptions::new()
        .append(true)
        .open(&transcript)
        .unwrap();
    file.write_all(b"{\"type\":\"CHECKPOINT\"}\n").unwrap();
    assert_eq!(
        call().as_deref(),
        Some(
            ALL.replace("DIRECTIVES.md is the largest", "STANDING.md is the largest")
                .as_str()
        )
    );
    assert_eq!(call(), None);
}

fn reset_failure(memory: &std::path::Path, cause: &str) -> String {
    let dir = memory.display();
    format!(
        "Could not reset the team file reminder in {dir} ({cause}). \
         For a read-only filesystem, save work in all boxes, then run \
         yoloctl space stop SPACE and yoloctl space start SPACE on the host \
         for this space. For a folder you own without write permission, run \
         chmod 700 {dir} in this box. Then resume this conversation."
    )
}

#[test]
fn a_reset_only_removes_the_record_and_names_the_folder_when_it_cannot() {
    for agent in ["claude", "codex", "agy"] {
        let f = Fixture::new(agent, "manager");
        let start = || match agent {
            "agy" => f.call("agy", agy("SessionStart", ONE, None).to_string().as_bytes()),
            _ => f.event(agent, "SessionStart", Some(ONE)),
        };
        let prompt = || match agent {
            "agy" => f.agy(agy("PreInvocation", ONE, Some(0))),
            _ => f.prompt(agent, ONE),
        };
        // A reset writes nothing: without a memory folder it creates none.
        let out = start();
        assert!(out.status.success() && out.stdout.is_empty() && out.stderr.is_empty());
        assert!(!f.memory().exists());
        assert_eq!(prompt().as_deref(), Some(ALL));
        // Claude and Codex show the failure as a warning; agy on stderr.
        let failed = |out: Output, cause: &str| {
            let line = reset_failure(&f.memory(), cause);
            if agent == "agy" {
                assert_eq!(out.status.code(), Some(1));
                assert!(out.stdout.is_empty());
                assert_eq!(stderr(&out), line + "\n");
            } else {
                assert!(
                    out.status.success() && out.stderr.is_empty(),
                    "{}",
                    stderr(&out)
                );
                let warning: serde_json::Value = serde_json::from_slice(&out.stdout).unwrap();
                assert_eq!(warning, serde_json::json!({"systemMessage": line}));
            }
        };
        // A folder that cannot be opened.
        let aside = f.home.path().join("aside");
        fs::rename(f.memory(), &aside).unwrap();
        fs::write(f.memory(), "not a directory").unwrap();
        failed(start(), "Not a directory (os error 20)");
        fs::remove_file(f.memory()).unwrap();
        fs::rename(&aside, f.memory()).unwrap();
        // A record that cannot be removed, unless the tests run as root.
        let mode =
            |bits| fs::set_permissions(f.memory(), fs::Permissions::from_mode(bits)).unwrap();
        mode(0o500);
        if fs::write(f.memory().join("probe"), "").is_err() {
            failed(start(), "Permission denied (os error 13)");
        }
        // The named step: chmod 700, then a reset is silent and complete.
        mode(0o700);
        let out = start();
        assert!(out.status.success() && out.stdout.is_empty() && out.stderr.is_empty());
        assert_eq!(prompt().as_deref(), Some(ALL));
    }
}

#[test]
fn an_observed_agy_reset_is_recorded_before_the_output() {
    let f = Fixture::new("agy", "coordinator");
    let transcript = f.home.path().join("transcript.jsonl");
    let payload = || {
        let mut payload = agy("PreInvocation", ONE, Some(0));
        payload["transcriptPath"] = transcript.to_str().unwrap().into();
        payload
    };
    fs::write(&transcript, "{\"type\":\"USER\"}\n").unwrap();
    assert_eq!(f.agy(payload()).as_deref(), Some(ALL));
    // A compaction is observed, but the reminder cannot be written.
    let mut file = fs::OpenOptions::new()
        .append(true)
        .open(&transcript)
        .unwrap();
    file.write_all(b"{\"type\":\"CHECKPOINT\"}\n").unwrap();
    let mut child = f.command("agy").spawn().unwrap();
    drop(child.stdout.take());
    let _ = child
        .stdin
        .take()
        .unwrap()
        .write_all(payload().to_string().as_bytes());
    assert!(!child.wait().unwrap().success());
    // The evidence is gone by the next prompt; the reset still holds.
    fs::remove_file(&transcript).unwrap();
    assert_eq!(f.agy(payload()).as_deref(), Some(ALL));
    assert_eq!(f.agy(payload()), None);
}
