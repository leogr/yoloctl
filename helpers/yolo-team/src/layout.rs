//! Read-only layout and prose checks shared by the reminder and board.
use std::collections::BTreeSet;
use std::path::Path;

pub fn names(directory: &Path) -> Vec<String> {
    if !std::fs::symlink_metadata(directory).is_ok_and(|stat| stat.is_dir()) {
        return Vec::new();
    }
    let mut names: Vec<_> = std::fs::read_dir(directory)
        .into_iter()
        .flatten()
        .filter_map(|entry| entry.ok()?.file_name().into_string().ok())
        .collect();
    names.sort();
    names
}

pub fn exceptions(team: &str) -> BTreeSet<String> {
    team.lines()
        .filter_map(|line| line.strip_prefix("Layout exceptions:"))
        .flat_map(|line| line.split(',').map(str::trim))
        .map(str::to_owned)
        .collect()
}

pub fn listed(root: &Path, exceptions: &BTreeSet<String>) -> Vec<String> {
    names(root)
        .into_iter()
        .filter(|name| {
            !matches!(
                name.as_str(),
                ".board-lock" | "BOARD-before-team-tool.md" | "ARCHIVED-before-team-tool.md"
            ) && !exceptions.contains(name)
                && !(name.starts_with(".yolo-team-") && name.ends_with(".tmp"))
        })
        .collect()
}

pub fn unexpected_names(names: &[String]) -> Vec<String> {
    let allowed = [
        "TEAM.md",
        "BOARD.md",
        "ARCHIVED.md",
        "STANDING.md",
        "DIRECTIVES.md",
        "channels",
        "tasks",
        "worktrees",
        "skill-snapshot",
        "archive",
        "notes",
    ];
    names
        .iter()
        .filter(|name| !allowed.contains(&name.as_str()))
        .map(|name| format!("{name} is outside the proposed layout."))
        .collect()
}

pub fn unexpected(root: &Path, team: &str) -> Vec<String> {
    unexpected_names(&listed(root, &exceptions(team)))
}

pub fn names_ticket(text: &str, ticket: &str) -> bool {
    text.match_indices(ticket).any(|(index, matched)| {
        let token = |c: char| c.is_alphanumeric() || matches!(c, '-' | '_');
        !text[..index].chars().next_back().is_some_and(token)
            && !text[index + matched.len()..]
                .chars()
                .next()
                .is_some_and(token)
    })
}
