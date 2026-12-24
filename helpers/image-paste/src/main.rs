use sha2::{Digest, Sha256};
use std::ffi::{CStr, CString, OsStr};
use std::fs::{File, OpenOptions};
use std::io::{self, Read, Write};
use std::os::fd::{AsRawFd, FromRawFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::OpenOptionsExt;
use std::process::ExitCode;

const DIRECTORY: i32 = libc::O_DIRECTORY | libc::O_NOFOLLOW;
const IMAGE: &CStr = c"clipboard.png";
const MAX_IMAGE_BYTES: u64 = 16 << 20;

fn component(bytes: &[u8]) -> io::Result<CString> {
    if matches!(bytes, b"" | b"." | b"..") || bytes.contains(&b'/') {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            "expected a path component",
        ));
    }
    CString::new(bytes).map_err(|err| io::Error::new(io::ErrorKind::InvalidInput, err))
}

fn directory(path: &OsStr) -> io::Result<File> {
    OpenOptions::new()
        .read(true)
        .custom_flags(DIRECTORY)
        .open(path)
}

fn open_at(parent: &File, name: &CStr, flags: i32, mode: libc::mode_t) -> io::Result<File> {
    // The returned descriptor belongs to this process and is closed by File.
    let fd = unsafe {
        libc::openat(
            parent.as_raw_fd(),
            name.as_ptr(),
            flags | libc::O_CLOEXEC,
            mode,
        )
    };
    if fd < 0 {
        return Err(io::Error::last_os_error());
    }
    Ok(unsafe { File::from_raw_fd(fd) })
}

fn matches_image(root: &OsStr, relative: &OsStr, size: u64, digest: &OsStr) -> io::Result<bool> {
    if size == 0 || size > MAX_IMAGE_BYTES {
        return Ok(false);
    }
    let mut parent = directory(root)?;
    let mut components = relative.as_bytes().rsplitn(2, |&byte| byte == b'/');
    let leaf = component(components.next().unwrap())?;
    if let Some(prefix) = components.next() {
        for part in prefix.split(|&byte| byte == b'/') {
            parent = open_at(&parent, &component(part)?, libc::O_RDONLY | DIRECTORY, 0)?;
        }
    }
    let file = open_at(
        &parent,
        &leaf,
        libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_NONBLOCK,
        0,
    )?;
    let info = file.metadata()?;
    if !info.is_file() || info.len() != size {
        return Ok(false);
    }
    let mut hasher = HashWriter(Sha256::new());
    let count = io::copy(&mut file.take(size + 1), &mut hasher)?;
    Ok(count == size && hex(&hasher.0.finalize()).as_bytes() == digest.as_bytes())
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

/// Lets io::copy feed the hash.
struct HashWriter(Sha256);

impl Write for HashWriter {
    fn write(&mut self, bytes: &[u8]) -> io::Result<usize> {
        self.0.update(bytes);
        Ok(bytes.len())
    }

    fn flush(&mut self) -> io::Result<()> {
        Ok(())
    }
}

fn write_image(directory: &File, size: u64, mut input: impl Read) -> io::Result<()> {
    let mut output = open_at(
        directory,
        IMAGE,
        libc::O_WRONLY | libc::O_CREAT | libc::O_EXCL | libc::O_NOFOLLOW,
        0o600,
    )?;
    let result = (|| {
        if io::copy(&mut input.by_ref().take(size), &mut output)? != size {
            return Err(io::Error::new(
                io::ErrorKind::UnexpectedEof,
                "incomplete image",
            ));
        }
        match input.read_exact(&mut [0]) {
            Ok(()) => {
                return Err(io::Error::new(
                    io::ErrorKind::InvalidData,
                    "excess image data",
                ))
            }
            Err(err) if err.kind() == io::ErrorKind::UnexpectedEof => {}
            Err(err) => return Err(err),
        }
        output.sync_all()?;
        directory.sync_all()
    })();
    if result.is_err() {
        // This attempt created the file through the same directory descriptor.
        unsafe { libc::unlinkat(directory.as_raw_fd(), IMAGE.as_ptr(), 0) };
    }
    result
}

fn upload(name: &OsStr, size: u64) -> io::Result<()> {
    let name = component(name.as_bytes())?;
    let root = directory(OsStr::new("/tmp"))?;
    if unsafe { libc::mkdirat(root.as_raw_fd(), name.as_ptr(), 0o700) } < 0 {
        return Err(io::Error::last_os_error());
    }
    let result = open_at(&root, &name, libc::O_RDONLY | DIRECTORY, 0)
        .and_then(|directory| write_image(&directory, size, io::stdin().lock()));
    if result.is_err() {
        unsafe { libc::unlinkat(root.as_raw_fd(), name.as_ptr(), libc::AT_REMOVEDIR) };
    }
    result
}

fn size(value: &OsStr) -> Option<u64> {
    value.to_str()?.parse().ok()
}

fn main() -> ExitCode {
    let args: Vec<_> = std::env::args_os().skip(1).collect();
    match args.as_slice() {
        [mode, root, relative, bytes, digest] if mode == "reuse" => {
            if size(bytes)
                .is_some_and(|size| matches_image(root, relative, size, digest).unwrap_or(false))
            {
                ExitCode::SUCCESS
            } else {
                ExitCode::from(3)
            }
        }
        [mode, name, bytes] if mode == "upload" => {
            let result = size(bytes)
                .ok_or_else(|| io::Error::new(io::ErrorKind::InvalidInput, "invalid image size"))
                .and_then(|size| upload(name, size));
            match result {
                Ok(()) => ExitCode::SUCCESS,
                Err(err) => {
                    eprintln!("image upload: {err}");
                    ExitCode::FAILURE
                }
            }
        }
        _ => ExitCode::FAILURE,
    }
}
