//! PID 1 publishes each complete runtime observation in its selected generation.
use crate::{
    children::Children,
    exit::MainExit,
    fs,
    material::Owner,
    mounts,
    readiness::{Child, Observation, Status},
    record::Record,
    wire::random_hex,
};
use rustix::fs::{AtFlags, Mode, OFlags, fchmod, mkdirat, open, openat, renameat, unlinkat};
use std::ffi::OsStr;
use std::fs::{DirBuilder, File};
use std::io::{self, Write};
use std::mem::MaybeUninit;
use std::os::unix::{ffi::OsStrExt, fs::DirBuilderExt};
use std::path::Path;

pub struct StatusWriter<'a> {
    generation: &'a str,
    record_digest: String,
}

impl<'a> StatusWriter<'a> {
    pub fn for_record(record: &'a Record) -> Result<Self, String> {
        Ok(Self {
            generation: record.generation_name()?,
            record_digest: record.identity(),
        })
    }

    pub fn publish(
        &self,
        observation: Observation,
        children: &Children,
        main_exit: Option<&MainExit>,
    ) -> io::Result<()> {
        if std::process::id() != 1 || unsafe { (libc::geteuid(), libc::getegid()) } != (0, 0) {
            return Err(io::Error::other("runtime status requires root PID 1"));
        }
        self.publish_at(
            Path::new(OsStr::from_bytes(mounts::NATIVE)),
            (0, 0),
            observation,
            children.observations(),
            main_exit,
        )
    }

    pub(crate) fn publish_at(
        &self,
        root: &Path,
        owner: Owner,
        observation: Observation,
        (supervisor, boundary): (Child, Child),
        main_exit: Option<&MainExit>,
    ) -> io::Result<()> {
        let now = timestamp()?;
        let status = Status::new(
            &self.record_digest,
            observation,
            supervisor,
            boundary,
            main_exit,
            &now,
        )
        .map_err(io::Error::other)?;
        let bytes = serde_json::to_vec(&status)?;
        let dir = status_directory(root, self.generation)?;
        let (mut file, name) = create_temporary(&dir)?;
        let publish = (|| -> io::Result<()> {
            file.write_all(&bytes)?;
            fchmod(&file, Mode::RUSR | Mode::WUSR)?;
            fs::set_owner(&file, owner)?;
            file.sync_all()?;
            fs::close(file).map_err(io::Error::other)?;
            renameat(&dir, &name, &dir, "runtime.json")?;
            Ok(())
        })();
        if let Err(e) = publish {
            let _ = unlinkat(&dir, &name, AtFlags::empty());
            return Err(e);
        }
        dir.sync_all()
    }
}

fn timestamp() -> io::Result<String> {
    let mut ts = MaybeUninit::uninit();
    if unsafe { libc::clock_gettime(libc::CLOCK_REALTIME, ts.as_mut_ptr()) } < 0 {
        return Err(io::Error::last_os_error());
    }
    let ts = unsafe { ts.assume_init() };
    let mut tm = MaybeUninit::uninit();
    if unsafe { libc::gmtime_r(&ts.tv_sec, tm.as_mut_ptr()) }.is_null() {
        return Err(io::Error::last_os_error());
    }
    let tm = unsafe { tm.assume_init() };
    let year = i64::from(tm.tm_year) + 1900;
    if !(0..=9999).contains(&year) {
        return Err(io::Error::other("timestamp outside RFC 3339 year range"));
    }
    Ok(format!(
        "{year:04}-{:02}-{:02}T{:02}:{:02}:{:02}.{:09}Z",
        tm.tm_mon + 1,
        tm.tm_mday,
        tm.tm_hour,
        tm.tm_min,
        tm.tm_sec,
        ts.tv_nsec,
    ))
}

fn status_directory(root: &Path, generation: &str) -> io::Result<File> {
    let flags = OFlags::RDONLY | OFlags::CLOEXEC | OFlags::DIRECTORY | OFlags::NOFOLLOW;
    DirBuilder::new().recursive(true).mode(0o700).create(root)?;
    let mut dir = File::from(open(root, flags, Mode::empty())?);
    for name in ["generations", generation, "status"] {
        let next = match openat(&dir, name, flags, Mode::empty()) {
            Err(rustix::io::Errno::NOENT) => {
                match mkdirat(&dir, name, Mode::RWXU) {
                    Ok(()) | Err(rustix::io::Errno::EXIST) => (),
                    Err(e) => return Err(e.into()),
                }
                let child = openat(&dir, name, flags, Mode::empty());
                dir.sync_all()?;
                child?
            }
            result => result?,
        };
        dir = File::from(next);
    }
    Ok(dir)
}

fn create_temporary(dir: &File) -> io::Result<(File, String)> {
    let flags = OFlags::WRONLY | OFlags::CREATE | OFlags::EXCL | OFlags::NOFOLLOW | OFlags::CLOEXEC;
    loop {
        // The controller recognizes this name during generation cleanup after an interrupted write.
        let name = format!(".yoloctl-{}.tmp", random_hex::<16>()?);
        match openat(dir, &name, flags, Mode::RUSR | Mode::WUSR) {
            Ok(fd) => return Ok((File::from(fd), name)),
            Err(rustix::io::Errno::EXIST) => continue,
            Err(e) => return Err(e.into()),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::readiness::{Phase, READY, STARTUP};
    use serde::Deserialize;

    #[derive(Deserialize)]
    struct Request {
        phase: String,
        reason: String,
        supervisor_pid: i32,
        boundary_pid: i32,
        supervisor_exit: Option<i32>,
        boundary_exit: Option<i32>,
        main_exit: Option<u8>,
        marker: bool,
    }

    #[test]
    #[ignore = "the controller's TestRustStatusPublication supplies a record and destination"]
    fn controller_publication() {
        let record: Record = crate::json::decode(&std::fs::read("record.json").unwrap()).unwrap();
        let writer = StatusWriter::for_record(&record).unwrap();
        let root = Path::new("native");
        let req: Request = serde_json::from_slice(&std::fs::read("request.json").unwrap()).unwrap();
        let phase = match req.phase.as_str() {
            "starting" => Phase::Starting,
            "ready" => Phase::Ready,
            "degraded" => Phase::Degraded,
            "stopping" => Phase::Stopping,
            "stopped" => Phase::Stopped,
            _ => panic!("fixture phase"),
        };
        let reason = [
            STARTUP.reason,
            READY.reason,
            "supervisor-lost",
            "endpoint-invalid",
            "upstream-unready",
            "stopped",
            "cleanup-unproved",
        ]
        .into_iter()
        .find(|r| *r == req.reason)
        .unwrap();
        let children = (
            Child {
                pid: req.supervisor_pid,
                exit: req.supervisor_exit,
            },
            Child {
                pid: req.boundary_pid,
                exit: req.boundary_exit,
            },
        );
        let marker = req.marker.then_some(MainExit(req.main_exit));
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        let result = match std::env::var("YOLOCTL_TEST_STATUS").unwrap().as_str() {
            "temporary" => {
                let dir = status_directory(root, writer.generation).unwrap();
                // Model a writer interrupted after exclusive creation. Native cleanup owns this name.
                let (_file, name) = create_temporary(&dir).unwrap();
                name
            }
            "publish" => match writer.publish_at(
                root,
                owner,
                Observation { phase, reason },
                children,
                marker.as_ref(),
            ) {
                Ok(()) => "stored".into(),
                Err(e) => format!("refused: {e}"),
            },
            _ => panic!("fixture mode"),
        };
        std::fs::write("rust-result", result).unwrap();
    }
}
