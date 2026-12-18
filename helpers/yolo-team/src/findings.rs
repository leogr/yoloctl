//! The read-only checks behind the team reminder.
use crate::{board, layout, ticket};
use std::collections::{BTreeMap, BTreeSet};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};

pub type Texts = BTreeMap<String, String>;

#[derive(Clone, Debug, Eq, Ord, PartialEq, PartialOrd, serde::Serialize, serde::Deserialize)]
pub struct Due {
    pub file: String,
    pub entry: String,
    pub date: String,
    pub source: String,
}

/// Only free-text board cells are prose. Retain the source line number.
fn prose(texts: &Texts) -> Vec<(&str, usize, &str)> {
    let mut result = Vec::new();
    for (name, text) in texts {
        if name == "ARCHIVED.md" {
            continue;
        }
        if name != "BOARD.md" {
            result.extend(
                text.lines()
                    .enumerate()
                    .map(|(index, line)| (name.as_str(), index + 1, line)),
            );
            continue;
        }
        let mut section = 0;
        for (index, line) in text.lines().enumerate() {
            match line {
                "## In progress" => section = 5,
                "## To do" => section = 3,
                "## Done" => section = 4,
                _ => {
                    if let Ok(cells) = board::cells(line, section)
                        && board::ticket_link(cells[0]).is_ok()
                    {
                        let selected = match section {
                            5 => &cells[3..],
                            3 => &cells[2..],
                            4 => &cells[3..],
                            _ => continue,
                        };
                        result.extend(
                            selected
                                .iter()
                                .map(|cell| (name.as_str(), index + 1, *cell)),
                        );
                    }
                }
            }
        }
    }
    result
}

/// Ticket names of archive rows and, separately, of currently Done rows.
pub fn closed_names(texts: &Texts) -> (BTreeSet<String>, BTreeSet<String>) {
    let mut archived = BTreeSet::new();
    if let Some(text) = texts.get("ARCHIVED.md") {
        for line in text.lines() {
            if let Ok(cells) = board::cells(line, 4)
                && let Ok((name, _)) = board::ticket_link(cells[0])
            {
                archived.insert(name);
            }
        }
    }
    let mut closed = archived.clone();
    if let Some(text) = texts.get("BOARD.md")
        && let Some((_, done)) = text.split_once("\n## Done\n")
    {
        for line in done.lines() {
            if let Ok(cells) = board::cells(line, 4)
                && let Ok((name, _)) = board::ticket_link(cells[0])
            {
                closed.insert(name);
            }
        }
    }
    (archived, closed)
}

/// Extract inline Markdown links and leave their labels and destinations out
/// of the surrounding prose. Escapes and nested parentheses are part of a link.
fn markdown(line: &str) -> (String, Vec<&str>) {
    fn closing(text: &str, open: u8, close: u8) -> Option<usize> {
        let mut depth = 1;
        let mut escaped = false;
        for (index, byte) in text.bytes().enumerate() {
            if escaped {
                escaped = false;
                continue;
            }
            if byte == b'\\' {
                escaped = true;
                continue;
            }
            if byte == open {
                depth += 1;
            }
            if byte == close {
                depth -= 1;
                if depth == 0 {
                    return Some(index);
                }
            }
        }
        None
    }
    let mut prose = String::new();
    let mut links = Vec::new();
    let mut rest = line;
    while let Some(open) = rest.find(['[', '`', '\\']) {
        prose.push_str(&rest[..open]);
        let token = &rest[open..];
        if token.starts_with('\\') {
            let end = token[1..].chars().next().map_or(1, |ch| 1 + ch.len_utf8());
            prose.push_str(&token[..end]);
            rest = &token[end..];
            continue;
        }
        if token.starts_with('`') {
            let length = token.bytes().take_while(|byte| *byte == b'`').count();
            let ticks = &token[..length];
            let end = token[length..]
                .find(ticks)
                .map_or(length, |close| length + close + length);
            prose.push_str(&token[..end]);
            rest = &token[end..];
            continue;
        }
        let inner = &token[1..];
        if let Some(end) = closing(inner, b'[', b']')
            && let Some(target) = inner[end + 1..].strip_prefix('(')
            && let Some(close) = closing(target, b'(', b')')
        {
            links.push(target[..close].trim());
            prose.push(' ');
            rest = &target[close + 1..];
        } else {
            prose.push('[');
            rest = inner;
        }
    }
    prose.push_str(rest);
    (prose, links)
}

fn relative_target(target: &str) -> Option<PathBuf> {
    let target = if let Some(rest) = target.strip_prefix('<') {
        rest.split_once('>')?.0
    } else {
        // A title starts after whitespace, except within an escaped destination.
        let mut escaped = false;
        let mut end = target.len();
        for (index, ch) in target.char_indices() {
            if ch.is_whitespace() && !escaped {
                end = index;
                break;
            }
            escaped = ch == '\\' && !escaped;
        }
        &target[..end]
    };
    let target = target.split('#').next()?;
    if target.is_empty() || target.starts_with('/') || target.split('/').next()?.contains(':') {
        return None;
    }
    let mut bytes = Vec::new();
    let mut input = target.bytes();
    while let Some(byte) = input.next() {
        match byte {
            b'%' => {
                let a = (input.next()? as char).to_digit(16)?;
                let b = (input.next()? as char).to_digit(16)?;
                bytes.push((a * 16 + b) as u8);
            }
            b'\\' => bytes.push(input.next()?),
            _ => bytes.push(byte),
        }
    }
    let path = PathBuf::from(String::from_utf8(bytes).ok()?);
    (!path.is_absolute() && !path.as_os_str().is_empty()).then_some(path)
}

pub fn links(root: &Path, texts: &Texts) -> Vec<(String, usize, PathBuf, PathBuf)> {
    let mut result = Vec::new();
    for (file, number, line) in prose(texts) {
        for target in markdown(line).1.into_iter().filter_map(relative_target) {
            let path = root.join(file).parent().unwrap().join(&target);
            result.push((file.to_owned(), number, target, path));
        }
    }
    result
}

pub fn stale(
    texts: &Texts,
    worktrees: &[String],
    commits: &[String],
    link_findings: Vec<String>,
) -> Vec<String> {
    let (archived, closed) = closed_names(texts);
    let mut findings = Vec::new();
    for (file, number, line) in prose(texts) {
        let (unlinked, _) = markdown(line);
        for ticket in &archived {
            if layout::names_ticket(&unlinked, ticket) {
                findings.push(format!(
                    "{file}:{number} names the archived ticket {ticket}."
                ));
            }
        }
    }
    findings.extend(commits.iter().cloned());
    findings.extend(link_findings);
    for name in worktrees {
        if closed.contains(name) {
            findings.push(format!("worktrees/{name} belongs to a closed ticket."));
        }
    }
    findings
}

fn commit_tokens(text: &str) -> impl Iterator<Item = &str> {
    text.split(|ch: char| !ch.is_alphanumeric() && ch != '_')
        .filter(|word| {
            (7..=40).contains(&word.len()) && word.bytes().all(|byte| byte.is_ascii_hexdigit())
        })
}

/// Resolve candidates in a single local lookup only when Git configuration
/// confirms there is no promisor/partial clone setting.
pub fn commits(project: &Path, texts: &Texts) -> Vec<String> {
    let mut occurrences = BTreeSet::new();
    for (file, number, line) in prose(texts) {
        if file == "BOARD.md" {
            continue;
        }
        let (unlinked, _) = markdown(line);
        for token in commit_tokens(&unlinked) {
            occurrences.insert((file, number, token.to_owned()));
        }
    }
    let candidates: BTreeSet<_> = occurrences
        .iter()
        .map(|(_, _, token)| token.as_str())
        .collect();
    if candidates.is_empty() {
        return Vec::new();
    }
    let git = || {
        let mut command = Command::new("git");
        command
            .current_dir(project)
            .env("GIT_OPTIONAL_LOCKS", "0")
            .env("GIT_NO_LAZY_FETCH", "1");
        command
    };
    let Ok(config) = git()
        .args([
            "config",
            "--get-regexp",
            r"^(extensions\.partialclone|remote\..*\.promisor)$",
        ])
        .output()
    else {
        return Vec::new();
    };
    // Exit 1 with no output is the documented no-match result. Any other
    // outcome, including an actual promisor setting, skips object lookup.
    if config.status.code() != Some(1) || !config.stdout.is_empty() || !config.stderr.is_empty() {
        return Vec::new();
    }
    let Ok(mut child) = git()
        .args(["cat-file", "--batch-check=%(objecttype)"])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
    else {
        return Vec::new();
    };
    // Write in a separate thread so a pipe full of replies cannot block the
    // request writer. The process is joined before this check returns.
    let mut input = child.stdin.take().unwrap();
    let requests = candidates
        .iter()
        .map(|token| format!("{token}\n"))
        .collect::<String>();
    let writer = std::thread::spawn(move || input.write_all(requests.as_bytes()));
    let output = child.wait_with_output();
    if !matches!(writer.join(), Ok(Ok(()))) {
        return Vec::new();
    }
    let Ok(output) = output else {
        return Vec::new();
    };
    if !output.status.success() {
        return Vec::new();
    }
    let result = String::from_utf8_lossy(&output.stdout);
    let answers: Vec<_> = result.lines().collect();
    if answers.len() != candidates.len() {
        return Vec::new();
    }
    let resolved: BTreeSet<_> = candidates
        .into_iter()
        .zip(answers)
        .filter_map(|(id, answer)| (answer == "commit").then_some(id))
        .collect();
    occurrences
        .iter()
        .filter(|(_, _, token)| resolved.contains(token.as_str()))
        .map(|(file, number, token)| {
            format!("{file}:{number} includes commit {token} in a standing rule.")
        })
        .collect()
}

pub fn overdue(texts: &Texts, today: &str) -> BTreeSet<Due> {
    let mut due = BTreeSet::new();
    for (file, text) in texts {
        if file == "BOARD.md" || file == "ARCHIVED.md" {
            continue;
        }
        let mut column = None;
        let mut count = 0;
        let mut add = |entry: &str, date: &str, source: &str| {
            if ticket::validate_date(date).is_ok() && date < today {
                due.insert(Due {
                    file: file.clone(),
                    entry: entry.trim().to_owned(),
                    date: date.to_owned(),
                    source: source.to_owned(),
                });
            }
        };
        for line in text.lines() {
            let trimmed = line.trim();
            if trimmed.starts_with('|') {
                if let Ok(cells) = board::split_cells(trimmed) {
                    if let Some(index) = cells.iter().position(|cell| *cell == "Due") {
                        column = Some(index);
                        count = cells.len();
                    } else if cells.len() == count
                        && let Some(index) = column
                    {
                        let entry = if index == 0 {
                            cells.get(1).copied().unwrap_or_default()
                        } else {
                            cells[0]
                        };
                        add(entry, cells[index], line);
                    }
                }
            } else {
                column = None;
            }
            if let Some((before, after)) = trimmed.split_once("(due ")
                && let Some((date, _)) = after.split_once(')')
            {
                add(before.trim_start_matches("- ").trim(), date, line);
            }
        }
    }
    due
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn previous_team_folder_reports_only_prose_and_relative_links() {
        let root = Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures/with-history");
        let texts: Texts = [
            "TEAM.md",
            "DIRECTIVES.md",
            "STANDING.md",
            "channels/dev.md",
            "BOARD.md",
            "ARCHIVED.md",
        ]
        .into_iter()
        .map(|name| {
            (
                name.to_owned(),
                std::fs::read_to_string(root.join(format!("{name}.fixture"))).unwrap(),
            )
        })
        .collect();
        let findings = stale(&texts, &["closed".into()], &[], Vec::new());
        assert_eq!(
            findings,
            [
                "TEAM.md:3 names the archived ticket retired.",
                "worktrees/closed belongs to a closed ticket."
            ]
        );
        let links = links(&root, &texts);
        assert!(links.iter().any(|(file, _, target, _)| file == "BOARD.md"
            && target == Path::new("tasks/live/missing.md")));
        assert!(
            !links
                .iter()
                .any(|(_, _, target, _)| target == Path::new("tasks/live")
                    || target == Path::new("#heading"))
        );
        let due = overdue(&texts, "2026-12-03");
        assert_eq!(due.len(), 4);
        assert_eq!(overdue(&texts, "2026-12-01").len(), 0);
        assert_eq!(overdue(&texts, "2026-12-02").len(), 2);
    }

    #[test]
    fn git_verifies_local_commits_in_code_spans_but_skips_linked_and_partial_clone_ids() {
        let root = tempfile::tempdir().unwrap();
        let git = |args: &[&str]| {
            Command::new("git")
                .current_dir(root.path())
                .args(args)
                .output()
                .unwrap()
        };
        assert!(git(&["init", "-q"]).status.success());
        assert!(
            git(&[
                "-c",
                "user.name=Fixture",
                "-c",
                "user.email=fixture@example.invalid",
                "commit",
                "--allow-empty",
                "-qm",
                "fixture"
            ])
            .status
            .success()
        );
        let id = String::from_utf8(git(&["rev-parse", "--short=12", "HEAD"]).stdout).unwrap();
        let id = id.trim();
        let tree =
            String::from_utf8(git(&["rev-parse", "--short=12", "HEAD^{tree}"]).stdout).unwrap();
        let tree = tree.trim();
        let texts: Texts = [("TEAM.md".into(), format!("`{id}` and `{tree}`\n[{id}](https://example.invalid/{id})\n`[{id}](example.md)`\n")), ("BOARD.md".into(), format!("Main: {id} · pushed: {id} · updated 00:00 UTC\n"))].into_iter().collect();
        assert_eq!(
            commits(root.path(), &texts),
            [
                format!("TEAM.md:1 includes commit {id} in a standing rule."),
                format!("TEAM.md:3 includes commit {id} in a standing rule.")
            ]
        );
        assert!(
            git(&["config", "remote.origin.promisor", "true"])
                .status
                .success()
        );
        assert!(commits(root.path(), &texts).is_empty());
        assert!(
            git(&["config", "--unset", "remote.origin.promisor"])
                .status
                .success()
        );
        assert!(
            git(&["config", "extensions.partialClone", "origin"])
                .status
                .success()
        );
        assert!(commits(root.path(), &texts).is_empty());
    }
}
