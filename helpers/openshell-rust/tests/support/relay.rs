use super::*;
use std::io::{BufRead, Read, Write};

#[test]
#[ignore = "the controller's TestRustPublicRelay supplies both directories and the socket clients"]
fn controller_relay() {
    let owner = unsafe { (libc::geteuid(), libc::getegid()) };
    let dir = File::from(
        rustix::fs::open(
            "public",
            rustix::fs::OFlags::PATH | rustix::fs::OFlags::CLOEXEC,
            rustix::fs::Mode::empty(),
        )
        .unwrap(),
    );
    let run = File::open("run").unwrap();
    let kind = std::env::var("YOLOCTL_TEST_RELAY").unwrap();
    let gate = Arc::new(AtomicBool::new(true));
    let public_owner = if kind == "owner" {
        (owner.0 ^ 1, owner.1)
    } else {
        owner
    };
    let private_owner = if kind == "private-owner" {
        (owner.0 ^ 1, owner.1)
    } else {
        owner
    };

    if kind.starts_with("second-") {
        let calls = std::cell::Cell::new(0);
        let result = connect(&run, owner, || {
            calls.set(calls.get() + 1);
            if calls.get() == 2 && kind == "second-path" {
                std::fs::remove_file("run/ssh/ssh.sock").unwrap();
                std::fs::write("run/ssh/ssh.sock", b"replacement").unwrap();
            }
            calls.get() != 2 || kind != "second-gate"
        });
        assert!(result.is_err());
        return;
    }
    let stdin = io::stdin();
    let mut out = io::stdout().lock();
    let mut relay = match Relay::start(dir, public_owner, run, private_owner, gate.clone()) {
        Ok(r) => r,
        Err(_) => {
            writeln!(out, "REFUSED").unwrap();
            return;
        }
    };
    writeln!(out, "LISTENING").unwrap();
    out.flush().unwrap();
    for line in stdin.lock().lines() {
        match line.unwrap().as_str() {
            "off" => gate.store(false, Ordering::SeqCst),
            "on" => gate.store(true, Ordering::SeqCst),
            "end" => {
                relay.control.shutdown(Shutdown::Write).unwrap();
                // The monitor observes completion on this same descriptor.
                assert_eq!(relay.control.read(&mut [0]).unwrap(), 0);
            }
            "close" => break,
            _ => panic!("unexpected fixture command"),
        }
        writeln!(out, "OK").unwrap();
        out.flush().unwrap();
    }
    let closed = relay.finish();
    writeln!(
        out,
        "{}",
        if closed.is_ok() {
            "CLOSED"
        } else {
            "CLEANUP-ERROR"
        }
    )
    .unwrap();
}
