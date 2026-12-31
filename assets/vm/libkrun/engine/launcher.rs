// One Linux VM per process. Built as a binary of libkrun, see README.md.
use krun::{
    BlockDevice, CachePolicy, ConsoleDevice, DeviceManager, DiskFormat, FsDevice, KernelFormat,
    LogLevel, LogOptions, LogStyle, MmioDeviceManager, Payload, PermissionSemantics, RngDevice,
    SyncMode, TermSize, TsiFlags, VmmBuilder, VsockDevice,
};
use serde::Deserialize;
use std::io::{self, BufRead, Read, Write};
use std::os::fd::{AsFd, RawFd};
use std::path::{Component, PathBuf};
use std::process;

const BAD_LINE: i32 = 10;
const BAD_FILE: i32 = 11;
const SETUP_FAILED: i32 = 13;
const PANIC: i32 = 14;
const LOST_HELPER: i32 = 20;
const RESET: u8 = 30;

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Launch {
    schema: u32,
    vcpus: u8,
    ram_mib: u32,
    uid: u32,
    gid: u32,
    kernel_fd: RawFd,
    cmdline: String,
    disks: [Disk; 4],
    ports: [Port; 3],
    shares: Vec<Share>,
    refuse_shared_file_memory: bool,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Disk {
    role: String,
    fd: RawFd,
    writable: bool,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Port {
    port: u32,
    socket: PathBuf,
    from_computer: bool,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Share {
    tag: String,
    fd: RawFd,
    read_only: bool,
}

fn read_launch(mut input: impl BufRead, console: &str) -> Result<Launch, String> {
    let mut line = Vec::new();
    input.read_until(b'\n', &mut line).map_err(|e| e.to_string())?;
    if line.last() != Some(&b'\n') || line.first() != Some(&b'{') {
        return Err("expected a launch object terminated by LF".into());
    }
    let spec: Launch = serde_json::from_slice(&line).map_err(|e| e.to_string())?;
    if spec.schema != 2 || spec.vcpus == 0 || spec.ram_mib == 0 {
        return Err("invalid launch version or resources".into());
    }
    if [spec.uid, spec.gid].iter().any(|&id| id == 0 || id == u32::MAX) {
        return Err("invalid folder owner".into());
    }
    let mut consoles = spec.cmdline.split_ascii_whitespace()
        .filter_map(|s| s.strip_prefix("console="));
    if consoles.next() != Some(console)
        || consoles.next().is_some()
        || spec.cmdline.contains('\0')
    {
        return Err("invalid kernel command line or guest console".into());
    }
    if spec.kernel_fd != 3 {
        return Err("expected kernel on fd 3".into());
    }
    let order = [("root", false), ("data", true), ("system", true), ("boot", false)];
    for (i, (role, writable)) in order.into_iter().enumerate() {
        let disk = &spec.disks[i];
        if disk.role != role || disk.writable != writable || disk.fd != 4 + i as RawFd {
            return Err(format!("invalid {role} disk"));
        }
    }
    let directions = [(5260, false), (5253, true), (5254, true)];
    for (i, (number, listen)) in directions.into_iter().enumerate() {
        let port = &spec.ports[i];
        let bytes = port.socket.as_os_str().as_encoded_bytes();
        if port.port != number
            || port.from_computer != listen
            || !port.socket.is_absolute()
            || port.socket.components().any(|c| c == Component::ParentDir)
            || bytes.contains(&0)
            || bytes.len() >= 108 // Linux sockaddr_un.sun_path including its terminator
            || spec.ports[..i].iter().any(|p| p.socket == port.socket)
        {
            return Err(format!("invalid private socket for port {number}"));
        }
    }
    for (i, share) in spec.shares.iter().enumerate() {
        if share.tag != format!("share{i}") || share.fd != 8 + i as RawFd {
            return Err(format!("invalid folder in slot {i}"));
        }
    }
    Ok(spec)
}

// These descriptors belong to the process until it exits. In particular, keep
// the helper's original locked open file descriptions even after libkrun opens
// the paths. No second flock and no unlock on a shared description.
fn path(fd: RawFd) -> PathBuf {
    PathBuf::from(format!("/proc/self/fd/{fd}"))
}

fn check_file(fd: RawFd, writable: bool) -> io::Result<()> {
    // SAFETY: F_GETFL takes only the integer descriptor and command.
    let flags = unsafe { libc::fcntl(fd, libc::F_GETFL) };
    if flags < 0 {
        return Err(io::Error::last_os_error());
    }
    let info = path(fd).metadata()?;
    let access = if writable { libc::O_RDWR } else { libc::O_RDONLY };
    if !info.is_file() || info.len() == 0 || flags & (libc::O_PATH | libc::O_ACCMODE) != access {
        return Err(io::Error::other(format!("unexpected file or access on fd {fd}")));
    }
    Ok(())
}

fn check_files(spec: &Launch) -> io::Result<()> {
    check_file(spec.kernel_fd, false)?;
    for disk in &spec.disks {
        check_file(disk.fd, disk.writable)?;
    }
    for share in &spec.shares {
        if !path(share.fd).metadata()?.is_dir() {
            return Err(io::Error::other(format!("expected a directory for {}", share.tag)));
        }
    }
    Ok(())
}

const X86: bool = cfg!(target_arch = "x86_64");

fn boot(spec: Launch) -> Result<(), Box<dyn std::error::Error>> {
    krun::init_log(None, LogLevel::Warn, LogStyle::Never, LogOptions::NO_ENV)?;
    let stdout = io::stdout();
    let mut builder = VmmBuilder::new();
    builder.vcpus(spec.vcpus)?.ram_mib(spec.ram_mib)?.acpi(X86)?;
    #[cfg(target_os = "linux")]
    // SAFETY: Linux madvise(2) checks the advice on an empty range without touching memory.
    if unsafe { libc::madvise(std::ptr::null_mut(), 0, libc::MADV_HUGEPAGE) } == 0 {
        builder.transparent_huge_pages(true)?;
    }
    let format = if X86 { KernelFormat::Elf } else { KernelFormat::Raw };
    builder.payload(Payload::load_external(&path(spec.kernel_fd), format, None, &spec.cmdline)?);

    let mut devices = MmioDeviceManager::new();
    for disk in spec.disks {
        let mut block = BlockDevice::new(&disk.role, &path(disk.fd), DiskFormat::Raw)?;
        block.set_read_only(!disk.writable);
        block.set_sync_mode(SyncMode::Full);
        devices.add(block);
    }
    for share in spec.shares {
        // The last component must itself be a directory, even if the
        // directory's original name has changed since the helper opened it.
        let directory = path(share.fd).join(".");
        let mut fs = if share.read_only {
            FsDevice::new_read_only(&share.tag, &directory)?
        } else {
            FsDevice::new(&share.tag, &directory)?
        };
        fs.set_permission_semantics(PermissionSemantics::LinuxSimplifiedFixedOwner)?;
        fs.set_fixed_owner(spec.uid, spec.gid)?;
        fs.set_cache_timeouts(0, 0)?;
        // Neither mode uses a DAX window. Allow keeps libkrun's default cache policy.
        if spec.refuse_shared_file_memory {
            fs.set_cache_policy(CachePolicy::Never)?;
        }
        devices.add(fs);
    }
    let mut vsock = VsockDevice::new(3, TsiFlags::empty())?;
    for port in spec.ports {
        vsock.add_unix_port(port.port, &port.socket, port.from_computer);
    }
    devices.add(vsock);
    if X86 {
        builder.add_serial_console(None, Some(stdout.as_fd()))?;
    } else {
        // A console requires a terminal size. Without it this is a data port.
        let mut console = ConsoleDevice::builder();
        let size = TermSize { cols: 0, rows: 0 };
        console.add_inout_port("", None, Some(stdout.as_fd()), Some(&size))?;
        devices.add(console.build()?);
    }
    devices.add(RngDevice::new()?);
    builder.devices(devices).reset_exit_code(RESET);
    match builder.build()?.run_and_exit() {
        Ok(never) => never,
        Err(e) => Err(e.into()),
    }
}

// Stop the whole VM even if a worker panics or the helper can no longer
// drain diagnostics. Do not run process exit handlers alongside live vCPUs.
fn stop(code: i32) -> ! {
    // SAFETY: _exit terminates this process without accessing caller memory.
    unsafe { libc::_exit(code) }
}

fn fail(code: i32, error: impl std::fmt::Display) -> ! {
    let _ = writeln!(io::stderr(), "libkrun launcher: {error}");
    process::exit(code)
}

fn main() {
    std::panic::set_hook(Box::new(|_| stop(PANIC)));
    let console = if X86 { "ttyS0" } else { "hvc0" };
    let spec = read_launch(io::stdin().lock(), console).unwrap_or_else(|e| fail(BAD_LINE, e));
    // The helper sends exactly one line and holds the pipe. Any further
    // input, EOF or read failure ends ownership. Linux also has Pdeathsig.
    std::thread::spawn(|| {
        let mut byte = [0];
        let _ = io::stdin().read_exact(&mut byte);
        stop(LOST_HELPER);
    });
    check_files(&spec).unwrap_or_else(|e| fail(BAD_FILE, e));
    boot(spec).unwrap_or_else(|e| fail(SETUP_FAILED, e));
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs::File;
    use std::os::fd::AsRawFd;

    const LINE: &str = include_str!("launch.json");

    #[test]
    fn launcher_requests_transparent_huge_pages() {
        // libkrun 2.0 has no getter. Check the call before build, excluding this test.
        let (setup, _) = include_str!("launcher.rs").split_once("builder.build()").unwrap();
        assert!(setup.lines().any(|line| line.trim() == "builder.transparent_huge_pages(true)?;"));
    }

    #[test]
    fn shared_file_memory_decision_is_required() {
        let field = r#","refuse_shared_file_memory":false"#;
        let refuse = LINE.replace(field, r#","refuse_shared_file_memory":true"#);
        assert!(!read_launch(LINE.as_bytes(), "ttyS0").unwrap().refuse_shared_file_memory);
        assert!(read_launch(refuse.as_bytes(), "ttyS0").unwrap().refuse_shared_file_memory);
        assert!(read_launch(LINE.replace(field, "").as_bytes(), "ttyS0").is_err());
    }

    #[test]
    fn shares_keep_default_policy_unless_refused() {
        let (setup, _) = include_str!("launcher.rs").split_once("devices.add(fs);").unwrap();
        assert!(!setup.contains("set_dax_window_size"));
        // Check the common setup after the read-only and writable branches.
        let (_, common) = setup.rsplit_once("};").unwrap();
        let (_, branch) = common.split_once("if spec.refuse_shared_file_memory {").unwrap();
        let (body, _) = branch.split_once('}').unwrap();
        assert_eq!(body.trim(), "fs.set_cache_policy(CachePolicy::Never)?;");
        assert_eq!(setup.matches("set_cache_policy").count(), 1);
    }

    #[test]
    fn go_launch_line_and_arm_console() {
        let x86 = read_launch(LINE.as_bytes(), "ttyS0").unwrap();
        assert_eq!((x86.vcpus, x86.ram_mib), (2, 4096));
        assert_eq!(x86.shares.len(), 6);
        assert!(!x86.shares[0].read_only);
        assert!(x86.shares[1..].iter().all(|s| s.read_only));
        assert!(read_launch(LINE.as_bytes(), "hvc0").is_err());
        let arm = LINE.replace("ttyS0", "hvc0");
        assert!(read_launch(arm.as_bytes(), "hvc0").is_ok());
    }

    #[test]
    fn malformed_input_stops_before_devices() {
        assert!(read_launch(LINE.trim_end().as_bytes(), "ttyS0").is_err());
        for (old, new) in [
            (r#""schema":2"#, r#""schema":1"#),
            (r#""schema":2"#, r#""schema":2,"schema":2"#),
            (r#""kernel_fd":3"#, r#""kernel_fd":4"#),
            (r#""vcpus":2"#, r#""vcpus":256"#),
            (r#""uid":1000"#, r#""uid":0"#),
            (r#""role":"system""#, r#""role":"data""#),
            (r#""writable":true"#, r#""writable":false"#),
            (r#""from_computer":true"#, r#""from_computer":false"#),
            ("/tmp/k/forward", "/tmp/k/net"),
            ("/tmp/k/ssh", "relative"),
            ("/tmp/k/ssh", "/tmp/k/../ssh"),
            ("console=ttyS0", "console=ttyS0 console=hvc0"),
            ("share1", "share4"),
            (r#""fd":8"#, r#""fd":9"#),
            (r#""fd":9"#, r#""fd":9,"path":"other""#),
        ] {
            let changed = LINE.replacen(old, new, 1);
            assert_ne!(changed, LINE);
            assert!(read_launch(changed.as_bytes(), "ttyS0").is_err(), "{old}");
        }
    }

    #[test]
    fn check_descriptor_type_and_access_without_taking_ownership() {
        let f = File::open("src/bin/launch.json").unwrap();
        check_file(f.as_raw_fd(), false).unwrap();
        assert!(check_file(f.as_raw_fd(), true).is_err());
        assert!(f.metadata().unwrap().len() > 0);
        let dir = File::open(".").unwrap();
        assert!(check_file(dir.as_raw_fd(), false).is_err());
    }
}
