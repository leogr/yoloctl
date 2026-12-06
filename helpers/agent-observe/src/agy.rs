//! The Antigravity CLI (agy) status line's report, and the command it
//! replaced. agy has no system settings layer: its status line is the
//! account's, and `yoloctl account observe` saved the command it replaced in
//! yoloctl-statusline.json beside agy's settings.

use crate::claude::{effort, used_tokens, CONTEXT_TOKENS};
use crate::payload::{count, number, printable, Payload};
use crate::plan::{cost, window};
use crate::statusline::{command, read_settings};
use crate::writer::{self, Line};
use serde_json::Value;

const SAVED: &str = ".gemini/antigravity-cli/yoloctl-statusline.json";

/// agy's documented agent states; initializing and authenticating say
/// nothing about a turn.
fn state(s: &str) -> Option<&'static str> {
    Some(match s {
        "working" | "tool_use" | "reviewing" => "working",
        "idle" => "idle",
        "error" => "failed",
        _ => return None,
    })
}

/// The kept fields of one agy status line payload. A window size of 0 is
/// unknown, which leaves the used tokens alone.
pub fn record(p: &Payload, ts: &str, pid: i64, wrapped: bool, handover: Option<&str>) -> Line {
    let mut out = writer::line("statusline", pid, ts);
    out.insert("wrapped".into(), wrapped.into());
    if let Some(h) = handover {
        out.insert("handover".into(), h.into());
    }
    if let Some(session) = p
        .str("conversation_id")
        .map(|s| s.to_lowercase())
        .filter(|s| crate::is_uuid(s))
    {
        out.insert("session_id".into(), session.into());
    }
    if let Some(model) = p.get("model").filter(Value::is_object) {
        if let Some(id) = printable(model.get("id"), 128) {
            out.insert("model".into(), id.into());
        }
        if let Some(effort) = effort(model.get("effort").cloned()) {
            out.insert("effort".into(), effort.into());
        }
    }
    if let Some(version) = printable(p.get("version").as_ref(), 32) {
        out.insert("version".into(), version.into());
    }
    if let Some(w) = p.get("context_window").filter(Value::is_object) {
        let size = count(w.get("context_window_size"), CONTEXT_TOKENS);
        let pct = number(w.get("used_percentage"))
            .filter(|n| (0.0..=100.0).contains(n))
            .map(|n| (n + 0.5) as u64);
        let used = used_tokens(w.get("current_usage"));
        match (size, pct) {
            (Some(size), Some(pct)) if size > 0 => {
                out.insert("ctx_size".into(), size.into());
                out.insert("ctx_pct".into(), pct.into());
                if let Some(used) = used {
                    out.insert("ctx_used".into(), used.into());
                }
            }
            (Some(0), _) => {
                if let Some(used) = used {
                    out.insert("ctx_used".into(), used.into());
                }
            }
            _ => {}
        }
    }
    if p.get("tool_confirmation_pending") == Some(Value::Bool(true)) {
        out.insert("state".into(), "waiting_permission".into());
    } else if let Some(s) = p.str("agent_state").and_then(|s| state(&s)) {
        out.insert("state".into(), s.into());
    }
    plan_session(p, &mut out);
    out
}

/// agy's quota buckets and the windows they become: the Gemini pool, the
/// third-party (Claude/GPT) pool, then the documented five_hour and weekly.
const BUCKETS: [(&str, &str); 6] = [
    ("gemini-5h", "gemini 5h"),
    ("gemini-weekly", "gemini week"),
    ("3p-5h", "3p 5h"),
    ("3p-weekly", "3p week"),
    ("five_hour", "5h"),
    ("weekly", "week"),
];

/// agy's plan and cost: each quota bucket in BUCKETS that is not disabled,
/// used = 100 x (1 - remaining_fraction); plan_tier; cost.total_usd with its
/// own estimated flag.
fn plan_session(p: &Payload, out: &mut Line) {
    let mut windows = Vec::new();
    if let Some(quota) = p.get("quota") {
        for (key, name) in BUCKETS {
            let Some(w) = quota.get(key).filter(|w| w.is_object()) else {
                continue;
            };
            if w.get("disabled") == Some(&Value::Bool(true)) {
                continue;
            }
            if let Some(left) =
                number(w.get("remaining_fraction")).filter(|n| (0.0..=1.0).contains(n))
            {
                let reset = w
                    .get("reset_time")
                    .and_then(Value::as_str)
                    .and_then(crate::parse_utc);
                let reset = reset.and_then(|r| u64::try_from(r).ok());
                windows.push(window(name, (100.0 * (1.0 - left) + 0.5) as u64, reset));
            }
        }
    }
    if !windows.is_empty() {
        out.insert("plan".into(), windows.into());
    }
    if let Some(tier) = printable(p.get("plan_tier").as_ref(), 32) {
        out.insert("plan_name".into(), tier.into());
    }
    if let Some(spent) = p.get("cost").filter(Value::is_object) {
        if let Some(usd) = cost(spent.get("total_usd")) {
            out.insert("cost_usd".into(), usd.into());
            if let Some(est) = spent.get("estimated").and_then(Value::as_bool) {
                out.insert("cost_est".into(), est.into());
            }
        }
    }
}

/// The status line command `yoloctl account observe` replaced, or None.
pub fn saved_command() -> Option<String> {
    let home = String::from_utf8(crate::env("HOME")?)
        .ok()
        .filter(|h| h.starts_with('/'))?;
    let saved = read_settings(&format!("{home}/{SAVED}"))?;
    if saved.get("v").and_then(Value::as_u64) != Some(1) {
        return None;
    }
    let previous = saved.get("previous")?.as_object()?;
    let kind = previous.get("type").map_or(Some("command"), Value::as_str);
    let enabled = previous.get("enabled").map_or(Some(true), Value::as_bool);
    if kind != Some("command") || enabled != Some(true) {
        return None;
    }
    command(previous.get("command"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn plan_and_cost() {
        let p = Payload::parse(
            br#"{"quota":{"weekly":{"remaining_fraction":0.25,"reset_time":"2026-11-02T00:00:00.5Z"},"five_hour":{"remaining_fraction":1.2}},"plan_tier":"pro","cost":{"total_usd":1.23456,"estimated":false}}"#,
        )
        .unwrap();
        let out = record(&p, "t", 1, false, None);
        assert_eq!(
            out["plan"],
            serde_json::json!([{"w": "week", "pct": 75, "reset": 1793577600}])
        );
        assert_eq!(
            (
                out["plan_name"].as_str(),
                out["cost_usd"].as_f64(),
                out["cost_est"].as_bool()
            ),
            (Some("pro"), Some(1.2346), Some(false))
        );
        let state = |raw: &str| {
            record(
                &Payload::parse(raw.as_bytes()).unwrap(),
                "t",
                1,
                false,
                None,
            )
            .get("state")
            .cloned()
        };
        assert_eq!(
            state(r#"{"agent_state":"tool_use"}"#),
            Some("working".into())
        );
        assert_eq!(
            state(r#"{"agent_state":"idle","tool_confirmation_pending":true}"#),
            Some("waiting_permission".into())
        );
        assert_eq!(state(r#"{"agent_state":"initializing"}"#), None);
    }

    #[test]
    fn quota_pools() {
        let plan = |raw: &str| {
            let out = record(
                &Payload::parse(raw.as_bytes()).unwrap(),
                "t",
                1,
                false,
                None,
            );
            (out.get("plan").cloned(), out.get("plan_name").cloned())
        };
        // The four buckets in agy's order of keys, whole and fractional.
        let (windows, tier) = plan(
            r#"{"quota":{"3p-5h":{"remaining_fraction":1,"reset_in_seconds":60,"reset_time":"2026-11-02T00:00:00Z"},"3p-weekly":{"remaining_fraction":0,"reset_in_seconds":60,"reset_time":"2026-11-03T00:00:00.25Z"},"gemini-5h":{"remaining_fraction":0.25,"reset_in_seconds":60,"reset_time":"2026-11-02T05:00:00Z"},"gemini-weekly":{"remaining_fraction":0.875,"reset_in_seconds":60,"reset_time":"2026-11-04T00:00:00Z"}}}"#,
        );
        assert_eq!(
            windows,
            Some(serde_json::json!([
                {"w": "gemini 5h", "pct": 75, "reset": 1793595600},
                {"w": "gemini week", "pct": 13, "reset": 1793750400},
                {"w": "3p 5h", "pct": 0, "reset": 1793577600},
                {"w": "3p week", "pct": 100, "reset": 1793664000}
            ]))
        );
        assert_eq!(tier, None);
        // A disabled bucket gives no window, even with a fraction; the others
        // and the tier stay. A reset agy spells otherwise drops only the reset.
        let (windows, tier) = plan(
            r#"{"quota":{"3p-5h":{"remaining_fraction":0.5,"disabled":true},"gemini-5h":{"remaining_fraction":0.5,"disabled":false,"reset_time":"2026-11-02T05:00:00+00:00"},"weekly":{"remaining_fraction":0.5,"disabled":true}},"plan_tier":"pro"}"#,
        );
        assert_eq!(
            windows,
            Some(serde_json::json!([{"w": "gemini 5h", "pct": 50}]))
        );
        assert_eq!(tier, Some("pro".into()));
        // Startup: no quota yet, or only disabled buckets, gives no plan.
        assert_eq!(plan(r#"{"agent_state":"initializing"}"#), (None, None));
        assert_eq!(
            plan(r#"{"quota":{"3p-weekly":{"remaining_fraction":0.5,"disabled":true}}}"#),
            (None, None)
        );
    }
}
