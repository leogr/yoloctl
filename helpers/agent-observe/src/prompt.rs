use crate::writer::{open, DIR_FLAGS};
use serde_json::json;
use std::fs::File;
use std::io::{self, Read, Write};
use std::os::fd::AsRawFd;

pub(crate) const GUEST_ROOT: &str = "/usr/local/share/yoloctl/prompt";
const LEAF: &str = "AGENTS.md";

pub(crate) fn hook(root: &str) {
    let Some(text) = read_prompt(root) else {
        return;
    };
    let output = json!({
        "hookSpecificOutput": {
            "hookEventName": "SessionStart",
            "additionalContext": text,
        },
    });
    let _ = writeln!(io::stdout().lock(), "{output}");
}

fn read_prompt(root: &str) -> Option<String> {
    let target = String::from_utf8(crate::env("YOLOCTL_PROMPT_FILE")?).ok()?;
    let (name, leaf) = target
        .strip_prefix(GUEST_ROOT)?
        .strip_prefix('/')?
        .split_once('/')?;
    // Match the name syntax accepted by layout.ValidateName.
    let mut bytes = name.bytes();
    if leaf != LEAF
        || !(2..=63).contains(&name.len())
        || !bytes.next()?.is_ascii_alphanumeric()
        || !bytes.all(|c| c.is_ascii_alphanumeric() || matches!(c, b'_' | b'-' | b'.'))
    {
        return None;
    }

    let parent = open(libc::AT_FDCWD, root, DIR_FLAGS)?;
    let dir = open(parent.as_raw_fd(), name, DIR_FLAGS)?;
    let mut file = File::from(open(
        dir.as_raw_fd(),
        LEAF,
        libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_CLOEXEC | libc::O_NONBLOCK,
    )?);
    if !file.metadata().ok()?.is_file() {
        return None;
    }
    let mut text = String::new();
    file.read_to_string(&mut text).ok()?;
    Some(text)
}
