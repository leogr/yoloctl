//! An agent's JSON input. Only the keys a mode uses are decoded: every other
//! value is skipped whatever it holds (any depth, any escape), so a tool's
//! input can never cost the line. A used key whose value cannot be decoded
//! counts as absent.

use serde_json::value::RawValue;
use serde_json::Value;
use std::collections::BTreeMap;

pub struct Payload(BTreeMap<String, Box<RawValue>>);

impl Payload {
    /// The top-level object of `raw`, or None.
    pub fn parse(raw: &[u8]) -> Option<Payload> {
        serde_json::from_slice(raw).ok().map(Payload)
    }

    pub fn has(&self, key: &str) -> bool {
        self.0.contains_key(key)
    }

    pub fn get(&self, key: &str) -> Option<Value> {
        serde_json::from_str(self.0.get(key)?.get()).ok()
    }

    pub fn str(&self, key: &str) -> Option<String> {
        match self.get(key)? {
            Value::String(s) => Some(s),
            _ => None,
        }
    }

    /// `key`, or its `inner` member when it is an object.
    pub fn field(&self, key: &str, inner: &str) -> Option<Value> {
        match self.get(key)? {
            Value::Object(mut m) => m.remove(inner),
            v => Some(v),
        }
    }
}

/// A string of 1 to `limit` characters.
pub fn text(v: Option<&Value>, limit: usize) -> Option<String> {
    match v? {
        Value::String(s) if !s.is_empty() && s.chars().count() <= limit => Some(s.clone()),
        _ => None,
    }
}

/// A text of printable ASCII only.
pub fn printable(v: Option<&Value>, limit: usize) -> Option<String> {
    text(v, limit).filter(|s| s.bytes().all(|c| (0x20..=0x7e).contains(&c)))
}

/// A whole number in [0, limit].
pub fn count(v: Option<&Value>, limit: u64) -> Option<u64> {
    v?.as_u64().filter(|&n| n <= limit)
}

/// A number, whole or not.
pub fn number(v: Option<&Value>) -> Option<f64> {
    match v? {
        Value::Number(n) => n.as_f64(),
        _ => None,
    }
}

/// Is `v` a non-empty array?
pub fn non_empty_array(v: Option<&Value>) -> bool {
    matches!(v, Some(Value::Array(a)) if !a.is_empty())
}

/// `[a-z][A-Za-z0-9_]{0,31}`
pub fn error_code(c: &str) -> bool {
    let b = c.as_bytes();
    (1..=32).contains(&b.len())
        && b[0].is_ascii_lowercase()
        && b.iter().all(|&x| x.is_ascii_alphanumeric() || x == b'_')
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn unused_values_are_skipped() {
        let deep = format!("{}{}", "[".repeat(100_000), "]".repeat(100_000));
        let raw = format!(
            r#"{{"tool_input":{deep},"prompt":"\ud800 alone","a":1,"a":2,"session_id":"x"}}"#
        );
        let p = Payload::parse(raw.as_bytes()).unwrap();
        assert_eq!(p.str("session_id").as_deref(), Some("x"));
        assert_eq!(p.get("a"), Some(Value::from(2)));
        assert!(p.has("tool_input") && p.get("tool_input").is_none() && p.get("prompt").is_none());
        assert!(Payload::parse(b"[1]").is_none() && Payload::parse(b"{} x").is_none());
    }

    #[test]
    fn values() {
        let p =
            Payload::parse(br#"{"m":{"id":"opus"},"n":"x","c":5,"f":5.0,"t":true,"e":[],"l":[0]}"#)
                .unwrap();
        assert_eq!(p.field("m", "id"), Some(Value::from("opus")));
        assert_eq!(p.field("n", "id"), Some(Value::from("x")));
        assert_eq!(count(p.get("c").as_ref(), 5), Some(5));
        assert_eq!(count(p.get("c").as_ref(), 4), None);
        assert_eq!(count(p.get("f").as_ref(), 9), None);
        assert_eq!(count(p.get("t").as_ref(), 9), None);
        assert_eq!(number(p.get("f").as_ref()), Some(5.0));
        assert!(!non_empty_array(p.get("e").as_ref()) && non_empty_array(p.get("l").as_ref()));
        assert_eq!(printable(Some(&Value::from("a\u{e9}")), 9), None);
        assert_eq!(text(Some(&Value::from("")), 9), None);
    }
}
