use crate::new_session::{AIRC, CODEX, LEGACY_STORE, STORE};
use std::ffi::OsStr;
use std::io;
use std::os::unix::ffi::OsStrExt;
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

const ACTIVE: i32 = 10;
const DISCONNECTED: i32 = 11;
const UNKNOWN: i32 = 12;
const FAILED: i32 = 13;
const PENDING: i32 = 14;

#[derive(Debug, PartialEq, Eq)]
enum ClientStatus<'a> {
    Ready,
    Active,
    Disconnected,
    Unknown,
    Pending(&'a str),
}

fn parse_status<'a>(text: &'a str, account: &str) -> ClientStatus<'a> {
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
    if !expected_account {
        return Disconnected;
    }
    let (mut pending, mut waiter, mut consumer) = (None, None, None);
    for line in lines {
        if let Some(value) = line.strip_prefix("delivery: ") {
            if pending.is_some() {
                return Unknown;
            }
            pending = if value == "unused" {
                Some("none")
            } else {
                value
                    .split_ascii_whitespace()
                    .find_map(|field| field.strip_prefix("pending="))
            };
        } else if let Some(value) = line.strip_prefix("waiter: ") {
            if waiter.replace(value).is_some() {
                return Unknown;
            }
        } else if let Some(value) = line.strip_prefix("delivery consumer: ") {
            if consumer.replace(value).is_some() {
                return Unknown;
            }
        }
    }
    match (pending, waiter, consumer) {
        (Some(id), _, _) if crate::is_uuid(id) => Pending(id),
        _ if connection == "stopped" => Disconnected,
        (Some("none"), Some("none"), Some("none")) => Ready,
        (Some("none"), Some(w), Some(c))
            if w.starts_with("armed ") || c.starts_with("subscribe ") || c.starts_with("wait ") =>
        {
            Active
        }
        _ => Unknown,
    }
}

fn status(state: &OsStr) -> io::Result<String> {
    // The pinned client's status is one bounded local IPC request. Its output
    // stays in this process because it also contains channel and send records.
    let output = Command::new(AIRC)
        .arg("--state-dir")
        .arg(state)
        .args(["status", "space"])
        .stderr(Stdio::null())
        .output()?;
    Ok(String::from_utf8_lossy(&output.stdout).into_owned())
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

fn subscriber(state: &OsStr, wake: &[u8], thread: &[u8]) -> Command {
    let mut command = Command::new(AIRC);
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
    if !matches!(state, STORE | LEGACY_STORE)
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
    let code = match status(state)
        .as_deref()
        .map(|text| parse_status(text, account))
    {
        Ok(ClientStatus::Ready) => 0,
        Ok(ClientStatus::Active) => ACTIVE,
        Ok(ClientStatus::Disconnected) => DISCONNECTED,
        Ok(ClientStatus::Pending(id)) => {
            println!("{id}");
            PENDING
        }
        Ok(ClientStatus::Unknown) | Err(_) => UNKNOWN,
    };
    if code != 0 || holder_gone(libc::STDIN_FILENO, 0) {
        return code;
    }

    let Ok(mut child) = subscriber(state, wake, thread).spawn() else {
        return FAILED;
    };
    match supervise(&mut child, libc::STDIN_FILENO) {
        Ok(true) => return 0,
        Ok(false) => {}
        Err(_) => return FAILED,
    }
    if let Ok(ref text) = status(state) {
        if let ClientStatus::Pending(id) = parse_status(text, account) {
            println!("{id}");
            return PENDING;
        }
    }
    FAILED
}

#[cfg(test)]
mod tests {
    use super::{parse_status, subscriber, supervise, ClientStatus, AIRC};
    use std::ffi::OsStr;
    use std::os::fd::AsRawFd;
    use std::os::unix::net::UnixStream;
    use std::os::unix::process::ExitStatusExt;
    use std::process::Command;

    #[test]
    fn subscriber_uses_the_named_store_and_exact_thread() {
        let thread = "7e9f4b0d-505d-497b-8547-86c2f887dca6";
        let command = subscriber(
            OsStr::new("/var/lib/yoloctl/box-data/airc"),
            b"messages",
            thread.as_bytes(),
        );
        assert_eq!(command.get_program(), AIRC);
        assert!(command.get_args().eq([
            "--state-dir",
            "/var/lib/yoloctl/box-data/airc",
            "subscribe",
            "space",
            "--wake",
            "messages",
            "--",
            "/usr/local/bin/airc-codex",
            "--thread",
            thread
        ]));
    }

    #[test]
    fn holder_eof_terminates_and_reaps_only_its_child() {
        let (input, owner) = UnixStream::pair().unwrap();
        let mut child = Command::new("/bin/sleep").arg("600").spawn().unwrap();
        drop(owner);
        assert!(supervise(&mut child, input.as_raw_fd()).unwrap());
        assert_eq!(
            child.try_wait().unwrap().unwrap().signal(),
            Some(libc::SIGTERM)
        );
    }

    #[test]
    fn checks_account_and_known_client_state_before_subscribing() {
        use ClientStatus::*;
        let header = "connected; member(mfixture); epoch=abc; unread=2\n";
        let pending = "7e9f4b0d-505d-497b-8547-86c2f887dca6";
        let fields = "delivery: unused\nwaiter: none\ndelivery consumer: none\n";
        assert_eq!(
            parse_status(&format!("{header}{fields}"), "mfixture"),
            Ready
        );
        assert_eq!(
            parse_status(&format!("{header}{fields}"), "mother"),
            Disconnected
        );
        assert_eq!(
            parse_status(&format!("stopped; {fields}"), "mfixture"),
            Disconnected
        );
        for (replacement, expected) in [
            ("waiter: armed wake=mentions", Active),
            ("waiter: unknown (worker unavailable)", Unknown),
        ] {
            let status = format!("{header}{}", fields.replace("waiter: none", replacement));
            assert_eq!(parse_status(&status, "mfixture"), expected);
        }
        assert_eq!(
            parse_status(
                &format!(
                    "{header}{}",
                    fields.replace(
                        "delivery consumer: none",
                        "delivery consumer: subscribe pid=42"
                    )
                ),
                "mfixture"
            ),
            Active
        );
        let delivery = format!("delivery: cursor=1 pending={pending} last=none");
        // A registered subscriber can own a pending batch while its adapter
        // runs. Once it ends, the same batch can still need manual recovery.
        for consumer in ["none", "subscribe pid=42"] {
            let status =
                format!("{header}{delivery}\nwaiter: none\ndelivery consumer: {consumer}\n");
            assert_eq!(parse_status(&status, "mfixture"), Pending(pending));
        }
        assert_eq!(
            parse_status(&format!("{header}{fields}waiter: none\n"), "mfixture"),
            Unknown
        );
        assert_eq!(
            parse_status(
                &format!("stopped; member(mfixture); epoch=abc; unread=2\ndelivery: cursor=1 pending={pending} last=none\n"),
                "mfixture"
            ),
            Pending(pending)
        );
        assert_eq!(parse_status(header, "mfixture"), Unknown);
    }
}
