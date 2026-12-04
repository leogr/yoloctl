use super::*;
use crate::{children::wait_any, record::Record, status::StatusWriter};
use std::io::{BufRead, BufReader};
use std::path::Path;
use std::process::{Child as Process, Command, Stdio};

fn start(action: &str) -> Process {
    // The test owns both ends of this child's lifetime. Closing its stdin
    // also ends the shell if the fixture fails before the final wait.
    let mut child = Command::new("/bin/sh")
        .args([
            "-c",
            r#"trap "$1" TERM; echo armed; read -r line"#,
            "child",
            action,
        ])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut ready = String::new();
    BufReader::new(child.stdout.take().unwrap())
        .read_line(&mut ready)
        .unwrap();
    assert_eq!(ready.trim_end(), "armed");
    child
}

#[test]
#[ignore = "the controller's TestRustChildShutdown supplies the scenario and record"]
fn controller_shutdown() {
    let kind = std::env::var("YOLOCTL_TEST_SHUTDOWN").unwrap();
    if kind == "pre-exited" {
        // A launcher may have inherited automatic child reaping. PID 1
        // must still observe its own children's exact exits.
        assert_ne!(
            unsafe { libc::signal(libc::SIGCHLD, libc::SIG_IGN) },
            libc::SIG_ERR
        );
    }
    crate::signals::install().unwrap();
    let record: Record = crate::json::decode(&std::fs::read("record.json").unwrap()).unwrap();
    let supervisor = (kind != "empty").then(|| {
        start(if matches!(kind.as_str(), "force" | "together") {
            ""
        } else {
            "exit 7"
        })
    });
    let boundary = (!matches!(kind.as_str(), "partial" | "empty")).then(|| start("exit 41"));
    let named = |p: &Option<Process>| Child {
        pid: p.as_ref().map_or(0, |p| p.id() as i32),
        exit: None,
    };
    let mut tracked = Children {
        supervisor: named(&supervisor),
        boundary: named(&boundary),
    };
    if kind == "pre-exited" {
        signal_child(tracked.boundary.pid, libc::SIGTERM).unwrap();
        // Wait for this exact fixture child to become waitable; leave the
        // original status pending for the ordered pre-stop reap.
        let mut info = std::mem::MaybeUninit::uninit();
        assert_eq!(
            unsafe {
                libc::waitid(
                    libc::P_PID,
                    tracked.boundary.pid as _,
                    info.as_mut_ptr(),
                    libc::WEXITED | libc::WNOWAIT,
                )
            },
            0
        );
    }
    let supervisor_pid = tracked.supervisor.pid;
    let mut supervisor_signals = Vec::new();
    let mut boundary_signals = Vec::new();
    let stages = if matches!(kind.as_str(), "force" | "together") {
        [Duration::from_secs(1), Duration::from_secs(3)]
    } else {
        STAGES
    };
    let errors = tracked.stop_with(
        kind != "together",
        stages,
        |c| c.drain(wait_any),
        |pid, sig| {
            if pid == supervisor_pid {
                supervisor_signals.push(sig);
            } else {
                boundary_signals.push(sig);
            }
            if kind == "ordered" && pid != supervisor_pid && sig == libc::SIGTERM {
                // The boundary must stay up until the supervisor has exited.
                // Its wait status may have already been collected.
                let mut info: libc::siginfo_t = unsafe { std::mem::zeroed() };
                let result = unsafe {
                    libc::waitid(
                        libc::P_PID,
                        supervisor_pid as _,
                        &mut info,
                        libc::WNOHANG | libc::WNOWAIT | libc::WEXITED,
                    )
                };
                if result == 0 {
                    assert_eq!(unsafe { info.si_pid() }, supervisor_pid);
                } else {
                    assert_eq!(
                        io::Error::last_os_error().raw_os_error(),
                        Some(libc::ECHILD)
                    );
                }
            }
            signal_child(pid, sig)
        },
    );
    assert!(errors.is_empty(), "{errors:?}");
    let writer = StatusWriter::for_record(&record).unwrap();
    writer
        .publish_at(
            Path::new("native"),
            unsafe { (libc::geteuid(), libc::getegid()) },
            tracked.final_observation(),
            tracked.observations(),
            None,
        )
        .unwrap();
    std::fs::write(
        "rust-result",
        serde_json::to_vec(&[supervisor_signals, boundary_signals]).unwrap(),
    )
    .unwrap();
}

#[test]
fn unobserved_exit_keeps_the_runtime_stopping() {
    let mut tracked = Children {
        supervisor: Child { pid: 7, exit: None },
        boundary: Child::default(),
    };
    let mut signals = Vec::new();
    let errors = tracked.stop_with(
        false,
        [Duration::ZERO; 2],
        |_| Ok(()),
        |_, signal| {
            signals.push(signal);
            Ok(())
        },
    );
    assert_eq!(signals, [libc::SIGTERM, libc::SIGKILL]);
    assert!(!errors.is_empty());
    assert_eq!(tracked.final_observation().phase, Phase::Stopping);
    assert_eq!(tracked.final_observation().reason, "cleanup-unproved");
    assert_eq!(tracked.supervisor.exit, None);
}
