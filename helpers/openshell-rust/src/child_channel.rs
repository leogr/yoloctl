//! The private re-exec channel owns anonymous, completely sealed bytes.
use crate::environment::MAX_CHILD_BYTES;
use crate::fs::{errno, filesystem};
use std::fs::{File, Permissions};
use std::io::{Seek, SeekFrom, Write};
use std::os::fd::{AsFd, AsRawFd, FromRawFd};
use std::os::unix::fs::{FileExt, MetadataExt, PermissionsExt};

const SEALS: i32 = libc::F_SEAL_WRITE | libc::F_SEAL_GROW | libc::F_SEAL_SHRINK | libc::F_SEAL_SEAL;

pub fn seal(raw: &[u8]) -> Result<File, String> {
    if raw.is_empty() || raw.len() > MAX_CHILD_BYTES {
        return Err("runtime child authority exceeds its private channel bound".into());
    }
    let fd = unsafe {
        libc::memfd_create(
            c"yoloctl-openshell-child".as_ptr(),
            libc::MFD_CLOEXEC | libc::MFD_ALLOW_SEALING,
        )
    };
    if fd < 0 {
        return Err(format!("create private child memfd: {}", errno()));
    }
    let mut file = unsafe { File::from_raw_fd(fd) };
    file.write_all(raw)
        .map_err(|e| format!("write child payload: {e}"))?;
    file.set_permissions(Permissions::from_mode(0o400))
        .map_err(|e| format!("protect child payload: {e}"))?;
    if unsafe { libc::fcntl(fd, libc::F_ADD_SEALS, SEALS) } < 0 {
        return Err(format!("seal private child memfd: {}", errno()));
    }
    file.seek(SeekFrom::Start(0))
        .map_err(|e| format!("rewind child payload: {e}"))?;
    Ok(file)
}

pub fn read(file: &File, uid: u32, gid: u32) -> Result<Vec<u8>, String> {
    let bad = "runtime child channel is not a bounded private anonymous file";
    let st = file.metadata().map_err(|_| bad)?;
    if !st.is_file()
        || st.mode() & 0o7777 != 0o400
        || st.nlink() != 0
        || st.uid() != uid
        || st.gid() != gid
        || st.len() == 0
        || st.len() > MAX_CHILD_BYTES as u64
    {
        return Err(bad.into());
    }
    if !filesystem(file.as_fd()).is_ok_and(|s| s.f_type as u64 == libc::TMPFS_MAGIC as u64) {
        return Err("runtime child channel is not memory backed".into());
    }
    if unsafe { libc::fcntl(file.as_raw_fd(), libc::F_GET_SEALS) } != SEALS {
        return Err("runtime child channel is not completely sealed".into());
    }
    let mut raw = vec![0; st.len() as usize];
    file.read_exact_at(&mut raw, 0).map_err(|e| e.to_string())?;
    Ok(raw)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn exact_bytes_survive_seek_and_refuse_foreign_files() {
        let u = unsafe { libc::geteuid() };
        let g = unsafe { libc::getegid() };
        let mut f = seal(b"role-specific payload").unwrap();
        f.seek(SeekFrom::End(0)).unwrap();
        assert_eq!(read(&f, u, g).unwrap(), b"role-specific payload");
        assert!(read(&f, u.wrapping_add(1), g).is_err());
        assert!(read(&File::open("/dev/null").unwrap(), u, g).is_err());
        assert!(f.write_all(b"alter").is_err());
    }
}
