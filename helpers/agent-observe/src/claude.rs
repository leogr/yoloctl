//! Claude Code: its async hooks and its status line's report.
//!
//! Main hooks give the state: working on UserPromptSubmit, idle on Stop
//! (working while background tasks or crons remain), failed on StopFailure,
//! and the mapped Notification types. A subagent's hooks carry no state.
//! An AskUserQuestion permission request is remembered in `events.lock`
//! until its prompt's question or turn ends, so that the permission notice
//! that follows reports waiting for input instead of for permission.

use crate::payload::{count, non_empty_array, printable, text, Payload};
use crate::plan::{cost, epoch, used_percent, window, LINES_LIMIT};
use crate::writer::{self, Line};
use crate::Run;
use serde_json::Value;
use std::fs::File;
use std::io::{Read, Seek, SeekFrom, Write};
use std::os::unix::fs::MetadataExt;

pub const PAYLOAD_BYTES: usize = 1 << 20;
pub const CONTEXT_TOKENS: u64 = 1_000_000_000;

const EVENTS: &[&str] = &[
    "SessionStart",
    "SessionEnd",
    "PostModelSwitch",
    "Stop",
    "SubagentStop",
    "UserPromptSubmit",
    "Notification",
    "StopFailure",
];
/// The reader's efforts; any other value is left out as unknown.
pub const EFFORTS: &[&str] = &[
    "none",
    "minimal",
    "low",
    "medium",
    "high",
    "xhigh",
    "max",
    "ultra",
    "persistent",
];
const QUESTION: &str = "AskUserQuestion";
const QUESTION_END: &[&str] = &["PermissionDenied", "PostToolUse", "PostToolUseFailure"];
const TURN_END: &[&str] = &["Stop", "StopFailure", "SessionEnd"];
const PROMPT_EVENTS: &[&str] = &["UserPromptSubmit", "Stop", "StopFailure", "Notification"];
/// The documented failure codes the failure profile uses.
const FAILURE_CODES: &[&str] = &[
    "rate_limit",
    "authentication_failed",
    "oauth_org_not_allowed",
    "cloud_credential_error",
    "server_error",
    "model_not_found",
];

fn notification_state(kind: &str) -> Option<&'static str> {
    Some(match kind {
        "permission_prompt" => "waiting_permission",
        "agent_needs_input" => "waiting_input",
        "elicitation_dialog" | "elicitation_url_dialog" => "waiting_dialog",
        "idle_prompt" => "idle",
        _ => return None,
    })
}

pub fn effort(v: Option<Value>) -> Option<String> {
    match v? {
        Value::String(s) if EFFORTS.contains(&s.as_str()) => Some(s),
        _ => None,
    }
}

/// The kept fields of one hook payload, or None.
pub fn record(p: &Payload, ts: &str, pid: i64) -> Option<Line> {
    let event = p
        .str("hook_event_name")
        .filter(|e| EVENTS.contains(&e.as_str()))?;
    let mut out = writer::line(&event, pid, ts);
    if let Some(session) = text(p.get("session_id").as_ref(), 128) {
        out.insert("session_id".into(), session.into());
    }
    let subagent = event == "SubagentStop" || p.has("agent_id") || p.has("agent_type");
    if event == "Notification" {
        // State only; a subagent's notification has no state to give.
        let state = p
            .str("notification_type")
            .and_then(|k| notification_state(&k))?;
        if subagent {
            return None;
        }
        out.insert("state".into(), state.into());
        return Some(out);
    }
    if event == "SessionStart" {
        if let Some(source) = text(p.get("source").as_ref(), 32) {
            out.insert("source".into(), source.into());
        }
    }
    let model = p.field(
        if event == "PostModelSwitch" {
            "to_model"
        } else {
            "model"
        },
        "id",
    );
    if let Some(model) = printable(model.as_ref(), 128) {
        out.insert("model".into(), model.into());
    }
    if event == "PostModelSwitch" {
        // What the switch says about itself: which model the asked name stands for.
        for (key, value, limit) in [
            ("requested_model", p.get("requested_model"), 128),
            ("source", p.get("source"), 32),
        ] {
            if let Some(value) = printable(value.as_ref(), limit) {
                out.insert(key.into(), value.into());
            }
        }
    }
    if let Some(effort) = effort(p.field("effort", "level")) {
        out.insert("effort".into(), effort.into());
    }
    if subagent {
        out.insert("subagent".into(), true.into());
    } else {
        let state = match event.as_str() {
            "UserPromptSubmit" => "working",
            "Stop"
                if non_empty_array(p.get("background_tasks").as_ref())
                    || non_empty_array(p.get("session_crons").as_ref()) =>
            {
                "working"
            }
            "Stop" => "idle",
            "StopFailure" => "failed",
            _ => "",
        };
        if !state.is_empty() {
            out.insert("state".into(), state.into());
        }
    }
    if event == "SessionStart" && out.get("source").and_then(Value::as_str) == Some("startup")
        && p.get("pi_fresh") == Some(Value::Bool(true)) && out.contains_key("session_id") {
        out.insert("pi_fresh".into(), true.into());
    }
    Some(out)
}

/// The main prompt's ID on its prompt, notification and final lines, and a
/// final failure's code.
fn add_prompt(p: &Payload, out: &mut Line) {
    let event = out["event"].as_str().unwrap_or_default().to_owned();
    if out.contains_key("subagent") || !PROMPT_EVENTS.contains(&event.as_str()) {
        return;
    }
    let session_ok = out
        .get("session_id")
        .and_then(Value::as_str)
        .is_some_and(crate::is_uuid);
    let Some(prompt) = p.str("prompt_id").filter(|id| crate::is_uuid(id)) else {
        return;
    };
    if !session_ok {
        return;
    }
    out.insert("prompt_id".into(), prompt.into());
    if event == "StopFailure" {
        if let Some(code) = p
            .str("error")
            .filter(|c| FAILURE_CODES.contains(&c.as_str()))
        {
            out.insert("error_code".into(), code.into());
        }
    }
}

/// The main prompt a question marker names, when this hook takes part in
/// the question correlation.
fn prompt_key(p: &Payload, out: Option<&Line>) -> Option<Vec<u8>> {
    if p.has("agent_id") || p.has("agent_type") {
        return None;
    }
    let event = p.str("hook_event_name")?;
    let takes_part = match event.as_str() {
        "Notification" => {
            out.and_then(|o| o.get("state")).and_then(Value::as_str) == Some("waiting_permission")
        }
        e if QUESTION_END.contains(&e) => p.str("tool_name").as_deref() == Some(QUESTION),
        e => e == "PermissionRequest" || TURN_END.contains(&e),
    };
    let (session, prompt) = (
        p.str("session_id")?.to_lowercase(),
        p.str("prompt_id")?.to_lowercase(),
    );
    (takes_part && crate::is_uuid(&session) && crate::is_uuid(&prompt))
        .then(|| format!("{session} {prompt}").into_bytes())
}

/// Applies a question marker under the generation lock: an AskUserQuestion
/// permission request sets it, its notice then reports waiting for input,
/// and any other request, the question's end or the turn's end clears it.
fn correlate(lock: &File, key: &[u8], p: &Payload, out: &mut Option<Line>) -> Option<()> {
    let info = lock.metadata().ok()?;
    // SAFETY: geteuid has no preconditions.
    if !info.file_type().is_file() || info.uid() != unsafe { libc::geteuid() } || info.nlink() != 1
    {
        return None;
    }
    let mut held = Vec::new();
    let mut f = lock;
    f.seek(SeekFrom::Start(0)).ok()?;
    f.take(key.len() as u64 + 1).read_to_end(&mut held).ok()?;
    let same = held == key;
    let event = p.str("hook_event_name")?;
    if event == "PermissionRequest" && p.str("tool_name").as_deref() == Some(QUESTION) {
        if !same {
            lock.set_len(0).ok()?;
            f.seek(SeekFrom::Start(0)).ok()?;
            f.write_all(key).ok()?;
        }
    } else if same {
        if event == "Notification" {
            if let Some(o) = out.as_mut() {
                o.insert("state".into(), "waiting_input".into());
            }
        } else {
            lock.set_len(0).ok()?;
        }
    }
    Some(())
}

/// `agent-observe`: one Claude hook.
pub fn hook(run: &Run) {
    let ts = crate::timestamp(std::time::SystemTime::now());
    let Some(gen) = writer::selector() else {
        return;
    };
    let Some(raw) = crate::read_stdin(PAYLOAD_BYTES).filter(|r| r.len() <= PAYLOAD_BYTES) else {
        return;
    };
    let Some(p) = Payload::parse(&raw) else {
        return;
    };
    let mut out = record(&p, &ts, crate::parent_pid());
    if let Some(o) = out.as_mut() {
        add_prompt(&p, o);
    }
    match prompt_key(&p, out.as_ref()) {
        Some(key) => writer::locked(run, &gen, |lock| {
            // An unavailable marker leaves the ordinary state.
            let _ = correlate(lock, &key, &p, &mut out);
            out
        }),
        None => {
            if let Some(o) = out {
                writer::write(run, &gen, o);
            }
        }
    }
}

/// The kept fields of one status line payload. Context is the window size
/// with the used percentage; used tokens are the current request's input,
/// cache-creation and cache-read tokens (the documented basis of the
/// percentage), kept only when all three are reported.
pub fn statusline_record(
    p: &Payload,
    ts: &str,
    pid: i64,
    wrapped: bool,
    handover: Option<&str>,
) -> Line {
    let mut out = writer::line("statusline", pid, ts);
    out.insert("wrapped".into(), wrapped.into());
    if let Some(h) = handover {
        out.insert("handover".into(), h.into());
    }
    if let Some(session) = text(p.get("session_id").as_ref(), 128) {
        out.insert("session_id".into(), session.into());
    }
    selection(
        &mut out,
        printable(p.field("model", "id").as_ref(), 128),
        p.field("effort", "level"),
    );
    // The agent's own name for the model, for people to read; the ID above
    // stays the value.
    let model = p.get("model").filter(Value::is_object);
    let name = printable(model.as_ref().and_then(|m| m.get("display_name")), 128);
    if let (Some(name), true) = (name, out.contains_key("model")) {
        out.insert("model_name".into(), name.into());
    }
    if let Some(version) = printable(p.get("version").as_ref(), 32) {
        out.insert("version".into(), version.into());
    }
    if let Some(w) = p.get("context_window").filter(Value::is_object) {
        let size = count(w.get("context_window_size"), CONTEXT_TOKENS).filter(|&s| s > 0);
        if let (Some(size), Some(pct)) = (size, count(w.get("used_percentage"), 100)) {
            out.insert("ctx_size".into(), size.into());
            out.insert("ctx_pct".into(), pct.into());
            if let Some(used) = used_tokens(w.get("current_usage")) {
                out.insert("ctx_used".into(), used.into());
            }
        }
    }
    plan_session(p, &mut out);
    out
}

/// A complete selection read has one model and the result of reading its
/// level. A missing/null level is different from a filtered native value.
pub fn selection(out: &mut Line, model: Option<String>, level: Option<Value>) {
    out.insert("selection_read".into(), true.into());
    let Some(model) = model else { return };
    out.insert("model".into(), model.into());
    match level {
        None => {
            out.insert("effort_kind".into(), "unreported".into());
        }
        Some(Value::Null) => {
            out.insert("effort_kind".into(), "default".into());
        }
        value => {
            if let Some(level) = effort(value) {
                out.insert("effort".into(), level.into());
            }
        }
    }
}

/// The sum of a usage object's input, cache-creation and cache-read tokens.
pub fn used_tokens(usage: Option<&Value>) -> Option<u64> {
    let usage = usage.filter(|u| u.is_object())?;
    let mut sum = 0;
    for key in [
        "input_tokens",
        "cache_creation_input_tokens",
        "cache_read_input_tokens",
    ] {
        sum += count(usage.get(key), CONTEXT_TOKENS)?;
    }
    (sum <= CONTEXT_TOKENS).then_some(sum)
}

/// Claude's plan windows (five_hour as 5h, seven_day as week) and session
/// totals. No Claude report proves API-key billing, so its cost is always
/// an estimate.
fn plan_session(p: &Payload, out: &mut Line) {
    let mut windows = Vec::new();
    if let Some(limits) = p.get("rate_limits") {
        for (key, name) in [("five_hour", "5h"), ("seven_day", "week")] {
            let w = limits.get(key).filter(|w| w.is_object());
            if let Some(used) = w.and_then(|w| used_percent(w.get("used_percentage"))) {
                windows.push(window(
                    name,
                    used,
                    w.and_then(|w| epoch(w.get("resets_at"))),
                ));
            }
        }
    }
    if !windows.is_empty() {
        out.insert("plan".into(), windows.into());
    }
    if let Some(spent) = p.get("cost").filter(Value::is_object) {
        if let Some(usd) = cost(spent.get("total_cost_usd")) {
            out.insert("cost_usd".into(), usd.into());
            out.insert("cost_est".into(), true.into());
        }
        for (key, name) in [
            ("total_lines_added", "lines_added"),
            ("total_lines_removed", "lines_removed"),
        ] {
            if let Some(n) = count(spent.get(key), LINES_LIMIT) {
                out.insert(name.into(), n.into());
            }
        }
    }
    if let Some(cache) = p.get("prompt_cache").filter(Value::is_object) {
        if let Some(warm) = cache.get("warm").and_then(Value::as_bool) {
            out.insert("cache_warm".into(), warm.into());
        }
        if let Some(expires) = epoch(cache.get("expires_at")) {
            out.insert("cache_expires".into(), expires.into());
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rec(raw: &str) -> Option<Line> {
        let p = Payload::parse(raw.as_bytes()).unwrap();
        let mut out = record(&p, "t", 7);
        if let Some(o) = out.as_mut() {
            add_prompt(&p, o);
        }
        out
    }

    const S: &str = "0f8fad5b-d9cb-469f-a165-70867728950e";
    const P: &str = "ecae7316-38d8-46f3-83af-c15456a42930";

    #[test]
    fn states() {
        let stop = rec(&format!(r#"{{"hook_event_name":"Stop","session_id":"{S}","prompt_id":"{P}","background_tasks":[1]}}"#)).unwrap();
        assert_eq!(stop["state"], "working");
        assert_eq!(stop["prompt_id"], P);
        let fail = rec(&format!(r#"{{"hook_event_name":"StopFailure","session_id":"{S}","prompt_id":"{P}","error":"rate_limit"}}"#)).unwrap();
        assert_eq!(
            (fail["state"].as_str(), fail["error_code"].as_str()),
            (Some("failed"), Some("rate_limit"))
        );
        assert!(rec(r#"{"hook_event_name":"Notification","notification_type":"other"}"#).is_none());
        assert!(rec(
            r#"{"hook_event_name":"Notification","notification_type":"idle_prompt","agent_id":"a"}"#
        )
        .is_none());
        let sub = rec(r#"{"hook_event_name":"Stop","agent_type":"x","model":{"id":"m"}}"#).unwrap();
        assert!(sub["subagent"] == true && !sub.contains_key("state"));
        assert!(rec(r#"{"hook_event_name":"PermissionRequest"}"#).is_none());
        assert!(rec(r#"{"hook_event_name":"PostModelRequest","status":"completed"}"#).is_none());
    }

    #[test]
    fn model_switch() {
        let line = |more: &str| {
            let raw = format!(r#"{{"hook_event_name":"PostModelSwitch","session_id":"{S}","from_model":"a","to_model":"b"{more}}}"#);
            rec(&raw).unwrap()
        };
        let whole = line(r#","requested_model":"opus","source":"command""#);
        assert_eq!(whole["model"], "b");
        assert!(!whole.contains_key("from_model"));
        assert_eq!(whole["requested_model"], "opus");
        assert_eq!(whole["source"], "command");
        let long = "x".repeat(129);
        for key in ["requested_model", "source"] {
            for value in ["null", "7", r#""""#, r#""a\nb""#, r#""é""#, &format!(r#""{long}""#)] {
                let got = line(&format!(r#","{key}":{value}"#));
                assert!(!got.contains_key(key) && got["model"] == "b", "{key} {value}");
            }
        }
        let other = rec(r#"{"hook_event_name":"Stop","requested_model":"b","source":"command"}"#).unwrap();
        assert!(["requested_model", "source"].iter().all(|k| !other.contains_key(*k)));
    }

    #[test]
    fn statusline_model_name() {
        let line = |model: &str| {
            let raw = format!(r#"{{"model":{model},"effort":{{"level":"high"}}}}"#);
            statusline_record(&Payload::parse(raw.as_bytes()).unwrap(), "t", 1, true, None)
        };
        let named =
            line(r#"{"id":"claude-sonnet-4-6[1m]","display_name":"Sonnet 4.6 (1M context)"}"#);
        assert_eq!(named["model"], "claude-sonnet-4-6[1m]");
        assert_eq!(named["model_name"], "Sonnet 4.6 (1M context)");
        for unnamed in [
            r#"{"id":"m"}"#,
            r#"{"id":"m","display_name":null}"#,
            r#"{"id":"m","display_name":""}"#,
            r#"{"id":"m","display_name":"a\nb"}"#,
            r#"{"display_name":"Opus 5.6"}"#,
            r#""m""#,
        ] {
            assert!(!line(unnamed).contains_key("model_name"), "{unnamed}");
        }
    }

    #[test]
    fn statusline_context() {
        let p = Payload::parse(
            br#"{"context_window":{"context_window_size":1000,"used_percentage":4,"current_usage":{"input_tokens":1,"cache_creation_input_tokens":2,"cache_read_input_tokens":3}},"cost":{"total_cost_usd":0.52208}}"#,
        )
        .unwrap();
        let out = statusline_record(&p, "t", 1, true, None);
        assert_eq!(
            (
                out["ctx_size"].as_u64(),
                out["ctx_pct"].as_u64(),
                out["ctx_used"].as_u64()
            ),
            (Some(1000), Some(4), Some(6))
        );
        assert_eq!(out["cost_usd"].as_f64(), Some(0.5221));
    }
}
