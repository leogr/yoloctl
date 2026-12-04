//! PID 1 monitors the selected generation until cancellation, child loss or main exit.
use crate::{
    children::Children,
    exit::{self, Drain, MainExit},
    handoff::{SUPERVISOR_OWNER, Shared},
    material::Owner,
    readiness::{Child, Observation, Phase, Probe, READY, Readiness},
    status::StatusWriter,
    wait::{Wake, cancelled, poll_until},
};
use rustix::event::PollFlags;
use std::fs::File;
use std::io::{self, Write};
use std::os::fd::BorrowedFd;
use std::sync::{
    Arc,
    atomic::{AtomicBool, Ordering},
};
use std::time::{Duration, Instant};

const PERIOD: Duration = Duration::from_millis(100);
const INITIAL_WAIT: Duration = Duration::from_secs(120);
const STOPPING: Observation = Observation {
    phase: Phase::Stopping,
    reason: "cleanup-unproved",
};

/// The probe uses the selected host key and the caller's cancellation descriptor.
/// A started relay signals completion on a readable descriptor. close() cancels
/// and drains the relay, returning any serving or socket-cleanup error.
pub trait Endpoint {
    fn probe(&mut self, cancel: BorrowedFd<'_>) -> Probe;
    fn listen(&mut self, admission: Arc<AtomicBool>) -> Result<(), String>;
    fn completion(&self) -> Option<BorrowedFd<'_>>;
    fn close(&mut self) -> Result<(), String>;
}

pub struct Outcome {
    pub supervisor_first: bool,
    pub main_exit: Option<MainExit>,
    pub diagnostics: Vec<String>,
}

pub fn run(
    shared: &Shared,
    cancel: BorrowedFd<'_>,
    children: &mut Children,
    writer: &StatusWriter<'_>,
    endpoint: &mut impl Endpoint,
) -> Outcome {
    Monitor::new(&shared.supervisor_run, SUPERVISOR_OWNER, cancel).run(
        children,
        |children| {
            children.reap().map_err(|e| e.to_string())?;
            Ok(children.observations())
        },
        |children, obs, main| {
            writer
                .publish(obs, children, main)
                .map_err(|e| e.to_string())
        },
        endpoint,
    )
}

// Drop missed ticks after slow I/O, keeping the cadence relative to monitor start.
fn next_tick(previous: Instant, now: Instant) -> Instant {
    let late = now.saturating_duration_since(previous).as_nanos() % PERIOD.as_nanos();
    now + PERIOD - Duration::from_nanos(late as u64)
}

fn report_once(reported: &mut bool, operation: &str, error: Option<&str>) {
    if !*reported && let Some(err) = error {
        let _ = writeln!(io::stderr().lock(), "OpenShell {operation}: {err}");
    }
    *reported = error.is_some();
}

struct Monitor<'a> {
    directory: &'a File,
    owner: Owner,
    cancel: BorrowedFd<'a>,
    initial_deadline: Instant,
    next_tick: Instant,
    readiness: Readiness,
    drain: Option<Drain>,
    diagnostics: Vec<String>,
    status_reported: bool,
    exit_reported: bool,
    attachments_reported: bool,
}

impl<'a> Monitor<'a> {
    fn new(directory: &'a File, owner: Owner, cancel: BorrowedFd<'a>) -> Self {
        let now = Instant::now();
        Self {
            directory,
            owner,
            cancel,
            initial_deadline: now + INITIAL_WAIT,
            next_tick: now + PERIOD,
            readiness: Readiness::default(),
            drain: None,
            diagnostics: Vec::new(),
            status_reported: false,
            exit_reported: false,
            attachments_reported: false,
        }
    }

    fn run<C>(
        mut self,
        children: &mut C,
        mut reap: impl FnMut(&mut C) -> Result<(Child, Child), String>,
        mut publish: impl FnMut(&C, Observation, Option<&MainExit>) -> Result<(), String>,
        endpoint: &mut impl Endpoint,
    ) -> Outcome {
        let mut relay_ended = false;
        let result = (|| loop {
            self.observe_main(|obs, main| publish(children, obs, Some(main)));
            if let Some(drain) = &self.drain {
                let ended = exit::attachments_ended(self.directory, self.owner.0, self.owner.1);
                report_once(
                    &mut self.attachments_reported,
                    "attachment marker unavailable",
                    ended.as_ref().err().map(String::as_str),
                );
                if drain.complete(Instant::now(), ended.unwrap_or(false)) {
                    return Ok(false);
                }
            } else {
                if cancelled(self.cancel).map_err(|e| e.to_string())? {
                    return Ok(self.readiness.ordered_stop());
                }
                let (s, b) = reap(children)?;
                let alive = |c: Child| c.pid != 0 && c.exit.is_none();
                if let Some(ordered) = self.update(alive(s), alive(b), endpoint, |obs| {
                    publish(children, obs, None)
                })? {
                    return Ok(ordered);
                }
            }

            let relay = endpoint.completion().map(|fd| (fd, PollFlags::IN));
            match poll_until(self.cancel, relay, self.next_tick).map_err(|e| e.to_string())? {
                Wake::Timeout => self.next_tick = next_tick(self.next_tick, Instant::now()),
                Wake::Cancelled => return Ok(self.drain.is_none() && self.readiness.ordered_stop()),
                Wake::Ready => {
                    relay_ended = true;
                    return Ok(false);
                }
            }
        })();
        self.readiness.admission.store(false, Ordering::SeqCst);
        let ordered = match result {
            Ok(ordered) => ordered,
            Err(e) => {
                self.diagnostics.push(e);
                false
            }
        };
        match endpoint.close() {
            Err(e) => self.diagnostics.push(e),
            Ok(()) if relay_ended => self
                .diagnostics
                .push("public SSH relay ended unexpectedly".into()),
            Ok(()) => (),
        }
        Outcome {
            supervisor_first: ordered && self.diagnostics.is_empty(),
            main_exit: self.drain.map(|drain| drain.outcome),
            diagnostics: self.diagnostics,
        }
    }

    fn observe_main(&mut self, publish: impl FnOnce(Observation, &MainExit) -> Result<(), String>) {
        if self.drain.is_none() {
            let marker = exit::main_exit(self.directory, self.owner.0, self.owner.1);
            report_once(
                &mut self.exit_reported,
                "main-exit marker unavailable",
                marker.as_ref().err().map(String::as_str),
            );
            if let Ok(Some(outcome)) = marker {
                let drain = Drain::new(outcome, Instant::now());
                self.readiness.admission.store(false, Ordering::SeqCst);
                if let Err(e) = publish(STOPPING, &drain.outcome) {
                    self.diagnostics.push(e);
                }
                self.drain = Some(drain);
            }
        }
    }

    fn update(
        &mut self,
        supervisor: bool,
        boundary: bool,
        endpoint: &mut impl Endpoint,
        publish: impl FnOnce(Observation) -> Result<(), String>,
    ) -> Result<Option<bool>, String> {
        if self
            .readiness
            .probe_due(Instant::now(), supervisor, boundary)
        {
            let probe = endpoint.probe(self.cancel);
            self.readiness.finished_probe(Instant::now(), probe);
            if let Some(ordered) = self
                .readiness
                .stop_after_probe(cancelled(self.cancel).map_err(|e| e.to_string())?)
            {
                return Ok(Some(ordered));
            }
        }
        let obs = self.readiness.phase(supervisor, boundary)?;
        if !self.readiness.ever_ready && Instant::now() >= self.initial_deadline {
            return Err("initial SSH readiness timed out".into());
        }
        if obs == READY && endpoint.completion().is_none() {
            endpoint.listen(self.readiness.admission.clone())?;
        }
        if self.readiness.write_due(obs, Instant::now()) {
            let result = publish(obs);
            self.readiness
                .finished_write(obs, Instant::now(), result.is_ok());
            if !self.readiness.ever_ready {
                result?;
            } else {
                report_once(
                    &mut self.status_reported,
                    "runtime status unavailable",
                    result.as_ref().err().map(String::as_str),
                );
            }
        }
        Ok(None)
    }
}

#[cfg(test)]
#[path = "../tests/support/monitor.rs"]
mod tests;
