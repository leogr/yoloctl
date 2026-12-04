//! Stop and reap the original children under a shared grace period.
use crate::children::Children;
use crate::readiness::{Child, Observation, Phase};
use std::{
    io, thread,
    time::{Duration, Instant},
};

const STAGES: [Duration; 2] = [Duration::from_secs(5), Duration::from_secs(3)];
const TICK: Duration = Duration::from_millis(20);

fn alive(c: Child) -> bool {
    c.pid > 0 && c.exit.is_none()
}

impl Children {
    fn pending(&self) -> bool {
        let (s, b) = self.observations();
        alive(s) || alive(b)
    }

    pub(crate) fn final_observation(&self) -> Observation {
        if self.pending() {
            Observation {
                phase: Phase::Stopping,
                reason: "cleanup-unproved",
            }
        } else {
            Observation {
                phase: Phase::Stopped,
                reason: "stopped",
            }
        }
    }

    pub(crate) fn stop(&mut self, ordered: bool) -> Vec<String> {
        if std::process::id() != 1 || unsafe { (libc::geteuid(), libc::getegid()) } != (0, 0) {
            return vec!["stopping runtime children requires root PID 1".into()];
        }
        self.stop_with(ordered, STAGES, Self::reap, signal_child)
    }

    fn stop_with(
        &mut self,
        ordered: bool,
        stages: [Duration; 2],
        mut reap: impl FnMut(&mut Self) -> io::Result<()>,
        mut signal: impl FnMut(i32, i32) -> io::Result<()>,
    ) -> Vec<String> {
        let mut errors = Vec::new();
        let (s, b) = self.observations();
        if s.pid == 0 && b.pid == 0 {
            return errors;
        }
        let mut separate = false;
        if ordered && s.pid != 0 && b.pid != 0 {
            match reap(self) {
                Ok(()) => {
                    let (s, b) = self.observations();
                    separate = alive(s) && alive(b);
                }
                Err(e) => errors.push(e.to_string()),
            }
        }
        let mut send = |child: Child, sig| {
            if alive(child) {
                signal(child.pid, sig).err().map(|e| e.to_string())
            } else {
                None
            }
        };
        let (s, b) = self.observations();
        errors.extend(send(s, libc::SIGTERM));
        if !separate {
            errors.extend(send(b, libc::SIGTERM));
        }
        for (stage, duration) in stages.into_iter().enumerate() {
            if stage == 1 {
                let (s, b) = self.observations();
                for c in [s, b] {
                    errors.extend(send(c, libc::SIGKILL));
                }
            }
            let deadline = Instant::now() + duration;
            loop {
                if let Err(e) = reap(self) {
                    errors.push(e.to_string());
                    return errors;
                }
                if !self.pending() {
                    return errors;
                }
                if Instant::now() >= deadline {
                    break;
                }
                let (s, b) = self.observations();
                if stage == 0 && separate && !alive(s) {
                    errors.extend(send(b, libc::SIGTERM));
                    separate = false;
                }
                thread::sleep(TICK);
            }
        }
        errors.push("runtime child exit still unobserved after shutdown".into());
        errors
    }
}

fn signal_child(pid: i32, signal: i32) -> io::Result<()> {
    // The tracker is the sole waiter. Until it consumes the exit status a
    // named PID cannot be reused, and an observed child is never signalled.
    if unsafe { libc::kill(pid, signal) } == 0 {
        return Ok(());
    }
    let err = io::Error::last_os_error();
    if err.raw_os_error() == Some(libc::ESRCH) {
        Ok(())
    } else {
        Err(err)
    }
}

#[cfg(test)]
#[path = "../tests/support/shutdown.rs"]
mod tests;
