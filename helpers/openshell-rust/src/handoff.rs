//! PID 1 creates fresh generation-local mount sources. Its private re-exec
//! child verifies the inherited files before constructing its mount view.
use crate::{
    activation_server::{network_namespace, read_proof, selected_status},
    child_channel,
    entry::{Launch, Role},
    fs,
    material::{self, Material, Owner},
    mounts, parent,
    proof::Proof,
    qualification::Qualified,
    record::Record,
};
use std::ffi::{CStr, OsStr};
use std::fs::{File, Permissions};
use std::os::fd::{AsFd, AsRawFd, FromRawFd, RawFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::{MetadataExt, PermissionsExt};
use std::path::Path;

const CONTROL: &CStr = c"runtime-control";
const RUN: &CStr = c"runtime-supervisor";
pub(crate) const SUPERVISOR_OWNER: Owner = (65534, 65534);
const ROOT: Owner = (0, 0);

fn create_directory(parent: &File, name: &CStr, mode: u32, owner: Owner) -> Result<File, String> {
    if unsafe { libc::mkdirat(parent.as_raw_fd(), name.as_ptr(), 0o700) } < 0 {
        return Err(fs::errno());
    }
    let file = fs::open_at(
        parent.as_fd(),
        name,
        libc::O_RDONLY | libc::O_DIRECTORY | libc::O_CLOEXEC | libc::O_NOFOLLOW,
    )?;
    if owner != unsafe { (libc::geteuid(), libc::getegid()) }
        && unsafe { libc::fchown(file.as_raw_fd(), owner.0, owner.1) } < 0
    {
        return Err(fs::errno());
    }
    file.set_permissions(Permissions::from_mode(mode))
        .map_err(|e| e.to_string())?;
    file.sync_all()
        .and_then(|_| parent.sync_all())
        .map_err(|e| e.to_string())?;
    Ok(file)
}

pub struct Shared {
    pub control: File,
    pub supervisor_run: File,
}

impl Shared {
    pub fn prepare(record: &Record) -> Result<Self, String> {
        if std::process::id() != 1 || unsafe { (libc::geteuid(), libc::getegid()) } != ROOT {
            return Err("shared directories require root PID 1".into());
        }
        let status = selected_status(Path::new(OsStr::from_bytes(mounts::NATIVE)), record, ROOT)?;
        Self::prepare_at(&status, SUPERVISOR_OWNER)
    }

    pub fn close(self) -> Result<(), String> {
        fs::close(self.control).and(fs::close(self.supervisor_run))
    }

    fn prepare_at(status: &File, owner: Owner) -> Result<Self, String> {
        let control = create_directory(status, CONTROL, 0o711, owner)?;
        let supervisor_run = create_directory(status, RUN, 0o700, owner)?;
        for name in [c"tmp", c"ssh", c"proxy-tls"] {
            fs::close(create_directory(&supervisor_run, name, 0o700, owner)?)?;
        }
        status.sync_all().map_err(|e| e.to_string())?;
        Ok(Self {
            control,
            supervisor_run,
        })
    }
}

pub struct Sources {
    pub control: File,
    pub supervisor_run: Option<File>,
    pub artifacts: File,
}

fn verify_leaf(
    status: &File,
    name: &CStr,
    file: &File,
    mode: u32,
    owner: Owner,
) -> Result<(), String> {
    let named = fs::stat_at(status.as_fd(), name).map_err(|e| e.to_string())?;
    let actual = file.metadata().map_err(|e| e.to_string())?;
    if named.st_mode & (libc::S_IFMT | 0o7777) != libc::S_IFDIR | mode
        || (named.st_uid, named.st_gid) != owner
        || (named.st_dev, named.st_ino) != (actual.dev(), actual.ino())
    {
        return Err("child source differs from the selected generation".into());
    }
    Ok(())
}

impl Sources {
    fn from_slots(role: Role, control: File, run: File, artifacts: File) -> Result<Self, String> {
        let supervisor_run = match role {
            Role::Boundary => {
                let first = control.metadata().map_err(|e| e.to_string())?;
                let second = run.metadata().map_err(|e| e.to_string())?;
                if (first.dev(), first.ino()) != (second.dev(), second.ino()) {
                    return Err("boundary must receive the control directory twice".into());
                }
                fs::close(run)?;
                None
            }
            Role::Supervisor => Some(run),
            Role::Runtime => return Err("expected a private child role".into()),
        };
        Ok(Self {
            control,
            supervisor_run,
            artifacts,
        })
    }

    fn verify_leaves(&self, status: &File, owner: Owner) -> Result<(), String> {
        verify_leaf(status, CONTROL, &self.control, 0o711, owner)?;
        if let Some(run) = &self.supervisor_run {
            verify_leaf(status, RUN, run, 0o700, owner)?;
        }
        Ok(())
    }

    fn verify_artifacts(&self, projected: &File, owner: Owner) -> Result<(), String> {
        let actual = self.artifacts.metadata().map_err(|e| e.to_string())?;
        let expected = projected.metadata().map_err(|e| e.to_string())?;
        if !actual.is_dir()
            || actual.mode() & 0o7777 != 0o555
            || (actual.uid(), actual.gid()) != owner
            || (actual.dev(), actual.ino()) != (expected.dev(), expected.ino())
        {
            return Err("child artifacts differ from the qualified projection".into());
        }
        Ok(())
    }

    pub(crate) fn verify_selected(&self, native: &Path, record: &Record) -> Result<(), String> {
        let status = selected_status(native, record, ROOT)?;
        self.verify_leaves(&status, SUPERVISOR_OWNER)?;
        self.verify_artifacts(&fs::directory(mounts::ARTIFACTS, true)?, ROOT)
    }

    /// Release every source before the final privilege transition and exec.
    pub fn close(self) -> Result<(), String> {
        let control = fs::close(self.control);
        let run = self.supervisor_run.map(fs::close).transpose();
        let artifacts = fs::close(self.artifacts);
        control.and(run).and(artifacts)
    }
}

pub struct Handoff {
    pub(crate) role: Role,
    pub payload: Material,
    pub sources: Sources,
    pub proof: Proof,
}

/// # Safety
/// Called at fresh private process entry. Each open FD in slots 3..=6 must
/// belong exclusively to this handoff. The process must exit on refusal.
pub unsafe fn read_inherited(
    role: Role,
    launch: &Launch,
    release: &Qualified,
) -> Result<Handoff, String> {
    parent::verify(launch)?;
    material::child_files(role)?;
    if unsafe { libc::prctl(libc::PR_SET_DUMPABLE, 0usize, 0usize, 0usize, 0usize) } < 0 {
        return Err(fs::errno());
    }
    let authority = unsafe { take_slot(3)? };
    let decoded = child_channel::read(&authority, ROOT.0, ROOT.1)
        .and_then(|raw| material::decode_child(&raw, role, &release.selection(), launch));
    let payload = fs::closing(decoded, authority)?;
    let sources = Sources::from_slots(
        role,
        unsafe { take_slot(4)? },
        unsafe { take_slot(5)? },
        unsafe { take_slot(6)? },
    )?;
    let root = Path::new(OsStr::from_bytes(mounts::NATIVE));
    sources.verify_selected(root, &payload.record)?;
    let (_, identity) = network_namespace("/proc/thread-self/ns/net")?;
    let generation = root.join("generations").join(&payload.record.generation);
    let (proof, _) = read_proof(&generation, &payload.record, identity, ROOT)?;
    Ok(Handoff {
        role,
        payload,
        sources,
        proof,
    })
}

// Do not construct an owned File from a missing inherited descriptor.
unsafe fn take_slot(fd: RawFd) -> Result<File, String> {
    if unsafe { libc::fcntl(fd, libc::F_GETFD) } < 0 {
        return Err(fs::errno());
    }
    Ok(unsafe { File::from_raw_fd(fd) })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    #[ignore = "TestRustSharedDirectories supplies a private status directory"]
    fn prepare_directories() {
        let status = File::open("status").unwrap();
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        let ok = Shared::prepare_at(&status, owner).is_ok();
        std::fs::write("rust-result", ok.to_string()).unwrap();
    }

    #[test]
    #[ignore = "TestRustChildSources passes four fixture descriptors through exec"]
    fn inherited_directories() {
        let role = match std::env::var("YOLOCTL_TEST_ROLE").unwrap().as_str() {
            "boundary" => Role::Boundary,
            "supervisor" => Role::Supervisor,
            _ => panic!("invalid test role"),
        };
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        // Go's ExtraFiles owns this process layout. Slot 3 is deliberately
        // ordinary and must fail the real sealed-authority check.
        let authority = unsafe { take_slot(3).unwrap() };
        assert!(child_channel::read(&authority, owner.0, owner.1).is_err());
        fs::close(authority).unwrap();
        let check = || -> Result<(), String> {
            let sources = Sources::from_slots(
                role,
                unsafe { take_slot(4)? },
                unsafe { take_slot(5)? },
                unsafe { take_slot(6)? },
            )?;
            assert_eq!(sources.supervisor_run.is_some(), role == Role::Supervisor);
            let status = File::open("status").unwrap();
            let projected = File::open("artifacts").unwrap();
            sources.verify_leaves(&status, owner)?;
            sources.verify_artifacts(&projected, owner)?;
            sources.close()
        };
        std::fs::write("rust-result", check().is_ok().to_string()).unwrap();
    }
}
