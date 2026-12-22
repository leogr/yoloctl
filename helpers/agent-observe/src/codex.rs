//! Codex: its System-layer hooks, and the controller's read of a launch.
//!
//! A hook keeps the event, the session as a canonical UUID, the start source
//! and the model. On a main SessionStart or Stop it then asks the box's
//! Codex app-server daemon about exactly that thread: one read over the
//! daemon's socket in /tmp/codex-daemon-<uid> (owned by this user, mode
//! 0700, not a link), within 500 ms. It reads only after the socket's peer
//! is a `codex app-server` process of this user, and writes what it read
//! only when the peer is still that process afterwards. A Stop whose exact
//! thread the daemon has, idle or active, then also reads the plan limits
//! once, even when the thread's values are incomplete, with its own
//! two-minute wait; that reply is a line of its own, stamped when it arrived.

use crate::claude::{CONTEXT_TOKENS, EFFORTS, PAYLOAD_BYTES};
use crate::payload::{count, error_code, printable, Payload};
use crate::plan::{epoch, window, PERCENT_LIMIT};
use crate::writer::{self, Line};
use crate::Run;
use serde_json::{json, Value};
use std::io::Read;
use std::os::fd::{AsRawFd, FromRawFd};
use std::os::unix::fs::{FileTypeExt, MetadataExt, OpenOptionsExt};
use std::os::unix::net::UnixStream;
use std::time::{Duration, Instant, SystemTime};

const EVENTS: &[&str] = &[
    "SessionStart",
    "Stop",
    "SessionEnd",
    "SubagentStart",
    "UserPromptSubmit",
    "PostModelRequest",
    "PermissionRequest",
];
const SOURCES: &[&str] = &["startup", "resume", "fork", "clear", "compact"];
const QUERY_WAIT: Duration = Duration::from_millis(500);
/// Codex asks OpenAI for the limits; the hook is async, so no turn waits.
const LIMITS_WAIT: Duration = Duration::from_secs(120);
const DAEMON_SOCKETS: usize = 16;
const MESSAGE_BYTES: usize = 1 << 20;

/// The kept fields of one Codex hook payload, or None. A child agent's
/// prompts and model requests are not the box's and write nothing.
pub fn record(p: &Payload, ts: &str, pid: i64) -> Option<Line> {
    let event = p
        .str("hook_event_name")
        .filter(|e| EVENTS.contains(&e.as_str()))?;
    let subagent = event == "SubagentStart" || p.has("agent_id") || p.has("agent_type");
    if subagent && (event == "UserPromptSubmit" || event == "PostModelRequest") {
        return None;
    }
    let mut out = writer::line(&event, pid, ts);
    let session = p
        .str("session_id")
        .map(|s| s.to_lowercase())
        .filter(|s| crate::is_uuid(s));
    if let Some(session) = session.filter(|_| !(subagent && event == "PermissionRequest")) {
        out.insert("session_id".into(), session.into());
    }
    if !subagent
        && out.contains_key("session_id")
        && (event == "UserPromptSubmit" || event == "Stop")
    {
        if let Some(turn) = p.str("turn_id").filter(|t| crate::is_uuid(t)) {
            out.insert("prompt_id".into(), turn.into());
        }
    }
    match event.as_str() {
        // The main turn waits, whichever agent asked.
        "PermissionRequest" => {
            out.insert("state".into(), "waiting_permission".into());
            return Some(out);
        }
        "PostModelRequest" => {
            let usage = p.get("token_usage");
            if let Some(used) = count(
                usage.as_ref().and_then(|u| u.get("total_tokens")),
                CONTEXT_TOKENS,
            ) {
                out.insert("ctx_used".into(), used.into());
            }
            match p.str("status").as_deref() {
                Some("failed") => out.insert("state".into(), "failed".into()),
                Some("completed") => out.insert("state".into(), "working".into()),
                _ => None,
            };
            return Some(out);
        }
        _ => {}
    }
    if event == "SessionStart" {
        if let Some(source) = p.str("source").filter(|s| SOURCES.contains(&s.as_str())) {
            out.insert("source".into(), source.into());
        }
    }
    if let Some(model) = printable(p.get("model").as_ref(), 128) {
        out.insert("model".into(), model.into());
    }
    if event == "UserPromptSubmit" {
        out.insert("state".into(), "working".into());
    } else if event == "Stop" && !subagent {
        out.insert("state".into(), "idle".into());
    }
    if subagent {
        out.insert("subagent".into(), true.into());
    }
    Some(out)
}

/// What the daemon said about a thread.
struct Thread {
    selection: Line,
    state: &'static str,
    version: Option<String>,
}

/// `agent-observe-codex`: one Codex hook.
pub fn hook(run: &Run) {
    let Some(gen) = writer::selector() else {
        return;
    };
    let Some(raw) = crate::read_stdin(PAYLOAD_BYTES).filter(|r| r.len() <= PAYLOAD_BYTES) else {
        return;
    };
    let Some(p) = Payload::parse(&raw) else {
        return;
    };
    let ts = crate::timestamp(SystemTime::now());
    let Some(out) = record(&p, &ts, crate::parent_pid()) else {
        return;
    };
    writer::write_codex(run, &gen, out.clone());
    let event = out["event"].as_str().unwrap_or_default();
    let Some(session) = out.get("session_id").and_then(Value::as_str) else {
        return;
    };
    if out.contains_key("subagent") || (event != "SessionStart" && event != "Stop") {
        return;
    }
    let pid = out["pid"].as_i64().unwrap_or_default();
    let publish = |t: &Thread| {
        // The reader applies it only while that thread is the box's current one.
        let mut line = writer::line("query", pid, &ts);
        line.insert("session_id".into(), session.into());
        line.extend(t.selection.clone());
        if let Some(v) = &t.version {
            line.insert("version".into(), v.clone().into());
        }
        // A finishing turn may still read as active: the Stop's idle stands.
        if event == "SessionStart" {
            line.insert("state".into(), t.state.into());
        }
        writer::write_codex(run, &gen, line);
    };
    let found = query_daemon(run, session, event == "Stop", Some(&publish), None);
    if let Some(plan) = found.plan {
        let mut line = writer::line("plan", pid, &crate::timestamp(SystemTime::now()));
        line.insert("session_id".into(), session.into());
        line.extend(plan);
        writer::write_codex(run, &gen, line);
    }
}

/// `agent-observe-codex-query GEN THREAD [TURN]`: the controller's read of
/// a launch's thread and, when asked, of that turn's final result.
pub fn query(run: &Run, args: &[Vec<u8>]) {
    let args: Vec<&str> = args
        .iter()
        .filter_map(|a| std::str::from_utf8(a).ok())
        .collect();
    let (gen, thread, turn) = match args.as_slice() {
        [g, t] => (*g, *t, None),
        [g, t, u] => (*g, *t, Some(*u)),
        _ => return,
    };
    if !(writer::valid_generation(gen) || gen.strip_prefix("launch-").is_some_and(writer::valid_launch))
        || !crate::is_uuid(thread)
        || turn.is_some_and(|u| !crate::is_uuid(u))
    {
        return;
    }
    let ts = crate::timestamp(SystemTime::now());
    // SAFETY: getpid has no preconditions.
    let pid = i64::from(unsafe { libc::getpid() });
    let found = query_daemon(run, thread, false, None, turn);
    if let Some(t) = found.thread {
        let mut line = writer::line("query", pid, &ts);
        line.insert("session_id".into(), thread.into());
        line.extend(t.selection);
        line.insert("state".into(), t.state.into());
        if let Some(turn) = turn {
            line.insert("prompt_id".into(), turn.into());
        }
        if let Some(v) = t.version {
            line.insert("version".into(), v.into());
        }
        writer::write_codex(run, gen, line);
    }
    if let (Some(final_), Some(turn)) = (found.final_, turn) {
        let mut line = writer::line(
            "codex_turn_final",
            pid,
            &crate::timestamp(SystemTime::now()),
        );
        line.insert("session_id".into(), thread.into());
        line.insert("prompt_id".into(), turn.into());
        line.extend(final_);
        writer::write_codex(run, gen, line);
    }
}

#[derive(Default)]
struct Found {
    thread: Option<Thread>,
    plan: Option<Line>,
    final_: Option<Line>,
    /// The limits read was asked: no other socket is asked again.
    limits_asked: bool,
}

/// Asks each of the user's daemon sockets in name order until one answers.
fn query_daemon(
    run: &Run,
    thread: &str,
    limits: bool,
    publish: Option<&dyn Fn(&Thread)>,
    turn: Option<&str>,
) -> Found {
    let deadline = Instant::now() + QUERY_WAIT;
    for path in daemon_sockets(&run.paths.daemon_dir) {
        let mut c = Client {
            deadline,
            buf: Vec::new(),
            stream: None,
        };
        let found = c
            .run(&path, thread, limits, publish, turn)
            .unwrap_or_default();
        if found.thread.is_some()
            || found.final_.is_some()
            || found.limits_asked
            || Instant::now() >= deadline
        {
            return found;
        }
    }
    Found::default()
}

/// The user-owned sockets of the user's own daemon directory, in name order.
fn daemon_sockets(prefix: &str) -> Vec<String> {
    let uid = crate::uid();
    let dir = format!("{prefix}{uid}");
    let opened = std::fs::OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW)
        .open(&dir);
    let Ok(handle) = opened else {
        return Vec::new();
    };
    let Ok(info) = handle.metadata() else {
        return Vec::new();
    };
    if info.uid() != uid || info.mode() & 0o7777 != 0o700 {
        return Vec::new();
    }
    // The opened directory itself, whatever its path names now.
    let here = format!("/proc/self/fd/{}", handle.as_raw_fd());
    let Ok(entries) = std::fs::read_dir(&here) else {
        return Vec::new();
    };
    let mut names: Vec<String> = entries
        .filter_map(|e| e.ok()?.file_name().into_string().ok())
        .collect();
    names.sort();
    names.truncate(DAEMON_SOCKETS);
    names
        .into_iter()
        .filter(|n| {
            std::fs::symlink_metadata(format!("{here}/{n}"))
                .is_ok_and(|m| m.file_type().is_socket() && m.uid() == uid)
        })
        .map(|n| format!("{dir}/{n}"))
        .collect()
}

/// (start time, first three arguments) of a process: a reused PID differs.
fn identity(pid: i32) -> Option<(u64, Vec<Vec<u8>>)> {
    let stat = std::fs::read(format!("/proc/{pid}/stat")).ok()?;
    let after = &stat[stat.iter().rposition(|&c| c == b')')? + 1..];
    let start = std::str::from_utf8(after)
        .ok()?
        .split_whitespace()
        .nth(19)?
        .parse()
        .ok()?;
    let cmdline = std::fs::read(format!("/proc/{pid}/cmdline")).ok()?;
    Some((
        start,
        cmdline
            .split(|&c| c == 0)
            .take(3)
            .map(<[u8]>::to_vec)
            .collect(),
    ))
}

/// Connects to a daemon socket without waiting for it: when the daemon's
/// listen queue is full the connection is refused at once (EAGAIN) and
/// the read moves on, inside its budget, instead of waiting for an accept.
fn connect(path: &str) -> Step<UnixStream> {
    // SAFETY: an all-zero sockaddr_un is valid.
    let mut addr: libc::sockaddr_un = unsafe { std::mem::zeroed() };
    let bytes = path.as_bytes();
    if bytes.len() >= addr.sun_path.len() || bytes.contains(&0) {
        return Err(());
    }
    addr.sun_family = libc::AF_UNIX as libc::sa_family_t;
    for (to, from) in addr.sun_path.iter_mut().zip(bytes) {
        *to = *from as libc::c_char;
    }
    let flags = libc::SOCK_STREAM | libc::SOCK_CLOEXEC | libc::SOCK_NONBLOCK;
    // SAFETY: plain system calls; the descriptor is owned by the stream.
    let fd = unsafe { libc::socket(libc::AF_UNIX, flags, 0) };
    if fd < 0 {
        return Err(());
    }
    let stream = unsafe { UnixStream::from_raw_fd(fd) };
    let len = std::mem::size_of::<libc::sa_family_t>() + bytes.len() + 1;
    let at = (&addr as *const libc::sockaddr_un).cast();
    if unsafe { libc::connect(fd, at, len as libc::socklen_t) } != 0 {
        return Err(());
    }
    stream.set_nonblocking(false).map_err(drop)?;
    Ok(stream)
}

/// One conversation with one daemon socket, bounded by `deadline`.
struct Client {
    deadline: Instant,
    buf: Vec<u8>,
    stream: Option<UnixStream>,
}

type Step<T> = Result<T, ()>;
/// A process: its PID, start time and first arguments.
type Peer = (i32, (u64, Vec<Vec<u8>>));

impl Client {
    fn stream(&mut self) -> Step<&mut UnixStream> {
        let left = self
            .deadline
            .checked_duration_since(Instant::now())
            .filter(|d| !d.is_zero())
            .ok_or(())?;
        let s = self.stream.as_mut().ok_or(())?;
        s.set_read_timeout(Some(left)).map_err(drop)?;
        s.set_write_timeout(Some(left)).map_err(drop)?;
        Ok(s)
    }

    /// Writes all of `data`. MSG_NOSIGNAL: a daemon that hangs up must not
    /// stop the program with SIGPIPE, which it leaves as the agent set it.
    fn write(&mut self, mut data: &[u8]) -> Step<()> {
        while !data.is_empty() {
            let fd = self.stream()?.as_raw_fd();
            // SAFETY: a valid socket and buffer.
            let n = unsafe { libc::send(fd, data.as_ptr().cast(), data.len(), libc::MSG_NOSIGNAL) };
            if n <= 0 {
                return Err(());
            }
            data = &data[n as usize..];
        }
        Ok(())
    }

    fn fill(&mut self) -> Step<()> {
        let mut chunk = [0u8; 65536];
        let n = self.stream()?.read(&mut chunk).map_err(drop)?;
        if n == 0 || self.buf.len() + n > MESSAGE_BYTES + 16 {
            return Err(());
        }
        self.buf.extend_from_slice(&chunk[..n]);
        Ok(())
    }

    fn exact(&mut self, n: usize) -> Step<Vec<u8>> {
        while self.buf.len() < n {
            self.fill()?;
        }
        Ok(self.buf.drain(..n).collect())
    }

    /// Sends one masked frame.
    fn send(&mut self, opcode: u8, payload: &[u8]) -> Step<()> {
        let mut frame = vec![0x80 | opcode];
        match payload.len() {
            n if n < 126 => frame.push(0x80 | n as u8),
            n if n < 1 << 16 => {
                frame.push(0x80 | 126);
                frame.extend_from_slice(&(n as u16).to_be_bytes());
            }
            n => {
                frame.push(0x80 | 127);
                frame.extend_from_slice(&(n as u64).to_be_bytes());
            }
        }
        let mask = random::<4>();
        frame.extend_from_slice(&mask);
        frame.extend(payload.iter().enumerate().map(|(i, b)| b ^ mask[i % 4]));
        self.write(&frame)
    }

    /// One text message, answering pings; Err on close.
    fn message(&mut self) -> Step<String> {
        let mut parts: Option<Vec<u8>> = None;
        loop {
            let head = self.exact(2)?;
            if head[1] & 0x80 != 0 {
                return Err(());
            }
            let n = match head[1] & 0x7f {
                126 => u16::from_be_bytes(self.exact(2)?.try_into().map_err(drop)?) as usize,
                127 => {
                    usize::try_from(u64::from_be_bytes(self.exact(8)?.try_into().map_err(drop)?))
                        .map_err(drop)?
                }
                n => n as usize,
            };
            if n > MESSAGE_BYTES {
                return Err(());
            }
            let payload = self.exact(n)?;
            match head[0] & 0x0f {
                0x9 => {
                    self.send(0xa, &payload)?;
                    continue;
                }
                0xa => continue,
                0x1 => parts = Some(payload),
                0x0 if parts.is_some() => parts.as_mut().ok_or(())?.extend_from_slice(&payload),
                _ => return Err(()),
            }
            if parts.as_ref().map_or(0, Vec::len) > MESSAGE_BYTES {
                return Err(());
            }
            if head[0] & 0x80 != 0 {
                return String::from_utf8(parts.take().unwrap_or_default()).map_err(drop);
            }
        }
    }

    /// One request and its result. Notifications and the server's own
    /// requests are skipped, never answered.
    fn call(&mut self, id: &str, method: &str, params: Option<Value>) -> Step<Value> {
        let mut request = json!({"id": id, "method": method});
        if let Some(params) = params {
            request["params"] = params;
        }
        self.send(0x1, request.to_string().as_bytes())?;
        loop {
            let msg: Value = serde_json::from_str(&self.message()?).map_err(drop)?;
            if msg.get("method").is_none() && msg.get("id").and_then(Value::as_str) == Some(id) {
                if msg.get("error").is_some() {
                    return Err(());
                }
                return Ok(msg.get("result").cloned().unwrap_or(Value::Null));
            }
        }
    }

    fn upgrade(&mut self) -> Step<()> {
        let key = base64(&random::<16>());
        let request = format!(
            "GET /rpc HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n"
        );
        self.write(request.as_bytes())?;
        let end = loop {
            if let Some(i) = self.buf.windows(4).position(|w| w == b"\r\n\r\n") {
                break i;
            }
            if self.buf.len() > 16384 {
                return Err(());
            }
            self.fill()?;
        };
        let head: Vec<u8> = self.buf.drain(..end + 4).collect();
        let status = head.split(|&c| c == b' ').nth(1).unwrap_or_default();
        if status != b"101" {
            return Err(());
        }
        Ok(())
    }

    /// The peer's process when it is this user's `codex app-server`.
    fn peer(&mut self) -> Step<Peer> {
        let mut cred = libc::ucred {
            pid: 0,
            uid: 0,
            gid: 0,
        };
        let mut len = std::mem::size_of::<libc::ucred>() as libc::socklen_t;
        let fd = self.stream.as_ref().ok_or(())?.as_raw_fd();
        // SAFETY: cred and len describe a ucred buffer.
        let rc = unsafe {
            libc::getsockopt(
                fd,
                libc::SOL_SOCKET,
                libc::SO_PEERCRED,
                (&mut cred as *mut libc::ucred).cast(),
                &mut len,
            )
        };
        if rc != 0 || cred.pid <= 0 || cred.uid != crate::uid() {
            return Err(());
        }
        let ident = identity(cred.pid).ok_or(())?;
        let argv = &ident.1;
        let program = argv
            .first()
            .map(|a| a.rsplit(|&c| c == b'/').next().unwrap_or(a));
        if argv.len() < 2 || program != Some(b"codex".as_slice()) || argv[1] != b"app-server" {
            return Err(());
        }
        Ok((cred.pid, ident))
    }

    fn run(
        &mut self,
        path: &str,
        thread_id: &str,
        limits: bool,
        publish: Option<&dyn Fn(&Thread)>,
        turn: Option<&str>,
    ) -> Step<Found> {
        let stream = connect(path)?;
        self.stream = Some(stream);
        let (pid, ident) = self.peer()?;
        let same = || identity(pid).as_ref() == Some(&ident);
        self.upgrade()?;
        let params = json!({"clientInfo": {"name": "yoloctl-agent-observe", "title": null, "version": "1"},
                            "capabilities": {"experimentalApi": false}});
        let init = self.call("initialize", "initialize", Some(params))?;
        self.send(0x1, br#"{"method":"initialized"}"#)?;
        let result = self.call(
            "read-1",
            "thread/read",
            Some(json!({"threadId": thread_id, "includeTurns": false})),
        )?;
        if !same() {
            return Err(());
        }
        let mut found = Found::default();
        let Some(thread) = result
            .get("thread")
            .filter(|t| t.get("id").and_then(Value::as_str) == Some(thread_id))
        else {
            return Ok(found);
        };
        let kind = thread
            .pointer("/status/type")
            .and_then(Value::as_str)
            .unwrap_or_default();
        if kind != "idle" && kind != "active" && kind != "systemError" {
            return Ok(found);
        }
        if kind != "systemError" {
            found.thread = thread_values(thread, kind, &init);
            if let (Some(t), Some(publish)) = (&found.thread, publish) {
                publish(t);
            }
        }
        if let (Some(turn), "idle" | "systemError") = (turn, kind) {
            // An optional history read never discards what was read.
            if let Ok(Some(final_)) = self.turn_result(thread_id, turn) {
                if same() && (kind != "systemError" || final_.get("state").and_then(Value::as_str) == Some("failed")) {
                    found.final_ = Some(final_);
                }
            }
        }
        // The exact thread, idle or active, is enough for the plan: Codex can
        // give a thread's effort as null, which only leaves out its values.
        if limits && kind != "systemError" {
            found.limits_asked = true;
            self.deadline = Instant::now() + LIMITS_WAIT;
            // The count alone: Codex then skips its reset credits' detail request.
            let params = json!({"excludeResetCreditDetails": true});
            if let Ok(read) = self.call("limits-1", "account/rateLimits/read", Some(params)) {
                if same() {
                    found.plan = codex_plan(&read);
                }
            }
        }
        Ok(found)
    }

    /// One exact final result, without message items or error text.
    fn turn_result(&mut self, thread_id: &str, turn: &str) -> Step<Option<Line>> {
        let params = json!({"threadId": thread_id, "limit": 1, "itemsView": "notLoaded"});
        let result = self.call("turn-1", "thread/turns/list", Some(params))?;
        let Some([entry]) = result
            .get("data")
            .and_then(Value::as_array)
            .map(Vec::as_slice)
        else {
            return Ok(None);
        };
        if entry.get("id").and_then(Value::as_str) != Some(turn) {
            return Ok(None);
        }
        let mut out = Line::new();
        match entry.get("status").and_then(Value::as_str) {
            Some("completed" | "interrupted") => {
                out.insert("state".into(), "idle".into());
            }
            Some("failed") => {
                out.insert("state".into(), "failed".into());
                if let Some(code) = entry
                    .pointer("/error/codexErrorInfo")
                    .and_then(Value::as_str)
                    .filter(|c| error_code(c))
                {
                    out.insert("error_code".into(), code.into());
                }
            }
            _ => return Ok(None),
        }
        Ok(Some(out))
    }
}

fn thread_values(thread: &Value, kind: &str, init: &Value) -> Option<Thread> {
    if kind != "idle" && kind != "active" {
        return None;
    }
    let mut selection = Line::new();
    let level = thread.get("reasoningEffort").cloned();
    // Codex has its own supported effort set. A filtered native value
    // marks the selection read incomplete while state/version stay usable.
    let level = match level {
        Some(Value::String(ref effort)) if !EFFORTS.contains(&effort.as_str()) => Some(Value::Bool(false)),
        value => value,
    };
    crate::claude::selection(&mut selection, printable(thread.get("model"), 128), level);
    let flags: Vec<&str> = match kind {
        "active" => thread
            .pointer("/status/activeFlags")
            .and_then(Value::as_array)
            .map_or(Vec::new(), |a| a.iter().filter_map(Value::as_str).collect()),
        _ => Vec::new(),
    };
    let state = if kind == "idle" {
        "idle"
    } else if flags.contains(&"waitingOnApproval") {
        "waiting_permission"
    } else if flags.contains(&"waitingOnUserInput") {
        "waiting_input"
    } else {
        "working"
    };
    Some(Thread {
        selection,
        state,
        version: version(init),
    })
}

/// The CLI version in initialize's userAgent, whose first token is
/// CLIENT/VERSION (seen: "codex-tui/0.166.0 (...)").
fn version(init: &Value) -> Option<String> {
    let first = init.get("userAgent")?.as_str()?.split_whitespace().next()?;
    let (_, v) = first.rsplit_once('/')?;
    let b = v.as_bytes();
    // [0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*
    let mut i = 0;
    for part in 0..3 {
        let start = i;
        while i < b.len() && b[i].is_ascii_digit() {
            i += 1;
        }
        if i == start || (part < 2 && b.get(i) != Some(&b'.')) {
            return None;
        }
        if part < 2 {
            i += 1;
        }
    }
    let rest_ok = b[i..]
        .iter()
        .all(|&c| c.is_ascii_alphanumeric() || b".+-".contains(&c));
    (rest_ok && b.len() <= 32).then(|| v.to_owned())
}

/// A window named by its length: 300 min is 5h, 10080 week, any other its
/// own duration (90 min 1.5h, 1440 1 day, 45 min).
fn window_name(minutes: Option<u64>) -> Option<String> {
    let m = minutes.filter(|&m| m > 0 && m <= 10_000_000)?;
    Some(match m {
        300 => "5h".into(),
        10080 => "week".into(),
        m if m % 1440 == 0 => format!("{} day{}", m / 1440, if m == 1440 { "" } else { "s" }),
        m if m >= 60 && m * 10 % 60 == 0 => {
            let hours = format!("{:.1}", m as f64 / 60.0);
            format!("{}h", hours.trim_end_matches('0').trim_end_matches('.'))
        }
        m => format!("{m} min"),
    })
}

/// `-?[0-9]{1,12}(\.[0-9]{1,6})?`
fn balance(s: &str) -> bool {
    let s = s.strip_prefix('-').unwrap_or(s);
    let (whole, frac) = match s.split_once('.') {
        Some((w, f)) => (w, Some(f)),
        None => (s, None),
    };
    let digits =
        |t: &str, max| (1..=max).contains(&t.len()) && t.bytes().all(|c| c.is_ascii_digit());
    digits(whole, 12) && frac.is_none_or(|f| digits(f, 6))
}

/// The plan fields of an account/rateLimits/read result: the primary and
/// secondary windows named by length, the plan type and the credits.
fn codex_plan(result: &Value) -> Option<Line> {
    let limits = result.get("rateLimits").filter(|l| l.is_object())?;
    let mut windows: Vec<Value> = Vec::new();
    for key in ["primary", "secondary"] {
        let Some(w) = limits.get(key).filter(|w| w.is_object()) else {
            continue;
        };
        let name = window_name(w.get("windowDurationMins").and_then(Value::as_u64));
        let used = count(w.get("usedPercent"), PERCENT_LIMIT);
        if let (Some(name), Some(used)) = (name, used) {
            if !windows.iter().any(|x| x["w"] == name.as_str()) {
                windows.push(window(&name, used, epoch(w.get("resetsAt"))));
            }
        }
    }
    // A name or credits alone would replace the stored windows.
    if windows.is_empty() {
        return None;
    }
    let mut out = Line::new();
    out.insert("plan".into(), windows.into());
    if let Some(name) = printable(limits.get("planType"), 32) {
        out.insert("plan_name".into(), name.into());
    }
    if let Some(credits) = limits.get("credits").filter(|c| c.is_object()) {
        let mut kept = Line::new();
        if let Some(u) = credits.get("unlimited").and_then(Value::as_bool) {
            kept.insert("unlimited".into(), u.into());
        }
        if let Some(b) = credits
            .get("balance")
            .and_then(Value::as_str)
            .filter(|b| balance(b))
        {
            kept.insert("balance".into(), b.into());
        }
        if !kept.is_empty() {
            out.insert("credits".into(), kept.into());
        }
    }
    // The reset credits the account has earned (Codex's availableCount, an
    // i64), and ordinary usage only when it is not allowed.
    let earned = result
        .pointer("/rateLimitResetCredits/availableCount")
        .and_then(Value::as_u64);
    if let Some(n) = earned.filter(|&n| n > 0 && n <= i64::MAX as u64) {
        out.insert("reset_credits".into(), n.into());
    }
    if result.get("ordinaryUsageAllowed") == Some(&Value::Bool(false)) {
        out.insert("usage_allowed".into(), false.into());
    }
    Some(out)
}

/// Random bytes for the WebSocket key and masks; the protocol needs them
/// unpredictable to intermediaries, and there are none here.
fn random<const N: usize>() -> [u8; N] {
    let mut out = [0u8; N];
    // SAFETY: out has N bytes.
    // The system call itself: the static musl build has no getrandom(3).
    unsafe { libc::syscall(libc::SYS_getrandom, out.as_mut_ptr(), N, 0) };
    out
}

fn base64(data: &[u8]) -> String {
    const ABC: &[u8] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::new();
    for chunk in data.chunks(3) {
        let n = chunk
            .iter()
            .enumerate()
            .fold(0u32, |n, (i, &b)| n | u32::from(b) << (16 - 8 * i));
        for i in 0..4 {
            out.push(if i <= chunk.len() {
                ABC[(n >> (18 - 6 * i) & 63) as usize] as char
            } else {
                '='
            });
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn windows() {
        let name = |m| window_name(Some(m));
        assert_eq!(name(300).as_deref(), Some("5h"));
        assert_eq!(name(10080).as_deref(), Some("week"));
        assert_eq!(name(1440).as_deref(), Some("1 day"));
        assert_eq!(name(2880).as_deref(), Some("2 days"));
        assert_eq!(name(90).as_deref(), Some("1.5h"));
        assert_eq!(name(120).as_deref(), Some("2h"));
        assert_eq!(name(45).as_deref(), Some("45 min"));
        assert_eq!(name(0), None);
    }

    #[test]
    fn values() {
        assert!(balance("12.5") && balance("-3") && !balance("1.") && !balance("1234567890123"));
        assert!(error_code("usageLimitExceeded") && !error_code("Bad") && !error_code(""));
        let init = |ua: &str| json!({ "userAgent": ua });
        assert_eq!(
            version(&init("codex-tui/0.166.0 (Linux)")).as_deref(),
            Some("0.166.0")
        );
        assert_eq!(
            version(&init("codex/1.2.3-beta.1")).as_deref(),
            Some("1.2.3-beta.1")
        );
        assert_eq!(version(&init("codex/1.2")), None);
        assert_eq!(version(&init("1.2.3")), None);
        assert_eq!(base64(b"ab"), "YWI=");
        assert_eq!(base64(b"abc"), "YWJj");
        assert_eq!(base64(b"a"), "YQ==");
    }

    #[test]
    fn thread_states() {
        let state = |status: Value| {
            let thread = json!({"model": "gpt", "reasoningEffort": "high", "status": status});
            let kind = thread["status"]["type"].as_str().unwrap().to_owned();
            thread_values(&thread, &kind, &json!({})).map(|t| t.state)
        };
        assert_eq!(state(json!({"type": "idle"})), Some("idle"));
        assert_eq!(
            state(json!({"type": "active", "activeFlags": []})),
            Some("working")
        );
        assert_eq!(
            state(json!({"type": "active", "activeFlags": ["waitingOnApproval"]})),
            Some("waiting_permission")
        );
        assert_eq!(
            state(json!({"type": "active", "activeFlags": ["waitingOnUserInput"]})),
            Some("waiting_input")
        );
        let unknown =
            json!({"model": "gpt", "reasoningEffort": "custom", "status": {"type": "idle"}});
        let incomplete = thread_values(&unknown, "idle", &json!({})).unwrap();
        assert_eq!(incomplete.state, "idle");
        assert_eq!(incomplete.selection.get("selection_read"), Some(&json!(true)));
        assert!(!incomplete.selection.contains_key("effort"));
        assert!(!incomplete.selection.contains_key("effort_kind"));
        let null = json!({"model": "gpt", "reasoningEffort": null, "status": {"type": "idle"}});
        let complete = thread_values(&null, "idle", &json!({})).unwrap();
        assert_eq!(complete.selection.get("effort_kind"), Some(&json!("default")));
        assert!(thread_values(&null, "systemError", &json!({})).is_none());
    }

    #[test]
    fn reset_credits_and_usage_allowed() {
        let plan = |extra: Value| {
            let mut r =
                json!({"rateLimits": {"primary": {"usedPercent": 5, "windowDurationMins": 300}}});
            r.as_object_mut()
                .unwrap()
                .extend(extra.as_object().unwrap().clone());
            let out = codex_plan(&r).unwrap();
            (
                out.get("reset_credits").cloned(),
                out.get("usage_allowed").cloned(),
            )
        };
        let count = |n: Value| plan(json!({"rateLimitResetCredits": {"availableCount": n}})).0;
        assert_eq!(count(json!(2)), Some(json!(2)));
        assert_eq!(count(json!(i64::MAX)), Some(json!(i64::MAX)));
        for none in [
            json!(0),
            json!(-1),
            json!(1.5),
            json!("2"),
            json!(true),
            json!(u64::MAX),
        ] {
            assert_eq!(count(none), None);
        }
        assert_eq!(
            plan(json!({"ordinaryUsageAllowed": false})).1,
            Some(json!(false))
        );
        assert_eq!(plan(json!({"ordinaryUsageAllowed": true})).1, None);
        assert_eq!(plan(json!({"ordinaryUsageAllowed": null})).1, None);
    }

    #[test]
    fn hooks() {
        let rec = |raw: &str| record(&Payload::parse(raw.as_bytes()).unwrap(), "t", 1);
        let s = "0F8FAD5B-D9CB-469F-A165-70867728950E";
        let stop = rec(&format!(
            r#"{{"hook_event_name":"Stop","session_id":"{s}","turn_id":"{}","model":"gpt"}}"#,
            s.to_lowercase()
        ))
        .unwrap();
        assert_eq!(stop["session_id"], s.to_lowercase());
        assert_eq!(
            (stop["state"].as_str(), stop["model"].as_str()),
            (Some("idle"), Some("gpt"))
        );
        assert!(rec(r#"{"hook_event_name":"PostModelRequest","agent_id":"a"}"#).is_none());
        let pr = rec(r#"{"hook_event_name":"PostModelRequest","status":"failed","token_usage":{"total_tokens":5}}"#).unwrap();
        assert_eq!(
            (pr["state"].as_str(), pr["ctx_used"].as_u64()),
            (Some("failed"), Some(5))
        );
    }
}
