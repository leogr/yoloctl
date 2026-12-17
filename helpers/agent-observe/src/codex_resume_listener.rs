use crate::new_session::{selected_airc_store, AIRC, CODEX};
use std::ffi::OsStr;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

const ACTIVE: i32 = 10;
const DISCONNECTED: i32 = 11;
const UNKNOWN: i32 = 12;
const FAILED: i32 = 13;

#[derive(Debug, PartialEq, Eq)]
enum ClientStatus {
    Ready,
    Active,
    Disconnected,
    Unknown,
}

// Only a connected client of this account with no waiter or delivery consumer
// may start a subscriber. A pending batch does not block it: AIRC skips that
// batch for a new subscriber and delivers a notice instead. One report has
// one identity header and exactly one of each listener row.
fn parse_status(text: &str, account: &str) -> ClientStatus {
    use ClientStatus::*;
    let mut lines = text.lines();
    let Some((connection, identity)) = lines.next().and_then(|line| line.split_once("; ")) else {
        return Disconnected;
    };
    let expected_account = matches!(connection, "connected" | "stopped")
        && identity
            .split_once("); epoch=")
            .and_then(|(identity, _)| identity.split_once('('))
            .is_some_and(|(_, actual)| actual == account);
    // A stopped client's saved state has an unknown waiter and no consumer row.
    if !expected_account || connection == "stopped" {
        return Disconnected;
    }
    let (mut delivery, mut waiter, mut consumer) = (None, None, None);
    for line in lines {
        let (row, value) = if let Some(value) = line.strip_prefix("delivery: ") {
            (&mut delivery, value)
        } else if let Some(value) = line.strip_prefix("waiter: ") {
            (&mut waiter, value)
        } else if let Some(value) = line.strip_prefix("delivery consumer: ") {
            (&mut consumer, value)
        } else if identity_header(line) || ROWS.iter().any(|row| line.starts_with(row)) {
            // A second identity or a malformed listener row is ambiguous.
            return Unknown;
        } else {
            continue;
        };
        if row.replace(value).is_some() {
            return Unknown;
        }
    }
    let (Some(delivery), Some(waiter), Some(consumer)) = (delivery, waiter, consumer) else {
        return Unknown;
    };
    if !delivery_row(delivery) {
        return Unknown;
    }
    match (waiter, consumer) {
        ("none", "none") => Ready,
        _ if waiter.starts_with("armed ")
            || consumer.starts_with("subscribe ")
            || consumer.starts_with("wait ") =>
        {
            Active
        }
        _ => Unknown,
    }
}

const ROWS: [&str; 3] = ["delivery:", "waiter:", "delivery consumer:"];

// `STATE; NICK(ACCOUNT); epoch=...`. The informational
// `connected; no automatic reconnect or resend` line is not one.
fn identity_header(line: &str) -> bool {
    ["connected; ", "stopped; ", "unavailable; "]
        .iter()
        .any(|state| line.starts_with(state))
        && line.contains("); epoch=")
}

// `unused`, or a cursor row with exactly one `pending=none` or `pending=UUID`.
// Every field is checked: a repeated, malformed or missing field fails.
fn delivery_row(value: &str) -> bool {
    if value == "unused" {
        return true;
    }
    let mut keys = Vec::new();
    let mut pending = false;
    for (at, field) in value.split(' ').enumerate() {
        let Some((key, value)) = field.split_once('=') else {
            return false;
        };
        if key.is_empty() || keys.contains(&key) || (at == 0) != (key == "cursor") {
            return false;
        }
        keys.push(key);
        match key {
            "cursor" if value.is_empty() || !value.bytes().all(|b| b.is_ascii_digit()) => {
                return false
            }
            "pending" if value != "none" && !crate::is_uuid(value) => return false,
            "pending" => pending = true,
            _ => {}
        }
    }
    pending
}

fn read_status(airc: &OsStr, state: &OsStr, account: &str) -> ClientStatus {
    // The pinned client's status is one bounded local IPC request. Its output
    // stays in this process because it also contains channel and send records.
    let Ok(output) = Command::new(airc)
        .arg("--state-dir")
        .arg(state)
        .args(["status", "space"])
        .stderr(Stdio::null())
        .output()
    else {
        return ClientStatus::Unknown;
    };
    let text = String::from_utf8_lossy(&output.stdout);
    if output.status.success() {
        parse_status(&text, account)
    } else if text.starts_with("! session space is stopped;") {
        // A client with no saved state prints this reply and exits 1.
        ClientStatus::Disconnected
    } else {
        ClientStatus::Unknown
    }
}

// The SSH holder keeps stdin open without sending input. Any activity,
// including EOF or the channel going away, ends this helper's subscription.
fn holder_gone(input: libc::c_int, wait_ms: i32) -> bool {
    let mut fd = libc::pollfd {
        fd: input,
        events: libc::POLLIN,
        revents: 0,
    };
    loop {
        // SAFETY: fd is a valid, writable single-entry array for poll.
        match unsafe { libc::poll(&mut fd, 1, wait_ms) } {
            n if n >= 0 => return n != 0,
            _ if io::Error::last_os_error().kind() == io::ErrorKind::Interrupted => continue,
            _ => return true,
        }
    }
}

fn stop(child: &mut Child) -> io::Result<()> {
    // SAFETY: child is our own unreaped process, so its PID cannot be reused.
    // TERM lets AIRC cancel any running adapter and keep its pending batch.
    unsafe { libc::kill(child.id() as i32, libc::SIGTERM) };
    let deadline = Instant::now() + Duration::from_secs(120);
    while child.try_wait()?.is_none() {
        if Instant::now() >= deadline {
            let _ = child.kill();
            child.wait()?;
            break;
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    Ok(())
}

// Returning false means the subscriber ended while its owner was still live.
fn supervise(child: &mut Child, input: libc::c_int) -> io::Result<bool> {
    loop {
        if holder_gone(input, 100) {
            stop(child)?;
            return Ok(true);
        }
        match child.try_wait() {
            Ok(None) => continue,
            Ok(Some(_)) => return Ok(false),
            Err(err) => {
                let _ = stop(child);
                return Err(err);
            }
        }
    }
}

fn subscriber(airc: &OsStr, state: &OsStr, wake: &[u8], thread: &[u8]) -> Command {
    let mut command = Command::new(airc);
    command
        .arg("--state-dir")
        .arg(state)
        .args(["subscribe", "space", "--wake"])
        .arg(OsStr::from_bytes(wake))
        .arg("--")
        .arg(OsStr::from_bytes(CODEX))
        .arg("--thread")
        .arg(OsStr::from_bytes(thread))
        .env("CODEX_HOME", "/home/sandbox/.codex")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    command
}

pub(crate) fn run(state: &[u8], account: &[u8], wake: &[u8], thread: &[u8]) -> i32 {
    if !selected_airc_store(state)
        || !matches!(wake, b"mentions" | b"messages" | b"all")
        || !std::str::from_utf8(thread).is_ok_and(crate::is_uuid)
        || account.len() != 24
        || account[0] != b'm'
        || !account[1..]
            .iter()
            .all(|b| b.is_ascii_lowercase() || (b'2'..=b'7').contains(b))
    {
        return 2;
    }
    let account = std::str::from_utf8(account).unwrap();
    let state = OsStr::from_bytes(state);
    start(OsStr::new(AIRC), libc::STDIN_FILENO, state, account, wake, thread)
}

// One status read decides. The subscriber then runs until its holder goes
// away; its own end is a failure, whatever the client reports afterwards.
fn start(
    airc: &OsStr,
    holder: libc::c_int,
    state: &OsStr,
    account: &str,
    wake: &[u8],
    thread: &[u8],
) -> i32 {
    let code = match read_status(airc, state, account) {
        ClientStatus::Ready => 0,
        ClientStatus::Active => ACTIVE,
        ClientStatus::Disconnected => DISCONNECTED,
        ClientStatus::Unknown => UNKNOWN,
    };
    if code != 0 || holder_gone(holder, 0) {
        return code;
    }
    let Ok(mut child) = subscriber(airc, state, wake, thread).spawn() else {
        return FAILED;
    };
    match supervise(&mut child, holder) {
        Ok(true) => 0,
        Ok(false) | Err(_) => FAILED,
    }
}

#[cfg(test)]
mod tests {
    use super::{
        parse_status, start, subscriber, supervise, ClientStatus, ACTIVE, AIRC, DISCONNECTED,
        FAILED, UNKNOWN,
    };
    use std::ffi::{CString, OsStr};
    use std::fs;
    use std::os::fd::AsRawFd;
    use std::os::unix::ffi::OsStrExt;
    use std::os::unix::fs::PermissionsExt;
    use std::os::unix::net::UnixStream;
    use std::os::unix::process::ExitStatusExt;
    use std::path::PathBuf;
    use std::process::Command;

    const ACCOUNT: &str = "mfixture";
    const P: &str = "7e9f4b0d-505d-497b-8547-86c2f887dca6";
    const N: &str = "22222222-2222-4222-8222-222222222222";
    const THREAD: &str = "7c9e6679-7425-40de-944b-e07fc1f90ae7";
    const STATE: &str = "/var/lib/yoloctl/box-data/airc";

    fn report(delivery: &str, waiter: &str, consumer: &str) -> String {
        format!(
            "connected; member({ACCOUNT}); epoch=abc; unread=2\n\
             connected; no automatic reconnect or resend\n\
             channel #dev: followed; joined; setup complete; no topic\n\
             {delivery}\nwaiter: {waiter}\ndelivery consumer: {consumer}\n"
        )
    }

    fn pending(id: &str) -> String {
        format!("delivery: cursor=7 pending={id} since=2026-12-17T10:00:00.000Z events=8..10 last=none")
    }

    #[test]
    fn subscriber_uses_the_named_store_and_exact_thread() {
        let command = subscriber(OsStr::new(AIRC), OsStr::new(STATE), b"messages", THREAD.as_bytes());
        assert_eq!(command.get_program(), AIRC);
        assert!(command.get_args().eq([
            "--state-dir",
            STATE,
            "subscribe",
            "space",
            "--wake",
            "messages",
            "--",
            "/usr/local/bin/airc-codex",
            "--thread",
            THREAD
        ]));
    }

    #[test]
    fn holder_eof_terminates_and_reaps_only_its_child() {
        let (input, owner) = UnixStream::pair().unwrap();
        let mut child = Command::new("/bin/sleep").arg("600").spawn().unwrap();
        let mut other = Command::new("/bin/sleep").arg("600").spawn().unwrap();
        drop(owner);
        assert!(supervise(&mut child, input.as_raw_fd()).unwrap());
        assert_eq!(
            child.try_wait().unwrap().unwrap().signal(),
            Some(libc::SIGTERM)
        );
        assert!(other.try_wait().unwrap().is_none());
        other.kill().unwrap();
        other.wait().unwrap();
    }

    #[test]
    fn a_pending_batch_alone_does_not_block_the_subscriber() {
        use ClientStatus::*;
        let skipped = format!(
            "delivery: cursor=7 pending={N} since=2026-12-17T10:00:01.000Z events=8..10 last={P} skipped=2026-12-17T10:00:01.000Z"
        );
        let receipt = format!(
            "delivery: cursor=7 pending={P} since=2026-12-17T10:00:00.000Z events=8..10 receipt-scope={THREAD} received=2026-12-17T10:00:00.500Z last=none\n\
             delivery receipt: hold=none last={N} released=accepted at=2026-12-17T09:00:00.000Z received=none"
        );
        for delivery in [
            "delivery: unused".to_string(),
            "delivery: cursor=3 pending=none last=none".to_string(),
            pending(P),
            skipped,
            format!("delivery: cursor=10 pending=none last={N} accepted=2026-12-17T10:00:02.000Z"),
            receipt,
        ] {
            assert_eq!(parse_status(&report(&delivery, "none", "none"), ACCOUNT), Ready, "{delivery}");
        }
    }

    #[test]
    fn owners_stay_in_place_even_with_a_pending_batch() {
        use ClientStatus::*;
        for (waiter, consumer) in [
            ("armed wake=mentions since=2026-12-17T10:00:00.000Z deadline=2026-12-17T10:01:00.000Z", "none"),
            ("none", "subscribe pid=42 since=2026-12-17T10:00:00.000Z last_request=2026-12-17T10:00:00.000Z wake=mentions max-bytes=8192 wrap=off min-interval=0"),
            ("none", "wait pid=42 since=2026-12-17T10:00:00.000Z last_request=2026-12-17T10:00:00.000Z wake=all max-bytes=8192 wrap=off min-interval=0"),
            ("none", "subscribe pid=42 pid=43 wake=mentions"),
        ] {
            assert_eq!(parse_status(&report(&pending(P), waiter, consumer), ACCOUNT), Active);
        }
        assert_eq!(
            parse_status(&report(&pending(P), "unknown (worker unavailable)", "none"), ACCOUNT),
            Unknown
        );
    }

    #[test]
    fn stopped_or_foreign_clients_are_disconnected() {
        use ClientStatus::*;
        // The real stopped report keeps saved rows, with no consumer row.
        let stopped = format!(
            "stopped; member({ACCOUNT}); epoch=abc; unread=2\n\
             Previous connection ended without a recorded shutdown; inspect pending send receipts before retrying.\n\
             {}\n\
             Reconnect explicitly: airc connect SESSION --config FILE. Nothing will be resent.\n\
             waiter: unknown (worker not running)\n",
            pending(P)
        );
        assert_eq!(parse_status(&stopped, ACCOUNT), Disconnected);
        assert_eq!(parse_status(&report("delivery: unused", "none", "none"), "mother"), Disconnected);
        for text in [
            "connected; no automatic reconnect or resend\ndelivery: unused\nwaiter: none\ndelivery consumer: none\n",
            "! Session is starting/stopping or unavailable; saved state follows.\nunavailable; member(mfixture); epoch=abc; unread=2\nwaiter: unknown (worker unavailable)\n",
            "",
        ] {
            assert_eq!(parse_status(text, ACCOUNT), Disconnected, "{text}");
        }
    }

    #[test]
    fn malformed_or_ambiguous_reports_are_unknown() {
        use ClientStatus::*;
        let header = format!("connected; member({ACCOUNT}); epoch=abc; unread=2\n");
        let rows = |rows: &[&str]| format!("{header}{}\n", rows.join("\n"));
        let free = ["waiter: none", "delivery consumer: none"];
        for delivery in [
            "delivery: cursor=1 pending=batch".to_string(),
            "delivery: cursor=1 pending=held last=none".to_string(),
            "delivery: cursor=1 pending= last=none".to_string(),
            format!("delivery: cursor=1 pending={} last=none", P.to_uppercase()),
            format!("delivery: cursor=1 pending=none pending={P}"),
            format!("delivery: cursor=1 pending={P} pending=none"),
            format!("delivery: cursor=1 pending={P} pending={P}"),
            "delivery: cursor=1 xpending=none last=none".to_string(),
            format!("delivery: cursor=1 pending_id={P} last=none"),
            "delivery: cursor=1 last=pending=none".to_string(),
            "delivery: cursor=1 last=none".to_string(),
            "delivery: unused cursor=1 pending=none".to_string(),
            "delivery: cursor=1 pending=none unused".to_string(),
            "delivery: pending=none cursor=1".to_string(),
            "delivery: cursor=x pending=none".to_string(),
            "delivery: cursor=1 cursor=1 pending=none".to_string(),
            "delivery: cursor=1  pending=none".to_string(),
            "delivery: ".to_string(),
        ] {
            assert_eq!(parse_status(&rows(&[&delivery, free[0], free[1]]), ACCOUNT), Unknown, "{delivery}");
        }
        let good = "delivery: cursor=1 pending=none last=none";
        for report in [
            rows(&free),
            rows(&["delivery: cursor=1 pending=batch", good, free[0], free[1]]),
            rows(&[good, good, free[0], free[1]]),
            rows(&[good, free[1]]),
            rows(&[good, free[0]]),
            rows(&[good, free[0], free[0], free[1]]),
            rows(&[good, free[0], free[1], free[1]]),
            header.clone(),
            // A second identity, with the expected account on the first.
            rows(&["stopped; other(mforeign); epoch=b; unread=0", good, free[0], free[1]]),
            rows(&["connected; other(mforeign); epoch=b; unread=0", good, free[0], free[1]]),
            rows(&[&header.replace("member", "again").trim_end().to_string(), good, free[0], free[1]]),
            rows(&["unavailable; member(mfixture); epoch=b; unread=0", good, free[0], free[1]]),
            // A malformed listener row ahead of a good one.
            rows(&["delivery:", good, free[0], free[1]]),
            rows(&["delivery:pending=broken", good, free[0], free[1]]),
            rows(&[good, "waiter:none", free[0], free[1]]),
            rows(&[good, free[0], "delivery consumer:none", free[1]]),
        ] {
            assert_eq!(parse_status(&report, ACCOUNT), Unknown, "{report}");
        }
        // The informational footer and receipt rows are not listener rows.
        assert_eq!(
            parse_status(
                &rows(&[
                    "connected; no automatic reconnect or resend",
                    good,
                    "delivery receipt: hold=none last=none released=accepted at=2026-12-17T09:00:00.000Z received=none",
                    free[0],
                    free[1]
                ]),
                ACCOUNT
            ),
            Ready
        );
    }

    // A fake client that records each call and blocks a subscriber on a FIFO
    // barrier until the test has seen it start.
    struct Client {
        dir: PathBuf,
    }

    impl Client {
        // Ok is a status report; Err is a failed reply on stdout with exit 1.
        fn new(name: &str, status: Result<&str, &str>, subscribe: &str) -> Self {
            let dir = std::env::temp_dir().join(format!("codex-resume-{}-{name}", std::process::id()));
            let _ = fs::remove_dir_all(&dir);
            fs::create_dir_all(&dir).unwrap();
            let started = dir.join("started");
            let path = CString::new(started.as_os_str().as_bytes()).unwrap();
            // SAFETY: path is a valid NUL-terminated string.
            assert_eq!(unsafe { libc::mkfifo(path.as_ptr(), 0o600) }, 0);
            fs::write(dir.join("status"), status.unwrap_or_else(|failed| failed)).unwrap();
            let script = format!(
                "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '{dir}/calls'\n\
                 if [ \"$3\" = status ]; then cat '{dir}/status'; exit {code}; fi\n{subscribe}\n",
                dir = dir.display(),
                code = u8::from(status.is_err()),
                subscribe = subscribe.replace("STARTED", &started.display().to_string()),
            );
            let airc = dir.join("airc");
            fs::write(&airc, script).unwrap();
            fs::set_permissions(&airc, fs::Permissions::from_mode(0o700)).unwrap();
            Client { dir }
        }

        fn airc(&self) -> PathBuf {
            self.dir.join("airc")
        }

        fn calls(&self) -> Vec<String> {
            fs::read_to_string(self.dir.join("calls"))
                .unwrap_or_default()
                .lines()
                .map(str::to_owned)
                .collect()
        }

        fn start(&self, holder: &UnixStream) -> i32 {
            start(
                self.airc().as_os_str(),
                holder.as_raw_fd(),
                OsStr::new(STATE),
                ACCOUNT,
                b"mentions",
                THREAD.as_bytes(),
            )
        }
    }

    impl Drop for Client {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.dir);
        }
    }

    const STATUS_CALL: &str = "--state-dir /var/lib/yoloctl/box-data/airc status space";
    const SUBSCRIBE_CALL: &str = "--state-dir /var/lib/yoloctl/box-data/airc subscribe space --wake mentions -- /usr/local/bin/airc-codex --thread 7c9e6679-7425-40de-944b-e07fc1f90ae7";

    #[test]
    fn pending_client_starts_one_exact_subscriber_until_the_holder_ends() {
        let status = report(&pending(P), "none", "none");
        let client = Client::new("pending", Ok(&status), "echo started > 'STARTED'\nexec /bin/sleep 600");
        let (input, owner) = UnixStream::pair().unwrap();
        let started = client.dir.join("started");
        let barrier = std::thread::spawn(move || {
            assert_eq!(fs::read_to_string(started).unwrap(), "started\n");
            drop(owner);
        });
        assert_eq!(client.start(&input), 0);
        barrier.join().unwrap();
        assert_eq!(client.calls(), [STATUS_CALL, SUBSCRIBE_CALL]);
    }

    #[test]
    fn a_failed_subscriber_with_a_pending_batch_fails_without_another_read_or_output() {
        // Rerun this test alone in a child process so its own stdout can be
        // checked; the old helper printed the pending ID here.
        const CHILD: &str = "CODEX_RESUME_LISTENER_TEST_CHILD";
        if std::env::var_os(CHILD).is_some() {
            let status = report(&pending(P), "none", "none");
            let client = Client::new("failed-child", Ok(&status), "exit 1");
            let (input, _owner) = UnixStream::pair().unwrap();
            let code = client.start(&input);
            assert_eq!(client.calls(), [STATUS_CALL, SUBSCRIBE_CALL]);
            drop(client);
            std::process::exit(code);
        }
        let output = Command::new(std::env::current_exe().unwrap())
            .args([
                "--exact",
                "codex_resume_listener::tests::a_failed_subscriber_with_a_pending_batch_fails_without_another_read_or_output",
                "--nocapture",
                "--test-threads=1",
            ])
            .env(CHILD, "1")
            .output()
            .unwrap();
        assert_eq!(output.status.code(), Some(FAILED), "{output:?}");
        assert!(!String::from_utf8_lossy(&output.stdout).contains(P), "{output:?}");
    }

    #[test]
    fn a_lost_registration_race_fails_and_leaves_the_winner_running() {
        let mut winner = Command::new("/bin/sleep").arg("600").spawn().unwrap();
        let status = report(&pending(N), "none", "none");
        let client = Client::new("race", Ok(&status), "echo '! another consumer owns this session' >&2\nexit 1");
        let (input, _owner) = UnixStream::pair().unwrap();
        assert_eq!(client.start(&input), FAILED);
        assert_eq!(client.calls(), [STATUS_CALL, SUBSCRIBE_CALL]);
        assert!(winner.try_wait().unwrap().is_none());
        winner.kill().unwrap();
        winner.wait().unwrap();
    }

    #[test]
    fn a_blocked_or_unreadable_client_never_spawns() {
        let (input, _owner) = UnixStream::pair().unwrap();
        let occupied = report(&pending(P), "none", "subscribe pid=42 since=2026-12-17T10:00:00.000Z last_request=2026-12-17T10:00:00.000Z wake=mentions max-bytes=8192 wrap=off min-interval=0");
        let stopped = format!("stopped; member({ACCOUNT}); epoch=abc; unread=0\nstatus\n{}\nwaiter: unknown (worker not running)\n", pending(P));
        let malformed = report("delivery: cursor=1 pending=batch", "none", "none");
        let stopped_reply = "! session space is stopped; run airc connect space --config FILE. No request was sent.\n";
        for (name, status, code) in [
            ("occupied", Ok(occupied.as_str()), ACTIVE),
            ("stopped", Ok(stopped.as_str()), DISCONNECTED),
            ("malformed", Ok(malformed.as_str()), UNKNOWN),
            // A client with no saved state: the reply on stdout, exit 1.
            ("stopped reply", Err(stopped_reply), DISCONNECTED),
            ("failed", Err("! private diagnostic\n"), UNKNOWN),
            ("failed silently", Err(""), UNKNOWN),
        ] {
            let client = Client::new(name, status, "exit 1");
            assert_eq!(client.start(&input), code, "{name}");
            assert_eq!(client.calls(), [STATUS_CALL], "{name}");
        }
    }
}
