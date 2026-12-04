//! PID 1 starts only the two private roles of its own executable.
use crate::{
    child_channel,
    entry::{Launch, Role},
    handoff::Shared,
    material::Material,
};
use std::ffi::{CStr, CString};
use std::fs::File;
use std::io;
use std::mem::MaybeUninit;
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};

const SELF: &CStr = c"/proc/self/exe";

/// The caller's single wait loop owns the returned child, including an exit
/// between spawn and the first wait. Starting a role never waits for it.
pub(crate) fn start(
    material: &Material,
    role: Role,
    shared: &Shared,
    artifacts: &File,
) -> Result<libc::pid_t, String> {
    if std::process::id() != 1 || unsafe { libc::geteuid() != 0 || libc::getegid() != 0 } {
        return Err("starting a private child requires root PID 1".into());
    }
    let authority = child_channel::seal(&material.child_bytes(role)?)?;
    spawn_role(
        &material.record.launch.helper_launch(),
        role,
        &authority,
        shared,
        artifacts,
    )
    .map_err(|e| e.to_string())
}

struct Actions(libc::posix_spawn_file_actions_t);

fn checked(error: libc::c_int) -> io::Result<()> {
    match error {
        0 => Ok(()),
        e => Err(io::Error::from_raw_os_error(e)),
    }
}

impl Actions {
    fn new() -> io::Result<Self> {
        let mut actions = MaybeUninit::uninit();
        checked(unsafe { libc::posix_spawn_file_actions_init(actions.as_mut_ptr()) })?;
        Ok(Self(unsafe { actions.assume_init() }))
    }
}

impl Drop for Actions {
    fn drop(&mut self) {
        unsafe { libc::posix_spawn_file_actions_destroy(&mut self.0) };
    }
}

pub(super) fn spawn_role(
    launch: &Launch,
    role: Role,
    authority: &File,
    shared: &Shared,
    artifacts: &File,
) -> io::Result<libc::pid_t> {
    let run = match role {
        Role::Supervisor => &shared.supervisor_run,
        Role::Boundary => &shared.control,
        Role::Runtime => return Err(io::Error::other("expected a private child role")),
    };
    let mut args = launch.argv().map_err(io::Error::other)?;
    args[0] = SELF.to_bytes();
    args[2] = role.name().as_bytes();
    let strings = args
        .into_iter()
        .map(CString::new)
        .collect::<Result<Vec<_>, _>>()?;
    let mut argv: Vec<_> = strings.iter().map(|arg| arg.as_ptr().cast_mut()).collect();
    argv.push(std::ptr::null_mut());
    let env = [
        c"PATH=/usr/bin:/bin".as_ptr().cast_mut(),
        c"LC_ALL=C".as_ptr().cast_mut(),
        std::ptr::null_mut(),
    ];

    let mut actions = Actions::new()?;
    checked(unsafe { libc::posix_spawn_file_actions_addchdir_np(&mut actions.0, c"/".as_ptr()) })?;
    checked(unsafe {
        libc::posix_spawn_file_actions_addopen(
            &mut actions.0,
            0,
            c"/dev/null".as_ptr(),
            libc::O_RDONLY,
            0,
        )
    })?;
    // A source can occupy a slot that an earlier action overwrites. Keep
    // such sources alive above the entire destination range until spawn returns.
    let mut saved = Vec::new();
    for (slot, file) in (3..=6).zip([authority, &shared.control, run, artifacts]) {
        let source = file.as_raw_fd();
        let overwritten = source == 0 || (3..slot).contains(&source);
        let source = if overwritten {
            let copy = unsafe { libc::fcntl(source, libc::F_DUPFD_CLOEXEC, 7) };
            if copy < 0 {
                return Err(io::Error::last_os_error());
            }
            saved.push(unsafe { OwnedFd::from_raw_fd(copy) });
            copy
        } else {
            source
        };
        // POSIX dup2 file actions also clear CLOEXEC when source == slot.
        checked(unsafe { libc::posix_spawn_file_actions_adddup2(&mut actions.0, source, slot) })?;
    }
    let mut pid = 0;
    checked(unsafe {
        libc::posix_spawn(
            &mut pid,
            SELF.as_ptr(),
            &actions.0,
            std::ptr::null(),
            argv.as_ptr(),
            env.as_ptr(),
        )
    })?;
    Ok(pid)
}

// Keep the directory open through shutdown even if only the first child starts.
pub(crate) fn start_children(
    mut start: impl FnMut(Role, &File) -> Result<(), String>,
) -> Result<(File, Result<(), String>), String> {
    let artifacts = crate::fs::directory(crate::mounts::ARTIFACTS, true)?;
    let started = [Role::Supervisor, Role::Boundary]
        .into_iter()
        .try_for_each(|role| start(role, &artifacts));
    Ok((artifacts, started))
}
