use std::fs::{self, DirBuilder, File, OpenOptions};
use std::io::{self, Read};
use std::mem::size_of;
use std::os::fd::{AsRawFd, RawFd};
use std::os::unix::fs::{DirBuilderExt, FileTypeExt, MetadataExt, OpenOptionsExt};
use std::os::unix::net::{UnixListener, UnixStream};
use std::path::Path;
use std::time::{Duration, Instant};

use serde::Serialize;

pub(crate) const SOCKET: &str = "browser.sock";

fn owner() -> u32 {
    // getuid has no failure path and takes no pointers.
    unsafe { libc::getuid() }
}

pub(crate) struct Endpoint {
    pub(crate) listener: UnixListener,
    _socket: BoundSocket,
    _lock: File,
}

impl Endpoint {
    pub(crate) fn bind(directory: &Path) -> io::Result<Self> {
        match DirBuilder::new().mode(0o700).create(directory) {
            Err(err) if err.kind() == io::ErrorKind::AlreadyExists => {}
            result => result?,
        }
        let parent = OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW)
            .open(directory)?;
        let metadata = parent.metadata()?;
        if metadata.uid() != owner() || metadata.mode() & 0o7777 != 0o700 {
            return Err(io::Error::other("unsafe browser directory"));
        }
        // This service owns its process cwd. Do this before starting any thread.
        if unsafe { libc::fchdir(parent.as_raw_fd()) } != 0 {
            return Err(io::Error::last_os_error());
        }
        let lock = acquire_lock()?;
        for name in ["open-url", "xdg-open"] {
            publish_shim(name)?;
        }
        remove_socket()?;
        let endpoint = Self {
            listener: UnixListener::bind(SOCKET)?,
            _socket: BoundSocket,
            _lock: lock,
        };
        // Retain the Python bridge's listen backlog.
        if unsafe { libc::listen(endpoint.listener.as_raw_fd(), 4) } != 0 {
            return Err(io::Error::last_os_error());
        }
        Ok(endpoint)
    }
}

// Field order closes the listener before removing the socket, while the lock
// still belongs to this holder.
struct BoundSocket;

impl Drop for BoundSocket {
    fn drop(&mut self) {
        // The lock still belongs to this holder while the socket name is removed.
        let _ = remove_socket();
    }
}

fn acquire_lock() -> io::Result<File> {
    let lock = OpenOptions::new()
        .create(true)
        .read(true)
        .write(true)
        .mode(0o600)
        .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK)
        .open("bridge.lock")?;
    let metadata = lock.metadata()?;
    if !metadata.is_file()
        || metadata.uid() != owner()
        || metadata.mode() & 0o7777 != 0o600
        || metadata.nlink() != 1
    {
        return Err(io::Error::other("unsafe browser lock"));
    }
    let deadline = Instant::now() + Duration::from_secs(3);
    loop {
        if unsafe { libc::flock(lock.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) } == 0 {
            return Ok(lock);
        }
        let err = io::Error::last_os_error();
        if err.kind() != io::ErrorKind::WouldBlock {
            return Err(err);
        }
        if Instant::now() >= deadline {
            return Err(io::Error::other("another browser bridge is still active"));
        }
        std::thread::sleep(Duration::from_millis(20));
    }
}

fn publish_shim(name: &str) -> io::Result<()> {
    let mut temporary = *b".helper-XXXXXX\0";
    // Stage under a private directory so the rename publishes only a complete
    // link and never follows a previously installed alias.
    if unsafe { libc::mkdtemp(temporary.as_mut_ptr().cast()) }.is_null() {
        return Err(io::Error::last_os_error());
    }
    let temporary = std::str::from_utf8(&temporary[..temporary.len() - 1]).unwrap();
    let staged = Path::new(temporary).join(name);
    let result = std::os::unix::fs::symlink(yoloctl_browser_bridge::shim(), &staged)
        .and_then(|()| fs::rename(&staged, name));
    if result.is_err() {
        let _ = fs::remove_file(staged);
    }
    let cleanup = fs::remove_dir(temporary);
    result.and(cleanup)
}

fn remove_socket() -> io::Result<()> {
    match fs::symlink_metadata(SOCKET) {
        Ok(info) if info.file_type().is_socket() && info.uid() == owner() => {
            fs::remove_file(SOCKET)
        }
        Ok(_) => Err(io::Error::other("unsafe browser socket")),
        Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(()),
        Err(err) => Err(err),
    }
}

pub(crate) fn start_tick(pid: libc::pid_t) -> io::Result<u64> {
    let mut stat = Vec::new();
    File::open(format!("/proc/{pid}/stat"))?
        .take(4096)
        .read_to_end(&mut stat)?;
    stat.iter()
        .rposition(|byte| *byte == b')')
        .and_then(|end| std::str::from_utf8(&stat[end + 1..]).ok())
        .and_then(|fields| fields.split_ascii_whitespace().nth(19))
        .and_then(|tick| tick.parse().ok())
        .ok_or_else(|| io::Error::other("invalid process stat"))
}

#[derive(Serialize)]
pub(crate) struct Peer {
    pid: libc::pid_t,
    start: u64,
}

pub(crate) fn peer(conn: &UnixStream) -> Option<Peer> {
    let mut value = libc::ucred {
        pid: 0,
        uid: 0,
        gid: 0,
    };
    let mut len = size_of::<libc::ucred>() as libc::socklen_t;
    // Linux fills exactly one ucred for the accepted Unix connection.
    let result = unsafe {
        libc::getsockopt(
            conn.as_raw_fd(),
            libc::SOL_SOCKET,
            libc::SO_PEERCRED,
            (&mut value as *mut libc::ucred).cast(),
            &mut len,
        )
    };
    if result != 0 || len as usize != size_of::<libc::ucred>() {
        return None;
    }
    Some(Peer {
        pid: value.pid,
        start: start_tick(value.pid).ok()?,
    })
}

pub(crate) fn ready(socket: RawFd) -> io::Result<(bool, bool)> {
    let mut fds = [
        libc::pollfd {
            fd: libc::STDIN_FILENO,
            events: libc::POLLIN,
            revents: 0,
        },
        libc::pollfd {
            fd: socket,
            events: libc::POLLIN,
            revents: 0,
        },
    ];
    loop {
        // poll reads and writes only the two initialized descriptors.
        if unsafe { libc::poll(fds.as_mut_ptr(), fds.len() as libc::nfds_t, -1) } >= 0 {
            return Ok((fds[0].revents != 0, fds[1].revents != 0));
        }
        let err = io::Error::last_os_error();
        if err.kind() != io::ErrorKind::Interrupted {
            return Err(err);
        }
    }
}
