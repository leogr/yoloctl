//! `yolo-team facts --hook AGENT`: the team file reminder for a manager's or
//! coordinator's prompt.
//!
//! The managed launch names a selector in `YOLOCTL_TEAM_SELECTOR`. Only a
//! team manager or coordinator receives a reminder. Each cause keeps its own
//! delivered state; unchanged filesystem inputs never read the team texts or
//! run Git. The tool observes the project without editing it.
//!
//! Claude, Codex and agy run this as their own command hook; their memory is
//! one private file per conversation under `$HOME/.yoloctl-team-facts`, and
//! it advances only after the reminder was written and flushed. The OpenCode
//! and Pi shims keep the memory themselves and exchange it as JSON.
//!
//! The hook writes one diagnostic only: a reset that cannot remove its
//! record names the memory folder. Every other failure is only its status.

use crate::findings::{self, Due, Texts};
use crate::layout;
use crate::storage::{Clock, Folder};
use anyhow::{Context, Result, anyhow, bail};
use rustix::fs::{Mode, OFlags};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, BTreeSet};
use std::ffi::OsString;
use std::io::{BufRead, Read, Write};
use std::os::unix::fs::{DirBuilderExt, MetadataExt};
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
const MEMORY_FORMAT: &str = "yolo-team-facts-memory/2";
const SKILL: &str = "/usr/local/share/yoloctl/skills/yolo-team";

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
    #[serde(default)]
    prompt: Option<Prompt>,
    #[serde(skip)]
    digest: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
struct Prompt {
    mode: String,
    installed: String,
    offered: String,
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
        let mut selector: Self = serde_json::from_slice(&bytes)
            .map_err(|_| anyhow!("selector {} is not valid", path.display()))?;
        if !valid_box_name(&selector.name) || !selector.root.is_absolute() {
            bail!("selector {} is not valid", path.display());
        }
        selector.digest = hex(&Sha256::digest(&*bytes));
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
    #[serde(default)]
    scan: Option<ScanMemory>,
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
            scan: None,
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

/// Access to watched files, separate so tests can count it.
trait Files {
    fn status(&self, name: &str) -> Result<Option<rustix::fs::Stat>>;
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

    fn access<T>(
        &self,
        name: &str,
        action: impl FnOnce(&Folder, &str) -> Result<Option<T>>,
    ) -> Result<Option<T>> {
        let Some(folder) = &self.0 else {
            return Ok(None);
        };
        if let Some(leaf) = name.strip_prefix("channels/") {
            let Some(channels) = folder.folder("channels")? else {
                return Ok(None);
            };
            return action(&channels, leaf);
        }
        action(folder, name)
    }
}

impl Files for Project {
    fn status(&self, name: &str) -> Result<Option<rustix::fs::Stat>> {
        self.access(name, |folder, leaf| folder.stat(leaf))
    }

    fn read(&self, name: &str) -> Result<Option<(rustix::fs::Stat, Vec<u8>)>> {
        self.access(name, |folder, leaf| {
            Ok(folder
                .read(leaf)?
                .map(|document| (document.stat, document.to_vec())))
        })
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Deserialize, Serialize)]
enum Probe {
    Present { status: Status, mode: u32 },
    Missing,
    Unreadable,
}

impl Probe {
    fn metadata(path: &Path) -> Self {
        match std::fs::metadata(path) {
            Ok(stat) => Self::Present {
                status: Status {
                    dev: stat.dev(),
                    ino: stat.ino(),
                    size: stat.size() as i64,
                    mtime: stat.mtime(),
                    mtime_ns: stat.mtime_nsec(),
                    ctime: stat.ctime(),
                    ctime_ns: stat.ctime_nsec(),
                },
                mode: stat.mode(),
            },
            Err(err) if err.kind() == std::io::ErrorKind::NotFound => Self::Missing,
            Err(_) => Self::Unreadable,
        }
    }

    fn file(files: &dyn Files, name: &str) -> Self {
        match files.status(name) {
            Ok(Some(stat)) => Self::Present {
                status: Status::of(&stat),
                mode: stat.st_mode as u32,
            },
            Ok(None) => Self::Missing,
            Err(_) => Self::Unreadable,
        }
    }

    fn regular(&self) -> Option<Status> {
        match self {
            Self::Present { status, mode }
                if rustix::fs::FileType::from_raw_mode(*mode)
                    == rustix::fs::FileType::RegularFile =>
            {
                Some(*status)
            }
            _ => None,
        }
    }
}

/// The status of every scan input, including targets known from the last scan.
#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
struct Inputs {
    files: BTreeMap<String, Probe>,
    skill: Option<BTreeMap<PathBuf, Probe>>,
    links: BTreeMap<PathBuf, Probe>,
    root_names: Vec<String>,
    channels: Vec<String>,
    worktrees: Vec<String>,
    date: String,
    prompt: Option<Prompt>,
    role: String,
    selector_digest: String,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
struct ScanMemory {
    inputs: Inputs,
    exceptions: BTreeSet<String>,
    overdue: BTreeSet<Due>,
    fingerprint: Option<String>,
    skill_pair: Option<(String, String)>,
    prompt_pair: Option<(String, String)>,
    findings: String,
    commit_digest: String,
    commits: Vec<String>,
}

fn file_statuses(files: &dyn Files, names: &[String]) -> BTreeMap<String, Probe> {
    names
        .iter()
        .map(|name| (name.clone(), Probe::file(files, name)))
        .collect()
}

/// Reads only watched files whose status changed; a missing or special file
/// keeps the last delivered digest. Reuse these reads in the prose scan.
fn watch(
    files: &dyn Files,
    watched: &[String],
    statuses: &BTreeMap<String, Probe>,
    memory: &Memory,
) -> (Vec<String>, BTreeMap<String, Seen>, Texts) {
    let mut next = memory.files.clone();
    let mut changed = Vec::new();
    let mut texts = Texts::new();
    for name in watched {
        let Some(status) = statuses.get(name).and_then(Probe::regular) else {
            continue;
        };
        let previous = memory.files.get(name);
        if previous.is_some_and(|seen| seen.status == status) {
            continue;
        }
        let Ok(Some((stat, bytes))) = files.read(name) else {
            continue;
        };
        let digest = hex(&Sha256::digest(&bytes));
        if previous.is_none_or(|seen| seen.sha256 != digest) {
            changed.push(name.clone());
        }
        next.insert(
            name.clone(),
            Seen {
                status: Status::of(&stat),
                sha256: digest,
            },
        );
        if let Ok(text) = String::from_utf8(bytes) {
            texts.insert(name.clone(), text);
        }
    }
    (changed, next, texts)
}

/// The skill command uses each regular file under the skill directory, sorted
/// bytewise and named with the `./` prefix that find emits.
fn skill_files(root: &Path) -> Option<BTreeMap<PathBuf, Probe>> {
    fn visit(
        root: &Path,
        relative: &Path,
        result: &mut BTreeMap<PathBuf, Probe>,
    ) -> std::io::Result<()> {
        for entry in std::fs::read_dir(root.join(relative))? {
            let entry = entry?;
            let path = relative.join(entry.file_name());
            let kind = entry.file_type()?;
            if kind.is_dir() {
                visit(root, &path, result)?;
            } else if kind.is_file() {
                result.insert(path.clone(), Probe::metadata(&root.join(path)));
            }
        }
        Ok(())
    }
    let mut result = BTreeMap::new();
    visit(root, Path::new(""), &mut result).ok()?;
    Some(result)
}

fn skill_digest(root: &Path, files: &BTreeMap<PathBuf, Probe>) -> Option<String> {
    let mut digest = Sha256::new();
    // Path's component ordering differs from raw path byte ordering in some
    // cases (e.g. a.md and a/child). The skill uses LC_ALL=C sort.
    let mut names: Vec<_> = files.keys().collect();
    names.sort_by_key(|name| name.as_os_str().as_encoded_bytes());
    for name in names {
        let parent = Folder::open(root.join(name).parent()?).ok()?;
        let bytes = parent.read(name.file_name()?.to_str()?).ok()??;
        let hash = hex(&Sha256::digest(&*bytes));
        let name = name.to_str()?;
        if name.contains(['\\', '\n', '\r']) {
            digest.update(b"\\");
        }
        digest.update(hash);
        digest.update(b"  ./");
        digest.update(
            name.replace('\\', "\\\\")
                .replace('\n', "\\n")
                .replace('\r', "\\r"),
        );
        digest.update(b"\n");
    }
    Some(hex(&digest.finalize())[..12].to_owned())
}

fn version(value: &str) -> bool {
    value.len() == 12 && value.bytes().all(|byte| byte.is_ascii_hexdigit())
}

fn skill_pair(text: &str, installed: Option<&str>) -> Option<(String, String)> {
    let recorded = text
        .lines()
        .find_map(|line| line.strip_prefix("Team skill:"))?
        .split_whitespace()
        .find(|word| version(word))?;
    let installed = installed?;
    (recorded != installed).then(|| (recorded.to_owned(), installed.to_owned()))
}

fn prompt_pair(selector: &Selector) -> Option<(String, String)> {
    let prompt = selector.prompt.as_ref()?;
    (selector.role == "manager"
        && prompt.mode == "team"
        && version(&prompt.installed)
        && version(&prompt.offered)
        && prompt.installed != prompt.offered)
        .then(|| (prompt.installed.clone(), prompt.offered.clone()))
}

#[derive(Default)]
struct Reminder {
    changed: Vec<String>,
    overdue: Vec<Due>,
    skill: Option<(String, String)>,
    prompt: Option<(String, String)>,
    findings: Vec<String>,
    largest: Option<(String, u64)>,
}

fn observe_project(
    project: &Project,
    selector: &Selector,
    memory: &Memory,
    skill: &Path,
    today: &str,
) -> (String, Memory) {
    let Some(folder) = &project.0 else {
        return (String::new(), memory.clone());
    };
    let root = &folder.path;
    let previous = memory.scan.as_ref();
    let empty = ScanMemory::default();
    let old = previous.unwrap_or(&empty);
    let channels = if folder.folder("channels").ok().flatten().is_some() {
        layout::names(&root.join("channels"))
    } else {
        Vec::new()
    };
    let mut watched: Vec<_> = FILES.into_iter().map(str::to_owned).collect();
    watched.extend(
        channels
            .iter()
            .filter(|name| name.ends_with(".md"))
            .map(|name| format!("channels/{name}")),
    );
    let mut names = watched.clone();
    names.extend(["BOARD.md".into(), "ARCHIVED.md".into()]);
    let mut inputs = Inputs {
        files: file_statuses(project, &names),
        skill: skill_files(skill),
        links: old
            .inputs
            .links
            .keys()
            .map(|path| (path.clone(), Probe::metadata(path)))
            .collect(),
        root_names: layout::listed(root, &old.exceptions),
        channels,
        worktrees: layout::names(&root.join("worktrees")),
        date: today.into(),
        prompt: selector.prompt.clone(),
        role: selector.role.clone(),
        selector_digest: selector.digest.clone(),
    };
    if previous.is_some()
        && inputs == old.inputs
        && watched.iter().all(|name| {
            inputs
                .files
                .get(name)
                .and_then(Probe::regular)
                .is_none_or(|status| {
                    memory
                        .files
                        .get(name)
                        .is_some_and(|seen| seen.status == status)
                })
        })
    {
        return (String::new(), memory.clone());
    }
    let (mut changed, mut files, mut texts) = watch(project, &watched, &inputs.files, memory);
    for name in &names {
        if !texts.contains_key(name) && inputs.files.get(name).and_then(Probe::regular).is_some() {
            match project.read(name) {
                Ok(Some((stat, bytes))) => {
                    if watched.contains(name) {
                        let digest = hex(&Sha256::digest(&bytes));
                        if files.get(name).is_none_or(|seen| seen.sha256 != digest) {
                            changed.push(name.clone());
                        }
                        files.insert(
                            name.clone(),
                            Seen {
                                status: Status::of(&stat),
                                sha256: digest,
                            },
                        );
                    }
                    if let Ok(text) = String::from_utf8(bytes) {
                        texts.insert(name.clone(), text);
                    }
                }
                _ => {
                    inputs.files.insert(name.clone(), Probe::Unreadable);
                }
            }
        }
    }
    let changed = watched
        .iter()
        .filter(|name| changed.contains(name))
        .cloned()
        .collect();
    let team = texts.get("TEAM.md").map(String::as_str).unwrap_or_default();
    let exceptions = layout::exceptions(team);
    inputs.root_names = layout::listed(root, &exceptions);
    let overdue = findings::overdue(&texts, today);
    let fingerprint = if previous.is_some() && inputs.skill == old.inputs.skill {
        old.fingerprint.clone()
    } else {
        inputs
            .skill
            .as_ref()
            .and_then(|files| skill_digest(skill, files))
    };
    let skill_pair = skill_pair(team, fingerprint.as_deref());
    let prompt_pair = prompt_pair(selector);
    let mut link_findings = Vec::new();
    let mut links = BTreeMap::new();
    for (file, number, target, path) in findings::links(root, &texts) {
        let probe = links.entry(path.clone()).or_insert_with(|| {
            inputs
                .links
                .get(&path)
                .cloned()
                .unwrap_or_else(|| Probe::metadata(&path))
        });
        let reason = match probe {
            Probe::Missing => Some("missing"),
            Probe::Unreadable => Some("unreadable"),
            Probe::Present { mode, .. } if *mode & 0o444 == 0 => Some("unreadable"),
            _ => None,
        };
        if let Some(reason) = reason {
            link_findings.push(format!(
                "{file}:{number} links to the {reason} {}.",
                target.display()
            ));
        }
    }
    inputs.links = links;
    // Only changed scanned handwritten text calls Git. An unrelated selector,
    // date or link change reuses the already observed local answers.
    let hand_written: Texts = texts
        .iter()
        .filter(|(name, _)| *name != "BOARD.md" && *name != "ARCHIVED.md")
        .map(|(name, text)| (name.clone(), text.clone()))
        .collect();
    let commit_digest = hex(&Sha256::digest(
        serde_json::to_vec(&hand_written).expect("string map"),
    ));
    let commits = if commit_digest == old.commit_digest {
        old.commits.clone()
    } else {
        findings::commits(&selector.root, &hand_written)
    };
    let mut findings = findings::stale(&texts, &inputs.worktrees, &commits, link_findings);
    findings.extend(layout::unexpected_names(&inputs.root_names));
    // One deterministic occurrence per finding, preserving category order.
    let mut unique = BTreeSet::new();
    findings.retain(|finding| unique.insert(finding.clone()));
    let findings_digest = hex(&Sha256::digest(
        serde_json::to_vec(&findings).expect("string list"),
    ));
    let largest = if previous.is_none() {
        watched
            .iter()
            .filter_map(|name| {
                inputs
                    .files
                    .get(name)?
                    .regular()
                    .map(|status| (name.clone(), status.size.max(0) as u64))
            })
            .max_by(|(a, x), (b, y)| x.cmp(y).then_with(|| b.cmp(a)))
    } else {
        None
    };
    let due = Reminder {
        changed,
        overdue: overdue.difference(&old.overdue).cloned().collect(),
        skill: if skill_pair != old.skill_pair {
            skill_pair.clone()
        } else {
            None
        },
        prompt: if prompt_pair != old.prompt_pair {
            prompt_pair.clone()
        } else {
            None
        },
        findings: if findings_digest != old.findings {
            findings
        } else {
            Vec::new()
        },
        largest,
    };
    let mut next = memory.clone();
    next.files = files;
    next.scan = Some(ScanMemory {
        inputs,
        exceptions,
        overdue,
        fingerprint,
        skill_pair,
        prompt_pair,
        findings: findings_digest,
        commit_digest,
        commits,
    });
    (reminder(&due), next)
}

fn reminder(due: &Reminder) -> String {
    let mut sections = Vec::new();
    if !due.changed.is_empty() {
        let mut text = String::from("Read the changed team files before the next action.");
        for name in &due.changed {
            text.push_str(&format!("\n- {TEAM}/{name}"));
        }
        sections.push(text);
    }
    for entry in &due.overdue {
        sections.push(format!("{} has an overdue entry.\n- {} (due {})\nCheck whether it still applies and record the person's decision.", entry.file, entry.entry, entry.date));
    }
    if let Some((recorded, installed)) = &due.skill {
        sections.push(format!("TEAM.md records skill {recorded}. This box has {installed}.\nFollow “When the skill changes” in coordinator.md."));
    }
    if let Some((installed, offered)) = &due.prompt {
        sections.push(format!("This box has startup text {installed}. The space offers {offered}.\nFollow “When the startup text changes” in coordinator.md."));
    }
    if !due.findings.is_empty() {
        let mut text = String::from("Check these findings with the file owners.");
        for finding in &due.findings {
            text.push_str(&format!("\n- {finding}"));
        }
        sections.push(text);
    }
    if let Some((name, size)) = &due.largest {
        sections.push(format!("{name} is the largest team file at {} KB.\nFollow “Keep the team files short and current” in coordinator.md.", size.div_ceil(1024)));
    }
    if sections.is_empty() {
        String::new()
    } else {
        format!(
            "<reminder source=\"yolo-team\">\n{}\n</reminder>",
            sections.join("\n\n")
        )
    }
}

#[cfg(test)]
fn observe(files: &dyn Files, memory: &Memory) -> (Vec<String>, Memory) {
    let watched: Vec<_> = FILES.into_iter().map(str::to_owned).collect();
    let (changed, seen, _) = watch(files, &watched, &file_statuses(files, &watched), memory);
    let mut next = memory.clone();
    next.files = seen;
    (changed, next)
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
        memory.scan = None;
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
    if selector.adapter != agent.name()
        || !ROLES.contains(&selector.role.as_str())
        || selector
            .prompt
            .as_ref()
            .is_some_and(|prompt| prompt.mode != "team")
    {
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
        let (text, next) = observe_project(
            &Project::open(&selector.root),
            &selector,
            &memory,
            Path::new(SKILL),
            &Clock::local()?.date,
        );
        // Without a session no record is returned, so none is reused.
        let reply = serde_json::json!({
            "memory": if key.is_some() { serde_json::to_value(&next)? } else { serde_json::Value::Null },
            "text": text,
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
    let (text, next) = observe_project(
        &Project::open(&selector.root),
        &selector,
        &memory,
        Path::new(SKILL),
        &Clock::local()?.date,
    );
    if !text.is_empty() {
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
        let due = Reminder {
            changed: vec!["TEAM.md".into()],
            overdue: vec![Due {
                file: "DIRECTIVES.md".into(),
                entry: "Pause developer setup".into(),
                date: "2026-12-15".into(),
                source: String::new(),
            }],
            skill: Some(("1a2b3c4d5e6f".into(), "9f8e7d6c5b4a".into())),
            prompt: Some(("0123456789ab".into(), "abcdef012345".into())),
            findings: [
                "TEAM.md:41 names the archived ticket fix-login-timeout.",
                "TEAM.md:12 includes commit 4f2a9c1 in a standing rule.",
                "DIRECTIVES.md:7 links to the missing tasks/old-plan/PLAN.md.",
                "worktrees/fix-crash-on-empty belongs to a closed ticket.",
                "BUDGET.md is outside the proposed layout.",
            ]
            .into_iter()
            .map(str::to_owned)
            .collect(),
            largest: Some(("TEAM.md".into(), 12 * 1024)),
        };
        assert_eq!(
            reminder(&due),
            "<reminder source=\"yolo-team\">\n\
Read the changed team files before the next action.\n\
- .yolo-team/TEAM.md\n\n\
DIRECTIVES.md has an overdue entry.\n\
- Pause developer setup (due 2026-12-15)\n\
Check whether it still applies and record the person's decision.\n\n\
TEAM.md records skill 1a2b3c4d5e6f. This box has 9f8e7d6c5b4a.\n\
Follow “When the skill changes” in coordinator.md.\n\n\
This box has startup text 0123456789ab. The space offers abcdef012345.\n\
Follow “When the startup text changes” in coordinator.md.\n\n\
Check these findings with the file owners.\n\
- TEAM.md:41 names the archived ticket fix-login-timeout.\n\
- TEAM.md:12 includes commit 4f2a9c1 in a standing rule.\n\
- DIRECTIVES.md:7 links to the missing tasks/old-plan/PLAN.md.\n\
- worktrees/fix-crash-on-empty belongs to a closed ticket.\n\
- BUDGET.md is outside the proposed layout.\n\n\
TEAM.md is the largest team file at 12 KB.\n\
Follow “Keep the team files short and current” in coordinator.md.\n\
</reminder>"
        );
        assert_eq!(reminder(&Reminder::default()), "");
    }

    #[test]
    fn skill_fingerprint_matches_the_installed_command() {
        let root = tempfile::tempdir().unwrap();
        std::fs::create_dir(root.path().join("a")).unwrap();
        for name in ["SKILL.md", "a.md", "a/role.md"] {
            std::fs::write(root.path().join(name), name).unwrap();
        }
        let output = std::process::Command::new("sh")
            .current_dir(root.path())
            .args([
                "-c",
                "find . -type f | LC_ALL=C sort | xargs sha256sum | sha256sum | cut -c1-12",
            ])
            .output()
            .unwrap();
        assert!(output.status.success());
        assert_eq!(
            skill_digest(root.path(), &skill_files(root.path()).unwrap()).unwrap(),
            String::from_utf8(output.stdout).unwrap().trim()
        );
    }

    #[test]
    fn independent_causes_recheck_dates_links_and_selector_without_repeating() {
        let root = project(&[
            (
                "TEAM.md",
                "Team skill: yolo-team 123456789abc\nLayout exceptions: logs\n[report](reports/report.md#L1)\n",
            ),
            ("DIRECTIVES.md", "- Pause setup (due 2026-12-15)\n"),
            (
                "BOARD.md",
                "Main: — · pushed: — · updated 00:00 UTC\n\n## Done\n| [closed](tasks/closed/) | abc | 2026-12-10 | [other](other.md) |\n",
            ),
        ]);
        let team = root.path().join(TEAM);
        std::fs::create_dir_all(team.join("channels")).unwrap();
        std::fs::create_dir_all(team.join("worktrees/closed")).unwrap();
        std::fs::create_dir_all(team.join("logs")).unwrap();
        std::fs::write(team.join("channels/dev.md"), "# dev\n").unwrap();
        let skill = tempfile::tempdir().unwrap();
        std::fs::write(skill.path().join("SKILL.md"), "skill").unwrap();
        let mut selector = Selector {
            name: "manager".into(),
            root: root.path().to_owned(),
            role: "manager".into(),
            adapter: "codex".into(),
            prompt: Some(Prompt {
                mode: "team".into(),
                installed: "0123456789ab".into(),
                offered: "abcdef012345".into(),
            }),
            digest: String::new(),
        };
        let project = Project::open(root.path());
        let (first, memory) = observe_project(
            &project,
            &selector,
            &Memory::empty("k"),
            skill.path(),
            "2026-12-15",
        );
        assert!(
            first.contains("channels/dev.md")
                && first.contains("skill 123456789abc")
                && first.contains("This box has startup text")
                && first.contains("worktrees/closed")
                && first.contains("reports/report.md")
                && !first.contains("overdue")
                && !first.contains("logs is outside")
        );
        assert!(
            observe_project(&project, &selector, &memory, skill.path(), "2026-12-15")
                .0
                .is_empty()
        );
        let (dated, memory) =
            observe_project(&project, &selector, &memory, skill.path(), "2026-12-16");
        assert!(
            dated.contains("Pause setup (due 2026-12-15)")
                && !dated.contains("startup text")
                && !dated.contains("findings")
        );
        selector.prompt.as_mut().unwrap().offered = "111111111111".into();
        let (prompt, memory) =
            observe_project(&project, &selector, &memory, skill.path(), "2026-12-16");
        assert!(prompt.contains("space offers 111111111111") && !prompt.contains("overdue"));
        std::fs::create_dir_all(team.join("reports")).unwrap();
        std::fs::write(team.join("reports/report.md"), "result").unwrap();
        let (links, memory) =
            observe_project(&project, &selector, &memory, skill.path(), "2026-12-16");
        assert!(!links.contains("missing reports/report.md") && links.contains("other.md"));
        std::fs::remove_file(team.join("reports/report.md")).unwrap();
        let (links, _) = observe_project(&project, &selector, &memory, skill.path(), "2026-12-16");
        assert!(links.contains("missing reports/report.md"));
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
