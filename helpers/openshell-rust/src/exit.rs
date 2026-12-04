use crate::fs::{read_bounded, stat_at};
use std::ffi::CStr;
use std::fs::File;
use std::io;
use std::os::fd::{AsFd, AsRawFd, FromRawFd};
use std::os::unix::fs::MetadataExt;
use std::time::{Duration, Instant};

const EXIT: &CStr = c"main-exit";
const ENDED: &CStr = c"main-attachments-ended";

fn marker(
    dir: &File,
    name: &CStr,
    uid: u32,
    gid: u32,
    limit: u64,
) -> Result<Option<Vec<u8>>, String> {
    use std::io::ErrorKind::NotFound;
    let st = match stat_at(dir.as_fd(), name) {
        Ok(st) => st,
        Err(e) if e.kind() == NotFound => return Ok(None),
        Err(e) => return Err(e.to_string()),
    };
    if st.st_mode as u32 & libc::S_IFMT as u32 != libc::S_IFREG as u32
        || st.st_uid != uid
        || st.st_gid != gid
    {
        return Ok(Some(Vec::new()));
    }
    let fd = unsafe {
        libc::openat(
            dir.as_raw_fd(),
            name.as_ptr(),
            libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_CLOEXEC | libc::O_NONBLOCK,
        )
    };
    if fd < 0 {
        let e = io::Error::last_os_error();
        if e.raw_os_error() == Some(libc::ELOOP) {
            return Ok(Some(Vec::new()));
        }
        return Err(e.to_string());
    }
    let f = unsafe { File::from_raw_fd(fd) };
    let meta = match f.metadata() {
        Ok(m) => m,
        Err(e) => return crate::fs::closing(Err(e.to_string()), f),
    };
    if !meta.is_file() || meta.uid() != uid || meta.gid() != gid {
        return crate::fs::closing(Ok(Some(Vec::new())), f);
    }
    read_bounded(f, limit).map(Some)
}

pub struct MainExit(pub Option<u8>);
impl MainExit {
    pub fn code(&self) -> u8 {
        self.0.unwrap_or(1)
    }
}

fn parse(raw: &[u8]) -> MainExit {
    let code = raw
        .strip_prefix(b"exit_code=")
        .and_then(|b| b.strip_suffix(b"\n"))
        .and_then(|digits| {
            if digits.is_empty()
                || !digits.iter().all(u8::is_ascii_digit)
                || digits.len() > 1 && digits[0] == b'0'
            {
                return None;
            }
            std::str::from_utf8(digits).ok()?.parse::<u8>().ok()
        });
    MainExit(code)
}

pub fn main_exit(dir: &File, uid: u32, gid: u32) -> Result<Option<MainExit>, String> {
    Ok(marker(dir, EXIT, uid, gid, b"exit_code=255\n".len() as u64)?.map(|raw| parse(&raw)))
}

pub fn attachments_ended(dir: &File, uid: u32, gid: u32) -> Result<bool, String> {
    Ok(marker(dir, ENDED, uid, gid, b"ended\n".len() as u64)?.as_deref() == Some(b"ended\n"))
}

pub fn clear_stale(dir: &File, uid: u32, gid: u32) -> Result<(), String> {
    for name in [EXIT, ENDED] {
        let st = match stat_at(dir.as_fd(), name) {
            Ok(st) => st,
            Err(e) if e.kind() == io::ErrorKind::NotFound => continue,
            Err(e) => return Err(e.to_string()),
        };
        if st.st_mode as u32 & libc::S_IFMT as u32 != libc::S_IFREG as u32
            || st.st_uid != uid
            || st.st_gid != gid
        {
            return Err(format!(
                "stale {} marker has invalid type or ownership",
                name.to_str().unwrap()
            ));
        }
        if unsafe { libc::unlinkat(dir.as_raw_fd(), name.as_ptr(), 0) } < 0 {
            return Err(crate::fs::errno());
        }
        dir.sync_all()
            .map_err(|e| format!("sync marker directory: {e}"))?;
    }
    Ok(())
}

pub struct Drain {
    pub outcome: MainExit,
    deadline: Instant,
}
impl Drain {
    pub fn new(outcome: MainExit, now: Instant) -> Self {
        Self {
            outcome,
            deadline: now + Duration::from_secs(4),
        }
    }
    pub fn complete(&self, now: Instant, attachments_ended: bool) -> bool {
        self.outcome.0.is_none() || attachments_ended || now >= self.deadline
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn full_range_and_noncanonical_markers() {
        for code in 0..=u8::MAX {
            assert_eq!(
                parse(format!("exit_code={code}\n").as_bytes()).0,
                Some(code)
            );
        }
        for raw in [
            b"exit_code=-1\n".as_slice(),
            b"exit_code=256\n",
            b"exit_code=+7\n",
            b"exit_code=07\n",
            b"exit_code=7\n\n",
            b"exit_code=7",
            b"",
        ] {
            assert!(parse(raw).0.is_none());
        }
    }
    #[test]
    fn four_seconds_from_the_first_observation() {
        let now = Instant::now();
        let d = Drain::new(MainExit(Some(7)), now);
        assert!(!d.complete(now + Duration::from_millis(3999), false));
        assert!(d.complete(now + Duration::from_secs(4), false));
        assert!(d.complete(now, true));
        assert!(Drain::new(MainExit(None), now).complete(now, false));
    }
}
