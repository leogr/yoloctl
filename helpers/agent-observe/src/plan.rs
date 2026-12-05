//! The plan and session groups' values, within the reader's bounds
//! (internal/agentsession/observe/plan.go).

use serde_json::{json, Value};

/// A plan window's used percent; it may pass 100 (observe.PercentLimit).
pub const PERCENT_LIMIT: u64 = 100_000;
/// Unix seconds before year 10000 (observe.EpochLimit).
pub const EPOCH_LIMIT: u64 = 253_402_300_800;
const COST_LIMIT: f64 = 1_000_000.0;
pub const LINES_LIMIT: u64 = 1_000_000_000;

/// A reported percent, rounded to a whole number, in [0, PERCENT_LIMIT].
pub fn used_percent(v: Option<&Value>) -> Option<u64> {
    let n = crate::payload::number(v)?;
    (0.0..=PERCENT_LIMIT as f64)
        .contains(&n)
        .then_some((n + 0.5) as u64)
}

/// A Unix time a box record can store; 0 and anything later are left out.
pub fn epoch(v: Option<&Value>) -> Option<u64> {
    crate::payload::count(v, EPOCH_LIMIT - 1).filter(|&s| s > 0)
}

pub fn window(name: &str, used: u64, reset: Option<u64>) -> Value {
    let mut w = json!({"w": name, "pct": used});
    if let Some(reset) = reset.filter(|&r| r > 0 && r < EPOCH_LIMIT) {
        w["reset"] = reset.into();
    }
    w
}

/// A cost in USD, to four decimals.
pub fn cost(v: Option<&Value>) -> Option<f64> {
    let n = crate::payload::number(v)?;
    (0.0..=COST_LIMIT)
        .contains(&n)
        .then(|| (n * 10_000.0).round() / 10_000.0)
}
