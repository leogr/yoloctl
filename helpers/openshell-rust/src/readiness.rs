//! State transitions in the 100 ms PID 1 monitor. Only a successfully stored
//! ready observation may open new admission.
use serde::Serialize;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant};

#[derive(Clone, Copy, PartialEq, Eq, Debug, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Phase {
    Starting,
    Ready,
    Degraded,
    Stopping,
    Stopped,
}
#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub struct Observation {
    pub phase: Phase,
    pub reason: &'static str,
}

pub const STARTUP: Observation = Observation {
    phase: Phase::Starting,
    reason: "startup",
};
pub const READY: Observation = Observation {
    phase: Phase::Ready,
    reason: "confirmed",
};

pub enum Probe {
    Answer(bool),
    Invalid(String),
    TimedOut,
}

#[derive(Default)]
pub struct Readiness {
    pub ever_ready: bool,
    pub admission: Arc<AtomicBool>,
    last_probe: Option<Instant>,
    upstream_ready: bool,
    probe_error: Option<String>,
    last_write: Option<Instant>,
    last_observation: Option<Observation>,
    stored: bool,
}

impl Readiness {
    pub fn probe_due(&self, now: Instant, supervisor: bool, boundary: bool) -> bool {
        supervisor
            && boundary
            && self
                .last_probe
                .is_none_or(|t| now.duration_since(t) >= Duration::from_secs(1))
    }

    pub fn finished_probe(&mut self, completed: Instant, result: Probe) {
        self.last_probe = Some(completed);
        match result {
            Probe::TimedOut => {}
            Probe::Answer(ready) => {
                self.upstream_ready = ready;
                self.probe_error = None;
            }
            Probe::Invalid(e) => {
                self.upstream_ready = false;
                self.probe_error = Some(e);
            }
        }
    }

    pub fn phase(&self, supervisor: bool, boundary: bool) -> Result<Observation, String> {
        let observation = self.evaluate(supervisor, boundary)?;
        if observation.phase != Phase::Ready {
            self.admission.store(false, Ordering::SeqCst);
        }
        Ok(observation)
    }

    fn evaluate(&self, supervisor: bool, boundary: bool) -> Result<Observation, String> {
        if !boundary {
            return Err("OpenShell boundary exited; runtime terminated".into());
        }
        if !supervisor {
            if !self.ever_ready {
                return Err("OpenShell supervisor exited before initial readiness".into());
            }
            return Ok(Observation {
                phase: Phase::Degraded,
                reason: "supervisor-lost",
            });
        }
        if let Some(err) = &self.probe_error {
            if !self.ever_ready {
                return Err(err.clone());
            }
            return Ok(Observation {
                phase: Phase::Degraded,
                reason: "endpoint-invalid",
            });
        }
        if self.upstream_ready {
            return Ok(READY);
        }
        if self.ever_ready {
            return Ok(Observation {
                phase: Phase::Degraded,
                reason: "upstream-unready",
            });
        }
        Ok(STARTUP)
    }

    pub fn ordered_stop(&self) -> bool {
        self.last_observation == Some(READY)
    }
    pub fn stop_after_probe(&self, cancelled: bool) -> Option<bool> {
        (cancelled && self.probe_error.is_none()).then(|| self.ordered_stop())
    }

    pub fn write_due(&self, observation: Observation, now: Instant) -> bool {
        self.last_observation != Some(observation)
            || !self.stored
                && self
                    .last_write
                    .is_none_or(|t| now.duration_since(t) >= Duration::from_secs(1))
    }

    pub fn finished_write(&mut self, observation: Observation, completed: Instant, success: bool) {
        self.last_observation = Some(observation);
        self.last_write = Some(completed);
        self.stored = success;
        self.admission
            .store(success && observation == READY, Ordering::SeqCst);
        if success && observation == READY {
            self.ever_ready = true;
        }
    }
    pub fn admit(&self) -> bool {
        self.admission.load(Ordering::SeqCst)
    }
}

#[derive(Default, Clone, Copy)]
pub struct Child {
    pub pid: i32,
    pub exit: Option<i32>,
}

#[derive(Serialize)]
pub struct Status<'a> {
    schema: i32,
    record_sha256: &'a str,
    phase: Phase,
    reason: &'static str,
    supervisor_pid: i32,
    boundary_pid: i32,
    supervisor_exit: Option<i32>,
    boundary_exit: Option<i32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    main_exit: Option<u8>,
    observed_at: &'a str,
}

impl<'a> Status<'a> {
    pub fn new(
        record_digest: &'a str,
        obs: Observation,
        supervisor: Child,
        boundary: Child,
        main_exit: Option<&crate::exit::MainExit>,
        timestamp: &'a str,
    ) -> Result<Self, &'static str> {
        for child in [supervisor, boundary] {
            if child.pid < 0
                || child.pid == 1
                || child
                    .exit
                    .is_some_and(|exit| child.pid == 0 || !(-64..=255).contains(&exit))
            {
                return Err("invalid runtime child observation");
            }
        }
        if supervisor.pid != 0 && supervisor.pid == boundary.pid {
            return Err("shared child identity in runtime status");
        }
        let reason = if main_exit.is_some() {
            "main-exited"
        } else {
            obs.reason
        };
        let both_started = supervisor.pid != 0 && boundary.pid != 0;
        let neither_exited = supervisor.exit.is_none() && boundary.exit.is_none();
        let consistent = match obs.phase {
            Phase::Starting => reason == "startup" && neither_exited,
            Phase::Ready => reason == "confirmed" && both_started && neither_exited,
            Phase::Degraded => {
                both_started
                    && boundary.exit.is_none()
                    && match reason {
                        "supervisor-lost" => supervisor.exit.is_some(),
                        "upstream-unready" | "endpoint-invalid" => supervisor.exit.is_none(),
                        _ => false,
                    }
            }
            Phase::Stopping => matches!(reason, "cleanup-unproved" | "main-exited"),
            Phase::Stopped => {
                matches!(reason, "stopped" | "main-exited")
                    && [supervisor, boundary]
                        .iter()
                        .all(|c| c.pid == 0 || c.exit.is_some())
            }
        };
        if !consistent {
            return Err("inconsistent runtime phase and child observation");
        }
        Ok(Self {
            schema: 2,
            record_sha256: record_digest,
            phase: obs.phase,
            reason,
            supervisor_pid: supervisor.pid,
            boundary_pid: boundary.pid,
            supervisor_exit: supervisor.exit,
            boundary_exit: boundary.exit,
            main_exit: main_exit.and_then(|outcome| outcome.0),
            observed_at: timestamp,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn timeout_retains_last_answer_and_publication_controls_admission() {
        let start = Instant::now();
        let mut r = Readiness::default();
        assert_eq!(r.phase(true, true).unwrap(), STARTUP);
        assert!(r.probe_due(start, true, true));
        r.finished_probe(start, Probe::Answer(true));
        assert_eq!(r.phase(true, true).unwrap(), READY);
        assert!(!r.admit());
        r.finished_write(READY, start, true);
        assert!(r.admit());
        r.finished_probe(start + Duration::from_secs(1), Probe::TimedOut);
        assert_eq!(r.phase(true, true).unwrap(), READY);
        assert!(!r.probe_due(start + Duration::from_millis(1999), true, true));
        r.finished_probe(
            start + Duration::from_secs(2),
            Probe::Invalid("host key".into()),
        );
        let degraded = r.phase(true, true).unwrap();
        assert_eq!(degraded.reason, "endpoint-invalid");
        assert!(!r.admit());
        r.finished_write(degraded, start + Duration::from_secs(2), false);
        assert!(!r.admit());
        assert!(!r.write_due(degraded, start + Duration::from_millis(2999)));
        assert!(r.write_due(degraded, start + Duration::from_secs(3)));
        assert_eq!(r.phase(false, true).unwrap().reason, "supervisor-lost");
        assert!(r.phase(true, false).is_err());
    }
    #[test]
    fn status_keeps_null_child_exits_and_optional_main_exit() {
        let st = Status::new(
            "digest",
            STARTUP,
            Child::default(),
            Child::default(),
            None,
            "2026-01-02T03:04:05Z",
        )
        .unwrap();
        let starting = serde_json::to_value(st).unwrap();
        assert_eq!(
            starting,
            serde_json::json!({
                "schema": 2, "record_sha256": "digest", "observed_at": "2026-01-02T03:04:05Z",
                "supervisor_pid": 0, "supervisor_exit": null, "boundary_pid": 0, "boundary_exit": null,
                "phase": "starting", "reason": "startup"
            })
        );

        let stopped = Status::new(
            "digest",
            Observation {
                phase: Phase::Stopped,
                reason: "stopped",
            },
            Child {
                pid: 7,
                exit: Some(0),
            },
            Child {
                pid: 8,
                exit: Some(-15),
            },
            Some(&crate::exit::MainExit(Some(42))),
            "2026-01-02T03:04:06Z",
        )
        .unwrap();
        let stopped = serde_json::to_value(stopped).unwrap();
        assert_eq!(
            stopped,
            serde_json::json!({
                "schema": 2, "record_sha256": "digest", "observed_at": "2026-01-02T03:04:06Z",
                "supervisor_pid": 7, "supervisor_exit": 0, "boundary_pid": 8, "boundary_exit": -15,
                "phase": "stopped", "reason": "main-exited", "main_exit": 42
            })
        );
    }
}
