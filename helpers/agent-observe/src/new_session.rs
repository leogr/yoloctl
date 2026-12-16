use std::fs::{read_link, File};
use std::io::{self, Read};
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
use std::path::Path;

pub(crate) const AIRC: &str = "/usr/local/bin/airc";
pub(crate) const CODEX: &[u8] = b"/usr/local/bin/airc-codex";
pub(crate) const STORE: &[u8] = b"/var/lib/yoloctl/box-data/airc";
pub(crate) const LEGACY_STORE: &[u8] = b"/home/sandbox/.local/state/airc";
const STORE_SELECTION: &str = "/var/lib/yoloctl/box-data/chat-member/store";

pub(crate) fn selected_airc_store(state: &[u8]) -> bool {
    if matches!(state, STORE | LEGACY_STORE) {
        return true;
    }
    let Some(component) = state.strip_prefix(STORE).and_then(|path| path.strip_prefix(b"/")) else {
        return false;
    };
    if component.len() != 23
        || component[0] != b'.'
        || !component[1..]
            .iter()
            .all(|b| b.is_ascii_alphanumeric() || matches!(*b, b'-' | b'_'))
    {
        return false;
    }
    read(STORE_SELECTION).is_some_and(|raw| raw.strip_suffix(b"\n") == Some(component))
}

fn read(path: impl AsRef<Path>) -> Option<Vec<u8>> {
    let mut bytes = Vec::new();
    File::open(path)
        .ok()?
        .take(64 * 1024 + 1)
        .read_to_end(&mut bytes)
        .ok()?;
    (bytes.len() <= 64 * 1024).then_some(bytes)
}

fn start_time(raw: &[u8], pid: i32) -> Option<u64> {
    let raw = std::str::from_utf8(raw).ok()?;
    let (id, _) = raw.split_once(" (")?;
    let (head, tail) = raw.rsplit_once(") ")?;
    if id.parse::<i32>().ok()? != pid || head.len() <= id.len() + 1 {
        return None;
    }
    let mut fields = tail.split_ascii_whitespace();
    if matches!(fields.next()?, "Z" | "X" | "x") {
        return None;
    }
    fields.nth(18)?.parse::<u64>().ok().filter(|n| *n != 0)
}

fn managed_client_args(raw: &[u8]) -> Option<impl Iterator<Item = &[u8]>> {
    let mut args = raw.strip_suffix(b"\0")?.split(|b| *b == 0);
    if !matches!(args.next(), Some(prog) if prog == AIRC.as_bytes() || prog == b"airc")
        || args.next() != Some(b"--state-dir")
        || !args.next().is_some_and(selected_airc_store)
    {
        return None;
    }
    Some(args)
}

fn codex_subscriber(raw: &[u8], wake: &[u8], thread: &[u8]) -> bool {
    let Some(mut args) = managed_client_args(raw) else {
        return false;
    };
    args.next() == Some(b"subscribe")
        && args.next() == Some(b"space")
        && args.next() == Some(b"--wake")
        && args.next() == Some(wake)
        && args.next() == Some(b"--")
        && matches!(args.next(), Some(CODEX | b"airc-codex"))
        && args.next() == Some(b"--thread")
        && args.next() == Some(thread)
        && args.next().is_none()
}

const CLAUDE_MONITOR: &str = "/usr/local/share/airc/claude-plugin/scripts/airc-delivery";
const CLAUDE_MONITORS: &str = "/usr/local/share/airc/claude-plugin/monitors/monitors.json";
const CLAUDE_COMMAND: &str =
    r#""${CLAUDE_PLUGIN_ROOT}"/scripts/airc-delivery "$CLAUDE_CODE_SESSION_ID""#;

fn claude_monitor_config(raw: &[u8]) -> bool {
    serde_json::from_slice::<Vec<serde_json::Value>>(raw).is_ok_and(|monitors| {
        monitors.iter().any(|monitor| {
            monitor["name"] == "airc-delivery" && monitor["command"] == CLAUDE_COMMAND
        })
    })
}

fn claude_subscriber(raw: &[u8], wake: &[u8], thread: &[u8], parent: &[u8]) -> bool {
    let Some(args) = managed_client_args(raw) else {
        return false;
    };
    args.eq([
        b"subscribe".as_slice(),
        b"space",
        b"--wake",
        wake,
        b"--min-interval",
        b"15",
        b"--max-bytes",
        b"2560",
        b"--wrap",
        b"480",
        b"--",
        b"-",
    ]) && parent.strip_suffix(b"\0").is_some_and(|args| {
        args.split(|b| *b == 0)
            .eq([b"/bin/sh".as_slice(), CLAUDE_MONITOR.as_bytes(), thread])
    })
}

fn agy_waiter(raw: &[u8], wake: &[u8]) -> bool {
    managed_client_args(raw)
        .is_some_and(|args| args.eq([b"wait".as_slice(), b"space", b"--deliver", b"--wake", wake]))
}

fn process_is_live(pid: i32, fd: Option<&OwnedFd>) -> bool {
    if let Some(fd) = fd {
        if unsafe { libc::syscall(libc::SYS_pidfd_send_signal, fd.as_raw_fd(), 0, 0, 0) } == 0 {
            return true;
        }
        if io::Error::last_os_error().raw_os_error() != Some(libc::ENOSYS) {
            return false;
        }
    }
    // A profile may expose only signal-zero liveness. The caller checks the
    // same start time and argv again after this probe.
    unsafe { libc::kill(pid, 0) == 0 }
}

fn check(agent: &[u8], pid: i32, wake: &[u8], thread: &[u8]) -> Option<u64> {
    let fd = unsafe { libc::syscall(libc::SYS_pidfd_open, pid, 0) };
    let fd = if fd >= 0 {
        Some(unsafe { OwnedFd::from_raw_fd(fd as i32) })
    } else if io::Error::last_os_error().raw_os_error() == Some(libc::ENOSYS) {
        None
    } else {
        return None;
    };
    let procdir = format!("/proc/{pid}");
    let stat = format!("{procdir}/stat");
    let raw = read(&stat)?;
    let start = start_time(&raw, pid)?;
    // Confined sibling processes can read stat and argv even when the kernel
    // refuses the executable link. The caller checks the exact AIRC client
    // registration, whose PID comes from the consumer socket's peer.
    match read_link(format!("{procdir}/exe")) {
        Ok(exe) if exe == Path::new(AIRC) => {}
        Err(err) if err.kind() == io::ErrorKind::PermissionDenied => {}
        _ => return None,
    }
    let argv = read(format!("{procdir}/cmdline"))?;
    let matched = match agent {
        b"codex" => codex_subscriber(&argv, wake, thread),
        b"claude" => {
            let parent = std::str::from_utf8(&raw)
                .ok()?
                .rsplit_once(") ")?
                .1
                .split_ascii_whitespace()
                .nth(1)?
                .parse::<i32>()
                .ok()?;
            parent > 1
                && claude_subscriber(
                    &argv,
                    wake,
                    thread,
                    &read(format!("/proc/{parent}/cmdline"))?,
                )
        }
        b"agy" => agy_waiter(&argv, wake),
        _ => false,
    };
    if !matched
        || !process_is_live(pid, fd.as_ref())
        || start_time(&read(&stat)?, pid)? != start
        || read(format!("{procdir}/cmdline"))? != argv
    {
        return None;
    }
    Some(start)
}

pub(crate) fn listener(args: &[Vec<u8>]) -> i32 {
    use std::io::Write;
    if let [mode, state, account, wake, thread] = args {
        if mode == b"codex-resume" {
            return crate::codex_resume_listener::run(state, account, wake, thread);
        }
    }
    if let [mode, agent] = args {
        if mode == b"ready" {
            let adapter = match agent.as_slice() {
                b"claude" => {
                    Path::new(CLAUDE_MONITOR).is_file()
                        && read(CLAUDE_MONITORS).is_some_and(|raw| claude_monitor_config(&raw))
                }
                b"codex" => Path::new(std::str::from_utf8(CODEX).unwrap()).is_file(),
                b"agy" => true,
                _ => false,
            };
            return i32::from(!Path::new(AIRC).is_file() || !adapter);
        }
    }
    let [mode, agent, pid, wake, thread] = args else {
        return 2;
    };
    if mode != b"inspect" {
        return 2;
    }
    let Some(pid) = std::str::from_utf8(pid)
        .ok()
        .and_then(|s| s.parse::<i32>().ok())
        .filter(|n| *n > 1)
    else {
        return 2;
    };
    if !matches!(wake.as_slice(), b"mentions" | b"messages" | b"all")
        || agent != b"agy" && !std::str::from_utf8(thread).is_ok_and(crate::is_uuid)
    {
        return 2;
    }
    match check(agent, pid, wake, thread) {
        Some(start) => i32::from(writeln!(io::stdout().lock(), "{start}").is_err()),
        None => 1,
    }
}

#[cfg(test)]
mod tests {
    use super::{
        agy_waiter, claude_monitor_config, claude_subscriber, codex_subscriber, start_time,
        CLAUDE_COMMAND, CLAUDE_MONITOR,
    };

    #[test]
    fn verifies_only_the_exact_subscriber_arguments() {
        let good = b"/usr/local/bin/airc\0--state-dir\0/var/lib/yoloctl/box-data/airc\0subscribe\0space\0--wake\0messages\0--\0airc-codex\0--thread\0thread-a\0";
        assert!(codex_subscriber(good, b"messages", b"thread-a"));
        assert!(!codex_subscriber(good, b"mentions", b"thread-a"));
        assert!(!codex_subscriber(good, b"messages", b"thread-b"));
        assert!(!codex_subscriber(
            &good[..good.len() - 1],
            b"messages",
            b"thread-a"
        ));
    }

    #[test]
    fn claude_monitor_and_agy_wait_must_match_their_routes() {
        let good = b"/usr/local/bin/airc\0--state-dir\0/var/lib/yoloctl/box-data/airc\0subscribe\0space\0--wake\0mentions\0--min-interval\x0015\0--max-bytes\x002560\0--wrap\x00480\0--\0-\0";
        let parent = format!("/bin/sh\0{CLAUDE_MONITOR}\0a\0");
        assert!(claude_subscriber(
            good,
            b"mentions",
            b"a",
            parent.as_bytes()
        ));
        assert!(!claude_subscriber(
            good,
            b"mentions",
            b"b",
            parent.as_bytes()
        ));
        assert!(!claude_subscriber(good, b"mentions", b"a", b"user-shell"));
        let waiter = b"/usr/local/bin/airc\0--state-dir\0/var/lib/yoloctl/box-data/airc\0wait\0space\0--deliver\0--wake\0mentions\0";
        assert!(agy_waiter(waiter, b"mentions"));
        assert!(!agy_waiter(waiter, b"messages"));
        let plain_waiter = b"/usr/local/bin/airc\0--state-dir\0/var/lib/yoloctl/box-data/airc\0wait\0space\0--wake\0mentions\0";
        assert!(!agy_waiter(plain_waiter, b"mentions"));
        assert!(!agy_waiter(good, b"mentions"));
    }

    #[test]
    fn claude_binds_the_installed_monitor_from_argv_without_reading_its_environment() {
        let subscriber = b"/usr/local/bin/airc\0--state-dir\0/var/lib/yoloctl/box-data/airc\0subscribe\0space\0--wake\0mentions\0--min-interval\x0015\0--max-bytes\x002560\0--wrap\x00480\0--\0-\0";
        let parent = format!("/bin/sh\0{CLAUDE_MONITOR}\0thread-b\0");
        assert!(claude_subscriber(
            subscriber,
            b"mentions",
            b"thread-b",
            parent.as_bytes()
        ));
    }

    #[test]
    fn claude_ready_requires_the_installed_session_binding_command() {
        let config = serde_json::json!([{"name":"airc-delivery","command": CLAUDE_COMMAND}]);
        assert!(claude_monitor_config(config.to_string().as_bytes()));
        assert!(!claude_monitor_config(br#"[{"name":"airc-delivery","command":"\"${CLAUDE_PLUGIN_ROOT}\"/scripts/airc-delivery"}]"#));
    }

    #[test]
    fn start_ticks_keep_process_names_and_dead_processes_distinct() {
        let live = b"42 (name ) with spaces) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 928 19";
        assert_eq!(start_time(live, 42), Some(928));
        assert_eq!(start_time(live, 43), None);
        let dead = b"42 (name ) with spaces) Z 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 928 19";
        assert_eq!(start_time(dead, 42), None);
    }
}
