//! A standalone fixture so the real /proc/self/exe call can re-exec the
//! observer with the private argv. It runs only when driven by the Go test.
use yoloctl_openshell_helper::{child_channel, entry, handoff, material, mounts};

// Compile the same private launch routine as this fixture's own executable.
// Only the test can supply ordinary files in place of a sealed parent payload.
#[path = "../src/spawn.rs"]
mod spawn;

use entry::{Launch, Role};
use handoff::Shared;
use std::fs::{File, metadata};
use std::os::fd::FromRawFd;
use std::os::unix::ffi::OsStrExt;
use std::os::unix::fs::MetadataExt;

// Map the parent's absolute infrastructure lookup under the Go test's working
// directory. The choice of path, role order and FD actions come from spawn.rs.
mod fs {
    use std::{ffi::OsStr, fs::File, os::unix::ffi::OsStrExt, path::Path};

    pub fn directory(name: &[u8], infrastructure: bool) -> Result<File, String> {
        assert!(infrastructure);
        let path = Path::new(OsStr::from_bytes(name))
            .strip_prefix("/")
            .unwrap();
        File::open(path).map_err(|e| e.to_string())
    }
}

fn observe(private_spawn: bool) {
    let last = if private_spawn { 6 } else { 2 };
    let ids: Vec<_> = (3..=last)
        .map(|fd| {
            let stat = metadata(format!("/proc/self/fd/{fd}")).unwrap();
            assert_eq!(unsafe { libc::fcntl(fd, libc::F_GETFD) }, 0);
            [stat.dev(), stat.ino()]
        })
        .collect();
    let opened: Vec<_> = std::fs::read_dir("/proc/self/fd")
        .unwrap()
        .map(|entry| {
            entry
                .unwrap()
                .file_name()
                .to_str()
                .unwrap()
                .parse::<i32>()
                .unwrap()
        })
        .collect();
    let extra: Vec<_> = opened
        .into_iter()
        .filter(|&n| n > last && unsafe { libc::fcntl(n, libc::F_GETFD) } >= 0)
        .collect();
    let observation = serde_json::json!({
        "argv": std::env::args().collect::<Vec<_>>(),
        "env": std::env::vars().collect::<std::collections::BTreeMap<_,_>>(),
        "cwd": std::env::current_dir().unwrap(),
        "stdin": std::fs::read_link("/proc/self/fd/0").unwrap(),
        "files": ids,
        "extra": extra,
    });
    println!("{observation}");
    if !private_spawn {
        return;
    }
    eprintln!("child stderr");
    std::process::exit(if std::env::args().nth(2).unwrap() == "supervisor" {
        23
    } else {
        37
    });
}

fn observe_pid1_handoff(flags: &[std::ffi::OsString]) {
    let flags: Vec<_> = flags.iter().map(|s| s.as_bytes().to_vec()).collect();
    let launch = Launch::from_flags(&flags).unwrap();
    let authority = File::open("/dev/null").unwrap();
    let shared = Shared {
        control: File::open(".").unwrap(),
        supervisor_run: File::open(".").unwrap(),
    };
    let (_artifacts, started) = spawn::start_children(|role, artifacts| {
        let pid = spawn::spawn_role(&launch, role, &authority, &shared, artifacts)
            .map_err(|e| e.to_string())?;
        let expected = if role == Role::Supervisor { 23 } else { 37 };
        assert_eq!(wait_child(pid), expected);
        Ok(())
    })
    .unwrap();
    started.unwrap();
}

fn main() {
    let args: Vec<_> = std::env::args_os().collect();
    match args.get(1).map(|a| a.as_bytes()) {
        Some(entry::COMMAND) => observe(true),
        Some(b"launch-capability-free" | b"--backend-descriptor-file") => return observe(false),
        Some(b"--pid1-handoff") => return observe_pid1_handoff(&args[2..]),
        Some(b"--parent") => (),
        _ => return,
    }
    let role = match args[2].as_bytes() {
        b"supervisor" => Role::Supervisor,
        b"boundary" => Role::Boundary,
        b"runtime" => Role::Runtime,
        _ => panic!("invalid test role"),
    };
    let slots = match args[3].as_bytes() {
        b"direct" => [3, 4, 5, 6],
        b"reversed" => [6, 5, 4, 3],
        b"high" => [7, 8, 9, 10],
        b"stdin-source" => [0, 4, 5, 6],
        _ => panic!("invalid fixture descriptor layout"),
    };
    let [authority, control, supervisor_run, artifacts] = slots.map(|fd| {
        // The Go test supplies these ExtraFiles. Real PID 1 opens each source CLOEXEC.
        assert_eq!(
            unsafe { libc::fcntl(fd, libc::F_SETFD, libc::FD_CLOEXEC) },
            0
        );
        unsafe { File::from_raw_fd(fd) }
    });
    let shared = Shared {
        control,
        supervisor_run,
    };
    let launch = Launch::from_flags(
        &args[4..]
            .iter()
            .map(|s| s.as_bytes().to_vec())
            .collect::<Vec<_>>(),
    )
    .unwrap();
    let material = material::Material {
        record: yoloctl_openshell_helper::json::decode(include_bytes!("record.json")).unwrap(),
        files: Default::default(),
        boundary_env: Vec::new(),
    };
    assert!(std::process::id() != 1);
    assert!(spawn::start(&material, role, &shared, &artifacts).is_err());
    let result = spawn::spawn_role(&launch, role, &authority, &shared, &artifacts);
    if role == Role::Runtime {
        assert!(result.is_err());
        return;
    }
    std::process::exit(wait_child(result.unwrap()));
}

fn wait_child(pid: libc::pid_t) -> i32 {
    let mut status = 0;
    loop {
        let got = unsafe { libc::waitpid(pid, &mut status, 0) };
        if got == pid {
            break;
        }
        assert_eq!(
            std::io::Error::last_os_error().kind(),
            std::io::ErrorKind::Interrupted
        );
    }
    assert!(libc::WIFEXITED(status));
    libc::WEXITSTATUS(status)
}
