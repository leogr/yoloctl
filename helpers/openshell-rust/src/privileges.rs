//! Final supervisor identity on the thread that immediately calls execve.
use crate::handoff::SUPERVISOR_OWNER;
use rustix::thread::{self, CapabilitySet, CapabilitySets, Gid, Uid};
use std::io;

const EMPTY: CapabilitySets = CapabilitySets {
    effective: CapabilitySet::empty(),
    permitted: CapabilitySet::empty(),
    inheritable: CapabilitySet::empty(),
};

fn prctl(op: libc::c_int, a: libc::c_ulong, b: libc::c_ulong) -> io::Result<i32> {
    let n = unsafe { libc::prctl(op, a, b, 0 as libc::c_ulong, 0 as libc::c_ulong) };
    if n < 0 {
        Err(io::Error::last_os_error())
    } else {
        Ok(n)
    }
}

// The capget/capset v3 ABI holds 64 bits. Probe the kernel for the complete
// bounding set, including capabilities added after this helper was compiled.
fn clear_bounding() -> io::Result<libc::c_ulong> {
    for cap in 0..=libc::c_ulong::from(u64::BITS) {
        match prctl(libc::PR_CAPBSET_READ, cap, 0) {
            Err(e) if cap > 0 && e.raw_os_error() == Some(libc::EINVAL) => return Ok(cap),
            Err(e) => return Err(e),
            Ok(_) if cap == libc::c_ulong::from(u64::BITS) => break,
            Ok(_) => prctl(libc::PR_CAPBSET_DROP, cap, 0)?,
        };
    }
    Err(io::Error::other("unsupported kernel capability range"))
}

pub(super) fn drop_supervisor() -> io::Result<()> {
    if unsafe { libc::geteuid() } != 0 {
        return Err(io::Error::other("expected a privileged supervisor child"));
    }
    let count = clear_bounding()?;
    thread::set_keep_capabilities(false)?;
    thread::set_thread_groups(&[])?;
    let gid = Gid::from_raw(SUPERVISOR_OWNER.1);
    let uid = Uid::from_raw(SUPERVISOR_OWNER.0);
    thread::set_thread_res_gid(gid, gid, gid)?;
    thread::set_thread_res_uid(uid, uid, uid)?;
    thread::set_capabilities(None, EMPTY)?;
    thread::clear_ambient_capability_set()?;
    thread::set_no_new_privs(true)?;
    verify(count)
}

fn verify(cap_count: libc::c_ulong) -> io::Result<()> {
    let (uid, gid) = SUPERVISOR_OWNER;
    let (mut real, mut effective, mut saved) = (0, 0, 0);
    if unsafe { libc::getresuid(&mut real, &mut effective, &mut saved) } < 0 {
        return Err(io::Error::last_os_error());
    }
    if (real, effective, saved) != (uid, uid, uid) {
        return Err(io::Error::other("wrong supervisor UID"));
    }
    if unsafe { libc::getresgid(&mut real, &mut effective, &mut saved) } < 0 {
        return Err(io::Error::last_os_error());
    }
    if (real, effective, saved) != (gid, gid, gid)
        || unsafe { libc::setfsuid(u32::MAX) } != uid as i32
        || unsafe { libc::setfsgid(u32::MAX) } != gid as i32
        || unsafe { libc::getgroups(0, std::ptr::null_mut()) } != 0
    {
        return Err(io::Error::other(
            "wrong supervisor groups or filesystem identity",
        ));
    }
    if !thread::no_new_privs()? || thread::capabilities(None)? != EMPTY {
        return Err(io::Error::other("supervisor retained process privileges"));
    }
    for cap in 0..cap_count {
        if prctl(libc::PR_CAPBSET_READ, cap, 0)? != 0
            || prctl(libc::PR_CAP_AMBIENT, libc::PR_CAP_AMBIENT_IS_SET as _, cap)? != 0
        {
            return Err(io::Error::other(
                "supervisor retained bounding or ambient capabilities",
            ));
        }
    }
    Ok(())
}
