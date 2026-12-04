//! Validate effective mount intent against the selected compiled policy.
use crate::{fs::clean_absolute, record::Config};
use serde::Deserialize;

#[derive(Default, Deserialize)]
struct Policy {
    include_workdir: Option<bool>,
    #[serde(default)]
    read_only: Vec<String>,
    #[serde(default)]
    read_write: Vec<String>,
}
#[derive(Deserialize)]
struct Document {
    filesystem_policy: Option<Policy>,
}

pub fn validate(config: &Config, raw: &[u8]) -> Result<(), String> {
    config.validate()?;
    if raw.is_empty() || raw.len() > 1 << 20 {
        return Err("missing or unbounded runtime policy".into());
    }
    let mut docs = serde_yaml_ng::Deserializer::from_slice(raw);
    let doc = docs.next().ok_or("missing runtime workspace policy")?;
    let mut value = serde_yaml_ng::Value::deserialize(doc).map_err(|e| e.to_string())?;
    value.apply_merge().map_err(|e| e.to_string())?;
    let policy = serde_yaml_ng::from_value::<Document>(value)
        .map_err(|e| e.to_string())?
        .filesystem_policy
        .ok_or("missing filesystem policy")?;
    let include = policy.include_workdir.ok_or("missing include_workdir")?;
    let covered = |parent: &str, child: &str| {
        parent == child
            || child
                .strip_prefix(parent.trim_end_matches('/'))
                .is_some_and(|tail| tail.starts_with('/'))
    };
    let mut readable = false;
    let mut writable = false;
    for name in &policy.read_only {
        if !clean_absolute(name.as_bytes()) {
            return Err("invalid runtime policy filesystem path".into());
        }
        readable |= covered(name, &config.workdir);
    }
    for name in &policy.read_write {
        if !clean_absolute(name.as_bytes()) {
            return Err("invalid runtime policy filesystem path".into());
        }
        let parent = covered(name, &config.workdir);
        if config.workspace_read_only && (parent || covered(&config.workdir, name)) {
            return Err("read-only runtime policy contains an overlapping write grant".into());
        }
        writable |= parent;
    }
    if (config.workspace_read_only && (include || !readable))
        || (!config.workspace_read_only && !writable)
    {
        return Err("runtime bootstrap disagrees with workspace policy".into());
    }
    Ok(())
}
