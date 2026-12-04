//! Private health and SSH transport for one supervisor readiness attempt.
use crate::{
    fs,
    handoff::SUPERVISOR_OWNER,
    material::Owner,
    readiness::Probe,
    wait::{Wake, cancelled, poll_until},
    wire::random_bytes,
};
use rustix::{
    event::PollFlags,
    fs::{FileType, Mode, OFlags, ResolveFlags, fstat, openat2},
    net::{self, AddressFamily, SocketAddrUnix, SocketFlags, SocketType},
};
use std::fs::File;
use std::io;
use std::os::fd::{AsRawFd, BorrowedFd, OwnedFd};
use std::os::unix::net::UnixStream;
use std::time::{Duration, Instant};

mod ssh;

const HEALTH: &str = "ready.sock";
const SSH: &str = "ssh/ssh.sock";

pub(crate) fn private_socket(root: &File, name: &str, owner: Owner) -> io::Result<()> {
    let fd = openat2(
        root,
        name,
        OFlags::PATH | OFlags::CLOEXEC,
        Mode::empty(),
        ResolveFlags::BENEATH | ResolveFlags::NO_SYMLINKS | ResolveFlags::NO_MAGICLINKS,
    )?;
    let st = fstat(fd)?;
    if FileType::from_raw_mode(st.st_mode) != FileType::Socket
        || (st.st_uid, st.st_gid) != owner
        || st.st_nlink != 1
        || st.st_mode & 0o7000 != 0
    {
        return Err(io::Error::other(
            "unexpected private socket type, owner, links or mode",
        ));
    }
    Ok(())
}

fn readiness_label() -> io::Result<SocketAddrUnix> {
    // The supervisor uses this prefix and 26-character alphabet with peer credentials for logging.
    const ALPHABET: &[u8; 32] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
    const PREFIX: &[u8] = b"yoloctl-readiness-";
    let mut name = [0; PREFIX.len() + 26];
    name[..PREFIX.len()].copy_from_slice(PREFIX);
    let suffix = random_bytes::<26>()?.map(|b| ALPHABET[usize::from(b & 31)]);
    name[PREFIX.len()..].copy_from_slice(&suffix);
    Ok(SocketAddrUnix::new_abstract_name(&name)?)
}

pub struct Attempt<'a> {
    run: &'a File,
    owner: Owner,
    cancel: BorrowedFd<'a>,
    deadline: Instant,
}

impl<'a> Attempt<'a> {
    pub fn new(run: &'a File, cancel: BorrowedFd<'a>) -> Self {
        Self {
            run,
            owner: SUPERVISOR_OWNER,
            cancel,
            deadline: Instant::now() + Duration::from_secs(1),
        }
    }

    /// Check both current names before dialing and once more after SSH authentication.
    pub fn check_paths(&self) -> Result<(), Probe> {
        for name in [HEALTH, SSH] {
            match private_socket(self.run, name, self.owner) {
                Ok(()) => (),
                Err(e) if e.kind() == io::ErrorKind::NotFound => return Err(Probe::Answer(false)),
                Err(e) => return Err(Probe::Invalid(e.to_string())),
            }
        }
        Ok(())
    }

    /// Dialing supplies a connected stream. Readiness still requires authentication.
    pub fn connect(&self) -> Result<UnixStream, Probe> {
        self.check_paths()?;
        let health = self.dial(HEALTH, None).map_err(|e| self.classify(&e))?;
        fs::close(health.into()).map_err(Probe::Invalid)?;
        let label = readiness_label().map_err(|e| Probe::Invalid(e.to_string()))?;
        self.dial(SSH, Some(&label))
            .map(UnixStream::from)
            .map_err(|e| self.classify(&e))
    }

    /// A caller stop and a refused connection are definite. Only expiration of this
    /// try keeps the monitor's previous answer.
    pub fn classify(&self, error: &io::Error) -> Probe {
        if error.kind() == io::ErrorKind::ConnectionRefused {
            return Probe::Answer(false);
        }
        match cancelled(self.cancel) {
            Err(e) => Probe::Invalid(e.to_string()),
            Ok(true) => Probe::Answer(false),
            Ok(false)
                if error.kind() == io::ErrorKind::TimedOut || Instant::now() >= self.deadline =>
            {
                Probe::TimedOut
            }
            Ok(false) => Probe::Answer(false),
        }
    }

    fn active(&self) -> io::Result<()> {
        if cancelled(self.cancel)? {
            return Err(io::ErrorKind::ConnectionAborted.into());
        }
        if Instant::now() >= self.deadline {
            return Err(io::ErrorKind::TimedOut.into());
        }
        Ok(())
    }

    fn dial(&self, name: &str, local: Option<&SocketAddrUnix>) -> io::Result<OwnedFd> {
        self.active()?;
        let target = SocketAddrUnix::new(format!("/proc/self/fd/{}/{name}", self.run.as_raw_fd()))?;
        let socket = || {
            net::socket_with(
                AddressFamily::UNIX,
                SocketType::STREAM,
                SocketFlags::NONBLOCK | SocketFlags::CLOEXEC,
                None,
            )
        };
        let mut fd = socket()?;
        if let Some(label) = local
            && net::bind(&fd, label).is_err()
        {
            // The address is optional. Only failure to bind the label gets an anonymous dial.
            drop(fd);
            self.active()?;
            fd = socket()?;
        }
        // A nonblocking Linux Unix-stream dial to a full listen queue refuses this try.
        net::connect(&fd, &target)?;
        self.active()?;
        Ok(fd)
    }

    /// The SSH exchange and both dials use the same deadline and stop descriptor.
    pub fn wait_io(&self, fd: BorrowedFd<'_>, flags: PollFlags) -> io::Result<()> {
        if Instant::now() >= self.deadline {
            self.active()?;
        }
        match poll_until(self.cancel, Some((fd, flags)), self.deadline)? {
            Wake::Timeout => Err(io::ErrorKind::TimedOut.into()),
            Wake::Cancelled => Err(io::ErrorKind::ConnectionAborted.into()),
            Wake::Ready => Ok(()),
        }
    }
}

#[cfg(test)]
#[path = "../tests/support/probe.rs"]
mod tests;
