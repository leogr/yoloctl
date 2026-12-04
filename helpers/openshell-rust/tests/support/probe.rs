use super::*;
use std::fs;
use std::io::Read;
use std::os::fd::{AsFd, FromRawFd};

fn observed(result: Probe) -> &'static str {
    match result {
        Probe::Invalid(_) => "invalid",
        Probe::TimedOut => "timed-out",
        Probe::Answer(false) => "not-ready",
        Probe::Answer(true) => panic!("a transport check alone cannot establish SSH readiness"),
    }
}

#[test]
#[ignore = "the controller's TestRustPrivateProbe supplies local sockets and a cancellation FD"]
fn controller_transport() {
    // FD 3 is the cancellation pipe supplied to this isolated process.
    let cancel = unsafe { File::from_raw_fd(3) };
    let run = File::open(".").unwrap();
    let mut attempt = Attempt::new(&run, cancel.as_fd());
    attempt.owner = unsafe { (libc::geteuid(), libc::getegid()) };
    let case = std::env::var("YOLOCTL_TEST_PROBE").unwrap();
    if case == "wrong-owner" {
        attempt.owner.0 ^= 1;
    }
    let test = || -> Result<&'static str, Probe> {
        let mut ssh = if case == "busy-label" {
            let label = fs::read("label").unwrap();
            let local = SocketAddrUnix::new_abstract_name(&label).unwrap();
            UnixStream::from(
                attempt
                    .dial(SSH, Some(&local))
                    .map_err(|e| attempt.classify(&e))?,
            )
        } else {
            attempt.connect()?
        };
        attempt
            .wait_io(ssh.as_fd(), PollFlags::IN)
            .map_err(|e| attempt.classify(&e))?;
        // This byte releases the client once the peer has inspected its address or changed a name.
        // It stands only for synchronization. No authentication result is supplied by the fixture.
        let mut sync = [0u8; 1];
        ssh.read_exact(&mut sync).unwrap();
        if case.starts_with("recheck-") {
            attempt.check_paths()?;
        }
        Ok("connected")
    };
    fs::write("rust-result", test().unwrap_or_else(observed)).unwrap();
}

#[test]
fn refused_connection_and_explicit_stop_survive_expiration() {
    use std::net::Shutdown;
    let (cancel, stop) = UnixStream::pair().unwrap();
    let root = File::open(".").unwrap();
    let mut attempt = Attempt::new(&root, cancel.as_fd());
    let timeout = io::Error::from(io::ErrorKind::TimedOut);
    assert!(matches!(attempt.classify(&timeout), Probe::TimedOut));
    attempt.deadline = Instant::now();
    assert!(matches!(
        attempt.classify(&io::Error::from(io::ErrorKind::ConnectionRefused)),
        Probe::Answer(false)
    ));
    stop.shutdown(Shutdown::Write).unwrap();
    assert!(matches!(attempt.classify(&timeout), Probe::Answer(false)));
}

#[test]
#[ignore = "the controller's TestRustAuthenticatedProbe supplies a generation key and both sockets"]
fn generation_login() {
    let cancel = unsafe { File::from_raw_fd(3) };
    let run = File::open(".").unwrap();
    let key = crate::record::host_key(&fs::read_to_string("host.pub").unwrap()).unwrap();
    let mut attempt = Attempt::new(&run, cancel.as_fd());
    attempt.owner = unsafe { (libc::geteuid(), libc::getegid()) };
    let result = match attempt.authenticate(&key) {
        Probe::Answer(true) => "ready",
        other => observed(other),
    };
    fs::write("rust-result", result).unwrap();
}
