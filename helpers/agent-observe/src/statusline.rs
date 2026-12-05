//! The status line of Claude Code and of agy: record the report, then hand
//! the same input to the person's own status line command, which owns the
//! output and the exit status.
//!
//! The command is the one in the user-scope settings (Claude) or the one
//! `yoloctl account observe` saved (agy). Claude's project and local status
//! lines are not run: Claude runs those only in a trusted workspace, a
//! decision this program cannot make.

use crate::claude::{self, PAYLOAD_BYTES};
use crate::payload::Payload;
use crate::writer;
use crate::Run;
use serde_json::{Map, Value};
use std::ffi::CString;
use std::io::Read;
use std::os::fd::{AsRawFd, FromRawFd, IntoRawFd, OwnedFd};
use std::os::unix::fs::{FileTypeExt, OpenOptionsExt};

/// Set for the person's command, so a status line naming this program does
/// not run itself again.
const WRAPPED: &str = "YOLOCTL_STATUSLINE_WRAPPED";
const SETTINGS_BYTES: u64 = 1 << 20;
const COMMAND_CHARS: usize = 65_536;
/// Below this the input fits a pipe's default buffer.
const PIPE_BYTES: usize = 65_536;

pub enum Agent {
    Claude,
    Agy,
}

pub fn run(run: &Run, agent: Agent) {
    if std::env::var_os(WRAPPED).is_some() {
        return;
    }
    let Some(raw) = crate::read_stdin(PAYLOAD_BYTES).filter(|r| r.len() <= PAYLOAD_BYTES) else {
        return;
    };
    let command = match agent {
        Agent::Claude => user_command(),
        Agent::Agy => crate::agy::saved_command(),
    };
    let (staged, handover) = match &command {
        Some(_) => match stage(&run.paths.tmp, &raw) {
            Ok(fd) => (Some(fd), None),
            Err(reason) => (None, Some(reason)),
        },
        None => (None, None),
    };
    if let Some(gen) = writer::generation() {
        if let Some(p) = Payload::parse(&raw) {
            let ts = crate::timestamp(std::time::SystemTime::now());
            let (pid, wrapped) = (crate::parent_pid(), staged.is_some());
            let out = match agent {
                Agent::Claude => claude::statusline_record(&p, &ts, pid, wrapped, handover),
                Agent::Agy => crate::agy::record(&p, &ts, pid, wrapped, handover),
            };
            writer::write(run, &gen, out);
        }
    }
    if let (Some(fd), Some(command)) = (staged, command) {
        hand_over(fd, &command);
    }
}

/// statusLine.command of type command in the user-scope settings file.
fn user_command() -> Option<String> {
    let absolute = |name| {
        String::from_utf8(crate::env(name)?)
            .ok()
            .filter(|v| v.starts_with('/'))
    };
    let base =
        absolute("CLAUDE_CONFIG_DIR").or_else(|| Some(format!("{}/.claude", absolute("HOME")?)))?;
    let settings = read_settings(&format!("{base}/settings.json"))?;
    let line = settings.get("statusLine")?.as_object()?;
    if line.get("type").and_then(Value::as_str) != Some("command") {
        return None;
    }
    command(line.get("command"))
}

/// A command that can run: not blank, no NUL, at most COMMAND_CHARS.
pub fn command(v: Option<&Value>) -> Option<String> {
    let c = v?.as_str()?;
    (!c.trim().is_empty() && !c.contains('\0') && c.chars().count() <= COMMAND_CHARS)
        .then(|| c.to_owned())
}

/// A settings file's top-level object. Anything but a regular file of at
/// most SETTINGS_BYTES is none; it is opened non-blocking, so a FIFO in its
/// place cannot hold up the status line.
pub fn read_settings(path: &str) -> Option<Map<String, Value>> {
    let file = std::fs::OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NONBLOCK)
        .open(path)
        .ok()?;
    let kind = file.metadata().ok()?.file_type();
    if !kind.is_file() || kind.is_fifo() {
        return None;
    }
    let mut raw = Vec::new();
    (&file)
        .take(SETTINGS_BYTES + 1)
        .read_to_end(&mut raw)
        .ok()?;
    if raw.len() as u64 > SETTINGS_BYTES {
        return None;
    }
    // An editor may save the person's file with a UTF-8 byte-order mark.
    let text = raw.strip_prefix(b"\xef\xbb\xbf").unwrap_or(&raw);
    serde_json::from_slice(text).ok()
}

/// A descriptor at the start of `raw` for the person's command: an unnamed
/// file in `tmp` (the confined box refuses memfd_create and /dev/shm), else
/// a pipe when `raw` fits its buffer. A pipe is written without blocking,
/// so one smaller than its default fails instead of hanging.
fn stage(tmp: &str, raw: &[u8]) -> Result<OwnedFd, &'static str> {
    use std::io::{Seek, SeekFrom, Write};
    let unnamed = std::fs::OpenOptions::new()
        .read(true)
        .write(true)
        .custom_flags(libc::O_TMPFILE)
        .mode(0o600)
        .open(tmp);
    if let Ok(mut file) = unnamed {
        if file.write_all(raw).is_ok() && file.seek(SeekFrom::Start(0)).is_ok() {
            return Ok(file.into());
        }
    }
    if raw.len() >= PIPE_BYTES {
        return Err("too-large");
    }
    pipe(raw, None)
}

/// A pipe holding `raw`, its buffer set to `size` when given (a test's
/// model of a pipe the user's pipe quota shrank).
fn pipe(raw: &[u8], size: Option<libc::c_int>) -> Result<OwnedFd, &'static str> {
    use std::io::Write;
    let mut fds = [0; 2];
    // SAFETY: fds has room for the two descriptors.
    if unsafe { libc::pipe2(fds.as_mut_ptr(), libc::O_CLOEXEC) } != 0 {
        return Err("unavailable");
    }
    // SAFETY: pipe2 opened both and nothing else owns them.
    let (r, w) = unsafe { (OwnedFd::from_raw_fd(fds[0]), OwnedFd::from_raw_fd(fds[1])) };
    // SAFETY: a valid descriptor.
    unsafe { libc::fcntl(w.as_raw_fd(), libc::F_SETFL, libc::O_NONBLOCK) };
    if let Some(size) = size {
        // SAFETY: a valid descriptor.
        unsafe { libc::fcntl(w.as_raw_fd(), libc::F_SETPIPE_SZ, size) };
    }
    let mut w = std::fs::File::from(w);
    match w.write_all(raw) {
        Ok(()) => Ok(r),
        Err(_) => Err("unavailable"),
    }
}

/// Replaces this program with `/bin/sh -c command`, reading `input`: the
/// environment as received plus WRAPPED; signals, the other descriptors
/// and the working directory as the program received them.
fn hand_over(input: OwnedFd, command: &str) {
    let fd = input.into_raw_fd();
    // SAFETY: valid descriptors; descriptor 0 becomes the input, without
    // close-on-exec.
    unsafe {
        if fd == 0 {
            libc::fcntl(0, libc::F_SETFD, 0);
        } else {
            libc::dup2(fd, 0);
            libc::close(fd);
        }
    }
    let Ok(command) = CString::new(command) else {
        return;
    };
    let argv = [
        c"sh".as_ptr(),
        c"-c".as_ptr(),
        command.as_ptr(),
        std::ptr::null(),
    ];
    let marker = CString::new(format!("{WRAPPED}=1")).unwrap_or_default();
    extern "C" {
        static environ: *const *const libc::c_char;
    }
    // SAFETY: environ is the null-terminated environment exec left; the
    // program sets no variable.
    let mut envp: Vec<*const libc::c_char> = unsafe {
        let mut out = Vec::new();
        let mut at = environ;
        while !at.is_null() && !(*at).is_null() {
            out.push(*at);
            at = at.add(1);
        }
        out
    };
    envp.push(marker.as_ptr());
    envp.push(std::ptr::null());
    // SAFETY: null-terminated arrays of valid C strings.
    unsafe { libc::execve(c"/bin/sh".as_ptr(), argv.as_ptr(), envp.as_ptr()) };
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_short_pipe_is_unavailable_without_waiting() {
        let started = std::time::Instant::now();
        assert_eq!(pipe(&[b' '; 20_000], Some(4096)).err(), Some("unavailable"));
        assert!(started.elapsed() < std::time::Duration::from_secs(1));
        let mut got = String::new();
        let r = pipe(b"{}", Some(4096)).unwrap();
        std::fs::File::from(r).read_to_string(&mut got).unwrap();
        assert_eq!(got, "{}");
        let missing = stage("/nonexistent", &[b' '; PIPE_BYTES]);
        assert_eq!(missing.err(), Some("too-large"));
    }
}
