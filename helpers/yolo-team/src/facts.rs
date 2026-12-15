//! `yolo-team facts --hook AGENT`: the team file reminder for a manager's or
//! coordinator's prompt.
//!
//! The managed launch names a selector file in `YOLOCTL_TEAM_SELECTOR` with
//! the box, its project root as the box sees it, its role and its agent
//! adapter. Any other role, another adapter or no selector ends the call
//! before the event, the project or any memory is read. Otherwise the reader
//! stats `.yolo-team/TEAM.md`, `DIRECTIVES.md` and `STANDING.md` under that
//! root, in that order, without following links, and hashes only a file
//! whose status changed since this conversation last saw it. A file whose
//! bytes differ from the ones last delivered is named in the reminder.
//!
//! Claude, Codex and agy run this as their own command hook; their memory is
//! one private file per conversation under `$HOME/.yoloctl-team-facts`, and
//! it advances only after the reminder was written and flushed. The OpenCode
//! and Pi shims keep the memory themselves and exchange it as JSON.
//!
//! The hook writes one diagnostic only: a reset that cannot remove its
//! record names the memory folder. Every other failure is only its status.

use crate::storage::Folder;
use anyhow::{Context, Result, anyhow, bail};
use rustix::fs::{Mode, OFlags};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::ffi::OsString;
use std::io::{BufRead, Read, Write};
use std::os::unix::fs::DirBuilderExt;
use std::path::{Path, PathBuf};
use std::process::ExitCode;

/// The launch environment variable naming the selector file.
pub const SELECTOR: &str = "YOLOCTL_TEAM_SELECTOR";
const TEAM: &str = ".yolo-team";
/// The files the reminder covers, in reminder order.
const FILES: [&str; 3] = ["TEAM.md", "DIRECTIVES.md", "STANDING.md"];
/// The roles that get the reminder, as the launch writes them.
const ROLES: [&str; 2] = ["manager", "coordinator"];
/// The native memory directory under the box user's home.
const MEMORY_DIRECTORY: &str = ".yoloctl-team-facts";
const MEMORY_FORMAT: &str = "yolo-team-facts-memory/1";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Agent {
    Claude,
    Codex,
    OpenCode,
    Pi,
    Agy,
}

impl Agent {
    fn parse(name: &str) -> Option<Self> {
        Some(match name {
            "claude" => Self::Claude,
            "codex" => Self::Codex,
            "opencode" => Self::OpenCode,
            "pi" => Self::Pi,
            "agy" => Self::Agy,
            _ => return None,
        })
    }

    fn name(self) -> &'static str {
        match self {
            Self::Claude => "claude",
            Self::Codex => "codex",
            Self::OpenCode => "opencode",
            Self::Pi => "pi",
            Self::Agy => "agy",
        }
    }

    // Claude, Codex and agy run the reader as their own hook and it keeps
    // their memory; the OpenCode and Pi shims keep their own.
    fn native(self) -> bool {
        matches!(self, Self::Claude | Self::Codex | Self::Agy)
    }

    /// The agent's conversation ID in the form its profile declares, or
    /// `None`: an invalid ID counts as missing, so it never reuses, advances
    /// or clears a record. UUIDs are compared in lower case, as the observers
    /// record them.
    fn conversation(self, id: &str) -> Option<String> {
        let valid = match self {
            Self::OpenCode => opencode_session(id),
            _ => uuid(&id.to_ascii_lowercase()),
        };
        valid.then(|| match self {
            Self::OpenCode => id.to_owned(),
            _ => id.to_ascii_lowercase(),
        })
    }
}

// agentprofile's uuid format: lower-case 8-4-4-4-12 hexadecimal.
fn uuid(id: &str) -> bool {
    let bytes = id.as_bytes();
    bytes.len() == 36
        && bytes.iter().enumerate().all(|(index, &byte)| match index {
            8 | 13 | 18 | 23 => byte == b'-',
            _ => byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte),
        })
}

// agentprofile's opencode_session format: ses_, 12 lower-case hexadecimal
// digits, then 14 ASCII letters or digits.
fn opencode_session(id: &str) -> bool {
    id.strip_prefix("ses_").is_some_and(|rest| {
        rest.len() == 26
            && rest.bytes().enumerate().all(|(index, byte)| match index {
                0..12 => byte.is_ascii_digit() || (b'a'..=b'f').contains(&byte),
                _ => byte.is_ascii_alphanumeric(),
            })
    })
}

#[derive(Debug, PartialEq, Eq)]
pub struct Request {
    pub agent: Agent,
}

/// The arguments after `facts`, or `None` when they are not exactly one hook.
pub fn parse(args: &[OsString]) -> Option<Request> {
    let args: Vec<&str> = args.iter().map(|arg| arg.to_str()).collect::<Option<_>>()?;
    let agent = match args.as_slice() {
        ["--hook", name] => name,
        [flag] => flag.strip_prefix("--hook=")?,
        _ => return None,
    };
    Some(Request {
        agent: Agent::parse(agent)?,
    })
}

/// A reset whose record could not be removed: the next prompt would not list
/// the team files again, so this one failure is shown.
#[derive(Debug)]
struct ResetFailed {
    directory: PathBuf,
    /// The system's error text.
    cause: String,
}

impl std::fmt::Display for ResetFailed {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            f,
            "Could not reset the team file reminder in {dir} ({cause}). \
             For a read-only filesystem, save work in all boxes, then run \
             yoloctl space stop SPACE and yoloctl space start SPACE on the host \
             for this space. \
             For a folder you own without write permission, run \
             chmod 700 {dir} in this box. Then resume this conversation.",
            dir = self.directory.display(),
            cause = self.cause
        )
    }
}

/// The system error under a storage failure, if it carries one.
fn errno(err: &anyhow::Error) -> Option<rustix::io::Errno> {
    err.root_cause()
        .downcast_ref::<rustix::io::Errno>()
        .copied()
}

impl std::error::Error for ResetFailed {}

/// The `facts` command: success, or a failure status. Its arguments, input
/// and memory are never echoed; only a failed reset writes a line: here,
/// for agy, on stderr; Claude and Codex get it as their warning instead.
pub fn main(args: &[OsString]) -> ExitCode {
    let Some(request) = parse(args) else {
        return ExitCode::FAILURE;
    };
    let result = run(
        &request,
        &Environment::current(),
        &mut std::io::stdin().lock(),
        &mut std::io::stdout().lock(),
    );
    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            if let Some(reset) = err.downcast_ref::<ResetFailed>() {
                eprintln!("{reset}");
            }
            ExitCode::FAILURE
        }
    }
}

/// What the managed launch selected for this agent process.
#[derive(Debug, Deserialize)]
struct Selector {
    #[serde(rename = "box")]
    name: String,
    root: PathBuf,
    role: String,
    adapter: String,
}

impl Selector {
    /// The selector, or `None` when its file is absent.
    fn load(path: &Path) -> Result<Option<Self>> {
        let parent = path
            .parent()
            .filter(|_| path.is_absolute())
            .with_context(|| format!("{SELECTOR} needs an absolute file path"))?;
        let leaf = path
            .file_name()
            .and_then(|name| name.to_str())
            .context("the selector needs a UTF-8 file name")?;
        let directory = match Folder::open(parent) {
            Ok(directory) => directory,
            Err(_) if !parent.exists() => return Ok(None),
            Err(err) => return Err(err),
        };
        let Some(bytes) = directory.read(leaf)? else {
            return Ok(None);
        };
        // The parser's message could quote the file; it is not repeated.
        let selector: Self = serde_json::from_slice(&bytes)
            .map_err(|_| anyhow!("selector {} is not valid", path.display()))?;
        if !valid_box_name(&selector.name) || !selector.root.is_absolute() {
            bail!("selector {} is not valid", path.display());
        }
        Ok(Some(selector))
    }
}

// The name syntax accepted by layout.ValidateName.
fn valid_box_name(name: &str) -> bool {
    let mut bytes = name.bytes();
    (2..=63).contains(&name.len())
        && bytes.next().is_some_and(|b| b.is_ascii_alphanumeric())
        && bytes.all(|b| b.is_ascii_alphanumeric() || matches!(b, b'_' | b'-' | b'.'))
}

/// The file status fields that a change to its bytes moves. Access time is
/// left out: the reader's own read can change it.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
struct Status {
    dev: u64,
    ino: u64,
    size: i64,
    mtime: i64,
    mtime_ns: i64,
    ctime: i64,
    ctime_ns: i64,
}

impl Status {
    #[allow(clippy::unnecessary_cast)]
    fn of(stat: &rustix::fs::Stat) -> Self {
        Self {
            dev: stat.st_dev as u64,
            ino: stat.st_ino as u64,
            size: stat.st_size as i64,
            mtime: stat.st_mtime as i64,
            mtime_ns: stat.st_mtime_nsec as i64,
            ctime: stat.st_ctime as i64,
            ctime_ns: stat.st_ctime_nsec as i64,
        }
    }

    fn regular(stat: &rustix::fs::Stat) -> bool {
        rustix::fs::FileType::from_raw_mode(stat.st_mode) == rustix::fs::FileType::RegularFile
    }
}

/// One file as last delivered into a conversation: the digest of its bytes
/// and the status at which those bytes were last confirmed.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
struct Seen {
    status: Status,
    sha256: String,
}

/// One conversation's memory. The key binds it to the box, the launch root,
/// the adapter and the conversation, so it is never applied to another.
#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
struct Memory {
    format: String,
    key: String,
    #[serde(default)]
    files: BTreeMap<String, Seen>,
    /// agy only: the agy process (pid and start time) last observed.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    process: Option<String>,
    /// agy only: the line of the newest transcript CHECKPOINT last observed.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    checkpoint: Option<u64>,
}

impl Memory {
    fn empty(key: &str) -> Self {
        Self {
            format: MEMORY_FORMAT.to_owned(),
            key: key.to_owned(),
            files: BTreeMap::new(),
            process: None,
            checkpoint: None,
        }
    }

    /// A stored record, accepted only in this format and for this key.
    fn accept(value: serde_json::Value, key: &str) -> Option<Self> {
        let memory: Self = serde_json::from_value(value).ok()?;
        (memory.format == MEMORY_FORMAT && memory.key == key).then_some(memory)
    }
}

fn memory_key(selector: &Selector, conversation: &str) -> String {
    let mut key = Sha256::new();
    for part in [
        MEMORY_FORMAT.as_bytes(),
        selector.name.as_bytes(),
        selector.root.as_os_str().as_encoded_bytes(),
        selector.adapter.as_bytes(),
        conversation.as_bytes(),
    ] {
        key.update((part.len() as u64).to_be_bytes());
        key.update(part);
    }
    hex(&key.finalize())
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

/// Access to the three files, separate so tests can count it.
trait Files {
    /// The entry's status without following links; `None` when absent, an
    /// error when it cannot be inspected.
    fn status(&self, name: &str) -> Result<Option<rustix::fs::Stat>>;
    /// A regular file's bytes with the status of the opened file.
    fn read(&self, name: &str) -> Result<Option<(rustix::fs::Stat, Vec<u8>)>>;
}

/// The project's `.yolo-team`, or nothing when the folder cannot be opened.
struct Project(Option<Folder>);

impl Project {
    fn open(root: &Path) -> Self {
        Self(
            Folder::open(root)
                .ok()
                .and_then(|root| root.folder(TEAM).ok().flatten()),
        )
    }
}

impl Files for Project {
    fn status(&self, name: &str) -> Result<Option<rustix::fs::Stat>> {
        match &self.0 {
            Some(folder) => folder.stat(name),
            None => Ok(None),
        }
    }

    fn read(&self, name: &str) -> Result<Option<(rustix::fs::Stat, Vec<u8>)>> {
        match &self.0 {
            Some(folder) => Ok(folder
                .read(name)?
                .map(|document| (document.stat, document.to_vec()))),
            None => Ok(None),
        }
    }
}

/// Compares the three files with `memory` and returns the files due, in
/// order, and the memory to keep once they are delivered.
///
/// A file whose status matches is not read. A changed status reads and
/// hashes only that file: the same bytes update the status alone, other
/// bytes make it due. A missing or unreadable file, a link or any other
/// non-regular entry is skipped and keeps its last delivered record.
fn observe(files: &dyn Files, memory: &Memory) -> (Vec<&'static str>, Memory) {
    let mut next = memory.clone();
    let mut due = Vec::new();
    for name in FILES {
        let status = match files.status(name) {
            Ok(Some(stat)) if Status::regular(&stat) => Status::of(&stat),
            _ => continue,
        };
        let previous = memory.files.get(name);
        if previous.is_some_and(|seen| seen.status == status) {
            continue;
        }
        let (status, digest) = match files.read(name) {
            Ok(Some((stat, bytes))) => (Status::of(&stat), hex(&Sha256::digest(bytes))),
            _ => continue,
        };
        if previous.is_none_or(|seen| seen.sha256 != digest) {
            due.push(name);
        }
        next.files.insert(
            name.to_owned(),
            Seen {
                status,
                sha256: digest,
            },
        );
    }
    (due, next)
}

/// The approved reminder for the files due, or nothing.
fn reminder(due: &[&str]) -> String {
    if due.is_empty() {
        return String::new();
    }
    let mut text = String::from(
        "<reminder source=\"yolo-team\">\nTeam files changed since you last read them:\n",
    );
    for name in due {
        text.push_str(&format!("- {TEAM}/{name}\n"));
    }
    text.push_str("Read each one before your next action.\n</reminder>");
    text
}

// A hook command may run under a shell that agy started for it.
const SHELLS: &[&str] = &["sh", "bash", "dash", "ash", "zsh", "busybox"];

/// The agy process running this hook, as pid and start time. A restart, and
/// so a resumed conversation, changes it.
fn agent_process() -> Option<String> {
    let mut pid = std::os::unix::process::parent_id();
    loop {
        let stat = std::fs::read_to_string(format!("/proc/{pid}/stat")).ok()?;
        // The command name is in parentheses and may contain them itself.
        let (head, rest) = stat.rsplit_once(") ")?;
        let (_, name) = head.split_once(" (")?;
        // rest starts at field 3: the parent is field 4, the start time field 22.
        let fields: Vec<&str> = rest.split(' ').collect();
        let parent: u32 = fields.get(1)?.parse().ok()?;
        let start = fields.get(19)?;
        if SHELLS.contains(&name) && parent > 1 {
            pid = parent;
            continue;
        }
        return Some(format!("{pid}:{start}"));
    }
}

/// What agy's transcript says about compaction.
#[derive(Debug, PartialEq, Eq)]
enum Transcript {
    /// No file at the path: a new conversation, or one briefly unavailable.
    Missing,
    /// Unreadable, a link or not a regular file: no signal.
    Unavailable,
    /// The line of the newest compaction step, 0 before the first.
    Checkpoint(u64),
}

impl Transcript {
    /// The checkpoint to observe: a missing transcript sets the baseline of a
    /// conversation that has none and otherwise keeps the one observed.
    fn signal(self, memory: &Memory) -> Option<u64> {
        match self {
            Self::Missing => memory.checkpoint.is_none().then_some(0),
            Self::Unavailable => None,
            Self::Checkpoint(line) => Some(line),
        }
    }
}

/// Reads agy's transcript, streamed, without following a link or waiting on
/// a special file. agy sends no compaction event; a compaction appends a
/// CHECKPOINT step.
fn transcript(transcript: &str, home: Option<&Path>) -> Transcript {
    let path = match (transcript.strip_prefix("~/"), home) {
        (Some(rest), Some(home)) => home.join(rest),
        (Some(_), None) => return Transcript::Unavailable,
        (None, _) => PathBuf::from(transcript),
    };
    if !path.is_absolute() {
        return Transcript::Unavailable;
    }
    let flags = OFlags::RDONLY | OFlags::NOFOLLOW | OFlags::NONBLOCK | OFlags::CLOEXEC;
    let file: std::fs::File = match rustix::fs::open(&path, flags, Mode::empty()) {
        Ok(fd) => fd.into(),
        Err(rustix::io::Errno::NOENT) => return Transcript::Missing,
        Err(_) => return Transcript::Unavailable,
    };
    if !rustix::fs::fstat(&file).is_ok_and(|stat| Status::regular(&stat)) {
        return Transcript::Unavailable;
    }
    let mut last = 0;
    for (index, line) in std::io::BufReader::new(file).split(b'\n').enumerate() {
        let Ok(line) = line else {
            return Transcript::Unavailable;
        };
        let marked = line.windows(10).any(|window| window == b"CHECKPOINT")
            && serde_json::from_slice::<serde_json::Value>(&line)
                .ok()
                .is_some_and(|step| {
                    step.get("type").and_then(|t| t.as_str()) == Some("CHECKPOINT")
                });
        if marked {
            last = index as u64 + 1;
        }
    }
    Transcript::Checkpoint(last)
}

/// Applies agy's observed reset signals to its memory and reports a reset. A
/// signal that cannot be read keeps its last value and never counts as a
/// reset; the first observation only sets the baseline.
fn agy_signals(memory: &mut Memory, process: Option<String>, checkpoint: Option<u64>) -> bool {
    let restarted = matches!((&memory.process, &process), (Some(old), Some(new)) if old != new);
    let compacted = matches!((memory.checkpoint, checkpoint), (Some(old), Some(new)) if old != new);
    if restarted || compacted {
        memory.files.clear();
    }
    if process.is_some() {
        memory.process = process;
    }
    if checkpoint.is_some() {
        memory.checkpoint = checkpoint;
    }
    restarted || compacted
}

/// The native memory of one conversation, in a box-private directory.
struct Cursor {
    folder: Folder,
    name: String,
}

impl Cursor {
    fn open(home: &Path, key: &str) -> Result<Self> {
        let directory = home.join(MEMORY_DIRECTORY);
        std::fs::DirBuilder::new()
            .mode(0o700)
            .create(&directory)
            .or_else(|err| match err.kind() {
                std::io::ErrorKind::AlreadyExists => Ok(()),
                _ => Err(err),
            })
            .with_context(|| format!("create {}", directory.display()))?;
        Ok(Self {
            folder: Folder::open(&directory)?,
            name: format!("{key}.json"),
        })
    }

    /// The stored memory; an unreadable or foreign record counts as none.
    fn read(&self, key: &str) -> Memory {
        self.folder
            .read(&self.name)
            .ok()
            .flatten()
            .and_then(|document| serde_json::from_slice(&document).ok())
            .and_then(|value| Memory::accept(value, key))
            .unwrap_or_else(|| Memory::empty(key))
    }

    fn write(&self, memory: &Memory) -> Result<()> {
        let mut contents = serde_json::to_vec(memory)?;
        contents.push(b'\n');
        self.folder.replace(
            &self.name,
            &contents,
            Some(rustix::fs::Mode::from_bits_truncate(0o600)),
        )
    }

    /// Removes this conversation's record and writes nothing, so a reset
    /// also works on a full disk. A missing folder holds no record.
    fn clear(home: &Path, key: &str) -> Result<()> {
        let directory = home.join(MEMORY_DIRECTORY);
        let failed = |err: anyhow::Error| -> anyhow::Error {
            let cause = match errno(&err) {
                Some(errno) => std::io::Error::from(errno).to_string(),
                None => format!("{:#}", err.root_cause()),
            };
            ResetFailed {
                directory: directory.clone(),
                cause,
            }
            .into()
        };
        let folder = match Folder::open(&directory) {
            Ok(folder) => folder,
            Err(err) if errno(&err) == Some(rustix::io::Errno::NOENT) => return Ok(()),
            Err(err) => return Err(failed(err)),
        };
        folder.remove(&format!("{key}.json")).map_err(failed)
    }
}

/// The process environment the reader consults.
pub struct Environment {
    pub selector: Option<OsString>,
    pub home: Option<PathBuf>,
}

impl Environment {
    pub fn current() -> Self {
        Self {
            selector: std::env::var_os(SELECTOR).filter(|value| !value.is_empty()),
            home: std::env::var_os("HOME")
                .map(PathBuf::from)
                .filter(|path| path.is_absolute()),
        }
    }
}

/// Runs one hook call. The reminder is written and flushed before the memory
/// advances; a memory failure after that never fails the hook, because the
/// agent already has the reminder. A reset that cannot be recorded fails.
fn run(
    request: &Request,
    env: &Environment,
    input: &mut dyn Read,
    output: &mut dyn Write,
) -> Result<()> {
    let Some(path) = &env.selector else {
        return Ok(());
    };
    let Some(selector) = Selector::load(Path::new(path))? else {
        return Ok(());
    };
    let agent = request.agent;
    if selector.adapter != agent.name() || !ROLES.contains(&selector.role.as_str()) {
        return Ok(());
    }

    let mut payload = Vec::new();
    input.read_to_end(&mut payload)?;
    let payload: serde_json::Value =
        serde_json::from_slice(&payload).map_err(|_| anyhow!("hook input is not JSON"))?;
    let field = |name: &str| payload.get(name).and_then(|v| v.as_str());

    if !agent.native() {
        // The shim's exchange: {"session", "memory"} in, {"memory", "text"} out.
        let session = field("session").and_then(|id| agent.conversation(id));
        let key = session.map(|session| memory_key(&selector, &session));
        let memory = key
            .as_deref()
            .and_then(|key| {
                payload
                    .get("memory")
                    .cloned()
                    .and_then(|value| Memory::accept(value, key))
            })
            .unwrap_or_else(|| Memory::empty(key.as_deref().unwrap_or_default()));
        let (due, next) = observe(&Project::open(&selector.root), &memory);
        // Without a session no record is returned, so none is reused.
        let reply = serde_json::json!({
            "memory": if key.is_some() { serde_json::to_value(&next)? } else { serde_json::Value::Null },
            "text": reminder(&due),
        });
        writeln!(output, "{reply}")?;
        output.flush()?;
        return Ok(());
    }

    let (event, conversation) = match agent {
        Agent::Agy => (field("hookEventName"), field("conversationId")),
        _ => (field("hook_event_name"), field("session_id")),
    };
    let submit = match (agent, event) {
        // Start, resume, clear and compaction: the next prompt lists all files.
        (_, Some("SessionStart")) => false,
        (Agent::Claude | Agent::Codex, Some("UserPromptSubmit")) => true,
        // Only an explicit first model call of a turn, checked before any
        // read: agy runs this hook again between tool steps.
        (Agent::Agy, Some("PreInvocation")) => {
            if payload.get("invocationNum").and_then(|v| v.as_u64()) != Some(0) {
                return Ok(());
            }
            true
        }
        _ => return Ok(()),
    };
    // A missing or invalid conversation never reuses, advances or clears a
    // record.
    let key = conversation
        .and_then(|id| agent.conversation(id))
        .map(|conversation| memory_key(&selector, &conversation));
    let clear = || match (&key, &env.home) {
        (Some(key), Some(home)) => Cursor::clear(home, key),
        _ => Ok(()),
    };
    if !submit {
        // A prompt without a record lists every file. Claude and Codex show
        // a failed reset to the person as a warning, outside the model's
        // context.
        return match clear() {
            Err(err) if agent != Agent::Agy && err.is::<ResetFailed>() => {
                let warning = serde_json::json!({"systemMessage": err.to_string()});
                writeln!(output, "{warning}")?;
                output.flush()?;
                Ok(())
            }
            result => result,
        };
    }
    // An unavailable memory lists every file again on each prompt.
    let cursor = match (&key, &env.home) {
        (Some(key), Some(home)) => Cursor::open(home, key).ok(),
        _ => None,
    };
    let stored_key = key.clone().unwrap_or_default();
    let stored = cursor.as_ref().map(|cursor| cursor.read(&stored_key));
    let mut memory = stored.clone().unwrap_or_else(|| Memory::empty(&stored_key));
    if agent == Agent::Agy {
        let checkpoint = field("transcriptPath")
            .filter(|path| !path.is_empty())
            .and_then(|path| transcript(path, env.home.as_deref()).signal(&memory));
        // An observed reset is recorded before the output, as a SessionStart
        // is: the evidence for it may be gone by the next prompt.
        if agy_signals(&mut memory, agent_process(), checkpoint) {
            clear()?;
        }
    }
    let (due, next) = observe(&Project::open(&selector.root), &memory);
    if !due.is_empty() {
        let text = reminder(&due);
        let event = match agent {
            Agent::Agy => serde_json::json!({
                "injectSteps": [{"systemMessage": {"systemMessage": text}}],
            }),
            _ => serde_json::json!({
                "hookSpecificOutput": {
                    "hookEventName": "UserPromptSubmit",
                    "additionalContext": text,
                },
            }),
        };
        writeln!(output, "{event}")?;
        output.flush()?;
    }
    // A failed save after a flushed reminder still counts as delivered.
    if let Some(cursor) = cursor
        && stored.as_ref() != Some(&next)
    {
        let _ = cursor.write(&next);
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::RefCell;

    /// The real project with every stat and read counted.
    struct Counted {
        project: Project,
        stats: RefCell<Vec<&'static str>>,
        reads: RefCell<Vec<&'static str>>,
    }

    impl Counted {
        fn new(root: &Path) -> Self {
            Self {
                project: Project::open(root),
                stats: RefCell::default(),
                reads: RefCell::default(),
            }
        }

        fn counts(&self) -> (usize, usize) {
            (self.stats.borrow().len(), self.reads.borrow().len())
        }
    }

    fn known(name: &str) -> &'static str {
        FILES.into_iter().find(|file| *file == name).unwrap()
    }

    impl Files for Counted {
        fn status(&self, name: &str) -> Result<Option<rustix::fs::Stat>> {
            self.stats.borrow_mut().push(known(name));
            self.project.status(name)
        }

        fn read(&self, name: &str) -> Result<Option<(rustix::fs::Stat, Vec<u8>)>> {
            self.reads.borrow_mut().push(known(name));
            self.project.read(name)
        }
    }

    fn project(files: &[(&str, &str)]) -> tempfile::TempDir {
        let root = tempfile::tempdir().unwrap();
        std::fs::create_dir(root.path().join(TEAM)).unwrap();
        for (name, text) in files {
            std::fs::write(root.path().join(TEAM).join(name), text).unwrap();
        }
        root
    }

    #[test]
    fn the_reminder_is_the_approved_text() {
        assert_eq!(
            reminder(&["DIRECTIVES.md"]),
            "<reminder source=\"yolo-team\">\n\
             Team files changed since you last read them:\n\
             - .yolo-team/DIRECTIVES.md\n\
             Read each one before your next action.\n\
             </reminder>"
        );
        assert_eq!(
            reminder(&FILES),
            "<reminder source=\"yolo-team\">\n\
             Team files changed since you last read them:\n\
             - .yolo-team/TEAM.md\n\
             - .yolo-team/DIRECTIVES.md\n\
             - .yolo-team/STANDING.md\n\
             Read each one before your next action.\n\
             </reminder>"
        );
        assert_eq!(reminder(&[]), "");
    }

    #[test]
    fn unchanged_files_cost_three_stats_and_no_reads() {
        let root = project(&[
            ("TEAM.md", "t"),
            ("DIRECTIVES.md", "d"),
            ("STANDING.md", "s"),
        ]);
        let files = Counted::new(root.path());
        let (due, mut memory) = observe(&files, &Memory::empty("k"));
        assert_eq!(due, FILES);
        assert_eq!(files.counts(), (3, 3));
        for _ in 0..20 {
            let (due, next) = observe(&files, &memory);
            assert!(due.is_empty());
            assert_eq!(next, memory);
            memory = next;
        }
        assert_eq!(files.counts(), (3 + 60, 3));
    }

    #[test]
    fn a_touch_updates_the_status_without_a_reminder_or_a_later_read() {
        let root = project(&[("TEAM.md", "t"), ("DIRECTIVES.md", "d")]);
        let files = Counted::new(root.path());
        let (_, memory) = observe(&files, &Memory::empty("k"));
        let path = root.path().join(TEAM).join("DIRECTIVES.md");
        let later = std::time::SystemTime::now() + std::time::Duration::from_secs(5);
        std::fs::File::options()
            .write(true)
            .open(&path)
            .unwrap()
            .set_modified(later)
            .unwrap();
        let (due, touched) = observe(&files, &memory);
        assert!(due.is_empty());
        assert_ne!(touched, memory);
        assert_eq!(
            touched.files["DIRECTIVES.md"].sha256,
            memory.files["DIRECTIVES.md"].sha256
        );
        assert_eq!(
            files.reads.borrow().as_slice(),
            ["TEAM.md", "DIRECTIVES.md", "DIRECTIVES.md"]
        );
        let (due, again) = observe(&files, &touched);
        assert!(due.is_empty());
        assert_eq!(again, touched);
        assert_eq!(files.reads.borrow().len(), 3);
    }

    #[test]
    fn changed_files_are_listed_in_reminder_order() {
        let root = project(&[
            ("TEAM.md", "t"),
            ("DIRECTIVES.md", "d"),
            ("STANDING.md", "s"),
        ]);
        let files = Counted::new(root.path());
        let (_, memory) = observe(&files, &Memory::empty("k"));
        let team = root.path().join(TEAM);
        std::fs::write(team.join("STANDING.md"), "s2").unwrap();
        std::fs::write(team.join("TEAM.md"), "t2").unwrap();
        let (due, next) = observe(&files, &memory);
        assert_eq!(due, ["TEAM.md", "STANDING.md"]);
        assert_eq!(files.reads.borrow()[3..], ["TEAM.md", "STANDING.md"]);
        // A failed delivery keeps the old memory, so the change stays due.
        assert_eq!(observe(&files, &memory).0, ["TEAM.md", "STANDING.md"]);
        assert!(observe(&files, &next).0.is_empty());
    }

    #[test]
    fn missing_and_special_entries_are_skipped_and_keep_their_record() {
        let root = project(&[("TEAM.md", "t")]);
        let team = root.path().join(TEAM);
        std::os::unix::fs::symlink(team.join("TEAM.md"), team.join("DIRECTIVES.md")).unwrap();
        rustix::fs::mknodat(
            rustix::fs::CWD,
            team.join("STANDING.md"),
            rustix::fs::FileType::Fifo,
            rustix::fs::Mode::from_bits_truncate(0o600),
            0,
        )
        .unwrap();
        let files = Counted::new(root.path());
        let (due, memory) = observe(&files, &Memory::empty("k"));
        assert_eq!(due, ["TEAM.md"]);
        assert_eq!(files.reads.borrow().as_slice(), ["TEAM.md"]);
        // Removing a delivered file keeps its record and asks for nothing.
        std::fs::remove_file(team.join("TEAM.md")).unwrap();
        let (due, after) = observe(&files, &memory);
        assert!(due.is_empty());
        assert_eq!(after, memory);
        // A file created later is due once.
        std::fs::remove_file(team.join("DIRECTIVES.md")).unwrap();
        std::fs::write(team.join("DIRECTIVES.md"), "").unwrap();
        let (due, _) = observe(&files, &after);
        assert_eq!(due, ["DIRECTIVES.md"]);
    }

    #[test]
    fn a_missing_project_lists_nothing() {
        let root = tempfile::tempdir().unwrap();
        let (due, memory) = observe(
            &Project::open(&root.path().join("gone")),
            &Memory::empty("k"),
        );
        assert!(due.is_empty());
        assert!(memory.files.is_empty());
        let (due, _) = observe(&Project::open(root.path()), &Memory::empty("k"));
        assert!(due.is_empty());
    }

    #[test]
    fn agy_signals_reset_only_on_an_observed_change() {
        let mut memory = Memory::empty("k");
        memory.files.insert(
            "TEAM.md".into(),
            Seen {
                status: Status {
                    dev: 1,
                    ino: 1,
                    size: 1,
                    mtime: 1,
                    mtime_ns: 0,
                    ctime: 1,
                    ctime_ns: 0,
                },
                sha256: "x".into(),
            },
        );
        // The first observation sets the baseline.
        agy_signals(&mut memory, Some("10:1".into()), Some(0));
        assert_eq!(memory.files.len(), 1);
        // An unreadable signal keeps the baseline and resets nothing.
        agy_signals(&mut memory, None, None);
        assert_eq!(memory.files.len(), 1);
        assert_eq!(memory.process.as_deref(), Some("10:1"));
        agy_signals(&mut memory, Some("10:1".into()), Some(0));
        assert_eq!(memory.files.len(), 1);
        agy_signals(&mut memory, Some("10:1".into()), Some(7));
        assert!(memory.files.is_empty());
        assert_eq!(memory.checkpoint, Some(7));
        memory.files.insert(
            "TEAM.md".into(),
            Seen {
                status: Status {
                    dev: 0,
                    ino: 0,
                    size: 0,
                    mtime: 0,
                    mtime_ns: 0,
                    ctime: 0,
                    ctime_ns: 0,
                },
                sha256: "y".into(),
            },
        );
        agy_signals(&mut memory, Some("11:5".into()), None);
        assert!(memory.files.is_empty());
    }

    #[test]
    fn a_foreign_or_old_memory_is_not_used() {
        let memory = Memory::empty("k");
        let value = serde_json::to_value(&memory).unwrap();
        assert_eq!(Memory::accept(value.clone(), "k"), Some(memory));
        assert_eq!(Memory::accept(value, "other"), None);
        assert_eq!(Memory::accept(serde_json::json!("abc"), "k"), None);
        assert_eq!(
            Memory::accept(serde_json::json!({"format": "x", "key": "k"}), "k"),
            None
        );
    }

    #[test]
    fn arguments() {
        let args = |list: &[&str]| parse(&list.iter().map(OsString::from).collect::<Vec<_>>());
        assert_eq!(args(&["--hook", "pi"]).unwrap().agent, Agent::Pi);
        assert_eq!(args(&["--hook=agy"]).unwrap().agent, Agent::Agy);
        assert!(args(&[]).is_none());
        assert!(args(&["--hook", "emacs"]).is_none());
        assert!(args(&["--hook", "pi", "--previous", "x"]).is_none());
        assert!(args(&["--help"]).is_none());
    }

    #[test]
    fn conversation_ids_follow_the_profile_formats() {
        let id = "0f8fad5b-d9cb-469f-a165-70867728950e";
        for agent in [Agent::Claude, Agent::Codex, Agent::Agy, Agent::Pi] {
            assert_eq!(agent.conversation(id).as_deref(), Some(id));
            assert_eq!(
                agent.conversation(&id.to_ascii_uppercase()).as_deref(),
                Some(id)
            );
            for bad in [
                "",
                "one",
                "invalid-id",
                &id[1..],
                "ses_0123456789abABCDEFGHIJ0123",
            ] {
                assert_eq!(agent.conversation(bad), None, "{bad}");
            }
        }
        let session = "ses_0123456789abABCDEFGHIJ0123";
        assert_eq!(
            Agent::OpenCode.conversation(session).as_deref(),
            Some(session)
        );
        for bad in [
            "",
            "s",
            id,
            "ses_0123456789ABABCDEFGHIJ0123",
            "ses_0123456789abABCDEFGHIJ012",
            "ses_0123456789abABCDEFGHIJ012-",
        ] {
            assert_eq!(Agent::OpenCode.conversation(bad), None, "{bad}");
        }
    }

    #[test]
    fn a_missing_transcript_keeps_an_observed_checkpoint() {
        let home = tempfile::tempdir().unwrap();
        let path = home.path().join("t.jsonl");
        let name = path.to_str().unwrap();
        let mut memory = Memory::empty("k");
        // A new conversation: the baseline is "no checkpoint yet".
        assert_eq!(transcript(name, None), Transcript::Missing);
        assert_eq!(transcript(name, None).signal(&memory), Some(0));
        std::fs::write(&path, "{\"type\":\"USER\"}\n{\"type\":\"CHECKPOINT\"}\n").unwrap();
        assert_eq!(transcript(name, None), Transcript::Checkpoint(2));
        memory.checkpoint = Some(2);
        // Gone for a moment: the known checkpoint stays.
        std::fs::remove_file(&path).unwrap();
        assert_eq!(transcript(name, None).signal(&memory), None);
        // A link, a FIFO and a directory are no signal and never block.
        std::os::unix::fs::symlink(home.path().join("elsewhere"), &path).unwrap();
        assert_eq!(transcript(name, None), Transcript::Unavailable);
        std::fs::remove_file(&path).unwrap();
        rustix::fs::mknodat(
            rustix::fs::CWD,
            &path,
            rustix::fs::FileType::Fifo,
            Mode::from_bits_truncate(0o600),
            0,
        )
        .unwrap();
        assert_eq!(transcript(name, None), Transcript::Unavailable);
        assert_eq!(
            transcript(home.path().to_str().unwrap(), None),
            Transcript::Unavailable
        );
        assert_eq!(transcript("~/t.jsonl", None), Transcript::Unavailable);
        assert_eq!(transcript("t.jsonl", None), Transcript::Unavailable);
    }
}
