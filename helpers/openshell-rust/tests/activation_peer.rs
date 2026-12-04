//! Test endpoint driven by TestRustActivationPackets in the Go package.
use std::fs::File;
use std::io::Write;
use std::os::fd::{AsFd, FromRawFd};
use std::os::unix::fs::MetadataExt;
use std::os::unix::net::UnixStream;
use std::time::{Duration, Instant};
use yoloctl_openshell_helper::{
    activation::{Key, Message, Namespace},
    exchange::Server,
    packet::Exchange,
};

#[test]
#[ignore = "the Go interop test provides the private socketpair and fixture descriptor"]
fn go_peer() {
    // These are the two inherited ExtraFiles set by the Go test harness.
    let socket = unsafe { File::from_raw_fd(3) };
    let fixture = unsafe { File::from_raw_fd(4) };
    let metadata = fixture.metadata().unwrap();
    let namespace = Namespace {
        device: metadata.dev(),
        inode: metadata.ino(),
    };
    let (mut stop, cancel) = UnixStream::pair().unwrap();
    let key = Key::from_bytes([0x42; 32]);
    let server = Server {
        connection: Exchange {
            socket: socket.as_fd(),
            cancel: cancel.as_fd(),
            deadline: Instant::now() + Duration::from_secs(120),
        },
        key: &key,
    };
    let hello = server
        .hello(|nonce| {
            Ok(Message {
                kind: "hello".into(),
                schema: 2,
                record_sha256: "a".repeat(64),
                client_nonce: nonce.into(),
                ..Message::default()
            })
        })
        .unwrap();
    let offer = server
        .offer(hello, namespace, fixture.as_fd(), "c".repeat(64))
        .unwrap();
    let case = std::env::var("YOLOCTL_ACTIVATION_TEST_CASE").unwrap();
    let mut cancelled = false;
    let result = server.authorize(offer, |id| {
        assert!(id == namespace);
        if case == "cancel-before-ack" {
            stop.write_all(&[1]).unwrap();
            cancelled = true;
        }
        Ok(((), b"{ \"mode\": \"confined\" }\n".to_vec()))
    });
    match case.as_str() {
        "cancel-before-ack" => assert!(cancelled && result.is_err()),
        "complete" => result.unwrap(),
        "wrong-proof" | "wrong-mac" | "truncated" => assert!(result.is_err()),
        case => panic!("unknown test case {case}"),
    }
}
