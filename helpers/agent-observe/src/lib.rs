//! yoloctl's box agent reporter: one program, its mode chosen by the name it
//! is called by. Reporter hooks append what an agent reported to the launch's
//! observation directory, /run/yoloctl/agent/gen-$YOLOCTL_AGENT_GEN, which
//! the controller created and internal/agentsession/observe reads. The
//! program never creates that directory or follows a link into it. The
//! separate prompt hook reads instructions from the read-only prompt mount.
//! A failed hook exits 0 without supplying any data. The new-session listener
//! probe checks one confined process and returns its start ticks or a nonzero exit.

use std::ffi::CStr;
use std::io::Read;
use std::os::unix::ffi::OsStrExt;
use std::time::Instant;

mod agy;
mod claude;
mod codex;
#[cfg(target_os = "linux")]
mod codex_resume_listener;
#[cfg(target_os = "linux")]
mod new_session;
mod opencode;
mod payload;
mod pi;
mod plan;
mod prompt;
mod statusline;
mod snapshot;
mod writer;

/// Where the program reads and writes; tests name their own.
pub struct Paths {
    /// The parent of the generation directories.
    pub root: String,
    /// The Codex daemon directory, before the user ID.
    pub daemon_dir: String,
    /// Where the status line input is staged.
    pub tmp: String,
    /// The mounted parent of the per-box instructions.
    pub prompt: String,
}

impl Default for Paths {
    fn default() -> Paths {
        Paths {
            root: "/run/yoloctl/agent".into(),
            daemon_dir: "/tmp/codex-daemon-".into(),
            tmp: "/tmp".into(),
            prompt: prompt::GUEST_ROOT.into(),
        }
    }
}

/// The argument vector main received.
///
/// # Safety
/// `argv` must hold `argc` valid C strings.
pub unsafe fn args(argc: libc::c_int, argv: *const *const libc::c_char) -> Vec<Vec<u8>> {
    (0..argc.max(0) as usize)
        .map(|i| CStr::from_ptr(*argv.add(i)).to_bytes().to_vec())
        .collect()
}

/// One run: where it writes and when it started.
pub(crate) struct Run<'a> {
    pub paths: &'a Paths,
    pub started: Instant,
}

/// Runs the mode named by the last component of `argv[0]`.
pub fn run(paths: &Paths, argv: &[Vec<u8>]) -> i32 {
    let run = Run {
        paths,
        started: Instant::now(),
    };
    let name = argv
        .first()
        .map(|a| a.rsplit(|&c| c == b'/').next().unwrap_or(a))
        .unwrap_or(b"");
    let args = argv.get(1..).unwrap_or(&[]);
    match name {
        b"agent-observe" => claude::hook(&run),
        b"agent-statusline" => statusline::run(&run, statusline::Agent::Claude),
        b"agent-statusline-agy" => statusline::run(&run, statusline::Agent::Agy),
        #[cfg(target_os = "linux")]
        b"agent-clear-listener" => return new_session::listener(args),
        b"agent-observe-codex" => codex::hook(&run),
        b"agent-observe-codex-query" => codex::query(&run, args),
        b"agent-observe-opencode" => opencode::hook(&run),
        b"agent-observe-pi" => pi::hook(&run),
        b"agent-prompt" => prompt::hook(&paths.prompt),
        _ => {}
    }
    0
}

/// At most `limit` + 1 bytes of standard input; None when it cannot be read.
pub(crate) fn read_stdin(limit: usize) -> Option<Vec<u8>> {
    let mut raw = Vec::new();
    // SAFETY: borrows descriptor 0 without closing it.
    let file = std::mem::ManuallyDrop::new(unsafe {
        <std::fs::File as std::os::fd::FromRawFd>::from_raw_fd(0)
    });
    (&*file).take(limit as u64 + 1).read_to_end(&mut raw).ok()?;
    Some(raw)
}

/// The value of an environment variable as bytes.
pub(crate) fn env(name: &str) -> Option<Vec<u8>> {
    std::env::var_os(name).map(|v| v.as_bytes().to_vec())
}

pub(crate) fn parent_pid() -> i64 {
    // SAFETY: getppid has no preconditions.
    unsafe { libc::getppid() as i64 }
}

pub(crate) fn uid() -> u32 {
    // SAFETY: getuid has no preconditions.
    unsafe { libc::getuid() }
}

/// A canonical lowercase UUID.
pub(crate) fn is_uuid(s: &str) -> bool {
    let b = s.as_bytes();
    b.len() == 36
        && b.iter().enumerate().all(|(i, &c)| match i {
            8 | 13 | 18 | 23 => c == b'-',
            _ => c.is_ascii_digit() || (b'a'..=b'f').contains(&c),
        })
}

/// UTC time as RFC 3339 with nanoseconds.
pub(crate) fn timestamp(at: std::time::SystemTime) -> String {
    let d = at.duration_since(std::time::UNIX_EPOCH).unwrap_or_default();
    format!("{}.{:09}Z", civil(d.as_secs() as i64), d.subsec_nanos())
}

/// `YYYY-MM-DDTHH:MM:SS` of Unix seconds (H. Hinnant's days-to-civil).
pub(crate) fn civil(seconds: i64) -> String {
    let (days, rest) = (seconds.div_euclid(86400), seconds.rem_euclid(86400));
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let day = doy - (153 * mp + 2) / 5 + 1;
    let month = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = yoe + era * 400 + i64::from(month <= 2);
    format!(
        "{year:04}-{month:02}-{day:02}T{:02}:{:02}:{:02}",
        rest / 3600,
        rest % 3600 / 60,
        rest % 60
    )
}

/// Unix seconds of `YYYY-MM-DDTHH:MM:SS[.fraction]Z`, or None.
pub(crate) fn parse_utc(s: &str) -> Option<i64> {
    let b = s.as_bytes();
    let digits = |r: std::ops::Range<usize>| -> Option<i64> {
        let part = b.get(r)?;
        part.iter()
            .all(u8::is_ascii_digit)
            .then(|| part.iter().fold(0, |n, &c| n * 10 + i64::from(c - b'0')))
    };
    let tail = b.get(19..)?;
    let fraction_ok = match tail {
        [b'Z'] => true,
        [b'.', rest @ .., b'Z'] => !rest.is_empty() && rest.iter().all(u8::is_ascii_digit),
        _ => false,
    };
    if !fraction_ok
        || [4, 7].iter().any(|&i| b[i] != b'-')
        || b[10] != b'T'
        || b[13] != b':'
        || b[16] != b':'
    {
        return None;
    }
    let (y, mo, d) = (digits(0..4)?, digits(5..7)?, digits(8..10)?);
    let (h, mi, sec) = (digits(11..13)?, digits(14..16)?, digits(17..19)?);
    let leap = y % 4 == 0 && (y % 100 != 0 || y % 400 == 0);
    let month_days = [
        31,
        if leap { 29 } else { 28 },
        31,
        30,
        31,
        30,
        31,
        31,
        30,
        31,
        30,
        31,
    ];
    if !(1..=12).contains(&mo)
        || d < 1
        || d > month_days[mo as usize - 1]
        || h > 23
        || mi > 59
        || sec > 59
    {
        return None;
    }
    // Days from civil, the inverse of `civil`.
    let (yy, mm) = if mo <= 2 {
        (y - 1, mo + 9)
    } else {
        (y, mo - 3)
    };
    let era = yy.div_euclid(400);
    let yoe = yy - era * 400;
    let doy = (153 * mm + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    Some((era * 146_097 + doe - 719_468) * 86400 + h * 3600 + mi * 60 + sec)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn times() {
        assert_eq!(civil(0), "1970-01-01T00:00:00");
        assert_eq!(civil(253_402_300_799), "9999-12-31T23:59:59");
        assert_eq!(civil(951_782_400), "2000-02-29T00:00:00");
        for s in [0, 951_782_400, 1_793_136_000, 253_402_300_799] {
            assert_eq!(parse_utc(&format!("{}Z", civil(s))), Some(s));
            assert_eq!(parse_utc(&format!("{}.5Z", civil(s))), Some(s));
        }
        assert_eq!(parse_utc("2026-02-30T00:00:00Z"), None);
        assert_eq!(parse_utc("2026-01-01T00:00:00.Z"), None);
        assert_eq!(parse_utc("2026-01-01T00:00:00+01:00"), None);
        assert!(timestamp(std::time::SystemTime::now()).ends_with('Z'));
    }

    #[test]
    fn uuids() {
        assert!(is_uuid("0f8fad5b-d9cb-469f-a165-70867728950e"));
        assert!(!is_uuid("0F8FAD5B-D9CB-469F-A165-70867728950E"));
        assert!(!is_uuid("0f8fad5b-d9cb-469f-a165-70867728950"));
    }
}
