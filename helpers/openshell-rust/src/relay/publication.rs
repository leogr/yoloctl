//! Publish and withdraw only the socket owned by this generation.
use crate::{fs, material::Owner};
use rustix::fs::{AtFlags, FileType, Mode, OFlags, chmodat, fstat, openat, unlinkat};
use rustix::net::{self, AddressFamily, SocketAddrUnix, SocketFlags, SocketType};
use std::fs::File;
use std::io;
use std::os::fd::{AsFd, AsRawFd};
use std::os::unix::net::UnixListener;
use std::sync::OnceLock;

const NAME: &str = "ssh.sock";

pub(super) struct Publication {
    directory: File,
    original: libc::stat,
    owner: Owner,
    withdrawn: OnceLock<Result<(), String>>,
}

impl Publication {
    pub(super) fn bind(directory: File, owner: Owner) -> io::Result<(Self, UnixListener)> {
        let st = fstat(&directory)?;
        if FileType::from_raw_mode(st.st_mode) != FileType::Directory
            || (st.st_uid, st.st_gid) != owner
            || st.st_mode & 0o7022 != 0
        {
            return Err(io::Error::other("untrusted public socket directory"));
        }
        match fs::stat_at(directory.as_fd(), c"ssh.sock") {
            Err(e) if e.kind() == io::ErrorKind::NotFound => (),
            Err(e) => return Err(e),
            Ok(_) => return Err(io::Error::from(io::ErrorKind::AlreadyExists)),
        }
        let addr = SocketAddrUnix::new(format!("/proc/self/fd/{}/{NAME}", directory.as_raw_fd()))?;
        let fd = net::socket_with(
            AddressFamily::UNIX,
            SocketType::STREAM,
            SocketFlags::NONBLOCK | SocketFlags::CLOEXEC,
            None,
        )?;
        net::bind(&fd, &addr)?;
        let original = fs::stat_at(directory.as_fd(), c"ssh.sock")?;
        let published = Self {
            directory,
            original,
            owner,
            withdrawn: OnceLock::new(),
        };
        let prepare = || -> io::Result<()> {
            if !published.owns(&published.original) {
                return Err(io::Error::other("unexpected public SSH socket identity"));
            }
            net::listen(&fd, i32::MAX)?;
            chmodat(
                &published.directory,
                NAME,
                Mode::from_bits_truncate(0o600),
                AtFlags::empty(),
            )?;
            published.sync()
        };
        if let Err(e) = prepare() {
            drop(fd);
            published.withdraw()?;
            return Err(e);
        }
        Ok((published, UnixListener::from(fd)))
    }

    fn owns(&self, st: &libc::stat) -> bool {
        st.st_dev == self.original.st_dev
            && st.st_ino == self.original.st_ino
            && st.st_mode & libc::S_IFMT == libc::S_IFSOCK
            && st.st_nlink == 1
            && (st.st_uid, st.st_gid) == self.owner
    }

    fn sync(&self) -> io::Result<()> {
        // The infrastructure walker lends an O_PATH descriptor.
        let fd = openat(
            &self.directory,
            ".",
            OFlags::RDONLY | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC,
            Mode::empty(),
        )?;
        let dir = File::from(fd);
        let synced = dir.sync_all();
        let closed = fs::close(dir).map_err(io::Error::other);
        synced.and(closed)
    }

    pub(super) fn withdraw(&self) -> io::Result<()> {
        self.withdrawn
            .get_or_init(|| self.remove().map_err(|e| e.to_string()))
            .clone()
            .map_err(io::Error::other)
    }

    fn remove(&self) -> io::Result<()> {
        let current = fs::stat_at(self.directory.as_fd(), c"ssh.sock")?;
        if !self.owns(&current) {
            return Err(io::Error::other("public SSH socket changed"));
        }
        unlinkat(&self.directory, NAME, AtFlags::empty())?;
        self.sync()
    }
}
