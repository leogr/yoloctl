use super::*;
use crate::{readiness::STARTUP, record::Record};
use serde_json::{Value, json};
use std::cell::Cell;
use std::fs;
use std::net::Shutdown;
use std::os::fd::AsFd;
use std::os::unix::net::UnixStream;
use std::path::Path;

struct FixtureEndpoint<'a> {
    case: &'a str,
    cancel: &'a UnixStream,
    completed: &'a UnixStream,
    probes: &'a Cell<usize>,
    stored_degraded: &'a Cell<bool>,
    admission: Option<Arc<AtomicBool>>,
}

impl Endpoint for FixtureEndpoint<'_> {
    fn probe(&mut self, _: BorrowedFd<'_>) -> Probe {
        let n = self.probes.get() + 1;
        self.probes.set(n);
        match (self.case, n) {
            ("unavailable-at-start" | "initial-timeout", _) => Probe::Answer(false),
            ("probe-invalid-at-start", _) => Probe::Invalid("fixture identity refused".into()),
            ("cancel-in-probe", 2) => {
                self.cancel.shutdown(Shutdown::Write).unwrap();
                Probe::Answer(false)
            }
            ("retry", 2) => Probe::Invalid("fixture endpoint unavailable".into()),
            ("retry", 3..) if !self.stored_degraded.get() => Probe::TimedOut,
            ("timed-out-after-ready", 2) => Probe::TimedOut,
            ("invalid-at-cancel", 2) => {
                self.cancel.shutdown(Shutdown::Write).unwrap();
                Probe::Invalid("fixture host key refused".into())
            }
            _ => Probe::Answer(true),
        }
    }

    fn listen(&mut self, admission: Arc<AtomicBool>) -> Result<(), String> {
        assert!(!admission.load(Ordering::SeqCst));
        if self.case == "listen-fails" {
            return Err("fixture socket unavailable".into());
        }
        assert!(self.admission.replace(admission).is_none());
        Ok(())
    }

    fn completion(&self) -> Option<BorrowedFd<'_>> {
        self.admission.as_ref().map(|_| self.completed.as_fd())
    }

    fn close(&mut self) -> Result<(), String> {
        if let Some(admission) = &self.admission {
            assert!(!admission.load(Ordering::SeqCst));
        }
        if self.case == "drain-relay-error" {
            return Err("fixture relay failed".into());
        }
        Ok(())
    }
}

#[test]
fn overrun_drops_missed_ticks_and_keeps_cadence() {
    let first = Instant::now();
    for (late, next) in [(0, 100), (99, 100), (100, 200), (741, 800)] {
        assert_eq!(
            next_tick(first, first + Duration::from_millis(late)),
            first + Duration::from_millis(next)
        );
    }
}

#[test]
#[ignore = "the controller's TestRustMonitor provides a temporary generation and marker directory"]
fn controller_monitor() {
    let case = std::env::var("YOLOCTL_TEST_MONITOR").unwrap();
    let case = case.as_str();
    let record: Record = crate::json::decode(&fs::read("record.json").unwrap()).unwrap();
    let writer = StatusWriter::for_record(&record).unwrap();
    let run = File::open("run").unwrap();
    let owner = unsafe { (libc::geteuid(), libc::getegid()) };
    let (cancel, stop) = UnixStream::pair().unwrap();
    let (relay, completed) = UnixStream::pair().unwrap();
    let mut monitor = Monitor::new(&run, owner, cancel.as_fd());
    if case == "initial-timeout" {
        monitor.initial_deadline = Instant::now();
    }
    let gate = monitor.readiness.admission.clone();
    if matches!(case, "pre-cancel" | "malformed-cancel") {
        stop.shutdown(Shutdown::Write).unwrap();
    }
    let probes = Cell::new(0);
    let stored_degraded = Cell::new(false);
    let mut endpoint = FixtureEndpoint {
        case,
        cancel: &stop,
        completed: &relay,
        probes: &probes,
        stored_degraded: &stored_degraded,
        admission: None,
    };
    let mut children = (
        Child {
            pid: 12,
            exit: None,
        },
        Child {
            pid: 13,
            exit: None,
        },
    );
    let ready_writes = Cell::new(0);
    let recovered_admission = Cell::new(None);
    let mut failed_degraded = false;
    let mut attempts = Vec::new();
    let started = Instant::now();
    let admitted_between_passes = Cell::new(false);
    let outcome = monitor.run(
        &mut children,
        |c| {
            let admitted = gate.load(Ordering::SeqCst);
            if case == "retry" && ready_writes.get() == 2 {
                assert!(admitted, "stored recovery did not reopen admission");
                recovered_admission.set(Some(admitted));
                stop.shutdown(Shutdown::Write).unwrap();
            }
            if admitted {
                admitted_between_passes.set(true);
            }
            match case {
                "boundary-lost" => c.1.exit = Some(-15),
                "supervisor-lost" if ready_writes.get() > 0 => c.0.exit = Some(-15),
                "timed-out-after-ready" if probes.get() == 2 => {
                    stop.shutdown(Shutdown::Write).unwrap()
                }
                _ => (),
            }
            Ok(*c)
        },
        |c, obs, main| {
            let fail = (case == "unavailable-at-start" && obs == STARTUP)
                || (case == "drain-write-fails" && main.is_some())
                || (case == "retry" && obs.phase == Phase::Degraded && !failed_degraded);
            if fail && obs.phase == Phase::Degraded {
                failed_degraded = true;
            }
            let root = Path::new(if fail { "blocked" } else { "native" });
            // No new relay client may be accepted during any of these changes.
            let admission = gate.load(Ordering::SeqCst);
            let result = writer.publish_at(root, owner, obs, *c, main);
            let stored: Option<Value> = result.is_ok().then(|| {
                let path = root
                    .join("generations")
                    .join(&record.generation)
                    .join("status/runtime.json");
                serde_json::from_slice(&fs::read(path).unwrap()).unwrap()
            });
            attempts.push(json!({"admission":admission, "status":stored}));
            if obs.phase == Phase::Degraded && result.is_ok() {
                stored_degraded.set(true);
            }
            if main.is_some() {
                if case == "drain-cancel" {
                    stop.shutdown(Shutdown::Write).unwrap();
                }
                if case == "drain-relay-error" {
                    completed.shutdown(Shutdown::Write).unwrap();
                }
                if case == "drain-deadline" {
                    fs::write("run/main-exit", b"exit_code=255\n").unwrap();
                    fs::write("run/main-attachments-ended", b"incomplete\n").unwrap();
                }
            } else if obs == READY && result.is_ok() {
                ready_writes.set(ready_writes.get() + 1);
                if matches!(case, "ready-stop" | "marker-unavailable") {
                    stop.shutdown(Shutdown::Write).unwrap();
                }
                if matches!(case, "drain-deadline" | "drain-relay-error") {
                    fs::write("run/main-exit", b"exit_code=7\n").unwrap();
                }
                if case == "relay-ended" {
                    completed.shutdown(Shutdown::Write).unwrap();
                }
            } else if case == "supervisor-lost" && obs.phase == Phase::Degraded {
                stop.shutdown(Shutdown::Write).unwrap();
            }
            result.map_err(|e| e.to_string())
        },
        &mut endpoint,
    );
    let body = json!({
        "attempts":attempts, "ordered": outcome.supervisor_first, "diagnostics":!outcome.diagnostics.is_empty(),
        "main":outcome.main_exit.is_some(), "code":outcome.main_exit.as_ref().and_then(|e| e.0),
        "exit":outcome.main_exit.as_ref().map(MainExit::code), "admitted":admitted_between_passes.get(),
        "recovered_admission":recovered_admission.get(), "elapsed_ms":started.elapsed().as_millis(),
    });
    fs::write("rust-result", serde_json::to_vec(&body).unwrap()).unwrap();
}
