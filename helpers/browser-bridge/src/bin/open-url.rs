use serde_json::{json, Value};
use std::ffi::OsString;
use std::io::{self, BufRead, BufReader, Read, Write};
use std::mem::size_of;
use std::os::fd::{AsRawFd, FromRawFd};
use std::os::unix::ffi::OsStrExt;
use std::os::unix::net::UnixStream;
use std::path::Path;
use std::time::{Duration, Instant};

const WAIT: Duration = Duration::from_secs(180);

fn request(args: &[OsString]) -> Result<Value, &'static str> {
    let (args, port) = match args {
        [flag, port, args @ ..] if flag == "--callback-port" => {
            let port = port
                .to_str()
                .and_then(parse_port)
                .ok_or("--callback-port needs a port from 1 to 65535")?;
            (args, Some(port))
        }
        _ => (args, None),
    };
    let [url] = args else {
        return Err("expected one HTTP(S) URL");
    };
    let url = url
        .to_str()
        .filter(|url| url.len() <= 8192)
        .ok_or("expected one HTTP(S) URL")?;
    match port {
        Some(port) => Ok(json!({"url": url, "callback_port": port})),
        None => Ok(json!({"url": url})),
    }
}

fn parse_port(value: &str) -> Option<u16> {
    if !value.bytes().all(|digit| digit.is_ascii_digit()) {
        return None;
    }
    value.parse().ok().filter(|&port| port != 0)
}

fn connect(path: &Path) -> io::Result<UnixStream> {
    let deadline = Instant::now() + WAIT;
    let mut address = libc::sockaddr_un {
        sun_family: libc::AF_UNIX as libc::sa_family_t,
        sun_path: [0; 108],
    };
    let name = path.as_os_str().as_bytes();
    if name.len() >= address.sun_path.len() || name.contains(&0) {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            "invalid browser socket path",
        ));
    }
    for (slot, byte) in address.sun_path.iter_mut().zip(name) {
        *slot = *byte as libc::c_char;
    }
    // Stream timeouts take effect only after connect. A full queue must not stall the shim.
    let fd = unsafe {
        libc::socket(
            libc::AF_UNIX,
            libc::SOCK_STREAM | libc::SOCK_CLOEXEC | libc::SOCK_NONBLOCK,
            0,
        )
    };
    if fd < 0 {
        return Err(io::Error::last_os_error());
    }
    let conn = unsafe { UnixStream::from_raw_fd(fd) };
    // The address is initialized and includes a trailing NUL.
    if unsafe {
        libc::connect(
            conn.as_raw_fd(),
            (&address as *const libc::sockaddr_un).cast(),
            size_of::<libc::sockaddr_un>() as libc::socklen_t,
        )
    } != 0
    {
        let error = io::Error::last_os_error();
        if !matches!(error.raw_os_error(), Some(libc::EINPROGRESS | libc::EINTR)) {
            return Err(error);
        }
        finish_connect(&conn, deadline)?;
    }
    conn.set_nonblocking(false)?;
    conn.set_read_timeout(Some(WAIT))?;
    conn.set_write_timeout(Some(WAIT))?;
    Ok(conn)
}

fn finish_connect(conn: &UnixStream, deadline: Instant) -> io::Result<()> {
    let mut pending = libc::pollfd {
        fd: conn.as_raw_fd(),
        events: libc::POLLOUT,
        revents: 0,
    };
    loop {
        let remaining = deadline.saturating_duration_since(Instant::now());
        if remaining.is_zero() {
            return Err(io::ErrorKind::TimedOut.into());
        }
        // Round up to milliseconds without restarting the deadline on EINTR.
        match unsafe { libc::poll(&mut pending, 1, remaining.as_millis() as libc::c_int + 1) } {
            0 => return Err(io::ErrorKind::TimedOut.into()),
            1 => return conn.take_error()?.map_or(Ok(()), Err),
            _ => {
                let error = io::Error::last_os_error();
                if error.kind() != io::ErrorKind::Interrupted {
                    return Err(error);
                }
            }
        }
    }
}

fn open_url() -> Result<(), Box<dyn std::error::Error>> {
    let args = std::env::args_os().skip(1).collect::<Vec<_>>();
    let request = request(&args)?;
    let socket = yoloctl_browser_bridge::socket();
    let mut conn = match connect(&socket) {
        Err(err)
            if matches!(
                err.kind(),
                io::ErrorKind::NotFound | io::ErrorKind::ConnectionRefused
            ) =>
        {
            return Err("no active managed session for this box".into());
        }
        Err(err) if err.kind() == io::ErrorKind::WouldBlock => {
            return Err("browser socket queue is full".into());
        }
        result => result?,
    };
    // Publish the complete request in one write when the socket has room.
    // A competing request can be refused and closed as soon as it connects.
    let mut line = serde_json::to_vec(&request)?;
    line.push(b'\n');
    conn.write_all(&line)?;
    let mut line = Vec::new();
    BufReader::new(conn)
        .take(2048)
        .read_until(b'\n', &mut line)?;
    if line.is_empty() {
        return Err("browser request interrupted; no retry was made".into());
    }
    let result: Value = serde_json::from_slice(&line)?;
    if let Some(message) = result["error"]
        .as_str()
        .filter(|message| !message.is_empty())
    {
        return Err(message.into());
    }
    Ok(())
}

fn main() -> std::process::ExitCode {
    match open_url() {
        Ok(()) => std::process::ExitCode::SUCCESS,
        Err(err) => {
            let timed_out = err.downcast_ref::<io::Error>().is_some_and(|err| {
                matches!(
                    err.kind(),
                    io::ErrorKind::TimedOut | io::ErrorKind::WouldBlock
                )
            });
            if timed_out {
                eprintln!("yoloctl browser: timed out");
            } else {
                eprintln!("yoloctl browser: {err}");
            }
            std::process::ExitCode::FAILURE
        }
    }
}
