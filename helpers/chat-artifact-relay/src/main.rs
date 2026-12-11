//! Confined chat preview download. Stdin is the controller's cancel pipe.
use sha2::{Digest, Sha256};
use std::ffi::CStr;
use std::fs::{self, OpenOptions};
use std::io::{self, Read, Write};
use std::os::fd::{AsRawFd, RawFd};
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, ExitStatus, Stdio};
use std::time::{Duration, Instant};

const MAX_BYTES: usize = 8 << 20;
const OUTPUT_LIMIT: usize = 8 << 10;
type Result<T> = std::result::Result<T, &'static str>;

struct Request {
    export: bool,
    config: String,
    artifact: String,
    size: usize,
    digest: String,
}

fn lower_hex(c: u8) -> bool {
    c.is_ascii_digit() || (b'a'..=b'f').contains(&c)
}

impl Request {
    fn parse(args: &[String]) -> Result<Self> {
        let (fields, export) = match args {
            [fields @ .., flag] if flag == "--report-unavailable" => (fields, true),
            _ => (args, false),
        };
        let [config, artifact, count, digest] = fields else {
            return Err("usage");
        };
        if !Path::new(config).is_absolute() {
            return Err("invalid config");
        }
        if artifact.len() != 36
            || !artifact.bytes().enumerate().all(|(i, c)| match i {
                8 | 13 | 18 | 23 => c == b'-',
                _ => lower_hex(c),
            })
        {
            return Err("invalid artifact id");
        }
        let size = count.parse::<usize>().map_err(|_| "invalid size")?;
        if size > MAX_BYTES || (!export && size == 0) || size.to_string() != *count {
            return Err("invalid size");
        }
        if digest.len() != 64 || !digest.bytes().all(lower_hex) {
            return Err("invalid hash");
        }
        Ok(Self {
            export,
            config: config.clone(),
            artifact: artifact.clone(),
            size,
            digest: digest.clone(),
        })
    }

    fn verify(&self, path: &Path, reply: &[u8]) -> Result<Option<Vec<u8>>> {
        let receipt: serde_json::Value =
            serde_json::from_slice(reply).map_err(|_| "invalid download reply")?;
        if receipt.get("unavailable").is_some() {
            if self.export
                && reply
                    .iter()
                    .copied()
                    .filter(|c| !c.is_ascii_whitespace())
                    .eq(br#"{"unavailable":true}"#.iter().copied())
                && fs::symlink_metadata(path).is_err_and(|e| e.kind() == io::ErrorKind::NotFound)
            {
                return Ok(None);
            }
            return Err("invalid unavailable download reply");
        }
        if receipt["bytes"].as_u64() != Some(self.size as u64)
            || receipt["sha256"].as_str() != Some(&self.digest)
        {
            return Err("download reply does not match the artifact");
        }
        let file = OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK)
            .open(path)
            .map_err(|_| "cannot open download file")?;
        let meta = file
            .metadata()
            .map_err(|_| "cannot inspect download file")?;
        if !meta.is_file()
            || meta.uid() != unsafe { libc::getuid() }
            || meta.mode() & 0o7777 != 0o600
        {
            return Err("unexpected download file");
        }
        let mut data = Vec::with_capacity(self.size);
        file.take(self.size as u64 + 1)
            .read_to_end(&mut data)
            .map_err(|_| "cannot read download file")?;
        if data.len() != self.size || format!("{:x}", Sha256::digest(&data)) != self.digest {
            return Err("downloaded bytes do not match the artifact");
        }
        Ok(Some(data))
    }
}

fn watched(fd: RawFd, events: i16) -> libc::pollfd {
    libc::pollfd {
        fd,
        events,
        revents: 0,
    }
}

#[cfg(feature = "fixture")]
static CLOCK_ADVANCED: std::sync::atomic::AtomicBool = std::sync::atomic::AtomicBool::new(false);

fn now() -> Instant {
    #[cfg(feature = "fixture")]
    if CLOCK_ADVANCED.load(std::sync::atomic::Ordering::Relaxed) {
        return Instant::now() + Duration::from_secs(3600);
    }
    Instant::now()
}

// Consume input on readiness. Only EOF cancels.
fn poll(
    fds: &mut [libc::pollfd],
    deadline: Instant,
    timeout: &'static str,
    cancel: &'static str,
) -> Result<()> {
    loop {
        let left = deadline.checked_duration_since(now()).ok_or(timeout)?;
        // Also check for a child that exited after closing both output pipes.
        let ms = left.as_millis().clamp(1, 100) as i32;
        if unsafe { libc::poll(fds.as_mut_ptr(), fds.len() as _, ms) } >= 0 {
            break;
        }
        if io::Error::last_os_error().kind() != io::ErrorKind::Interrupted {
            return Err("cannot monitor transfer");
        }
    }
    if fds[0].revents != 0
        && io::stdin()
            .lock()
            .read(&mut [0u8; 4096])
            .map_err(|_| cancel)?
            == 0
    {
        return Err(cancel);
    }
    Ok(())
}

fn collect(child: &mut Child, deadline: Instant) -> Result<(ExitStatus, Vec<u8>)> {
    let mut stdout = child.stdout.take().unwrap();
    let mut stderr = child.stderr.take().unwrap();
    let mut fds = [
        watched(0, libc::POLLIN),
        watched(stdout.as_raw_fd(), libc::POLLIN),
        watched(stderr.as_raw_fd(), libc::POLLIN),
    ];
    let mut output = [Vec::new(), Vec::new()];
    loop {
        poll(&mut fds, deadline, "deadline", "canceled")?;
        for (i, reader) in [&mut stdout as &mut dyn Read, &mut stderr]
            .into_iter()
            .enumerate()
        {
            if fds[i + 1].revents == 0 {
                continue;
            }
            let mut chunk = [0; 4096];
            let n = reader
                .read(&mut chunk)
                .map_err(|_| "cannot read client output")?;
            if n == 0 {
                fds[i + 1].fd = -1;
            }
            if output[i].len() + n > OUTPUT_LIMIT {
                return Err("output too large");
            }
            output[i].extend_from_slice(&chunk[..n]);
        }
        // Keep ownership of the child PID until both pipes close, including
        // when a descendant inherited one of them.
        if fds[1].fd < 0 && fds[2].fd < 0 {
            if let Some(status) = child.try_wait().map_err(|_| "cannot reap download child")? {
                return Ok((status, std::mem::take(&mut output[0])));
            }
        }
    }
}

fn download(client: &str, req: &Request, path: &Path, deadline: Instant) -> Result<Vec<u8>> {
    let mut cmd = Command::new(client);
    cmd.args([
        "artifact",
        "download",
        "--config",
        &req.config,
        &req.artifact,
    ])
    .arg(path);
    if req.export {
        cmd.arg("--report-unavailable");
    }
    cmd.stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .process_group(0);
    unsafe {
        cmd.pre_exec(|| {
            let lim = libc::rlimit {
                rlim_cur: MAX_BYTES as _,
                rlim_max: MAX_BYTES as _,
            };
            if libc::setrlimit(libc::RLIMIT_FSIZE, &lim) < 0 {
                return Err(io::Error::last_os_error());
            }
            Ok(())
        });
    }
    let mut child = cmd.spawn().map_err(|_| "cannot start download")?;
    let reason = match collect(&mut child, deadline) {
        Ok((status, reply)) if status.success() => return Ok(reply),
        Ok(_) => return Err("download failed"),
        Err(reason) => reason,
    };
    // collect has not reaped this child, so the group ID cannot be reused.
    let group = -(child.id() as i32);
    unsafe {
        libc::kill(group, libc::SIGTERM);
    }
    std::thread::sleep(Duration::from_millis(500));
    unsafe {
        libc::kill(group, libc::SIGKILL);
    }
    let until = Instant::now() + Duration::from_millis(1500);
    while child
        .try_wait()
        .map_err(|_| "download child not reaped")?
        .is_none()
    {
        if Instant::now() >= until {
            return Err("download child not reaped");
        }
        std::thread::sleep(Duration::from_millis(20));
    }
    Err(reason)
}

fn private_dir() -> Result<PathBuf> {
    let mut template = *b"/tmp/yolo-artifact-XXXXXX\0";
    // mkdtemp requests 0700, subject to umask. This single-threaded relay
    // restores its caller's mask before starting the download child.
    let created = unsafe {
        let mask = libc::umask(0o077);
        let dir = libc::mkdtemp(template.as_mut_ptr().cast());
        libc::umask(mask);
        !dir.is_null()
    };
    if !created {
        return Err("cannot create a private download directory");
    }
    Ok(PathBuf::from(
        CStr::from_bytes_until_nul(&template)
            .unwrap()
            .to_str()
            .unwrap(),
    ))
}

fn send(data: &[u8], deadline: Instant) -> Result<()> {
    let flags = unsafe { libc::fcntl(1, libc::F_GETFL) };
    if flags < 0 || unsafe { libc::fcntl(1, libc::F_SETFL, flags | libc::O_NONBLOCK) } < 0 {
        return Err("cannot configure reply pipe");
    }
    let mut fds = [watched(0, libc::POLLIN), watched(1, libc::POLLOUT)];
    for mut bytes in [&(data.len() as u32).to_be_bytes()[..], data] {
        while !bytes.is_empty() {
            poll(
                &mut fds,
                deadline,
                "reply not read in time",
                "canceled during reply",
            )?;
            if fds[1].revents == 0 {
                continue;
            }
            let n = unsafe { libc::write(1, bytes.as_ptr().cast(), bytes.len()) };
            if n < 0
                && matches!(
                    io::Error::last_os_error().kind(),
                    io::ErrorKind::WouldBlock | io::ErrorKind::Interrupted
                )
            {
                continue;
            }
            if n <= 0 {
                return Err("cannot write reply");
            }
            bytes = &bytes[n as usize..];
        }
    }
    Ok(())
}

fn run(req: Request, client: &str, wait: Duration) -> std::result::Result<(), String> {
    let dir = private_dir()?;
    let path = dir.join("artifact");
    let result =
        download(client, &req, &path, now() + wait).and_then(|reply| req.verify(&path, &reply));
    let removed = match fs::remove_file(&path) {
        Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(()),
        other => other,
    };
    if removed.and_then(|_| fs::remove_dir(&dir)).is_err() {
        return Err(format!(
            "{}; private download left at {}",
            result.err().unwrap_or("cleanup failed"),
            dir.display()
        ));
    }
    if let Some(data) = result? {
        #[cfg(feature = "fixture")]
        CLOCK_ADVANCED.store(true, std::sync::atomic::Ordering::Relaxed);
        send(&data, now() + wait)?;
    }
    Ok(())
}

fn main() {
    let mut args = std::env::args().skip(1);
    #[cfg(feature = "fixture")]
    let (client, wait) = (
        args.next().unwrap(),
        Duration::from_secs_f64(args.next().unwrap().parse().unwrap()),
    );
    #[cfg(not(feature = "fixture"))]
    let (client, wait) = (
        String::from("/usr/local/bin/airc"),
        Duration::from_secs(120),
    );
    let result = Request::parse(&args.by_ref().collect::<Vec<_>>())
        .map_err(|e| (2, e.to_string()))
        .and_then(|req| run(req, &client, wait).map_err(|e| (1, e)));
    if let Err((code, message)) = result {
        let _ = writeln!(io::stderr(), "artifact relay: {message}");
        std::process::exit(code);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn preview_and_export_admit_eight_mib() {
        for export in [false, true] {
            for (size, accepted) in [
                (0, export),
                ((4 << 20) + 1, true),
                (8 << 20, true),
                ((8 << 20) + 1, false),
            ] {
                let mut args = vec![
                    "/test/client.toml".into(),
                    "01234567-89ab-cdef-0123-456789abcdef".into(),
                    size.to_string(),
                    "a".repeat(64),
                ];
                if export {
                    args.push("--report-unavailable".into());
                }
                assert_eq!(Request::parse(&args).is_ok(), accepted, "size={size}, export={export}");
            }
        }
    }
}
