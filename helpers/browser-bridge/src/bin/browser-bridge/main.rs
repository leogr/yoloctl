mod callback;
mod endpoint;
mod redirect;
mod response;

use std::io::{self, BufRead, BufReader, Read, Write};
use std::os::fd::AsRawFd;
use std::os::unix::net::UnixStream;
use std::path::Path;
use std::time::Duration;

use serde_json::{json, Value};

use crate::callback::{Delivery, Request};
use crate::endpoint::Endpoint;

const MAX_LINE: usize = 2 * 8192 + 1024;
const PENDING: &[u8] = b"{\"error\":\"another browser request is pending\"}\n";

fn write_json(mut output: impl Write, value: &Value) -> io::Result<()> {
    serde_json::to_writer(&mut output, value)?;
    output.write_all(b"\n")?;
    output.flush()
}

fn emit(value: &Value) -> io::Result<()> {
    write_json(io::stdout().lock(), value)
}

#[derive(Default)]
struct Bridge {
    active: Option<UnixStream>,
    approved: Option<u16>,
    delivery: Option<Delivery>,
}

impl Bridge {
    fn request(&mut self, mut conn: UnixStream) -> io::Result<()> {
        if self.active.is_some() {
            conn.write_all(PENDING)?;
            return Ok(());
        }
        if let Some(mut request) = shim_request(&conn) {
            if let Some(peer) = endpoint::peer(&conn) {
                request["helper"] = json!(peer);
            }
            emit(&request)?;
            self.active = Some(conn);
        }
        Ok(())
    }

    fn result(&mut self, mut value: Value) -> io::Result<()> {
        match value["op"].as_str() {
            Some("deliver") => {
                let request = serde_json::from_value::<Request>(value)?;
                if self.approved != Some(request.port)
                    || self.delivery.as_ref().is_some_and(Delivery::running)
                {
                    return emit(
                        &json!({"op":"done", "id":request.id, "kind":"error", "reason":"not approved"}),
                    );
                }
                self.approved = None;
                self.delivery = Some(Delivery::start(request)?);
            }
            Some("verdict" | "cancel") => {
                if let Some(delivery) = self
                    .delivery
                    .as_ref()
                    .filter(|delivery| value["id"].as_str() == Some(&delivery.id))
                {
                    if value["op"] == "cancel" {
                        delivery.cancel();
                    } else if let Some(conn) = value["conn"].as_u64() {
                        delivery.verdict(conn, value["ok"] == true);
                    }
                }
            }
            _ => {
                let result = value
                    .as_object_mut()
                    .ok_or_else(|| io::Error::other("invalid browser result"))?;
                let decision = result.remove("callback");
                let port = result
                    .remove("port")
                    .and_then(|port| port.as_u64())
                    .and_then(|port| port.try_into().ok());
                match decision {
                    Some(Value::String(decision)) if decision == "approved" => self.approved = port,
                    Some(decision) if !decision.is_null() => self.approved = None,
                    _ => {}
                }
                if let Some(conn) = self.active.take() {
                    // The shim may exit before its response arrives.
                    let _ = write_json(conn, &value);
                }
            }
        }
        Ok(())
    }
}

fn shim_request(conn: &UnixStream) -> Option<Value> {
    conn.set_read_timeout(Some(Duration::from_secs(2))).ok()?;
    conn.set_write_timeout(Some(Duration::from_secs(2))).ok()?;
    let mut line = Vec::new();
    BufReader::new(conn)
        .take((MAX_LINE + 1) as u64)
        .read_until(b'\n', &mut line)
        .ok()?;
    if line.len() > MAX_LINE || !line.ends_with(b"\n") {
        return None;
    }
    let value: Value = serde_json::from_slice(&line).ok()?;
    let request = value.as_object()?;
    if !request.get("url")?.is_string() {
        return None;
    }
    match request.get("callback_port") {
        Some(port) if request.len() == 2 && matches!(port.as_u64(), Some(1..=65535)) => Some(value),
        None if request.len() == 1 => Some(value),
        _ => None,
    }
}

fn serve(directory: &Path) -> io::Result<()> {
    let endpoint = Endpoint::bind(directory)?;
    let pid = std::process::id() as libc::pid_t;
    emit(&json!({"directory": directory, "pid": pid, "start": endpoint::start_tick(pid)?}))?;
    let mut bridge = Bridge::default();
    let mut incoming = Vec::new();
    let mut chunk = [0; MAX_LINE + 1];
    loop {
        let (input_ready, socket_ready) = endpoint::ready(endpoint.listener.as_raw_fd())?;
        if input_ready {
            // Read only what poll made available. A buffered Stdin could hide
            // complete protocol lines from the next poll.
            let size =
                unsafe { libc::read(libc::STDIN_FILENO, chunk.as_mut_ptr().cast(), chunk.len()) };
            if size < 0 {
                let err = io::Error::last_os_error();
                if err.kind() == io::ErrorKind::Interrupted {
                    continue;
                }
                return Err(err);
            }
            if size == 0 {
                return Ok(());
            }
            incoming.extend_from_slice(&chunk[..size as usize]);
            if incoming.len() > MAX_LINE {
                return Ok(());
            }
            let mut lines = incoming.split_inclusive(|byte| *byte == b'\n');
            let mut consumed = 0;
            for line in &mut lines {
                if !line.ends_with(b"\n") {
                    break;
                }
                bridge.result(serde_json::from_slice(line)?)?;
                consumed += line.len();
            }
            incoming.drain(..consumed);
        }
        if socket_ready {
            let (conn, _) = endpoint.listener.accept()?;
            bridge.request(conn)?;
        }
    }
}

fn run() -> io::Result<()> {
    let directory = std::env::args_os()
        .nth(1)
        .ok_or_else(|| io::Error::other("browser directory is required"))?;
    serve(Path::new(&directory))
}

fn main() -> std::process::ExitCode {
    if let Err(err) = run() {
        eprintln!("yoloctl browser bridge: {err}");
        return std::process::ExitCode::FAILURE;
    }
    std::process::ExitCode::SUCCESS
}
