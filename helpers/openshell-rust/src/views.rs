//! Mount view construction in the fresh, single-threaded private child.
use crate::{
    entry::Role,
    fs,
    handoff::{Handoff, SUPERVISOR_OWNER, Sources},
    material::{Material, Owner, child_files},
    mounts, wire,
};
use rustix::{
    fs::{AtFlags, CWD, Mode, OFlags, fchmod, mkdirat, openat, statfs},
    mount::{self, MountFlags, MountPropagationFlags, MoveMountFlags, OpenTreeFlags},
};
use std::ffi::OsStr;
use std::fs::File;
use std::io::{self, Write};
use std::os::fd::AsRawFd;
use std::os::unix::ffi::OsStrExt;
use std::path::Path;

const CONTROL: &str = "/.openshell/channel/control/supervisor";
const RUN: &str = "/.openshell/supervisor/run";
const CA: &str = "/run/openshell-supervisor-ca";

fn clone_mount(source: &File) -> io::Result<File> {
    Ok(mount::open_tree(
        source,
        c"",
        OpenTreeFlags::AT_EMPTY_PATH
            | OpenTreeFlags::OPEN_TREE_CLONE
            | OpenTreeFlags::OPEN_TREE_CLOEXEC,
    )?
    .into())
}

pub(super) fn require_private_child() -> io::Result<()> {
    if std::process::id() == 1
        || unsafe { libc::getppid() != 1 || libc::geteuid() != 0 || libc::getegid() != 0 }
    {
        return Err(io::Error::other("expected a private root child of PID 1"));
    }
    Ok(())
}

impl Handoff {
    pub(super) fn prepare_view(&self) -> Result<(), String> {
        require_private_child().map_err(|e| e.to_string())?;
        let owner = match self.role {
            Role::Supervisor if self.sources.supervisor_run.is_some() => SUPERVISOR_OWNER,
            Role::Boundary if self.sources.supervisor_run.is_none() => {
                let launch = &self.payload.record.launch;
                (launch.uid, launch.gid)
            }
            _ => return Err("incorrect source set for child view".into()),
        };
        let native = Path::new(OsStr::from_bytes(mounts::NATIVE));
        self.sources.verify_selected(native, &self.payload.record)?;
        self.mount_private(owner).map_err(|e| e.to_string())
    }

    fn mount_private(&self, owner: Owner) -> io::Result<()> {
        // Clone the exact descriptors before leaving the inherited namespace.
        let artifacts = clone_mount(&self.sources.artifacts)?;
        let control = clone_mount(&self.sources.control)?;
        let supervisor_run = self
            .sources
            .supervisor_run
            .as_ref()
            .map(clone_mount)
            .transpose()?;
        let detached = Sources {
            artifacts,
            control,
            supervisor_run,
        };
        if unsafe { libc::unshare(libc::CLONE_NEWNS) } < 0 {
            return Err(io::Error::last_os_error());
        }
        mount::mount_change(
            c"/",
            MountPropagationFlags::REC | MountPropagationFlags::PRIVATE,
        )?;
        drop(fs::directory(b"/.openshell", true).map_err(io::Error::other)?);
        mount::mount(
            c"yoloctl-openshell-child",
            c"/.openshell",
            c"tmpfs",
            MountFlags::NOSUID | MountFlags::NODEV,
            c"mode=0711,size=16m",
        )?;
        let root = File::open("/.openshell")?;
        populate(
            &root,
            self.role,
            &self.payload,
            &detached,
            (0, 0),
            owner,
            attach,
        )
    }
}

// All names here are fixed leaves under an already opened parent in the new tmpfs.
fn directory(parent: &File, name: &str, mode: u32, owner: Owner) -> io::Result<File> {
    mkdirat(parent, name, Mode::RWXU)?;
    let dir = File::from(openat(
        parent,
        name,
        OFlags::RDONLY | OFlags::DIRECTORY | OFlags::NOFOLLOW | OFlags::CLOEXEC,
        Mode::empty(),
    )?);
    fs::set_owner(&dir, owner)?;
    fchmod(&dir, Mode::from_bits_retain(mode))?;
    Ok(dir)
}

fn write_files(dir: &File, role: Role, material: &Material, owner: Owner) -> io::Result<()> {
    let mode = if role == Role::Supervisor {
        0o400
    } else {
        0o600
    };
    for name in child_files(role).map_err(io::Error::other)? {
        let key = format!("{}/{name}", role.name());
        let bytes = material
            .files
            .get(&key)
            .ok_or_else(|| io::Error::other("missing child view file"))?;
        if material.record.files.get(&key) != Some(&wire::sha256(bytes)) {
            return Err(io::Error::other(
                "child view file differs from its selected digest",
            ));
        }
        let mut file = File::from(openat(
            dir,
            *name,
            OFlags::WRONLY | OFlags::CREATE | OFlags::EXCL | OFlags::NOFOLLOW | OFlags::CLOEXEC,
            Mode::RUSR | Mode::WUSR,
        )?);
        fs::set_owner(&file, owner)?;
        file.write_all(bytes)?;
        fchmod(&file, Mode::from_bits_retain(mode))?;
        fs::close(file).map_err(io::Error::other)?;
    }
    Ok(())
}

enum Source<'a> {
    Detached(&'a File),
    BoundaryCa(&'a File),
}

fn populate(
    root: &File,
    role: Role,
    payload: &Material,
    detached: &Sources,
    root_owner: Owner,
    child_owner: Owner,
    mut attach: impl FnMut(Source<'_>, &str, MountFlags) -> io::Result<()>,
) -> io::Result<()> {
    let base = MountFlags::NOSUID | MountFlags::NODEV;
    let no_exec = base | MountFlags::NOEXEC;
    drop(directory(root, "runtime", 0o700, root_owner)?);
    attach(
        Source::Detached(&detached.artifacts),
        "/.openshell/runtime",
        base | MountFlags::RDONLY,
    )?;
    let channel = directory(root, "channel", 0o711, root_owner)?;
    let control = directory(&channel, "control", 0o711, root_owner)?;
    drop(directory(&control, "supervisor", 0o700, root_owner)?);
    let mut access = no_exec;
    access.set(MountFlags::RDONLY, role == Role::Boundary);
    attach(Source::Detached(&detached.control), CONTROL, access)?;

    let config = match role {
        Role::Supervisor => {
            let supervisor = directory(root, "supervisor", 0o711, root_owner)?;
            let config = directory(&supervisor, "config", 0o700, child_owner)?;
            drop(directory(&supervisor, "run", 0o700, root_owner)?);
            let run = detached
                .supervisor_run
                .as_ref()
                .ok_or_else(|| io::Error::other("missing supervisor run directory"))?;
            attach(Source::Detached(run), RUN, no_exec)?;
            config
        }
        Role::Boundary => {
            let config = directory(&channel, "sandbox", 0o700, child_owner)?;
            let ca = directory(root, "boundary-ca", 0o755, child_owner)?;
            attach(Source::BoundaryCa(&ca), CA, no_exec)?;
            config
        }
        Role::Runtime => return Err(io::Error::other("expected a private child role")),
    };
    write_files(&config, role, payload, child_owner)
}

fn ca_mountpoint(run: &File, owner: Owner) -> io::Result<()> {
    let name = c"openshell-supervisor-ca";
    match mkdirat(run, name, Mode::from_bits_retain(0o755)) {
        Ok(()) | Err(rustix::io::Errno::EXIST) => (),
        Err(e) => return Err(e.into()),
    }
    let st = rustix::fs::statat(run, name, AtFlags::SYMLINK_NOFOLLOW)?;
    if st.st_mode & libc::S_IFMT != libc::S_IFDIR
        || st.st_mode & 0o7022 != 0
        || (st.st_uid, st.st_gid) != owner
    {
        return Err(io::Error::other("invalid boundary CA mountpoint"));
    }
    Ok(())
}

fn attach(source: Source<'_>, target: &str, required: MountFlags) -> io::Result<()> {
    match source {
        Source::Detached(fd) => mount::move_mount(
            fd,
            c"",
            CWD,
            target,
            MoveMountFlags::MOVE_MOUNT_F_EMPTY_PATH,
        )?,
        Source::BoundaryCa(fd) => {
            let run = fs::directory(b"/run", true).map_err(io::Error::other)?;
            ca_mountpoint(&run, (0, 0))?;
            return bind_file(fd, Path::new(target), required);
        }
    }
    protect(Path::new(target), required)
}

pub(super) fn bind_file(file: &File, target: &Path, required: MountFlags) -> io::Result<()> {
    mount::mount_bind(format!("/proc/thread-self/fd/{}", file.as_raw_fd()), target)?;
    protect(target, required)
}

fn protect(target: &Path, required: MountFlags) -> io::Result<()> {
    mount::mount_remount(target, MountFlags::BIND | required, c"")?;
    verify_protection(statfs(target)?.f_flags as libc::c_ulong, required)
}

fn verify_protection(observed: libc::c_ulong, required: MountFlags) -> io::Result<()> {
    let mask = libc::ST_RDONLY | libc::ST_NOSUID | libc::ST_NODEV | libc::ST_NOEXEC;
    // The four ST_* mount status bits have the same Linux UAPI values as MS_*.
    if observed & mask != libc::c_ulong::from(required.bits()) {
        return Err(io::Error::other(
            "child mount did not retain the selected protection flags",
        ));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        json,
        material::{Selection, decode_child},
        record::Record,
    };
    use serde_json::json;
    use std::{env, fs as host, os::unix::fs::MetadataExt};

    #[test]
    fn verify_each_selected_mount_protection() {
        let base = MountFlags::NOSUID | MountFlags::NODEV;
        for required in [
            base | MountFlags::RDONLY,
            base | MountFlags::NOEXEC,
            base | MountFlags::RDONLY | MountFlags::NOEXEC,
        ] {
            let actual = libc::c_ulong::from(required.bits()) | libc::ST_NOATIME;
            assert!(verify_protection(actual, required).is_ok());
            for flag in [
                libc::ST_RDONLY,
                libc::ST_NOEXEC,
                libc::ST_NOSUID,
                libc::ST_NODEV,
            ] {
                assert!(verify_protection(actual ^ flag, required).is_err());
            }
        }
    }

    #[test]
    #[ignore = "the controller's TestRustChildView supplies a temporary generation payload"]
    fn controller_view() {
        let case = env::var("YOLOCTL_TEST_VIEW").unwrap();
        let (role, fault) = case.split_once('/').unwrap();
        let role = match role {
            "boundary" => Role::Boundary,
            "supervisor" => Role::Supervisor,
            _ => panic!("invalid test role"),
        };
        let record: Record = json::decode(&host::read("record.json").unwrap()).unwrap();
        let launch = record.launch.helper_launch();
        let selection = Selection {
            qualification: &launch.qualification,
            platform: &record.artifacts,
            rego_sha256: &record.files["supervisor/sandbox-policy.rego"],
            helper_sha256: &launch.helper_sha256,
        };
        let mut payload = decode_child(
            &host::read("payload.json").unwrap(),
            role,
            &selection,
            &launch,
        )
        .unwrap();
        let member = child_files(role).unwrap()[1];
        let key = format!("{}/{member}", role.name());
        match fault {
            "changed" => payload.files.get_mut(&key).unwrap().push(0),
            "missing" => {
                payload.files.remove(&key).unwrap();
            }
            _ => (),
        }
        let sources = Sources {
            artifacts: File::open("artifacts").unwrap(),
            control: File::open("control").unwrap(),
            supervisor_run: (role == Role::Supervisor).then(|| File::open("run").unwrap()),
        };
        let root = File::open("view").unwrap();
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        let mut calls = Vec::new();
        let ok = populate(&root, role, &payload, &sources, owner, owner, |source,path,flags| {
            let (fd, bind) = match source { Source::Detached(f) => (f,false), Source::BoundaryCa(f) => (f,true) };
            let st = fd.metadata()?;
            calls.push(json!({"path":path, "bind":bind, "dev":st.dev(), "ino":st.ino(), "flags":flags.bits()}));
            if fault == "control-refused" && path == CONTROL { return Err(io::Error::other("fixture refusal")); }
            if fault == "occupied" && (path == CA || path == RUN) {
                let config = match role { Role::Supervisor => "view/supervisor/config", _ => "view/channel/sandbox" };
                host::write(Path::new(config).join(member), b"keep")?;
            }
            Ok(())
        }).is_ok();
        host::write(
            "rust-result",
            json!({"accepted":ok,"mounts":calls}).to_string(),
        )
        .unwrap();
    }

    #[test]
    #[ignore = "the controller's TestRustCAMountpoint supplies an isolated run directory"]
    fn controller_ca_mountpoint() {
        let run = File::open("rust-run").unwrap();
        let owner = unsafe { (libc::geteuid(), libc::getegid()) };
        host::write(
            "rust-result",
            ca_mountpoint(&run, owner).is_ok().to_string(),
        )
        .unwrap();
    }
}
