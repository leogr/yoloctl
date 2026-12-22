//! Pi's extension reads its foreground selection synchronously and reports
//! only the final assistant of a settled run. No prompt or transcript enters
//! this reader.
use crate::payload::{printable, Payload};
use crate::writer::{self, Line};
use crate::Run;
use serde_json::Value;

pub fn record(p: &Payload, ts: &str, pid: i64) -> Option<Line> {
    let event = p.str("event")?;
    if !matches!(event.as_str(), "statusline" | "UserPromptSubmit" | "pi_settled" | "SessionEnd") {
        return None;
    }
    let mut out = writer::line(&event, pid, ts);
    if let Some(id) = p.str("session_id").filter(|s| crate::is_uuid(s)) {
        out.insert("session_id".into(), id.into());
    }
    match event.as_str() {
        "statusline" => {
            out.insert("wrapped".into(), false.into());
            out.insert("selection_read".into(), true.into());
            if let Some(model) = printable(p.get("model").as_ref(), 128) {
                out.insert("model".into(), model.into());
                if let Some(provider) = printable(p.get("provider").as_ref(), 128) {
                    out.insert("model_provider".into(), provider.into());
                }
                match p.get("effort") {
                    None | Some(Value::Null) => {
                        out.insert("effort_kind".into(), "unreported".into());
                    }
                    Some(Value::String(level)) if ["off", "minimal", "low", "medium", "high", "xhigh", "max"].contains(&level.as_str()) => {
                        out.insert("effort".into(), level.into());
                    }
                    _ => {}
                }
            }
        }
        "UserPromptSubmit" => {
            out.insert("state".into(), "working".into());
        }
        "pi_settled" => {
            let state = p.str("state").filter(|s| matches!(s.as_str(), "idle" | "failed"))?;
            if state == "failed" && p.str("code").as_deref() == Some("anthropic_refusal") {
                out.insert("error_code".into(), "anthropic_refusal".into());
            }
            out.insert("state".into(), state.into());
            if let Some(model) = printable(p.get("turn_model").as_ref(), 128) {
                out.insert("turn_model".into(), model.into());
                if let Some(provider) = printable(p.get("turn_provider").as_ref(), 128) {
                    out.insert("turn_provider".into(), provider.into());
                }
            }
        }
        _ => {}
    }
    Some(out)
}

pub fn hook(run: &Run) {
    let Some(selector) = writer::selector() else {
        return;
    };
    let Some(raw) = crate::read_stdin(writer::LINE_BYTES).filter(|r| r.len() <= writer::LINE_BYTES) else {
        return;
    };
    let Some(payload) = Payload::parse(&raw) else {
        return;
    };
    if let Some(line) = record(&payload, &crate::timestamp(std::time::SystemTime::now()), crate::parent_pid()) {
        writer::write(run, &selector, line);
    }
}
