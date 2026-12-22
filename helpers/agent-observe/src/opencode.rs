//! OpenCode prompt, compaction and foreground evidence share the generation
//! writer. Only the prompt events carry a prompt ID.

use crate::payload::{count, error_code, printable};
use crate::writer::{self, Line};
use crate::Run;
use serde_json::{Map, Value};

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
const COMPACTION_EVENT: &str = "opencode_compacted";
const DELETED_EVENT: &str = "opencode_deleted";
const RUNTIME_KEYS: &[&str] = &[
    "event",
    "session_id",
    "created",
    "sample",
    "route_verified",
    "route_home",
    "directory",
    "model",
    "model_source",
    "effort",
    "version",
    "state",
    "error_code",
    "ctx_used",
    "ctx_size",
    "report_version",
    "selection_read",
    "model_provider",
    "effort_kind",
    "turn_provider",
    "turn_model",
    "turn_effort",
    "turn_effort_kind",
    "created_at",
    "fresh",
    "plan",
    "started_at",
    "compacted_at",
];

/// `agent-observe-opencode`: one small envelope from the installed plugin.
pub fn hook(run: &Run) {
    let Some(gen) = writer::selector() else {
        return;
    };
    let Some(raw) = crate::read_stdin(writer::LINE_BYTES).filter(|r| r.len() <= writer::LINE_BYTES)
    else {
        return;
    };
    let Ok(Value::Object(payload)) = serde_json::from_slice::<Value>(&raw) else {
        return;
    };
    if let Some(record) = record(&payload, crate::parent_pid(), gen.starts_with("launch-")) {
        writer::write(run, &gen, record);
    }
}

fn record(payload: &Map<String, Value>, pid: i64, untracked: bool) -> Option<Line> {
    let event = payload.get("event")?.as_str()?;
    let session = match payload.get("session_id") {
        Some(value) => value.as_str()?,
        None if untracked => "",
        None => return None,
    };
    if untracked && event != RUNTIME_EVENT {
        return None;
    }
    let created = count(payload.get("created"), CREATED_LIMIT).filter(|&n| n > 0)?;
    let ts = format!(
        "{}.{:03}Z",
        crate::civil((created / 1000) as i64),
        created % 1000
    );
    let mut out = writer::line(event, pid, &ts);
    if event == RUNTIME_EVENT {
        if payload.keys().any(|k| !RUNTIME_KEYS.contains(&k.as_str())) {
            return None;
        }
        let sample = payload.get("sample")?.as_u64().filter(|&n| n > 0)?;
        out.insert("sample".into(), sample.into());
        let v2 = payload.get("report_version").and_then(Value::as_u64);
        if payload.contains_key("report_version") && v2 != Some(2) {
            return None;
        }
        if v2 == Some(2) {
            out.insert("report_version".into(), 2.into());
        }
        let route_verified = payload.get("route_verified").and_then(Value::as_bool) == Some(true);
        let home = payload.get("route_home").and_then(Value::as_bool) == Some(true);
        let private_route = untracked && v2 == Some(2);
        if (!untracked || private_route) && route_verified {
            out.insert("route_verified".into(), true.into());
        }
        if !untracked && session.is_empty() && !home {
            // Leaving a verified root invalidates selection without naming it.
            if !route_verified
                || payload.keys().any(|k| {
                    !matches!(
                        k.as_str(),
                        "event"
                            | "session_id"
                            | "created"
                            | "sample"
                            | "route_verified"
                            | "selection_read"
                            | "report_version"
                    )
                })
            {
                return None;
            }
            if payload.get("selection_read").and_then(Value::as_bool) == Some(true) {
                out.insert("selection_read".into(), true.into());
            }
        } else {
            if !session.is_empty() && !opencode_id(session, "ses_")
                || home && (!session.is_empty() || !route_verified)
            {
                return None;
            }
            if !untracked || private_route {
                if home {
                    out.insert("route_home".into(), true.into());
                }
                if home || !session.is_empty() {
                    if let Some(dir) =
                        payload
                            .get("directory")
                            .and_then(Value::as_str)
                            .filter(|s| {
                                s.starts_with('/')
                                    && s.len() <= 2048
                                    && !s.chars().any(char::is_control)
                            })
                    {
                        out.insert("directory".into(), dir.into());
                    }
                    if !untracked && !home && route_verified {
                        if let Some(created) =
                            count(payload.get("created_at"), CREATED_LIMIT).filter(|&n| n > 0)
                        {
                            out.insert("created_at".into(), created.into());
                            if payload.get("fresh").and_then(Value::as_bool) == Some(true) {
                                out.insert("fresh".into(), true.into());
                            }
                        }
                    }
                }
            }
            if private_route && !session.is_empty() {
                if let (Some(start), Some(end)) = (
                    count(payload.get("started_at"), created).filter(|&n| n > 0),
                    count(payload.get("compacted_at"), created).filter(|&n| n > 0),
                ) {
                    if start <= end {
                        out.insert("started_at".into(), start.into());
                        out.insert("compacted_at".into(), end.into());
                    }
                }
            }
            runtime_values(payload, &mut out);
        }
        if private_route && !session.is_empty() && opencode_id(session, "ses_") {
            out.insert("session_id".into(), session.into());
        }
    } else if event == COMPACTION_EVENT {
        if !opencode_id(session, "ses_")
            || payload.keys().any(|k| {
                !matches!(
                    k.as_str(),
                    "event" | "session_id" | "created" | "manual" | "started_at"
                )
            })
        {
            return None;
        }
        if let Some(value) = payload.get("manual") {
            out.insert("manual".into(), value.as_bool()?.into());
        }
        if let Some(value) = payload.get("started_at") {
            let started = count(Some(value), created).filter(|&n| n > 0)?;
            if !payload.contains_key("manual") {
                return None;
            }
            out.insert("started_at".into(), started.into());
        }
    } else if event == DELETED_EVENT {
        if payload.len() != 3 || !opencode_id(session, "ses_") {
            return None;
        }
    } else {
        if !EVENTS.contains(&event)
            || payload.keys().any(|k| {
                !KEYS.contains(&k.as_str()) && !matches!(k.as_str(), "created_at" | "fresh")
            })
            || !session.is_empty() && !opencode_id(session, "ses_")
        {
            return None;
        }
        let prompt = payload
            .get("prompt_id")?
            .as_str()
            .filter(|s| opencode_id(s, "msg_"))?;
        out.insert("prompt_id".into(), prompt.into());
        if !session.is_empty() {
            if let Some(created) =
                count(payload.get("created_at"), CREATED_LIMIT).filter(|&n| n > 0)
            {
                out.insert("created_at".into(), created.into());
                if payload.get("fresh").and_then(Value::as_bool) == Some(true) {
                    out.insert("fresh".into(), true.into());
                }
            }
        }
    }
    if !untracked {
        out.insert("session_id".into(), session.into());
    }
    Some(out)
}

fn pair(payload: &Map<String, Value>, out: &mut Line, keys: [&str; 4]) {
    let [provider_key, model_key, effort_key, kind_key] = keys;
    let Some(provider) = printable(payload.get(provider_key), 128)
        .filter(|s| !s.is_empty() && !s.contains(['/', '#']))
    else {
        return;
    };
    let Some(model) =
        printable(payload.get(model_key), 128).filter(|s| !s.is_empty() && !s.contains('#'))
    else {
        return;
    };
    let effort = match payload.get(effort_key) {
        None => String::new(),
        Some(Value::String(s)) if s.is_empty() => String::new(),
        Some(value) => {
            let Some(effort) = printable(Some(value), 128).filter(|s| !s.contains('#')) else {
                return;
            };
            effort
        }
    };
    let kind = match payload.get(kind_key) {
        None => "",
        Some(Value::String(kind)) => kind,
        _ => return,
    };
    let valid = match kind {
        "" => crate::claude::EFFORTS.contains(&effort.as_str()) || effort == "off",
        "default" | "unreported" => effort.is_empty(),
        "picker_default" | "variant" => !effort.is_empty(),
        _ => false,
    };
    if !valid {
        return;
    }
    out.insert(provider_key.into(), provider.into());
    out.insert(model_key.into(), model.into());
    if !effort.is_empty() {
        out.insert(effort_key.into(), effort.into());
    }
    if !kind.is_empty() {
        out.insert(kind_key.into(), kind.into());
    }
}

fn runtime_values(payload: &Map<String, Value>, out: &mut Line) {
    let source = payload.get("model_source").and_then(Value::as_str);
    if payload.get("selection_read").and_then(Value::as_bool) == Some(true) {
        out.insert("selection_read".into(), true.into());
        pair(
            payload,
            out,
            ["model_provider", "model", "effort", "effort_kind"],
        );
    } else if let (None, Some(model), Some(source @ ("execution" | "submitted" | "saved"))) = (
        payload.get("report_version"),
        printable(payload.get("model"), 128),
        source,
    ) {
        out.insert("model".into(), model.into());
        out.insert("model_source".into(), source.into());
        if let Some(effort) = crate::claude::effort(payload.get("effort").cloned()) {
            out.insert("effort".into(), effort.into());
        }
    }
    pair(
        payload,
        out,
        [
            "turn_provider",
            "turn_model",
            "turn_effort",
            "turn_effort_kind",
        ],
    );
    if let Some(windows) = payload.get("plan").and_then(Value::as_array) {
        let mut plan = Vec::new();
        let mut seen = std::collections::BTreeSet::new();
        for entry in windows {
            let Some(name) = entry
                .get("w")
                .and_then(Value::as_str)
                .filter(|name| matches!(*name, "rolling" | "week" | "month" | "5h"))
            else {
                continue;
            };
            let Some(used) = crate::plan::used_percent(entry.get("pct")) else {
                continue;
            };
            if seen.insert(name) {
                plan.push(crate::plan::window(
                    name,
                    used,
                    crate::plan::epoch(entry.get("reset")),
                ));
            }
        }
        if !plan.is_empty() {
            out.insert("plan".into(), plan.into());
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
                .filter(|c| {
                    matches!(
                        *c,
                        "provider.auth"
                            | "provider.rate-limit"
                            | "provider.timeout"
                            | "provider.quota"
                            | "provider.no-route"
                            | "provider.invalid-request"
                            | "provider.transport"
                            | "model_not_found"
                            | "modelNotFound"
                    ) || payload.get("report_version").is_none() && error_code(c)
                })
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
    fn compaction_carries_only_the_native_session() {
        let payload = serde_json::json!({
            "event": COMPACTION_EVENT,
            "session_id": "ses_0123456789abAbCdEfGhIjKlMn",
            "created": 1796947200000_u64,
        });
        let mut fields = payload.as_object().unwrap().clone();
        let line = record(&fields, 9, false).unwrap();
        assert_eq!(line["session_id"], fields["session_id"]);
        assert!(!line.contains_key("prompt_id"));
        fields.insert("prompt_id".into(), "msg_0123456789abAbCdEfGhIjKlMn".into());
        assert!(record(&fields, 9, false).is_none());
    }

    #[test]
    fn no_route_keeps_only_the_native_ordering_stamp() {
        let payload = serde_json::json!({
            "event": RUNTIME_EVENT,
            "session_id": "",
            "created": 1796947200000_u64,
            "sample": 4,
            "route_verified": true,
        });
        let mut fields = payload.as_object().unwrap().clone();
        let line = record(&fields, 9, false).unwrap();
        assert_eq!(line["session_id"], "");
        assert_eq!(line["route_verified"], true);
        fields.insert("state".into(), "idle".into());
        assert!(record(&fields, 9, false).is_none());
    }

    #[test]
    fn v2_selection_never_turns_invalid_effort_into_default_or_uses_legacy_model() {
        let payload = serde_json::json!({
            "event": RUNTIME_EVENT,
            "session_id": "ses_0123456789abAbCdEfGhIjKlMn",
            "created": 1796947200000_u64,
            "sample": 1,
            "route_verified": true,
            "report_version": 2,
            "selection_read": true,
            "model_provider": "test",
            "model": "m",
            "effort_kind": "default",
        });
        let mut fields = payload.as_object().unwrap().clone();
        assert_eq!(record(&fields, 9, false).unwrap()["effort_kind"], "default");
        fields.insert("effort".into(), "bad#v".into());
        let line = record(&fields, 9, false).unwrap();
        assert_eq!(line["selection_read"], true);
        assert!(!line.contains_key("model"));
        fields.remove("selection_read");
        fields.insert("model_source".into(), "execution".into());
        assert!(!record(&fields, 9, false).unwrap().contains_key("model"));
        fields.insert("report_version".into(), "2".into());
        assert!(record(&fields, 9, false).is_none());
    }

    #[test]
    fn ids() {
        assert!(opencode_id("ses_0123456789abAbCdEfGhIjKlMn", "ses_"));
        assert!(!opencode_id("ses_0123456789aBAbCdEfGhIjKlMn", "ses_"));
        assert!(!opencode_id("msg_0123456789abAbCdEfGhIjKlM", "msg_"));
    }
}
