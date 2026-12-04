//! PID 1 is the sole waiter for the named private children and any adopted descendants.
use crate::{entry::Role, handoff::Shared, material::Material, readiness::Child, spawn};
use std::fs::File;
use std::io;

#[path = "shutdown.rs"]
mod shutdown;

#[derive(Default)]
pub struct Children {
    supervisor: Child,
    boundary: Child,
}

impl Children {
    pub fn start(
        &mut self,
        material: &Material,
        role: Role,
        shared: &Shared,
        artifacts: &File,
    ) -> Result<(), String> {
        let slot = match role {
            Role::Supervisor => &mut self.supervisor,
            Role::Boundary => &mut self.boundary,
            Role::Runtime => return Err("expected a private child role".into()),
        };
        if slot.pid != 0 {
            return Err("private child already started".into());
        }
        slot.pid = spawn::start(material, role, shared, artifacts)?;
        Ok(())
    }

    /// Original PIDs and their own wait results, in supervisor/boundary order.
    /// A role that has not started has the status protocol's absent PID (0).
    pub fn observations(&self) -> (Child, Child) {
        (self.supervisor, self.boundary)
    }

    pub fn reap(&mut self) -> io::Result<()> {
        if std::process::id() != 1 || unsafe { libc::geteuid() } != 0 {
            return Err(io::Error::other("reaping the runtime requires root PID 1"));
        }
        self.drain(wait_any)
    }

    fn drain(
        &mut self,
        mut wait: impl FnMut() -> io::Result<Option<(i32, i32)>>,
    ) -> io::Result<()> {
        loop {
            let (pid, status) = match wait() {
                Ok(Some(outcome)) => outcome,
                Ok(None) => return Ok(()),
                Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
                Err(e) if e.raw_os_error() == Some(libc::ECHILD) => {
                    if [self.supervisor, self.boundary]
                        .iter()
                        .any(|c| c.pid != 0 && c.exit.is_none())
                    {
                        return Err(io::Error::other("child disappeared without a wait result"));
                    }
                    return Ok(());
                }
                Err(e) => return Err(e),
            };
            // Already observed PIDs can be reused by an orphan. Keep the
            // original outcome and consume untracked statuses without adoption.
            for child in [&mut self.supervisor, &mut self.boundary] {
                if child.pid == pid && child.exit.is_none() {
                    child.exit = Some(if libc::WIFSIGNALED(status) {
                        -libc::WTERMSIG(status)
                    } else if libc::WIFEXITED(status) {
                        libc::WEXITSTATUS(status)
                    } else {
                        -1
                    });
                }
            }
        }
    }
}

fn wait_any() -> io::Result<Option<(i32, i32)>> {
    let mut status = 0;
    match unsafe { libc::waitpid(-1, &mut status, libc::WNOHANG) } {
        -1 => Err(io::Error::last_os_error()),
        0 => Ok(None),
        pid => Ok(Some((pid, status))),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        readiness::{Observation, Phase, Status},
        record::Record,
    };
    use std::{fs, process::Command, time::Duration};

    fn named(pid: i32) -> Child {
        Child { pid, exit: None }
    }

    #[test]
    fn original_status_survives_pid_reuse_and_interruption() {
        let mut tracked = Children {
            supervisor: named(7),
            boundary: named(8),
        };
        let mut events = [
            Err(io::Error::from_raw_os_error(libc::EINTR)),
            Ok(Some((8, 41 << 8))),
            Ok(Some((8, 7 << 8))),
            Ok(Some((9, 0))),
            Ok(None),
        ]
        .into_iter();
        tracked.drain(|| events.next().unwrap()).unwrap();
        assert_eq!(tracked.supervisor.exit, None);
        assert_eq!(tracked.boundary.exit, Some(41));
        assert!(
            tracked
                .drain(|| Err(io::Error::from_raw_os_error(libc::ECHILD)))
                .is_err()
        );
        assert_eq!(tracked.supervisor.exit, None);
        assert!(
            Children::default()
                .drain(|| Err(io::Error::from_raw_os_error(libc::ECHILD)))
                .is_ok()
        );
    }

    #[test]
    #[ignore = "the controller's TestRustReapedStatus supplies a generation record"]
    fn controller_wait() {
        let record: Record = crate::json::decode(&fs::read("record.json").unwrap()).unwrap();
        let kind = std::env::var("YOLOCTL_TEST_WAIT").unwrap();
        let supervisor = Command::new("/bin/sh")
            .args(["-c", "exit 7"])
            .spawn()
            .unwrap();
        let boundary = (kind != "partial").then(|| {
            Command::new("/bin/sh")
                .args(["-c", "kill -TERM \"$$\""])
                .spawn()
                .unwrap()
        });
        let mut tracked = Children {
            supervisor: named(supervisor.id() as i32),
            boundary: boundary
                .as_ref()
                .map_or_else(Child::default, |child| named(child.id() as i32)),
        };
        // This untracked child exercises the orphan branch of the sole waiter.
        let other = Command::new("/bin/sh")
            .args(["-c", "exit 19"])
            .spawn()
            .unwrap();
        let mut all_reaped = false;
        while !all_reaped {
            tracked
                .drain(|| {
                    let next = wait_any();
                    all_reaped = next
                        .as_ref()
                        .is_err_and(|e| e.raw_os_error() == Some(libc::ECHILD));
                    next
                })
                .unwrap();
            if !all_reaped {
                std::thread::sleep(Duration::from_millis(1));
            }
        }
        let (s, b) = tracked.observations();
        let digest = record.identity();
        let status = Status::new(
            &digest,
            Observation {
                phase: Phase::Stopped,
                reason: "stopped",
            },
            s,
            b,
            None,
            "2026-01-02T03:04:05Z",
        )
        .unwrap();
        let body = serde_json::json!({
            "status": status,
            "supervisor": supervisor.id(),
            "boundary": boundary.as_ref().map_or(0, |child| child.id()),
            "untracked": other.id(),
        });
        fs::write("rust-result", serde_json::to_vec(&body).unwrap()).unwrap();
    }
}
