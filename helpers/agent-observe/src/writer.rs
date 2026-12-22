//! The observation files the Go reader reads (`ReadWithin`): in a
//! generation directory, `events.<k>.jsonl` files of whole lines and the
//! `events.lock` every writer takes first.

use crate::Run;
use serde_json::{Map, Value};
use std::ffi::CString;
use std::fs::File;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
use std::time::{Duration, Instant};

pub type Line = Map<String, Value>;

/// The reader's line limit (observe.LineBytes).
pub const LINE_BYTES: usize = 4096;
/// A file is closed at this size and the next one started (observe.FileBytes).
pub(crate) const FILE_BYTES: u64 = 262_144;
/// A hook must not hold up the agent: past this wait its line is dropped.
const LOCK_WAIT: Duration = Duration::from_millis(500);

/// The optional groups, dropped in this order before a line would pass
/// LINE_BYTES, so that they never cost the fields the line carries.
const SESSION_KEYS: &[&str] = &[
    "cost_usd",
    "cost_est",
    "lines_added",
    "lines_removed",
    "cache_warm",
    "cache_expires",
];
pub const PLAN_KEYS: &[&str] = &[
    "plan",
    "plan_name",
    "credits",
    "reset_credits",
    "usage_allowed",
];

pub(crate) const DIR_FLAGS: libc::c_int =
    libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC;
const FILE_FLAGS: libc::c_int = libc::O_WRONLY
    | libc::O_APPEND
    | libc::O_CREAT
    | libc::O_NOFOLLOW
    | libc::O_CLOEXEC
    | libc::O_NONBLOCK;
const LOCK_FLAGS: libc::c_int =
    libc::O_RDWR | libc::O_CREAT | libc::O_NOFOLLOW | libc::O_CLOEXEC | libc::O_NONBLOCK;

/// The launch generation the controller passed, when it is one.
pub fn generation() -> Option<String> {
    String::from_utf8(crate::env("YOLOCTL_AGENT_GEN")?)
        .ok()
        .filter(|g| valid_generation(g))
}

/// Exactly one selector comes from the launch wrapper. Keep the existing
/// numeric generation format and use an explicit launch directory name for
/// an untracked holder.
pub fn selector() -> Option<String> {
    let generation = crate::env("YOLOCTL_AGENT_GEN");
    let launch = crate::env("YOLOCTL_AGENT_LAUNCH");
    match (generation, launch) {
        (Some(g), None) => String::from_utf8(g).ok().filter(|g| valid_generation(g)),
        (None, Some(s)) => String::from_utf8(s).ok().filter(|s| valid_launch(s)).map(|s| format!("launch-{s}")),
        _ => None,
    }
}

pub(crate) fn valid_launch(s: &str) -> bool {
    s.len() == 64 && s.bytes().all(|c| c.is_ascii_digit() || (b'a'..=b'f').contains(&c))
}

/// A decimal generation number: 1 to 2^64 - 1, no leading zero.
pub fn valid_generation(g: &str) -> bool {
    !g.starts_with('0') && g.bytes().all(|c| c.is_ascii_digit()) && g.parse::<u64>().is_ok()
}

/// A line's envelope.
pub fn line(event: &str, pid: i64, ts: &str) -> Line {
    let mut out = Line::new();
    out.insert("v".into(), 1.into());
    out.insert("event".into(), event.into());
    out.insert("pid".into(), pid.into());
    out.insert("ts".into(), ts.into());
    out
}

/// Appends `out` to generation `gen`; any failure drops it.
pub fn write(run: &Run, gen: &str, out: Line) {
    locked(run, gen, |_| Some(out));
}

/// Codex prompt hooks also name the foreground thread.
pub fn write_codex(run: &Run, gen: &str, out: Line) {
    locked_with_identity(run, gen, true, |_| Some(out));
}

/// Takes generation `gen`'s lock, calls `f` with the lock file (which a
/// mode may use for its own small state), and appends the line `f` returns,
/// stamped with this run's time so far. Any failure drops the line.
pub fn locked(run: &Run, gen: &str, f: impl FnOnce(&File) -> Option<Line>) {
    locked_with_identity(run, gen, false, f);
}

fn locked_with_identity(run: &Run, gen: &str, codex: bool, f: impl FnOnce(&File) -> Option<Line>) {
    let Some(dir) = open_dir(&run.paths.root, gen) else {
        return;
    };
    let Some(lock) = open_at(&dir, "events.lock", LOCK_FLAGS) else {
        return;
    };
    if !take(&lock) {
        return;
    }
    let Some(mut out) = f(&lock) else {
        return;
    };
    let ms = run.started.elapsed().as_nanos() as f64 / 1e6;
    out.insert("dur_ms".into(), ((ms * 1000.0).round() / 1000.0).into());
    if gen.starts_with("launch-") {
        crate::snapshot::publish(&dir, out, codex);
    } else if let Some(bytes) = encode(&out) {
        append(&dir, &bytes);
    }
}

fn open_dir(root: &str, gen: &str) -> Option<File> {
    let root = File::from(open(libc::AT_FDCWD, root, DIR_FLAGS)?);
    let leaf = if valid_generation(gen) {
        format!("gen-{gen}")
    } else if gen.strip_prefix("launch-").is_some_and(valid_launch) {
        gen.to_owned()
    } else {
        return None;
    };
    Some(File::from(open(root.as_raw_fd(), &leaf, DIR_FLAGS)?))
}

pub(crate) fn open(dir: libc::c_int, name: &str, flags: libc::c_int) -> Option<OwnedFd> {
    let name = CString::new(name).ok()?;
    // SAFETY: a valid C string; the result is checked.
    let fd = unsafe { libc::openat(dir, name.as_ptr(), flags, 0o600 as libc::c_uint) };
    // SAFETY: a descriptor this call opened and nothing else owns.
    (fd >= 0).then(|| unsafe { OwnedFd::from_raw_fd(fd) })
}

fn open_at(dir: &File, name: &str, flags: libc::c_int) -> Option<File> {
    open(dir.as_raw_fd(), name, flags).map(File::from)
}

/// An exclusive flock within LOCK_WAIT.
fn take(lock: &File) -> bool {
    let deadline = Instant::now() + LOCK_WAIT;
    loop {
        // SAFETY: a valid descriptor.
        if unsafe { libc::flock(lock.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) } == 0 {
            return true;
        }
        if Instant::now() >= deadline {
            return false;
        }
        std::thread::sleep(Duration::from_millis(5));
    }
}

/// The line as written: compact JSON and a newline, within LINE_BYTES,
/// leaving out the optional groups when it would not fit.
pub fn encode(out: &Line) -> Option<Vec<u8>> {
    let mut candidate = out.clone();
    for drop in [&[][..], SESSION_KEYS, PLAN_KEYS] {
        for key in drop {
            candidate.remove(*key);
        }
        let mut bytes = serde_json::to_vec(&candidate).ok()?;
        bytes.push(b'\n');
        if bytes.len() <= LINE_BYTES {
            return Some(bytes);
        }
    }
    None
}

/// The number of an events file name.
fn events_index(name: &[u8]) -> Option<u64> {
    let digits = name.strip_prefix(b"events.")?.strip_suffix(b".jsonl")?;
    if digits.is_empty() || digits.len() > 19 || (digits[0] == b'0' && digits.len() > 1) {
        return None;
    }
    std::str::from_utf8(digits).ok()?.parse().ok()
}

/// The highest events file number in `dir`, or 0.
fn current(dir: &File) -> Option<u64> {
    // SAFETY: dup of a valid descriptor; fdopendir owns the copy and
    // closedir releases it.
    unsafe {
        let copy = libc::dup(dir.as_raw_fd());
        if copy < 0 {
            return None;
        }
        let stream = libc::fdopendir(copy);
        if stream.is_null() {
            libc::close(copy);
            return None;
        }
        libc::rewinddir(stream);
        let mut k = 0;
        loop {
            let entry = libc::readdir(stream);
            if entry.is_null() {
                break;
            }
            let name = std::ffi::CStr::from_ptr((*entry).d_name.as_ptr()).to_bytes();
            k = k.max(events_index(name).unwrap_or(0));
        }
        libc::closedir(stream);
        Some(k)
    }
}

fn size(file: &File) -> Option<u64> {
    file.metadata().ok().map(|m| m.len())
}

/// Appends one whole line: at FILE_BYTES the next file is started and the
/// one before the previous removed, so two are kept. A short write is cut
/// back, so no half line remains.
fn append(dir: &File, line: &[u8]) {
    let Some(mut k) = current(dir) else {
        return;
    };
    let Some(mut file) = open_at(dir, &format!("events.{k}.jsonl"), FILE_FLAGS) else {
        return;
    };
    let Some(mut at) = size(&file) else {
        return;
    };
    if at + line.len() as u64 > FILE_BYTES {
        k += 1;
        let Some(next) = open_at(dir, &format!("events.{k}.jsonl"), FILE_FLAGS) else {
            return;
        };
        file = next;
        if k >= 2 {
            if let Ok(old) = CString::new(format!("events.{}.jsonl", k - 2)) {
                // SAFETY: a valid directory descriptor and C string.
                unsafe { libc::unlinkat(dir.as_raw_fd(), old.as_ptr(), 0) };
            }
        }
        let Some(fresh) = size(&file) else {
            return;
        };
        at = fresh;
    }
    // SAFETY: a valid descriptor and buffer.
    let n = unsafe { libc::write(file.as_raw_fd(), line.as_ptr().cast(), line.len()) };
    if n != line.len() as isize {
        let _ = file.set_len(at);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn generations() {
        assert!(valid_generation("1") && valid_generation("18446744073709551615"));
        assert!(!valid_generation("0") && !valid_generation("01") && !valid_generation(""));
        assert!(!valid_generation("18446744073709551616") && !valid_generation("+1"));
    }

    #[test]
    fn names() {
        assert_eq!(events_index(b"events.0.jsonl"), Some(0));
        assert_eq!(events_index(b"events.12.jsonl"), Some(12));
        assert_eq!(events_index(b"events.01.jsonl"), None);
        assert_eq!(events_index(b"events.lock"), None);
    }

    #[test]
    fn long_lines_lose_the_session_group_then_the_plan_group() {
        let mut out = line("statusline", 1, "t");
        out.insert("model".into(), "m".repeat(3000).into());
        out.insert("plan_name".into(), "p".repeat(600).into());
        out.insert("cost_usd".into(), 1.5.into());
        out.insert("lines_added".into(), "x".repeat(600).into());
        let kept: Line = serde_json::from_slice(&encode(&out).unwrap()).unwrap();
        assert!(
            kept.contains_key("plan_name")
                && !kept.contains_key("cost_usd")
                && !kept.contains_key("lines_added")
        );
        out.insert("plan".into(), "q".repeat(600).into());
        out.insert("reset_credits".into(), 2.into());
        out.insert("usage_allowed".into(), false.into());
        let kept: Line = serde_json::from_slice(&encode(&out).unwrap()).unwrap();
        assert!(
            kept.contains_key("model")
                && !kept.contains_key("plan")
                && !kept.contains_key("plan_name")
                && !kept.contains_key("reset_credits")
                && !kept.contains_key("usage_allowed")
        );
        out.insert("model".into(), "m".repeat(5000).into());
        assert!(encode(&out).is_none());
    }
}
