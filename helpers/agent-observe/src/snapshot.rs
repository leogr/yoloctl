//! The current untracked holder's reports. A private transient witness keeps
//! callback identities separate from the selection, activity and usage sample.
use crate::writer::{self, Line};
use serde_json::{json, Value};
use std::ffi::CString;
use std::fs::File;
use std::io::{Read, Write};
use std::os::fd::AsRawFd;
use std::os::unix::fs::MetadataExt;

const SAMPLE: &str = "snapshot.json";
const WITNESS: &str = "recipe.json";
const GROUPS: &[(&str, &[&str])] = &[
    ("version", &["version"]),
    ("context", &["ctx_size", "ctx_pct", "ctx_used"]),
    ("state", &["state"]),
    ("plan", writer::PLAN_KEYS),
    ("session", &[
        "cost_usd", "cost_est", "lines_added", "lines_removed", "cache_warm", "cache_expires",
    ]),
];

fn read(dir: &File, name: &str, limit: u64) -> Option<Value> {
    let fd = writer::open(
        dir.as_raw_fd(), name,
        libc::O_RDONLY | libc::O_CLOEXEC | libc::O_NOFOLLOW | libc::O_NONBLOCK,
    )?;
    let file = File::from(fd);
    let info = file.metadata().ok()?;
    if !info.is_file()
        || info.uid() != crate::uid()
        || info.nlink() != 1
        || info.mode() & 0o777 != 0o600
        || info.len() > limit
    {
        return None;
    }
    let mut raw = Vec::new();
    file.take(limit + 1).read_to_end(&mut raw).ok()?;
    (raw.len() as u64 <= limit).then_some(())?;
    serde_json::from_slice(&raw).ok()
}

fn replace(dir: &File, name: &str, value: &Value, limit: usize) -> Option<()> {
    let bytes = serde_json::to_vec(value).ok()?;
    if bytes.len() > limit {
        return None;
    }
    let tmp = format!("{name}.next");
    let tmp_c = CString::new(tmp.as_str()).ok()?;
    let name_c = CString::new(name).ok()?;
    let root = dir.as_raw_fd();
    // The existing writer lock owns this temporary name. unlinkat does not
    // follow a link, and an unexpected directory makes publication fail.
    unsafe { libc::unlinkat(root, tmp_c.as_ptr(), 0) };
    let fd = writer::open(
        root, &tmp,
        libc::O_WRONLY | libc::O_CREAT | libc::O_EXCL | libc::O_CLOEXEC | libc::O_NOFOLLOW,
    )?;
    let mut file = File::from(fd);
    let written = file.write_all(&bytes).is_ok();
    drop(file);
    if written && unsafe { libc::renameat(root, tmp_c.as_ptr(), root, name_c.as_ptr()) } == 0 {
        return Some(());
    }
    unsafe { libc::unlinkat(root, tmp_c.as_ptr(), 0) };
    None
}

fn newer(line: &Line, prior: Option<&Value>) -> bool {
    let Some(ts) = line.get("ts").and_then(Value::as_str) else {
        return false;
    };
    prior.and_then(|v| v.get("ts")).and_then(Value::as_str).map_or(true, |old| ts >= old)
}

fn milliseconds(value: Option<&Value>) -> Option<String> {
    let ms = value?.as_u64()?;
    Some(format!("{}.{:03}Z", crate::civil((ms / 1000) as i64), ms % 1000))
}

// OpenCode's recipe-only route is updated with the same ordered full sample.
// Public groups are sanitized below. The private route time is the time
// of its newest verified sample.
fn open_code_route(witness: &mut Value, line: &Line, ts: &str) {
    let fields = witness.as_object_mut().unwrap();
    for key in ["session", "home", "directory", "foreground_at", "compaction_started_at", "compacted_at"] {
        fields.remove(key);
    }
    let Some(directory) = line.get("directory") else { return; };
    if line.get("route_verified").and_then(Value::as_bool) != Some(true) { return; }
    if line.get("route_home").and_then(Value::as_bool) == Some(true) {
        fields.insert("home".into(), true.into());
    } else if let Some(session) = line.get("session_id") {
        fields.insert("session".into(), session.clone());
    } else {
        return;
    }
    fields.insert("directory".into(), directory.clone());
    fields.insert("foreground_at".into(), ts.into());
    if let (Some(start), Some(end)) = (milliseconds(line.get("started_at")), milliseconds(line.get("compacted_at"))) {
        if start <= end && end.as_str() <= ts {
            fields.insert("compaction_started_at".into(), start.into());
            fields.insert("compacted_at".into(), end.into());
        }
    }
}

// The caller holds events.lock. Selection invalidation and group changes
// are one sample publication. The matching witness revision lets readers
// withhold an old sample if either of the two atomic publications fails.
pub fn publish(dir: &File, line: Line, codex: bool) {
    if line.contains_key("subagent") {
        return;
    }
    let Some(ts) = line.get("ts").and_then(Value::as_str) else {
        return;
    };
    let Some(event) = line.get("event").and_then(Value::as_str) else {
        return;
    };
    let open_code = event == "opencode_runtime" && line.get("report_version").and_then(Value::as_u64) == Some(2);
    let session = line.get("session_id").and_then(Value::as_str).filter(|s| crate::is_uuid(s));
    if !open_code && line.contains_key("session_id") && session.is_none() {
        return;
    }
    let old_sample = read(dir, SAMPLE, writer::FILE_BYTES);
    let old_witness = read(dir, WITNESS, writer::LINE_BYTES as u64).filter(Value::is_object);
    let revision = old_witness.as_ref().and_then(|v| v.get("revision")).and_then(Value::as_u64).unwrap_or(0);
    let matching = old_sample.as_ref().and_then(|v| v.get("revision")).and_then(Value::as_u64) == Some(revision) && revision != 0;
    let mut sample = if matching { old_sample.unwrap() } else { json!({"v": 1, "groups": {}}) };
    let mut witness = old_witness.unwrap_or_else(|| json!({"v": 1}));
    let Some(groups) = sample.get_mut("groups").and_then(Value::as_object_mut) else {
        return;
    };
    if open_code {
        let Some(pid) = line.get("pid").and_then(Value::as_i64) else { return; };
        let Some(number) = line.get("sample").and_then(Value::as_u64) else { return; };
        let previous_pid = witness.get("opencode_pid").and_then(Value::as_i64);
        let previous_number = witness.get("opencode_sample").and_then(Value::as_u64);
        let previous_at = witness.get("opencode_at").and_then(Value::as_str);
        if previous_pid == Some(pid) && previous_number.is_some_and(|n| number <= n)
            || previous_pid != Some(pid) && previous_at.is_some_and(|at| ts <= at)
        {
            return;
        }
        witness["opencode_pid"] = pid.into();
        witness["opencode_sample"] = number.into();
        witness["opencode_at"] = ts.into();
        // Unlike sparse hooks, the v2 TUI sends a full synchronous snapshot.
        // A missing group on that sample is no longer current, particularly
        // after changing tabs. Route evidence belongs only to the private witness.
        if line.get("selection_read").and_then(Value::as_bool) == Some(true) {
            groups.clear();
            witness.as_object_mut().unwrap().remove("state");
            witness.as_object_mut().unwrap().remove("state_at");
            open_code_route(&mut witness, &line, ts);
        }
    }
    let previous = if open_code { None } else { witness.get("session").and_then(Value::as_str).map(str::to_owned) };
    let establishes = matches!(event, "SessionStart" | "statusline") || codex && event == "UserPromptSubmit";
    if witness.get("foreground_at").and_then(Value::as_str).is_some_and(|at| ts < at)
        || (establishes || event == "SessionEnd") && witness.get("identity_at").and_then(Value::as_str).is_some_and(|at| ts < at) {
        return;
    }
    if let Some(session) = session {
        if previous.as_deref() != Some(session) {
            if !establishes {
                return;
            }
            for group in ["selection", "state", "context", "session", "turn"] {
                groups.remove(group);
            }
            witness = json!({"v": 1, "session": session, "foreground_at": ts});
        }
    } else if previous.is_some() && establishes {
        // A producer reports a foreground read with no usable identity.
        // It cannot make the previous pair look current again.
        for group in ["selection", "state", "context", "session", "turn"] {
            groups.remove(group);
        }
        witness = json!({"v": 1, "foreground_at": ts});
    }
    if establishes {
        witness["identity_at"] = ts.into();
    }
    if session.is_none() && previous.is_some() && !establishes {
        return;
    }
    if event == "SessionEnd" {
        witness["ended_at"] = ts.into();
    } else if witness.get("ended_at").and_then(Value::as_str).is_some_and(|at| ts <= at) {
        return;
    } else if establishes {
        witness.as_object_mut().unwrap().remove("ended_at");
    }
    let prompt = line.get("prompt_id").and_then(Value::as_str).filter(|s| crate::is_uuid(s));
    if event == "UserPromptSubmit" {
        if witness.get("prompt_at").and_then(Value::as_str).is_some_and(|at| ts < at) {
            return;
        }
        if let Some(prompt) = prompt {
            witness["prompt"] = prompt.into();
        } else {
            witness.as_object_mut().unwrap().remove("prompt");
        }
        witness["prompt_at"] = ts.into();
        witness.as_object_mut().unwrap().remove("final_at");
    }
    let mut safe = line.clone();
    safe.remove("session_id");
    safe.remove("prompt_id");
    safe.remove("pi_fresh");
    if open_code {
        for key in ["route_verified", "route_home", "directory", "created_at", "fresh", "started_at", "compacted_at"] {
            safe.remove(key);
        }
    }
    // A terminal cause is usable only for the current foreground prompt;
    // stale callbacks cannot overwrite a later turn's activity.
    let pending = witness.get("prompt").and_then(Value::as_str);
    let terminal = matches!(event, "Stop" | "StopFailure" | "codex_turn_final");
    let stale = witness.get("prompt_at").and_then(Value::as_str).is_some_and(|at| ts < at)
        || (prompt.is_some() && prompt != pending)
        || (!terminal && matches!(event, "query" | "Notification")
            && witness.get("final_at").and_then(Value::as_str).is_some());
    if stale && event == "pi_settled" {
        return;
    }
    if stale || (terminal && pending.is_some() && pending != prompt) {
        safe.remove("state");
        safe.remove("error_code");
    } else if terminal {
        if pending.is_none() || prompt != pending {
            safe.remove("error_code");
        }
        if event != "Stop" || !codex {
            witness["final_at"] = ts.into();
        }
    }
    // The usual bounded wire encoder also bounds each persisted group.
    let Some(bytes) = writer::encode(&safe) else {
        return;
    };
    let Ok(safe) = serde_json::from_slice::<Line>(&bytes) else {
        return;
    };
    let sample_event = Value::Object(safe.clone());
    let full = safe.get("selection_read").and_then(Value::as_bool) == Some(true);
    if (full || event == "PostModelSwitch") && newer(&safe, groups.get("selection")) {
        // Keep a full but incomplete sample as the invalidation decision;
        // it must not be filled from an older selection.
        if full {
            let conflict = groups.get("selection").is_some_and(|old| {
                old.get("ts") == sample_event.get("ts") &&
                    ["model", "model_provider", "effort", "effort_kind"].iter()
                        .any(|key| old.get(*key) != sample_event.get(*key))
            });
            let mut selection = sample_event.clone();
            if conflict {
                let m = selection.as_object_mut().unwrap();
                for key in ["model", "model_name", "model_provider", "effort", "effort_kind"] {
                    m.remove(key);
                }
            }
            groups.insert("selection".into(), selection);
        } else {
            let mut invalidation = writer::line("PostModelSwitch", safe["pid"].as_i64().unwrap_or(1), ts);
            invalidation.insert("selection_read".into(), true.into());
            groups.insert("selection".into(), Value::Object(invalidation));
        }
    }
    if matches!(event, "pi_settled" | "opencode_runtime") && safe.contains_key("turn_model") && newer(&safe, groups.get("turn")) {
        groups.insert("turn".into(), sample_event.clone());
    }
    for (group, keys) in GROUPS {
        if keys.iter().any(|key| safe.contains_key(*key)) && newer(&safe, groups.get(*group)) {
            groups.insert((*group).into(), sample_event.clone());
        }
    }
    if safe.contains_key("state") && witness.get("state_at").and_then(Value::as_str).map_or(true, |at| ts >= at) {
        witness["state"] = safe["state"].clone();
        witness["state_at"] = ts.into();
    }
    let Some(revision) = revision.checked_add(1) else {
        return;
    };
    witness["revision"] = revision.into();
    sample["revision"] = revision.into();
    sample["ended_at"] = witness.get("ended_at").cloned().unwrap_or(Value::Null);
    if replace(dir, WITNESS, &witness, writer::LINE_BYTES).is_some() {
        let _ = replace(dir, SAMPLE, &sample, writer::FILE_BYTES as usize);
    }
}
