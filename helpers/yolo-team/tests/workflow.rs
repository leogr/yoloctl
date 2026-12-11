use std::fs;
use std::path::{Path, PathBuf};
use std::process::{Command, Output};

const LEGACY_BOARD: &str = "Main: head · pushed: previous · updated 18:20 UTC\n\n\
## In progress\n| Ticket | Stage | Owner | Waits on | Next |\n|---|---|---|---|---|\n\
| [existing](tasks/existing/) | ▶️ Review | sol | human: [question](m:ref) | evaluate \\| compare |\n\n\
## To do\n| Ticket | Stage | Why / reopens when |\n|---|---|---|\n\
| [missing](tasks/missing/) | ⚪ Plan | after review |\n\n\
Parked projects are linked here.\n\n\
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
            .matches("| from-before | — | Legacy date 12-08 · earlier completion |")
            .count(),
        2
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
fn adoption_uses_original_views_and_resumes_a_partial_pass() {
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
    assert!(p.read("BOARD.md").contains("| ⏸ QA |"));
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
    assert_eq!(
        fs::read(p.team.join("tasks/archive-only/TASK.md")).unwrap(),
        legacy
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
    let row = "| [archive-only](tasks/archive-only/) | from-before | — | Legacy date 12-08 · prior result |";
    assert_eq!(p.read("ARCHIVED.md").matches(row).count(), 1);
    p.ok(&["board"]);
    assert_eq!(p.read("ARCHIVED.md").matches(row).count(), 1);
}

#[test]
fn replacing_private_files_and_taking_snapshots_keep_the_modes() {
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
    for (name, bits) in expected.into_iter().chain([
        ("BOARD-before-team-tool.md", 0o600),
        ("ARCHIVED-before-team-tool.md", 0o640),
    ]) {
        assert_eq!(mode(name), bits, "{name}");
    }
    fs::remove_file(p.team.join("BOARD.md")).unwrap();
    fs::remove_file(p.team.join("ARCHIVED.md")).unwrap();
    run(&["board"]);
    assert_eq!(mode("BOARD.md"), 0o600);
    assert_eq!(mode("ARCHIVED.md"), 0o640);
}
