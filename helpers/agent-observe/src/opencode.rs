//! OpenCode's prompt record: its plugin passes one prompt envelope, of
//! exactly the keys `event`, `session_id`, `prompt_id` and `created`.

use crate::writer;
use crate::Run;
use serde_json::Value;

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

/// `agent-observe-opencode`: one prompt envelope.
pub fn hook(run: &Run) {
    let Some(gen) = writer::generation() else {
        return;
    };
    let Some(raw) = crate::read_stdin(ENVELOPE_BYTES).filter(|r| r.len() <= ENVELOPE_BYTES) else {
        return;
    };
    let Ok(Value::Object(p)) = serde_json::from_slice::<Value>(&raw) else {
        return;
    };
    if !p.keys().map(String::as_str).eq(KEYS.iter().copied()) {
        return;
    }
    let (Some(event), Some(session), Some(prompt)) = (
        p["event"].as_str(),
        p["session_id"].as_str(),
        p["prompt_id"].as_str(),
    ) else {
        return;
    };
    let created = p["created"]
        .as_u64()
        .filter(|&c| c > 0 && c <= CREATED_LIMIT);
    let session_ok = session.is_empty() || opencode_id(session, "ses_");
    let Some(created) =
        created.filter(|_| EVENTS.contains(&event) && session_ok && opencode_id(prompt, "msg_"))
    else {
        return;
    };
    let ts = format!(
        "{}.{:03}Z",
        crate::civil((created / 1000) as i64),
        created % 1000
    );
    let mut out = writer::line(event, crate::parent_pid(), &ts);
    out.insert("session_id".into(), session.into());
    out.insert("prompt_id".into(), prompt.into());
    writer::write(run, &gen, out);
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
