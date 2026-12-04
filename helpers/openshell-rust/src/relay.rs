//! PID 1 publishes one public Unix socket and forwards admitted streams to the supervisor.
mod publication;
mod stream;

use crate::{
    fs, handoff::SUPERVISOR_OWNER, material::Owner, monitor, probe, readiness::Probe, record,
};
use publication::Publication;
use rustix::net::{self, AddressFamily, SocketAddrUnix, SocketFlags, SocketType};
use std::fs::File;
use std::io;
use std::net::Shutdown;
use std::os::fd::{AsFd, AsRawFd, BorrowedFd};
use std::os::unix::net::{UnixListener, UnixStream};
use std::sync::{
    Arc,
    atomic::{AtomicBool, Ordering},
    mpsc,
};
use std::thread;
use std::time::Duration;
use stream::{Connection, poll_fd};

const TARGET: &str = "ssh/ssh.sock";
const SLOTS: usize = 64;

pub struct Endpoint<'a> {
    run: &'a File,
    key: [u8; 32],
    relay: Option<Relay>,
}

impl<'a> Endpoint<'a> {
    pub fn new(run: &'a File, record: &record::Record) -> Result<Self, String> {
        Ok(Self {
            run,
            key: record::host_key(&record.ssh_host_public_key)?,
            relay: None,
        })
    }
}

impl monitor::Endpoint for Endpoint<'_> {
    fn probe(&mut self, cancel: BorrowedFd<'_>) -> Probe {
        probe::Attempt::new(self.run, cancel).authenticate(&self.key)
    }

    fn listen(&mut self, admission: Arc<AtomicBool>) -> Result<(), String> {
        let directory = fs::directory(b"/run/openshell", true)?;
        let run = self.run.try_clone().map_err(|e| e.to_string())?;
        self.relay = Some(
            Relay::start(directory, (0, 0), run, SUPERVISOR_OWNER, admission)
                .map_err(|e| e.to_string())?,
        );
        Ok(())
    }

    fn completion(&self) -> Option<BorrowedFd<'_>> {
        self.relay.as_ref().map(|r| r.control.as_fd())
    }

    fn close(&mut self) -> Result<(), String> {
        self.relay
            .take()
            .map_or(Ok(()), |mut r| r.finish())
            .map_err(|e| e.to_string())
    }
}

struct Relay {
    control: UnixStream,
    published: Arc<Publication>,
    done: Option<mpsc::Receiver<io::Result<()>>>,
}

impl Relay {
    fn start(
        dir: File,
        owner: Owner,
        run: File,
        supervisor: Owner,
        gate: Arc<AtomicBool>,
    ) -> io::Result<Self> {
        let (control, stop) = UnixStream::pair()?;
        let (result, done) = mpsc::channel();
        let (published, listener) = Publication::bind(dir, owner)?;
        let published = Arc::new(published);
        let name = published.clone();
        let started = thread::Builder::new()
            .name("ssh-relay".into())
            .spawn(move || {
                let served = serve(&stop, &listener, &run, supervisor, &gate);
                drop(listener);
                let cleanup = name.withdraw();
                let _ = result.send(served.and(cleanup));
                // Dropping stop wakes the monitor once the relay and cleanup have finished.
                drop(stop);
            });
        if let Err(e) = started {
            published.withdraw()?;
            return Err(e);
        }
        Ok(Self {
            control,
            published,
            done: Some(done),
        })
    }

    fn finish(&mut self) -> io::Result<()> {
        let Some(done) = self.done.take() else {
            return Ok(());
        };
        let _ = self.control.shutdown(Shutdown::Write);
        let withdrawn = self.published.withdraw();
        let drained = done
            .recv_timeout(Duration::from_secs(2))
            .map_err(io::Error::other)?;
        withdrawn.and(drained)
    }
}

impl Drop for Relay {
    fn drop(&mut self) {
        let _ = self.finish();
    }
}

fn connect(run: &File, supervisor: Owner, admit: impl Fn() -> bool) -> io::Result<UnixStream> {
    let check = || {
        if !admit() {
            return Err(io::ErrorKind::ConnectionRefused.into());
        }
        probe::private_socket(run, TARGET, supervisor)
    };
    check()?;
    let addr = SocketAddrUnix::new(format!("/proc/self/fd/{}/{TARGET}", run.as_raw_fd()))?;
    let fd = net::socket_with(
        AddressFamily::UNIX,
        SocketType::STREAM,
        SocketFlags::NONBLOCK | SocketFlags::CLOEXEC,
        None,
    )?;
    // Linux local stream connect completes synchronously or refuses a full backlog.
    // No dial or stream can block the other accepted clients.
    net::connect(&fd, &addr)?;
    check()?;
    Ok(UnixStream::from(fd))
}

fn serve(
    stop: &UnixStream,
    listener: &UnixListener,
    run: &File,
    owner: Owner,
    gate: &AtomicBool,
) -> io::Result<()> {
    let mut connections: Vec<Connection> = Vec::new();
    let mut fds = Vec::new();
    loop {
        fds.clear();
        fds.push(poll_fd(stop, libc::POLLIN));
        fds.push(poll_fd(listener, libc::POLLIN));
        for stream in &connections {
            fds.extend(stream.interests());
        }
        let ready = unsafe { libc::poll(fds.as_mut_ptr(), fds.len() as libc::nfds_t, -1) };
        if ready < 0 {
            let e = io::Error::last_os_error();
            if e.kind() == io::ErrorKind::Interrupted {
                continue;
            }
            return Err(e);
        }
        if fds[0].revents != 0 {
            return Ok(());
        }
        // Process both directions independently. Removing a completed connection
        // releases its slot before admitting another client from this wake.
        for (i, pair) in fds[2..].chunks_exact(2).enumerate().rev() {
            let public = pair[0].revents;
            let private = pair[1].revents;
            if (public != 0 || private != 0) && !connections[i].active(public, private) {
                connections.swap_remove(i);
            }
        }
        if fds[1].revents == 0 {
            continue;
        }
        let incoming =
            match net::accept_with(listener, SocketFlags::CLOEXEC | SocketFlags::NONBLOCK) {
                Ok(fd) => UnixStream::from(fd),
                Err(
                    rustix::io::Errno::AGAIN
                    | rustix::io::Errno::INTR
                    | rustix::io::Errno::CONNABORTED,
                ) => continue,
                Err(e) => return Err(e.into()),
            };
        if connections.len() < SLOTS
            && let Ok(outgoing) = connect(run, owner, || gate.load(Ordering::SeqCst))
        {
            connections.push(Connection::new(incoming, outgoing));
        }
    }
}

#[cfg(test)]
#[path = "../tests/support/relay.rs"]
mod tests;
