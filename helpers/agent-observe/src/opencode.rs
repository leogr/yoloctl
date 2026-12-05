//! OpenCode prompt evidence and foreground observations share the existing
//! generation writer. Only the prompt events carry a prompt ID.

use crate::payload::{count, error_code, printable};
use crate::writer::{self, Line};
use crate::Run;
use serde_json::{Map, Value};

const ENVELOPE_BYTES: usize = 1024;
const EVENTS: &[&str] = &["opencode_candidate", "opencode_foreground"];
const KEYS: &[&str] = &["created", "event", "prompt_id", "session_id"];
/// The last millisecond of year 9999.
const CREATED_LIMIT: u64 = 253_402_300_799_999;

/// `<prefix>` then 12 lowercase hex digits and 14 letters or digits.
fn opencode_id(s: &str, prefix: &str) -> bool {
    let Some(rest) = s.strip_prefix(prefix) else {
        return false;
    };
    let b = rest.as_bytes();
    b.len() == 26
        && b[..12]
            .iter()
            .all(|c| c.is_ascii_digit() || (b'a'..=b'f').contains(c))
        && b[12..].iter().all(u8::is_ascii_alphanumeric)
}

const RUNTIME_EVENT: &str = "opencode_runtime";
const RUNTIME_KEYS: &[&str] = &[
    "event",
    "session_id",
    "created",
    "sample",
    "model",
    "model_source",
    "effort",
    "version",
    "state",
    "error_code",
    "ctx_used",
    "ctx_size",
];

/// `agent-observe-opencode`: one small envelope from the installed plugin.
pub fn hook(run: &Run) {
    let Some(gen) = writer::generation() else {
        return;
    };
    let Some(raw) = crate::read_stdin(ENVELOPE_BYTES).filter(|r| r.len() <= ENVELOPE_BYTES) else {
        return;
    };
    let Ok(Value::Object(payload)) = serde_json::from_slice::<Value>(&raw) else {
        return;
    };
    if let Some(record) = record(&payload, crate::parent_pid()) {
        writer::write(run, &gen, record);
    }
}

fn record(payload: &Map<String, Value>, pid: i64) -> Option<Line> {
    let event = payload.get("event")?.as_str()?;
    let session = payload.get("session_id")?.as_str()?;
    let created = count(payload.get("created"), CREATED_LIMIT).filter(|&n| n > 0)?;
    let ts = format!(
        "{}.{:03}Z",
        crate::civil((created / 1000) as i64),
        created % 1000
    );
    let mut out = writer::line(event, pid, &ts);
    if event == RUNTIME_EVENT {
        if !opencode_id(session, "ses_")
            || payload.keys().any(|k| !RUNTIME_KEYS.contains(&k.as_str()))
        {
            return None;
        }
        let sample = payload.get("sample")?.as_u64().filter(|&n| n > 0)?;
        out.insert("sample".into(), sample.into());
        runtime_values(payload, &mut out);
    } else {
        if !EVENTS.contains(&event)
            || !payload.keys().map(String::as_str).eq(KEYS.iter().copied())
            || !session.is_empty() && !opencode_id(session, "ses_")
        {
            return None;
        }
        let prompt = payload
            .get("prompt_id")?
            .as_str()
            .filter(|s| opencode_id(s, "msg_"))?;
        out.insert("prompt_id".into(), prompt.into());
    }
    out.insert("session_id".into(), session.into());
    Some(out)
}

fn runtime_values(payload: &Map<String, Value>, out: &mut Line) {
    let source = payload.get("model_source").and_then(Value::as_str);
    if let (Some(model), Some(source @ ("execution" | "submitted" | "saved"))) =
        (printable(payload.get("model"), 128), source)
    {
        out.insert("model".into(), model.into());
        out.insert("model_source".into(), source.into());
        if let Some(effort) = crate::claude::effort(payload.get("effort").cloned()) {
            out.insert("effort".into(), effort.into());
        }
    }
    if let Some(version) = printable(payload.get("version"), 32) {
        out.insert("version".into(), version.into());
    }
    if let Some(state @ ("working" | "idle" | "waiting_permission" | "waiting_input" | "failed")) =
        payload.get("state").and_then(Value::as_str)
    {
        out.insert("state".into(), state.into());
        if state == "failed" {
            if let Some(code) = payload
                .get("error_code")
                .and_then(Value::as_str)
                .filter(|c| error_code(c))
            {
                out.insert("error_code".into(), code.into());
            }
        }
    }
    if let Some(used) = count(payload.get("ctx_used"), crate::claude::CONTEXT_TOKENS) {
        match payload.get("ctx_size") {
            None => {
                out.insert("ctx_used".into(), used.into());
            }
            Some(size) => {
                if let Some(size) =
                    count(Some(size), crate::claude::CONTEXT_TOKENS).filter(|&n| n > 0)
                {
                    out.insert("ctx_used".into(), used.into());
                    out.insert("ctx_size".into(), size.into());
                    // Match the OpenCode sidebar's operation order.
                    let percent = ((used as f64 / size as f64) * 100.0).round() as u64;
                    out.insert("ctx_pct".into(), percent.into());
                }
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ids() {
        assert!(opencode_id("ses_0123456789abAbCdEfGhIjKlMn", "ses_"));
        assert!(!opencode_id("ses_0123456789aBAbCdEfGhIjKlMn", "ses_"));
        assert!(!opencode_id("msg_0123456789abAbCdEfGhIjKlM", "msg_"));
    }
}
