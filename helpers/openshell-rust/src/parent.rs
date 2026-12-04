//! Root-child admission through the pinned PID 1 and projected executable.
use crate::{
    entry::{Launch, PROJECTION, PROTOCOL},
    fs,
    mounts::fields,
};
use std::ffi::CStr;
use std::fs::File;
use std::os::fd::{AsFd, FromRawFd};
use std::os::unix::fs::MetadataExt;

pub fn parent_status(raw: &[u8]) -> Result<(), String> {
    if raw.is_empty() || raw.len() > 64 << 10 || raw.contains(&0) {
        return Err("missing or unbounded runtime parent status".into());
    }
    let mut found = std::collections::BTreeSet::new();
    for line in raw.split(|b| *b == b'\n') {
        let Some(colon) = line.iter().position(|b| *b == b':') else {
            continue;
        };
        let name = &line[..colon];
        if !matches!(name, b"Uid" | b"Gid" | b"PPid" | b"NSpid") {
            continue;
        }
        if !found.insert(name) {
            return Err("duplicate runtime parent identity field".into());
        }
        let parts = fields(&line[colon + 1..]);
        match name {
            b"Uid" | b"Gid" if parts != [b"0"; 4] => {
                return Err(
                    "runtime parent retains a non-root real/effective/saved/filesystem identity"
                        .into(),
                );
            }
            b"PPid" if parts != [b"0"] => {
                return Err("runtime parent is not the PID namespace init".into());
            }
            b"NSpid" if parts.last().copied() != Some(b"1") => {
                return Err("runtime parent is not PID 1 in the selected namespace".into());
            }
            _ => {}
        }
    }
    if found.len() != 4 {
        return Err("runtime parent identity fields are incomplete".into());
    }
    Ok(())
}

pub fn parent_command(raw: &[u8], launch: &Launch) -> Result<(), String> {
    if raw.is_empty() || raw.len() > 64 << 10 || raw.last() != Some(&0) {
        return Err("missing or unbounded runtime parent command".into());
    }
    let expected = launch.argv()?;
    let actual: Vec<_> = raw[..raw.len() - 1].split(|b| *b == 0).collect();
    if actual.len() != expected.len() {
        return Err("runtime parent command has unexpected arguments".into());
    }
    if actual != expected {
        return Err("runtime parent command differs from the selected launch".into());
    }
    Ok(())
}

fn genuine_proc(f: &File) -> bool {
    fs::filesystem(f.as_fd()).is_ok_and(|s| s.f_type as u64 == libc::PROC_SUPER_MAGIC as u64)
}
fn read_proc(dir: &File, name: &CStr, wrong_fs: &str) -> Result<Vec<u8>, String> {
    let file = fs::open_at(dir.as_fd(), name, libc::O_RDONLY | libc::O_CLOEXEC)?;
    if !genuine_proc(&file) {
        return Err(wrong_fs.into());
    }
    fs::read_bounded(file, 64 << 10)
}

pub fn verify(launch: &Launch) -> Result<(), String> {
    if std::process::id() == 1
        || unsafe { libc::getppid() != 1 || libc::geteuid() != 0 || libc::getegid() != 0 }
        || launch.protocol != PROTOCOL
    {
        return Err("private runtime child requires its matching root PID 1 parent".into());
    }
    launch.validate()?;
    let fd = unsafe {
        libc::open(
            c"/proc".as_ptr(),
            libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC,
        )
    };
    if fd < 0 {
        return Err(fs::errno());
    }
    let proc = unsafe { File::from_raw_fd(fd) };
    if !genuine_proc(&proc) {
        return Err("private runtime child requires genuine procfs".into());
    }
    parent_status(&read_proc(
        &proc,
        c"1/status",
        "private runtime parent status is outside procfs",
    )?)?;
    let parent = fs::open_at(proc.as_fd(), c"1/exe", libc::O_RDONLY | libc::O_CLOEXEC)?;
    let own = fs::open_at(proc.as_fd(), c"self/exe", libc::O_RDONLY | libc::O_CLOEXEC)?;
    let fail = "private runtime child executable differs from its exact-build parent";
    let p = parent.metadata().map_err(|_| fail)?;
    let s = own.metadata().map_err(|_| fail)?;
    if p.dev() != s.dev()
        || p.ino() != s.ino()
        || p.uid() != 0
        || p.gid() != 0
        || !p.is_file()
        || p.mode() & 0o7777 != 0o555
        || p.nlink() != 1
    {
        return Err(fail.into());
    }
    let helper = fs::directory(PROJECTION, true)?;
    let member = c"yoloctl-openshell-helper";
    crate::installed::executable(&helper, member.to_bytes(), &launch.helper_sha256, (0, 0))?;
    let projected = fs::stat_at(helper.as_fd(), member).map_err(|e| e.to_string())?;
    if projected.st_dev != s.dev() || projected.st_ino != s.ino() {
        return Err("private runtime child is outside its projected helper".into());
    }
    parent_command(
        &read_proc(
            &proc,
            c"1/cmdline",
            "private runtime parent command is outside procfs",
        )?,
        launch,
    )
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn namespace_parent_and_real_saved_effective_filesystem_ids() {
        let valid = b"Name:\thelper\nPPid:\t0\nNSpid:\t42 1\nGid:\t0 0 0 0\nUid:\t0 0 0 0\n";
        assert!(parent_status(valid).is_ok());
        let mut dup = valid.to_vec();
        dup.extend_from_slice(b"PPid:\t0\n");
        assert!(parent_status(&dup).is_err());
        assert!(parent_status(b"Uid: 0 0 0 3").is_err());
        assert!(parent_status(b"NSpid: 1 4").is_err());
        assert!(parent_status(b"PPid: 0").is_err());
    }
}
