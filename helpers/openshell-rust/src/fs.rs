//! Descriptor-relative access to the helper's pinned projections.
use std::ffi::{CStr, CString};
use std::fs::File;
use std::io::{self, Read};
use std::mem::MaybeUninit;
use std::os::fd::{AsFd, AsRawFd, BorrowedFd, FromRawFd, IntoRawFd};
use std::os::unix::fs::MetadataExt;

pub fn errno() -> String {
    io::Error::last_os_error().to_string()
}

pub fn open_at(dir: BorrowedFd<'_>, name: &CStr, flags: i32) -> Result<File, String> {
    let fd = unsafe { libc::openat(dir.as_raw_fd(), name.as_ptr(), flags) };
    if fd < 0 {
        return Err(errno());
    }
    Ok(unsafe { File::from_raw_fd(fd) })
}

pub(crate) fn set_owner(file: &File, owner: (u32, u32)) -> io::Result<()> {
    use rustix::fs::{Gid, Uid, fchown};
    Ok(fchown(
        file,
        Some(Uid::from_raw(owner.0)),
        Some(Gid::from_raw(owner.1)),
    )?)
}

pub fn close(file: File) -> Result<(), String> {
    if unsafe { libc::close(file.into_raw_fd()) } < 0 {
        Err(errno())
    } else {
        Ok(())
    }
}

pub fn closing<T>(result: Result<T, String>, file: File) -> Result<T, String> {
    let closed = close(file);
    let value = result?;
    closed?;
    Ok(value)
}

pub fn stat_at(dir: BorrowedFd<'_>, name: &CStr) -> io::Result<libc::stat> {
    let mut s = MaybeUninit::uninit();
    let ok = unsafe {
        libc::fstatat(
            dir.as_raw_fd(),
            name.as_ptr(),
            s.as_mut_ptr(),
            libc::AT_SYMLINK_NOFOLLOW,
        )
    };
    if ok < 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(unsafe { s.assume_init() })
}

pub fn filesystem(fd: BorrowedFd<'_>) -> io::Result<libc::statfs> {
    let mut fs = MaybeUninit::uninit();
    if unsafe { libc::fstatfs(fd.as_raw_fd(), fs.as_mut_ptr()) } < 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(unsafe { fs.assume_init() })
}

fn member(name: &[u8], error: &'static str) -> Result<CString, String> {
    if name.is_empty() || name == b"." || name == b".." || name.contains(&b'/') {
        return Err(error.into());
    }
    CString::new(name).map_err(|_| error.into())
}

pub fn clean_absolute(path: &[u8]) -> bool {
    path == b"/"
        || (path.starts_with(b"/")
            && path[1..]
                .split(|b| *b == b'/')
                .all(|c| !c.is_empty() && c != b"." && c != b".."))
}

pub fn directory(path: &[u8], infrastructure: bool) -> Result<File, String> {
    if !clean_absolute(path) || path == b"/" {
        return Err("invalid runtime directory".into());
    }
    let flags = libc::O_PATH | libc::O_DIRECTORY | libc::O_CLOEXEC;
    let fd = unsafe { libc::open(c"/".as_ptr(), flags) };
    if fd < 0 {
        return Err(errno());
    }
    let mut file = unsafe { File::from_raw_fd(fd) };
    let trusted = |f: &File| -> Result<(), String> {
        if infrastructure {
            let st = f.metadata().map_err(|e| e.to_string())?;
            if st.uid() != 0 || st.gid() != 0 || st.mode() & 0o7022 != 0 {
                return Err(
                    "runtime infrastructure has an untrusted ancestor owner or writer".into(),
                );
            }
        }
        Ok(())
    };
    trusted(&file)?;
    for component in path[1..].split(|b| *b == b'/') {
        let c = CString::new(component).map_err(|_| "invalid argument".to_owned())?;
        file = open_at(file.as_fd(), &c, flags | libc::O_NOFOLLOW)?;
        trusted(&file)?;
    }
    Ok(file)
}

pub fn private_directory(file: &File, uid: u32, gid: u32) -> Result<(), String> {
    if let Ok(st) = file.metadata() {
        if st.is_dir() && st.uid() == uid && st.gid() == gid && st.mode() & 0o7777 == 0o700 {
            return Ok(());
        }
    }
    Err("runtime authority directory has unexpected ownership, type or mode".into())
}

pub fn private_child(parent: &File, name: &[u8], uid: u32, gid: u32) -> Result<File, String> {
    let name = member(name, "invalid runtime authority directory member")?;
    let file = open_at(
        parent.as_fd(),
        &name,
        libc::O_PATH | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC,
    )?;
    private_directory(&file, uid, gid)?;
    Ok(file)
}

pub fn regular(
    parent: &File,
    name: &[u8],
    mode: u32,
    uid: u32,
    gid: u32,
    limit: u64,
) -> Result<File, String> {
    let name = member(name, "invalid runtime authority file member")?;
    let file = open_at(
        parent.as_fd(),
        &name,
        libc::O_RDONLY | libc::O_NONBLOCK | libc::O_NOFOLLOW | libc::O_CLOEXEC,
    )?;
    if let Ok(st) = file.metadata() {
        if st.is_file()
            && st.uid() == uid
            && st.gid() == gid
            && st.nlink() == 1
            && st.mode() & 0o7777 == mode
            && st.len() != 0
            && st.len() <= limit
        {
            return Ok(file);
        }
    }
    Err("runtime authority file has unexpected ownership, type, links, size or mode".into())
}

pub fn read_bounded(file: File, max: u64) -> Result<Vec<u8>, String> {
    let mut raw = Vec::new();
    let result = (&file)
        .take(max + 1)
        .read_to_end(&mut raw)
        .map_err(|e| e.to_string());
    closing(result, file)?;
    Ok(raw)
}

pub fn read_private(
    parent: &File,
    name: &str,
    uid: u32,
    gid: u32,
    limit: u64,
) -> Result<Vec<u8>, String> {
    let file = regular(parent, name.as_bytes(), 0o600, uid, gid, limit)?;
    let raw = read_bounded(file, limit)?;
    if raw.len() as u64 > limit {
        return Err("runtime authority file grew beyond its limit".into());
    }
    Ok(raw)
}
