use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

const LEGACY_BOARD: &str = "Main: head · pushed: previous · updated 18:20 UTC\n\n\
## In progress\n| Ticket | Stage | Owner | Waits on | Next |\n|---|---|---|---|---|\n\
| [existing](tasks/existing/) | ▶️ Review | sol | human: [question](m:ref) | evaluate \\| compare |\n\n\
## To do\n| Ticket | Stage | Why / reopens when |\n|---|---|---|\n\
| [missing](tasks/missing/) | ⚪ Plan | after review |\n\n\
## Done\n| Ticket | Commit | Date | Notes |\n|---|---|---|---|\n\
| [legacy](tasks/legacy/) | abc | 12-10 | first delivery |\n\
| [complete](tasks/complete/) | def | 2026-12-10 | full date |\n";
const LEGACY_ARCHIVE: &str = "# Archived tickets\n\n| Ticket | Commit | Date | Notes |\n|---|---|---|---|\n\
| [existing](tasks/existing/) | from-before | 12-08 | earlier completion |\n\
| [existing](tasks/existing/) | from-before | 12-08 | earlier completion |\n";

struct Project {
    root: tempfile::TempDir,
    team: PathBuf,
}

impl Project {
    fn new() -> Self {
        let root = tempfile::tempdir().unwrap();
        let team = root.path().join(".yolo-team");
        fs::create_dir(&team).unwrap();
        Self { root, team }
    }

    fn run(&self, args: &[&str]) -> Output {
        run(self.root.path(), args)
    }

    fn ok(&self, args: &[&str]) {
        let out = self.run(args);
        assert!(
            out.status.success(),
            "{args:?}: {}",
            String::from_utf8_lossy(&out.stderr)
        );
    }

    fn refused(&self, args: &[&str], message: &str) {
        let out = self.run(args);
        assert!(!out.status.success());
        assert!(
            String::from_utf8_lossy(&out.stderr).contains(message),
            "{}",
            String::from_utf8_lossy(&out.stderr)
        );
    }

    fn write(&self, name: &str, body: &[u8]) {
        let path = self.team.join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, body).unwrap();
    }

    fn read(&self, name: &str) -> String {
        fs::read_to_string(self.team.join(name)).unwrap()
    }
}

fn run(cwd: &Path, args: &[&str]) -> Output {
    Command::new(env!("CARGO_BIN_EXE_yolo-team"))
        .current_dir(cwd)
        .args(args)
        .env("TZ", "UTC")
        .output()
        .unwrap()
}

#[test]
fn new_set_done_and_header_preserve_ticket_body() {
    let p = Project::new();
    p.ok(&["ticket", "new", "sample"]);
    let task = "tasks/sample/TASK.md";
    assert!(p.read(task).starts_with("```yolo-team-ticket\n"));
    let mut existing = fs::read(p.team.join(task)).unwrap();
    let suffix = b"\r\nfollow-up \xff\x00\n";
    existing.extend_from_slice(suffix);
    p.write(task, &existing);
    p.refused(&["ticket", "new", "sample"], "already exists");
    p.ok(&[
        "ticket",
        "set",
        "sample",
        "--section",
        "in-progress",
        "--stage",
        "Plan Check",
        "--state",
        "active",
        "--owner",
        "dev",
        "--waits-on",
        "human: [review](m:ref)",
        "--next",
        "A | B",
    ]);
    let board = p.read("BOARD.md");
    assert!(board.contains(
        "| [sample](tasks/sample/) | ▶️ Plan Check | dev | human: [review](m:ref) | A \\| B |"
    ));
    p.ok(&["ticket", "set", "sample", "--owner=", "--waits-on", ""]);
    assert!(p.read("BOARD.md").contains("▶️ Plan Check | — | — |"));
    p.ok(&["board", "--main", "aaa", "--pushed", "bbb"]);
    p.refused(
        &[
            "ticket",
            "done",
            "sample",
            "--commit",
            "abc",
            "--date",
            "2026-02-29",
        ],
        "YYYY-MM-DD",
    );
    assert!(!p.read("BOARD.md").contains(" | abc |"));
    p.ok(&[
        "ticket",
        "done",
        "sample",
        "--commit",
        "abc",
        "--date",
        "2024-02-29",
        "--notes",
        "passed",
    ]);
    let board = p.read("BOARD.md");
    assert!(board.starts_with("Main: aaa · pushed: bbb · updated "));
    assert!(board.contains("| [sample](tasks/sample/) | abc | 2024-02-29 | passed |"));
    assert!(fs::read(p.team.join(task)).unwrap().ends_with(suffix));
}

#[test]
fn archived_completions_are_frozen_across_reopen_and_render() {
    let p = Project::new();
    p.write("BOARD.md", LEGACY_BOARD.as_bytes());
    p.write("ARCHIVED.md", LEGACY_ARCHIVE.as_bytes());
    p.ok(&["board", "--adopt"]);
    p.ok(&["ticket", "new", "redo"]);
    p.ok(&[
        "ticket",
        "done",
        "redo",
        "--commit",
        "commitA",
        "--date",
        "2026-12-10",
        "--notes",
        "first notes",
    ]);
    p.ok(&["ticket", "set", "redo", "--pushed-in", "pushA"]);
    p.ok(&["ticket", "done", "redo", "--commit", "commitA"]);
    p.ok(&[
        "ticket",
        "set",
        "redo",
        "--date",
        "2026-12-11",
        "--notes",
        "mutable notes",
        "--pushed-in",
        "pushA",
    ]);
    p.ok(&[
        "ticket",
        "set",
        "redo",
        "--section",
        "todo",
        "--state",
        "unstarted",
    ]);
    assert!(
        p.read("BOARD.md")
            .contains("| [redo](tasks/redo/) | ⚪ Plan |")
    );
    assert!(
        p.read("ARCHIVED.md")
            .contains("| commitA | 2026-12-10 | first notes |")
    );
    p.ok(&[
        "ticket",
        "done",
        "redo",
        "--commit",
        "commitB",
        "--date",
        "2026-12-14",
        "--notes",
        "second notes",
    ]);
    p.ok(&["ticket", "set", "redo", "--pushed-in", "pushB"]);
    p.ok(&["ticket", "set", "redo", "--pushed-in", "pushB"]);
    p.ok(&["board"]);
    p.ok(&["board"]);
    let archive = p.read("ARCHIVED.md");
    assert_eq!(
        archive
            .matches("| commitA | 2026-12-10 | first notes |")
            .count(),
        1
    );
    assert_eq!(
        archive
            .matches("| commitB | 2026-12-14 | second notes |")
            .count(),
        1
    );
    assert_eq!(
        archive
            .matches("| from-before | 12-08 | earlier completion |")
            .count(),
        1
    );
    assert!(archive.find("commitB").unwrap() < archive.find("commitA").unwrap());
    assert!(!p.read("BOARD.md").contains("tasks/redo/"));
    p.ok(&["ticket", "set", "redo", "--commit", "commitC"]);
    assert!(p.read("BOARD.md").contains(" | commitC |"));
    assert_eq!(p.read("ARCHIVED.md"), archive);
    p.ok(&[
        "ticket",
        "done",
        "redo",
        "--cancelled",
        "duplicate [decision](m:c)",
        "--date",
        "2026-12-16",
        "--notes",
        "confirmed",
    ]);
    p.ok(&["board"]);
    assert!(
        p.read("ARCHIVED.md")
            .contains("| — | 2026-12-16 | Cancelled: duplicate [decision](m:c) · confirmed |")
    );
}

#[test]
fn adoption_preserves_current_views_and_resumes_a_partial_pass() {
    let p = Project::new();
    let body = b"# Existing\r\n\r\nOlder notes.\r\n";
    p.write("tasks/existing/TASK.md", body);
    p.write("tasks/evidence-only/RESULT.txt", b"kept");
    p.write("BOARD.md", LEGACY_BOARD.as_bytes());
    p.write("ARCHIVED.md", LEGACY_ARCHIVE.as_bytes());
    p.refused(&["board"], "yolo-team board --adopt");
    p.write("BOARD-before-team-tool.md", LEGACY_BOARD.as_bytes());
    p.write("ARCHIVED-before-team-tool.md", LEGACY_ARCHIVE.as_bytes());
    let managed = b"```yolo-team-ticket\nsection: todo\nstate: postponed\nstage: QA\norder: 2\n```\n\n# Partial first pass\n";
    p.write("tasks/missing/TASK.md", managed);
    p.refused(
        &["board", "--adopt"],
        "Settle all listed rows and records by hand before any render",
    );
    assert_eq!(p.read("BOARD.md"), LEGACY_BOARD);
    assert_eq!(p.read("ARCHIVED.md"), LEGACY_ARCHIVE);
    assert_eq!(
        fs::read(p.team.join("tasks/existing/TASK.md")).unwrap(),
        body
    );
    let managed = b"```yolo-team-ticket\nsection: todo\nstate: unstarted\nstage: Plan\nnotes: after review\norder: 2\n```\n\n# Partial first pass\n";
    p.write("tasks/missing/TASK.md", managed);
    p.ok(&["board", "--adopt"]);
    p.ok(&["board", "--adopt"]);
    assert_eq!(p.read("BOARD-before-team-tool.md"), LEGACY_BOARD);
    assert_eq!(p.read("ARCHIVED-before-team-tool.md"), LEGACY_ARCHIVE);
    assert!(
        fs::read(p.team.join("tasks/existing/TASK.md"))
            .unwrap()
            .ends_with(body)
    );
    assert_eq!(
        fs::read(p.team.join("tasks/missing/TASK.md")).unwrap(),
        managed
    );
    assert!(p.read("tasks/legacy/TASK.md").ends_with("# legacy\n"));
    assert!(
        p.read("BOARD.md")
            .contains("| abc | — | Legacy date 12-10 · first delivery |")
    );
    assert!(
        p.read("BOARD.md")
            .contains("| def | 2026-12-10 | full date |")
    );
    assert!(p.read("BOARD.md").contains("| ⚪ Plan | after review |"));
    assert!(!p.team.join("tasks/evidence-only/TASK.md").exists());
    p.ok(&["ticket", "set", "legacy", "--date", "2026-12-10"]);
    assert!(p.read("BOARD.md").contains("| abc | 2026-12-10 |"));
}

#[test]
fn project_selection_and_namespace_refusals() {
    let p = Project::new();
    let other = Project::new();
    let deep = p.root.path().join("nested/worktree");
    fs::create_dir_all(&deep).unwrap();
    assert!(run(&deep, &["ticket", "new", "outer"]).status.success());
    let explicit = other.root.path().to_str().unwrap();
    assert!(
        run(
            &deep,
            &["--project", explicit, "ticket", "new", "elsewhere"]
        )
        .status
        .success()
    );
    assert!(p.read("BOARD.md").contains("tasks/outer/"));
    assert!(!p.read("BOARD.md").contains("tasks/elsewhere/"));
    assert!(other.read("BOARD.md").contains("tasks/elsewhere/"));
    p.refused(&["ticket", "new", "../escaped"], "single path component");
    let lock = p.team.join(".board-lock");
    fs::create_dir(&lock).unwrap();
    p.refused(
        &["ticket", "set", "outer", "--stage", "QA"],
        lock.to_str().unwrap(),
    );
    fs::remove_dir(lock).unwrap();
    p.ok(&["ticket", "set", "outer", "--stage", "QA"]);
    let out = other.team.join("tasks/elsewhere");
    std::os::unix::fs::symlink(&out, p.team.join("tasks/linked")).unwrap();
    let before = other.read("tasks/elsewhere/TASK.md");
    p.refused(
        &["ticket", "set", "linked", "--stage", "Changed"],
        "symlink",
    );
    assert_eq!(other.read("tasks/elsewhere/TASK.md"), before);
}

#[test]
fn ticket_set_registers_a_legacy_archive_only_ticket() {
    let p = Project::new();
    let legacy = b"# Archive-only work\n\nOriginal details.\r\n";
    p.write("tasks/archive-only/TASK.md", legacy);
    p.write("BOARD.md", LEGACY_BOARD.as_bytes());
    p.write(
        "ARCHIVED.md",
        b"# Archived tickets\n\n| Ticket | Commit | Date | Notes |\n|---|---|---|---|\n\
| [archive-only](tasks/archive-only/) | from-before | 12-08 | prior result |\n",
    );
    p.ok(&["board", "--adopt"]);
    assert!(
        fs::read(p.team.join("tasks/archive-only/TASK.md"))
            .unwrap()
            .ends_with(legacy)
    );
    p.refused(&["ticket", "new", "archive-only"], "already exists");
    p.ok(&[
        "ticket",
        "set",
        "archive-only",
        "--section",
        "in-progress",
        "--state",
        "active",
        "--stage",
        "QA",
    ]);
    assert!(
        p.read("BOARD.md")
            .contains("| [archive-only](tasks/archive-only/) | ▶️ QA |")
    );
    assert!(
        fs::read(p.team.join("tasks/archive-only/TASK.md"))
            .unwrap()
            .ends_with(legacy)
    );
    let row = "| [archive-only](tasks/archive-only/) | from-before | 12-08 | prior result |";
    assert_eq!(p.read("ARCHIVED.md").matches(row).count(), 1);
    p.ok(&["board"]);
    assert_eq!(p.read("ARCHIVED.md").matches(row).count(), 1);
}

#[test]
fn replacing_private_files_keeps_the_modes_without_snapshots() {
    use std::os::unix::fs::PermissionsExt;
    use std::os::unix::process::CommandExt;

    let p = Project::new();
    p.write("BOARD.md", LEGACY_BOARD.as_bytes());
    p.write("ARCHIVED.md", LEGACY_ARCHIVE.as_bytes());
    p.write("tasks/existing/TASK.md", b"# Private notes\n");
    for directory in [
        p.root.path(),
        &p.team,
        &p.team.join("tasks"),
        &p.team.join("tasks/existing"),
    ] {
        fs::set_permissions(directory, fs::Permissions::from_mode(0o755)).unwrap();
    }
    let mode = |name| {
        fs::metadata(p.team.join(name))
            .unwrap()
            .permissions()
            .mode()
            & 0o777
    };
    let expected = [
        ("BOARD.md", 0o600),
        ("ARCHIVED.md", 0o640),
        ("tasks/existing/TASK.md", 0o600),
    ];
    for (name, bits) in expected {
        fs::set_permissions(p.team.join(name), fs::Permissions::from_mode(bits)).unwrap();
    }
    let run = |args: &[&str]| {
        let mut command = Command::new(env!("CARGO_BIN_EXE_yolo-team"));
        command.current_dir(p.root.path()).args(args);
        // Change only the child process's umask, without racing the other tests.
        unsafe {
            command.pre_exec(|| {
                libc::umask(0o022);
                Ok(())
            });
        }
        let output = command.output().unwrap();
        assert!(
            output.status.success(),
            "{}",
            String::from_utf8_lossy(&output.stderr)
        );
    };
    run(&["board", "--adopt"]);
    run(&["ticket", "set", "existing", "--notes", "private update"]);
    for (name, bits) in expected {
        assert_eq!(mode(name), bits, "{name}");
    }
    fs::remove_file(p.team.join("BOARD.md")).unwrap();
    fs::remove_file(p.team.join("ARCHIVED.md")).unwrap();
    run(&["board"]);
    assert_eq!(mode("BOARD.md"), 0o644);
    assert_eq!(mode("ARCHIVED.md"), 0o644);
    assert!(!p.team.join("BOARD-before-team-tool.md").exists());
    assert!(!p.team.join("ARCHIVED-before-team-tool.md").exists());
}

#[test]
fn no_commit_results_archive_and_explicit_push_receipts_remain_independent() {
    let p = Project::new();
    p.ok(&["ticket", "new", "audit"]);
    p.ok(&["ticket", "new", "depends", "--next", "after audit"]);
    p.refused(&["ticket", "done", "audit", "--no-commit"], "with notes");
    let out = p.run(&[
        "ticket",
        "done",
        "audit",
        "--no-commit",
        "--notes",
        "report",
        "--date",
        "2026-12-10",
    ]);
    assert!(
        out.status.success(),
        "{}",
        String::from_utf8_lossy(&out.stderr)
    );
    assert!(String::from_utf8_lossy(&out.stdout).contains("depends names audit"));
    p.ok(&[
        "ticket",
        "done",
        "audit",
        "--no-commit",
        "--notes",
        "report",
    ]);
    p.ok(&["board"]);
    let archive = p.read("ARCHIVED.md");
    assert_eq!(archive.matches("| — | 2026-12-10 | report |").count(), 1);
    assert!(!p.read("BOARD.md").contains("tasks/audit/"));
    p.ok(&["ticket", "new", "code"]);
    p.ok(&["ticket", "done", "code", "--commit", "abc"]);
    p.ok(&["board", "--pushed", "abc"]);
    assert!(p.read("BOARD.md").contains("tasks/code/"));
    p.ok(&[
        "ticket",
        "set",
        "code",
        "--commit",
        "abc",
        "--pushed-in",
        "abc",
    ]);
    assert!(p.read("ARCHIVED.md").contains("tasks/code/"));
}

#[test]
fn adoption_collects_conflicts_and_unrepresentable_lines_before_any_write() {
    let p = Project::new();
    p.ok(&["ticket", "new", "one"]);
    p.ok(&["ticket", "new", "two"]);
    let mut board = p.read("BOARD.md");
    board = board.replace("[one](tasks/one/) | ⚪ Plan", "[one](tasks/one/) | ⏸ Build");
    board = board.replace("[two](tasks/two/) | ⚪ Plan", "[two](tasks/two/) | ⏸ QA");
    board.push_str("unrepresentable prose\n| malformed row |\n");
    p.write("BOARD.md", board.as_bytes());
    let archive = p.read("ARCHIVED.md");
    let records = [p.read("tasks/one/TASK.md"), p.read("tasks/two/TASK.md")];
    let out = p.run(&["board", "--adopt"]);
    assert!(!out.status.success());
    let diagnostic = String::from_utf8_lossy(&out.stderr);
    for expected in [
        "tasks/one/TASK.md",
        "tasks/two/TASK.md",
        "unrepresentable prose",
        "malformed row",
        "Do not run ticket commands or ordinary board between fixes",
    ] {
        assert!(diagnostic.contains(expected), "{diagnostic}");
    }
    assert_eq!(p.read("BOARD.md"), board);
    assert_eq!(p.read("ARCHIVED.md"), archive);
    assert_eq!(p.read("tasks/one/TASK.md"), records[0]);
    assert_eq!(p.read("tasks/two/TASK.md"), records[1]);
}

#[test]
fn archive_adoption_covers_generated_rows_and_keeps_unclaimed_rows() {
    let p = Project::new();
    p.ok(&[
        "ticket",
        "new",
        "active",
        "--section",
        "in-progress",
        "--state",
        "active",
    ]);
    p.ok(&["ticket", "new", "cancelled"]);
    p.ok(&[
        "ticket",
        "done",
        "cancelled",
        "--cancelled",
        "duplicate",
        "--notes",
        "explained",
    ]);
    let mut archive = p.read("ARCHIVED.md");
    archive.push_str("| [active](tasks/active/) | abc | 2026-12-10 | former result |\n| [active](tasks/active/) | abc | 2026-12-10 | former result |\n| unclaimed | — | 12-10 | legacy |\n");
    p.write("ARCHIVED.md", archive.as_bytes());
    p.write("ARCHIVED-before-team-tool.md", archive.as_bytes());
    p.ok(&["board", "--adopt"]);
    p.ok(&["board", "--adopt"]);
    p.ok(&["board"]);
    let result = p.read("ARCHIVED.md");
    assert_eq!(result.matches("former result").count(), 1);
    assert_eq!(
        result.matches("Cancelled: duplicate · explained").count(),
        1
    );
    assert_eq!(
        result.matches("| unclaimed | — | 12-10 | legacy |").count(),
        1
    );
    assert!(p.read("BOARD.md").contains("tasks/active/"));
    assert_eq!(p.read("ARCHIVED-before-team-tool.md"), archive);
}

fn fixture(name: &str) -> Project {
    fn copy(source: &Path, target: &Path) {
        for entry in fs::read_dir(source).unwrap() {
            let entry = entry.unwrap();
            // The old lock fixture is only for the read-only reminder. The
            // board's command lock must be acquired by this invocation.
            if entry.file_name() == ".board-lock" {
                continue;
            }
            let name = entry.file_name();
            let name = name.to_str().unwrap();
            let dest = target.join(name.strip_suffix(".fixture").unwrap_or(name));
            if entry.file_type().unwrap().is_dir() {
                fs::create_dir(&dest).unwrap();
                copy(&entry.path(), &dest);
            } else {
                fs::copy(entry.path(), dest).unwrap();
            }
        }
    }
    let p = Project::new();
    let source = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("tests/fixtures")
        .join(name);
    copy(&source, &p.team);
    p
}

#[test]
fn previous_store_fixtures_convert_and_repeat_without_a_second_history_entry() {
    let p = fixture("with-history");
    let saved = p.read("ARCHIVED-before-team-tool.md");
    p.ok(&["board", "--adopt"]);
    p.ok(&["board", "--adopt"]);
    assert!(
        p.read("BOARD.md")
            .starts_with("Main: df91933d7 · pushed: ce84dbee7")
    );
    let archive = p.read("ARCHIVED.md");
    for result in [
        "earlier result",
        "different result",
        "first delivery",
        "nameless historical completion",
    ] {
        assert_eq!(archive.matches(result).count(), 1, "{archive}");
    }
    assert_eq!(p.read("ARCHIVED-before-team-tool.md"), saved);
    assert!(
        p.read("tasks/reopened/TASK.md")
            .ends_with("Keep reopened ticket body.\n")
    );
    assert!(p.read("BOARD.md").contains("continue the edited work"));
    let p = fixture("empty-history");
    p.ok(&["board", "--adopt"]);
    p.ok(&["board"]);
    assert!(!p.team.join("tasks").exists());
    let p = fixture("hand-written");
    let out = p.run(&["board", "--adopt"]);
    assert!(!out.status.success());
    let diagnostic = String::from_utf8_lossy(&out.stderr);
    assert!(
        diagnostic.contains("tasks/first/TASK.md") && diagnostic.contains("tasks/second/TASK.md")
    );
    assert!(p.read("BOARD.md").contains("new-owner-a"));
}

#[test]
fn board_warnings_use_the_current_records_and_layout_exceptions() {
    let p = fixture("with-history");
    p.ok(&["board", "--adopt"]);
    p.ok(&["ticket", "set", "live", "--owner", ""]);
    p.write("tasks/evidence-only/RESULT.txt", b"report");
    p.write("BUDGET.md", b"extra");
    let out = p.run(&["board"]);
    assert!(out.status.success());
    let warnings = String::from_utf8_lossy(&out.stdout);
    for expected in [
        "live is active without an owner.",
        "tasks/evidence-only has no ticket record.",
        "worktrees/closed belongs to a closed ticket.",
        "BUDGET.md is outside the proposed layout.",
    ] {
        assert!(warnings.contains(expected), "{warnings}");
    }
    for exempt in [
        "cache is outside",
        "logs is outside",
        ".yolo-team-leftover.tmp is outside",
        "ARCHIVED-before-team-tool.md is outside",
    ] {
        assert!(!warnings.contains(exempt), "{warnings}");
    }
}

const RECEIPT: &str =
    "a push receipt needs a Done ticket with a commit. Set --commit and --section done first";

#[test]
fn a_damaged_record_is_repaired_with_ticket_set() {
    let p = Project::new();
    let damaged = b"```yolo-team-ticket\nsection: todo\nstate: completed\nstage: Merge\ncommit: abc\norder: 1\npushed_in: push\n```\n\n# By hand\n";
    p.ok(&["ticket", "new", "other"]);
    p.write("tasks/first/TASK.md", damaged);
    let before = p.read("tasks/other/TASK.md");
    // Another ticket's command stops before a write and names the damaged file.
    p.refused(
        &["ticket", "set", "other", "--owner", "dev"],
        "read tasks/first/TASK.md",
    );
    p.refused(&["board"], RECEIPT);
    assert_eq!(p.read("tasks/other/TASK.md"), before);
    // A change that doesn't repair the record is refused and saves nothing.
    p.refused(&["ticket", "set", "first", "--owner", "dev"], RECEIPT);
    assert_eq!(p.read("tasks/first/TASK.md").as_bytes(), damaged);
    // The advice of the refusal works.
    p.ok(&[
        "ticket",
        "set",
        "first",
        "--commit",
        "abc",
        "--section",
        "done",
    ]);
    assert!(
        p.read("ARCHIVED.md")
            .contains("| [first](tasks/first/) | abc |")
    );
    assert!(p.read("tasks/first/TASK.md").ends_with("\n\n# By hand\n"));

    // Two damaged records don't hold each other.
    p.write("tasks/first/TASK.md", damaged);
    p.write("tasks/second/TASK.md", damaged);
    p.refused(
        &["ticket", "set", "first", "--section", "todo"],
        "read tasks/second/TASK.md",
    );
    assert!(!p.read("tasks/first/TASK.md").contains("pushed_in"));
    p.ok(&["ticket", "set", "second", "--section", "todo"]);
    let board = p.read("BOARD.md");
    assert!(board.contains("[first](tasks/first/)") && board.contains("[second](tasks/second/)"));
}

#[test]
fn a_header_below_other_lines_keeps_its_fields() {
    let header = "```yolo-team-ticket\nsection: in-progress\nstate: active\nstage: QA\nowner: dev\norder: 7\n```\n";
    let row = "| [sample](tasks/sample/) | ▶️ QA | dev | — | next |";
    for (name, content, body) in [
        (
            "title",
            format!("# Sample\n\n{header}\nText\n"),
            "# Sample\n\nText\n",
        ),
        (
            "blank line",
            format!("\n{header}\n# Sample\n"),
            "# Sample\n",
        ),
        (
            "byte order mark",
            format!("\u{feff}{header}\n# Sample\n"),
            "# Sample\n",
        ),
        (
            "CRLF",
            format!("{header}\n# Sample\n").replace('\n', "\r\n"),
            "# Sample\r\n",
        ),
    ] {
        let p = Project::new();
        p.write("tasks/sample/TASK.md", content.as_bytes());
        p.ok(&["ticket", "set", "sample", "--next", "next"]);
        assert!(
            p.read("BOARD.md").contains(row),
            "{name}: {}",
            p.read("BOARD.md")
        );
        let saved = p.read("tasks/sample/TASK.md");
        assert!(
            saved.starts_with("```yolo-team-ticket\n"),
            "{name}: {saved}"
        );
        assert_eq!(
            saved.matches("yolo-team-ticket").count(),
            1,
            "{name}: {saved}"
        );
        assert!(
            saved.ends_with(&format!("order: 7\n```\n\n{body}")),
            "{name}: {saved}"
        );
    }

    // A quoted example is not a header.
    let p = Project::new();
    let quoted = format!("# Sample\n\n````markdown\n{header}````\n");
    p.write("tasks/sample/TASK.md", quoted.as_bytes());
    p.ok(&["ticket", "set", "sample", "--owner", "sol"]);
    assert!(
        p.read("BOARD.md")
            .contains("| [sample](tasks/sample/) | ⚪ Plan |")
    );
    assert!(p.read("tasks/sample/TASK.md").ends_with(&quoted));
}

#[test]
fn a_forgotten_name_creates_no_ticket() {
    let p = Project::new();
    p.refused(
        &["ticket", "new", "--owner=dev"],
        "expected board or ticket new/set/done",
    );
    assert!(!p.team.join("tasks").exists());
    // A ticket that an earlier version created stays reachable.
    p.write("tasks/--owner=dev/TASK.md", b"```yolo-team-ticket\nsection: todo\nstate: unstarted\nstage: Plan\norder: 1\n```\n\n# x\n");
    p.ok(&["ticket", "done", "--owner=dev", "--cancelled", "wrong name"]);
}

#[test]
fn help_is_shown_after_a_name_or_a_field() {
    let p = Project::new();
    for args in [
        &["ticket", "new", "sample", "--help"][..],
        &["ticket", "set", "sample", "-h"],
        &["ticket", "done", "sample", "--commit", "abc", "--help"],
        &["board", "--main", "abc", "-h"],
    ] {
        let out = p.run(args);
        assert!(
            out.status.success(),
            "{args:?}: {}",
            String::from_utf8_lossy(&out.stderr)
        );
        assert!(String::from_utf8_lossy(&out.stdout).starts_with("Manage the shared project's"));
    }
    assert!(!p.team.join("tasks").exists());
    p.ok(&["ticket", "new", "sample", "--notes", "--help"]);
    assert!(p.read("BOARD.md").contains("| --help |"));
}
