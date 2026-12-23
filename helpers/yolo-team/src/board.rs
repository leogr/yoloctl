use crate::layout;
use crate::storage::{Document, Folder};
use crate::ticket::{Completion, Section, State, Ticket, row_field, validate_date, validate_id};
use anyhow::{Context, Result, bail};
use std::collections::{BTreeMap, BTreeSet};
use std::fmt::Write as _;
use std::path::Path;

const BOARD: &str = "BOARD.md";
const ARCHIVE: &str = "ARCHIVED.md";
const BOARD_SNAPSHOT: &str = "BOARD-before-team-tool.md";
const ARCHIVE_SNAPSHOT: &str = "ARCHIVED-before-team-tool.md";
const MISSING: &str = "—";
const IN_PROGRESS: &str = "| Ticket | Stage | Owner | Waits on | Next |\n|---|---|---|---|---|";
const TODO: &str = "| Ticket | Stage | Why / reopens when |\n|---|---|---|";
const DONE: &str = "| Ticket | Commit | Date | Notes |\n|---|---|---|---|";

pub type Tickets = BTreeMap<String, Ticket>;

#[derive(Default)]
pub struct Header {
    pub main: String,
    pub pushed: String,
}

impl Header {
    fn parse(board: &str) -> Result<Self> {
        let line = board.lines().next().unwrap_or_default();
        let (main, tail) = line
            .strip_prefix("Main: ")
            .and_then(|line| line.split_once(" · pushed: "))
            .context("BOARD.md needs the fixed Main and pushed header")?;
        let (pushed, _) = tail
            .split_once(" · updated ")
            .context("BOARD.md needs the fixed updated header")?;
        Ok(Self {
            main: optional(main),
            pushed: optional(pushed),
        })
    }
}

#[derive(Default)]
struct Board {
    header: Header,
    tickets: Tickets,
    locations: BTreeMap<String, (usize, String)>,
}

impl Board {
    fn inspect(board: &[u8], strict: bool) -> Result<(Self, Vec<String>)> {
        let text = std::str::from_utf8(board).context("read BOARD.md as UTF-8")?;
        let mut result = Self::default();
        let mut issues = Vec::new();
        let mut lines = text.lines().enumerate();
        if let Err(err) = Header::parse(text).map(|header| result.header = header) {
            issues.push(format!("1: {err}"));
        }
        lines.next();
        let mut table = None;
        let mut next_section = 0;
        let sections = [
            ("## In progress", IN_PROGRESS, 5, Section::InProgress),
            ("## To do", TODO, 3, Section::Todo),
            ("## Done", DONE, 4, Section::Done),
        ];
        let mut order = 0;
        for (index, line) in lines.by_ref() {
            let number = index + 1;
            if line.trim().is_empty() {
                continue;
            }
            if let Some(position) = sections
                .iter()
                .position(|(heading, _, _, _)| *heading == line)
            {
                if table.is_some_and(|(_, phase)| phase < 2) {
                    issues.push(format!(
                        "{number}: previous section is missing its table header or separator"
                    ));
                }
                if position != next_section {
                    issues.push(format!("{number}: unexpected section {line}"));
                }
                next_section = position + 1;
                table = Some((position, 0));
                continue;
            }
            if let Some((position, phase)) = table {
                let (_, layout, count, section) = sections[position];
                match phase {
                    0 => {
                        if Some(line) != layout.lines().next() {
                            issues.push(format!(
                                "{number}: expected fixed table columns, got {line}"
                            ));
                        }
                        table = Some((position, 1));
                        continue;
                    }
                    1 => {
                        if let Err(err) = separator(Some(line), count) {
                            issues.push(format!("{number}: {err}: {line}"));
                        }
                        table = Some((position, 2));
                        continue;
                    }
                    _ if line.starts_with('|') => {
                        order += 1;
                        match parse_board_row(line, count, section, order) {
                            Ok((name, ticket)) => {
                                if result.tickets.contains_key(&name) {
                                    issues
                                        .push(format!("{number}: duplicate ticket {name}: {line}"));
                                } else {
                                    result
                                        .locations
                                        .insert(name.clone(), (number, line.to_owned()));
                                    result.tickets.insert(name, ticket);
                                }
                            }
                            Err(err) => issues.push(format!("{number}: {err}: {line}")),
                        }
                        continue;
                    }
                    _ => table = None,
                }
            }
            if strict || line.starts_with('|') {
                issues.push(format!("{number}: unrepresentable line: {line}"));
            }
        }
        if next_section != sections.len() || table.is_some_and(|(_, phase)| phase < 2) {
            issues.push("missing required section or table rows".into());
        }
        Ok((result, issues))
    }

    fn parse(board: &[u8]) -> Result<Self> {
        let (parsed, issues) = Self::inspect(board, false)?;
        if !issues.is_empty() {
            bail!("BOARD.md:\n{}", issues.join("\n"));
        }
        Ok(parsed)
    }
}

fn parse_board_row(
    line: &str,
    count: usize,
    section: Section,
    order: u64,
) -> Result<(String, Ticket)> {
    let columns = cells(line, count)?;
    let (name, label) = ticket_link(columns[0])?;
    let mut ticket = Ticket {
        section,
        order,
        label,
        ..Ticket::default()
    };
    match section {
        Section::InProgress | Section::Todo => {
            (ticket.state, ticket.stage) = State::from_stage(columns[1])?;
            if section == Section::InProgress {
                (ticket.owner, ticket.waits_on, ticket.next) = (
                    optional(columns[2]),
                    optional(columns[3]),
                    optional(columns[4]),
                );
            } else {
                ticket.notes = optional(columns[2]);
            }
        }
        Section::Done => {
            ticket.state = State::Completed;
            ticket.commit = optional(columns[1]);
            let mut notes = columns[3];
            if ticket.commit.is_empty()
                && let Some(reason) = notes.strip_prefix("Cancelled: ")
            {
                ticket.cancelled = reason.to_owned();
                notes = MISSING;
            }
            (ticket.date, ticket.notes) = legacy_date(columns[2], notes)?;
            ticket.freeze_completion();
        }
    }
    ticket
        .validate()
        .with_context(|| format!("read board ticket {name}"))?;
    Ok((name, ticket))
}

fn board_row(name: &str, row: &Ticket) -> String {
    let mut output = String::new();
    match row.section {
        Section::InProgress => write_row(
            &mut output,
            &[
                &link(name, &row.label),
                &stage(row),
                &row.owner,
                &row.waits_on,
                &row.next,
            ],
        ),
        Section::Todo => write_row(
            &mut output,
            &[&link(name, &row.label), &stage(row), &row.notes],
        ),
        Section::Done => {
            let notes = completion_notes(&row.notes, &row.cancelled);
            write_row(
                &mut output,
                &[&link(name, &row.label), &row.commit, &row.date, &notes],
            );
        }
    }
    output
}

#[derive(Clone)]
struct ArchiveRow {
    number: usize,
    raw: String,
    ticket: Option<(String, String)>,
    entry: Completion,
}

impl ArchiveRow {
    fn covered(&self, tickets: &Tickets) -> bool {
        self.ticket
            .as_ref()
            .and_then(|(name, _)| tickets.get(name))
            .is_some_and(|ticket| {
                ticket.archive_history.iter().any(|entry| {
                    escape_field(&entry.commit) == escape_field(&self.entry.commit)
                        && display(&entry.date) == display(&self.entry.date)
                        && escape_field(&completion_notes(&entry.notes, &entry.cancelled))
                            == escape_field(&self.entry.notes)
                })
            })
    }
}

fn history(contents: &[u8]) -> Result<Vec<ArchiveRow>> {
    if contents.is_empty() {
        return Ok(Vec::new());
    }
    let mut lines = std::str::from_utf8(contents)
        .context("read ARCHIVED.md as UTF-8")?
        .lines()
        .enumerate();
    lines
        .by_ref()
        .find(|(_, line)| Some(*line) == DONE.lines().next())
        .context("ARCHIVED.md needs the fixed Done columns")?;
    separator(lines.next().map(|(_, line)| line), 4)?;
    Ok(lines
        .filter(|(_, line)| !line.trim().is_empty())
        .map(|(index, line)| {
            let mut row = ArchiveRow {
                number: index + 1,
                raw: line.into(),
                ticket: None,
                entry: Completion::default(),
            };
            if let Ok(fields) = cells(line, 4) {
                row.ticket = ticket_link(fields[0]).ok();
                row.entry = Completion {
                    adopted: true,
                    commit: optional(fields[1]),
                    date: optional(fields[2]),
                    notes: optional(fields[3]),
                    ..Completion::default()
                };
            }
            row
        })
        .collect())
}

pub struct Views<'a> {
    folder: &'a Folder,
    board: Option<Document>,
    archive: Option<Document>,
}

impl<'a> Views<'a> {
    pub fn read(folder: &'a Folder) -> Result<Self> {
        Ok(Self {
            folder,
            board: folder.read(BOARD)?,
            archive: folder.read(ARCHIVE)?,
        })
    }

    pub fn normal(&self, tickets: &Tickets) -> Result<Header> {
        let board = self
            .board
            .as_deref()
            .map(Board::parse)
            .transpose()?
            .unwrap_or_default();
        if board.tickets.keys().any(|name| !tickets.contains_key(name)) {
            bail!(
                "existing board rows are outside the ticket records. Run yolo-team board --adopt first"
            );
        }
        Ok(board.header)
    }

    pub fn render(&self, header: &Header, tickets: &Tickets, time: &str) -> Result<()> {
        let past: Vec<_> = history(self.archive.as_deref().unwrap_or_default())?
            .into_iter()
            .filter(|row| !row.covered(tickets))
            .collect();
        if !past.is_empty() {
            println!(
                "{} archive rows are outside the ticket records. Run yolo-team board --adopt.",
                past.len()
            );
        }
        self.publish(header, tickets, &past, time)
    }

    fn publish(
        &self,
        header: &Header,
        tickets: &Tickets,
        past: &[ArchiveRow],
        time: &str,
    ) -> Result<()> {
        let (board, archive) = render(header, tickets, past, time);
        self.folder.replace(
            ARCHIVE,
            archive.as_bytes(),
            self.archive.as_ref().map(|file| file.mode),
        )?;
        self.folder.replace(
            BOARD,
            board.as_bytes(),
            self.board.as_ref().map(|file| file.mode),
        )?;
        Ok(())
    }

    pub fn adopt(&self, time: &str) -> Result<()> {
        let (board, mut issues) = self
            .board
            .as_deref()
            .map(|bytes| Board::inspect(bytes, true))
            .transpose()?
            .unwrap_or_default();
        let tasks = self.folder.folder("tasks")?;
        let mut tickets = read_tickets(tasks.as_ref())?;
        validate(&tickets)?;
        let original = tickets.clone();
        for (name, desired) in &board.tickets {
            if let Some(saved) = tickets.get(name) {
                if saved.section != desired.section
                    || board_row(name, saved) != board_row(name, desired)
                {
                    let (number, line) = &board.locations[name];
                    issues.push(format!(
                        "{number}: {line}\n  tasks/{name}/TASK.md: {}",
                        board_row(name, saved).trim_end()
                    ));
                }
            } else {
                tickets.insert(name.clone(), desired.clone());
            }
        }
        if !issues.is_empty() {
            bail!(
                "BOARD.md adoption conflicts:\n{}\nSettle all listed rows and records by hand before any render. Then run yolo-team board --adopt once. Do not run ticket commands or ordinary board between fixes.",
                issues.join("\n")
            );
        }
        if let Some(snapshot) = self.folder.read(BOARD_SNAPSHOT)? {
            let (old, issues) = Board::inspect(&snapshot, true)?;
            for issue in issues {
                println!("{BOARD_SNAPSHOT}:{issue}");
            }
            for (name, (number, line)) in old.locations {
                if !tickets.contains_key(&name) {
                    println!("{BOARD_SNAPSHOT}:{number}: unresolved: {line}");
                }
            }
        }
        let snapshot = self.folder.read(ARCHIVE_SNAPSHOT)?;
        let mut unresolved: Vec<ArchiveRow> = Vec::new();
        let mut locations = BTreeMap::new();
        for (source, bytes) in [
            (ARCHIVE, self.archive.as_deref()),
            (ARCHIVE_SNAPSHOT, snapshot.as_deref()),
        ] {
            for row in history(bytes.unwrap_or_default())? {
                let location = format!("{source}:{}", row.number);
                let Some((name, label)) = &row.ticket else {
                    println!("{location}: unresolved: {}", row.raw);
                    if !unresolved.iter().any(|old| old.raw == row.raw) {
                        unresolved.push(row);
                    }
                    continue;
                };
                let identity = (
                    name.clone(),
                    row.entry.commit.clone(),
                    row.entry.date.clone(),
                    row.entry.notes.clone(),
                );
                if let Some(first) = locations.insert(identity, location.clone()) {
                    println!(
                        "Duplicate archive row at {first} and {location}: {}",
                        row.raw
                    );
                }
                if row.covered(&tickets) {
                    continue;
                }
                let ticket = tickets.entry(name.clone()).or_insert_with(|| Ticket {
                    section: Section::Done,
                    state: State::Completed,
                    label: label.clone(),
                    commit: row.entry.commit.clone(),
                    archive_index: Some(0),
                    ..Ticket::default()
                });
                ticket.archive_history.push(row.entry);
            }
        }
        // Preflight every record and body before the first publication.
        let mut pending = Vec::new();
        for (name, desired) in &tickets {
            if original.get(name) == Some(desired) {
                continue;
            }
            let folder = tasks
                .as_ref()
                .map(|directory| directory.folder(name))
                .transpose()?
                .flatten();
            let file = folder
                .as_ref()
                .map(|directory| directory.read("TASK.md"))
                .transpose()?
                .flatten();
            let heading = format!("# {name}\n");
            let body = match &file {
                Some(document) => Ticket::split(document)?.1,
                None => heading.as_bytes().into(),
            };
            pending.push((
                name,
                file.as_ref().map(|file| file.mode),
                desired.encode(&body)?,
            ));
        }
        println!(
            "Adopting {} board rows ({} ticket files to write).",
            board.tickets.len(),
            pending.len()
        );
        if !pending.is_empty() {
            let tasks = self.folder.ensure_folder("tasks")?;
            for (name, mode, contents) in pending {
                let folder = tasks.ensure_folder(name)?;
                if mode.is_some() {
                    folder.replace("TASK.md", &contents, mode)?;
                } else {
                    folder.create("TASK.md", &contents, None)?;
                }
            }
        }
        self.publish(&board.header, &tickets, &unresolved, time)
            .context("ticket adoption saved. Run yolo-team board --adopt to retry publication")?;
        warnings(self.folder, &tickets);
        Ok(())
    }
}

/// Reads every record. A hand edit can leave one that `validate` refuses.
pub fn read_tickets(folder: Option<&Folder>) -> Result<Tickets> {
    let mut tickets = Tickets::new();
    let Some(folder) = folder else {
        return Ok(tickets);
    };
    for name in folder.ticket_ids()? {
        let directory = folder
            .folder(&name)?
            .with_context(|| format!("tasks/{name} disappeared during the scan"))?;
        if let Some(contents) = directory.read("TASK.md")?
            && let (Some(row), _) =
                Ticket::split(&contents).with_context(|| format!("read tasks/{name}/TASK.md"))?
        {
            validate_id(&name)?;
            tickets.insert(name, row);
        }
    }
    Ok(tickets)
}

pub fn validate(tickets: &Tickets) -> Result<()> {
    for (name, ticket) in tickets {
        ticket
            .validate()
            .with_context(|| format!("read tasks/{name}/TASK.md"))?;
    }
    Ok(())
}

fn render(header: &Header, tickets: &Tickets, past: &[ArchiveRow], time: &str) -> (String, String) {
    let mut board = format!(
        "Main: {} · pushed: {} · updated {time}\n\n",
        display(&header.main),
        display(&header.pushed)
    );
    let mut archive = format!("# Archived tickets\n\n{DONE}\n");
    let mut sorted: Vec<_> = tickets.iter().collect();
    sorted.sort_by_key(|(name, row)| (row.order, name.as_str()));
    for (heading, layout, section) in [
        ("## In progress", IN_PROGRESS, Section::InProgress),
        ("\n## To do", TODO, Section::Todo),
        ("\n## Done", DONE, Section::Done),
    ] {
        writeln!(board, "{heading}\n{layout}").unwrap();
        for (name, row) in &sorted {
            if row.section == section && !row.archived() {
                board.push_str(&board_row(name, row));
            }
        }
    }
    let mut frozen: Vec<_> = tickets
        .iter()
        .flat_map(|(name, row)| {
            row.archive_history
                .iter()
                .rev()
                .map(move |entry| (name, &row.label, entry))
        })
        .collect();
    frozen.sort_by(|(a, _, x), (b, _, y)| y.date.cmp(&x.date).then_with(|| a.cmp(b)));
    for (name, label, entry) in frozen {
        let notes = completion_notes(&entry.notes, &entry.cancelled);
        write_row(
            &mut archive,
            &[&link(name, label), &entry.commit, &entry.date, &notes],
        );
    }
    for row in past {
        writeln!(archive, "{}", row.raw).unwrap();
    }
    (board, archive)
}

fn stage(row: &Ticket) -> String {
    format!("{} {}", row.state.icon(), row.stage)
}

fn joined(first: &str, second: &str) -> String {
    if second.is_empty() {
        first.to_owned()
    } else {
        format!("{first} · {second}")
    }
}

fn display(value: &str) -> &str {
    if value.trim().is_empty() {
        MISSING
    } else {
        value
    }
}

fn optional(value: &str) -> String {
    if value == MISSING {
        String::new()
    } else {
        value.to_owned()
    }
}

fn markdown_label(name: &str) -> String {
    name.replace('\\', "\\\\")
        .replace('[', "\\[")
        .replace(']', "\\]")
}

fn link(name: &str, label: &str) -> String {
    let mut encoded = String::new();
    for byte in name.bytes() {
        if byte.is_ascii_alphanumeric() || b"-._~".contains(&byte) {
            encoded.push(byte as char);
        } else {
            write!(encoded, "%{byte:02X}").unwrap();
        }
    }
    let label = if label.is_empty() {
        markdown_label(name)
    } else {
        label.to_owned()
    };
    format!("[{label}](tasks/{encoded}/)")
}

pub(crate) fn ticket_link(cell: &str) -> Result<(String, String)> {
    let (label, name) = cell
        .strip_prefix('[')
        .and_then(|s| s.strip_suffix("/)"))
        .and_then(|s| s.rsplit_once("](tasks/"))
        .with_context(|| format!("ticket {cell:?} needs a link to tasks/NAME/"))?;
    row_field("ticket label", label)?;
    let mut bytes = Vec::new();
    let mut raw = name.as_bytes().iter().copied();
    while let Some(b) = raw.next() {
        if b == b'%' {
            let hi = raw.next().and_then(|x| (x as char).to_digit(16));
            let lo = raw.next().and_then(|x| (x as char).to_digit(16));
            let (Some(hi), Some(lo)) = (hi, lo) else {
                bail!("invalid ticket link escape in {cell:?}")
            };
            bytes.push((hi * 16 + lo) as u8);
        } else {
            bytes.push(b);
        }
    }
    let name = String::from_utf8(bytes).context("ticket link must name a UTF-8 directory")?;
    validate_id(&name)?;
    if label.is_empty() {
        bail!("ticket link {cell:?} needs a label")
    }
    let alt = if label == markdown_label(&name) {
        String::new()
    } else {
        label.to_owned()
    };
    Ok((name, alt))
}

fn completion_notes(notes: &str, cancelled: &str) -> String {
    if cancelled.is_empty() {
        notes.to_owned()
    } else {
        joined(&format!("Cancelled: {cancelled}"), notes)
    }
}

fn escape_field(field: &str) -> String {
    let mut output = String::new();
    let mut escaped = false;
    for ch in display(field).chars() {
        if ch == '|' && !escaped {
            output.push('\\');
        }
        output.push(ch);
        escaped = ch == '\\' && !escaped;
    }
    output
}

fn write_row(output: &mut String, fields: &[&str]) {
    output.push('|');
    for field in fields {
        write!(output, " {} |", escape_field(field)).unwrap();
    }
    output.push('\n');
}

pub(crate) fn split_cells(line: &str) -> Result<Vec<&str>> {
    let content = line
        .strip_prefix('|')
        .and_then(|s| s.strip_suffix('|'))
        .with_context(|| format!("invalid table row {line:?}"))?;
    let mut fields = Vec::new();
    let mut start = 0;
    let mut escaped = false;
    for (index, ch) in content.char_indices() {
        if ch == '|' && !escaped {
            fields.push(content[start..index].trim());
            start = index + 1;
        }
        escaped = ch == '\\' && !escaped;
    }
    fields.push(content[start..].trim());
    Ok(fields)
}

pub(crate) fn cells(line: &str, count: usize) -> Result<Vec<&str>> {
    let fields = split_cells(line)?;
    if fields.len() != count {
        bail!("table row needs {count} columns. Escape literal pipes with a backslash in {line:?}");
    }
    Ok(fields)
}

fn separator(line: Option<&str>, count: usize) -> Result<()> {
    let row = cells(line.context("missing table separator")?, count)?;
    if !row
        .iter()
        .all(|cell| cell.len() >= 3 && cell.bytes().all(|byte| byte == b'-'))
    {
        bail!("use the fixed table separator from the team skill");
    }
    Ok(())
}

fn legacy_date(date: &str, notes: &str) -> Result<(String, String)> {
    let (date, notes) = (optional(date), optional(notes));
    if date.len() == 5 && validate_date(&format!("2000-{date}")).is_ok() {
        return Ok((
            String::new(),
            joined(&format!("Legacy date {date}"), &notes),
        ));
    }
    if !date.is_empty() {
        validate_date(&date)?;
    }
    Ok((date, notes))
}

/// Warnings only, using the records already read for this command.
pub fn warnings(folder: &Folder, tickets: &Tickets) {
    for (name, ticket) in tickets {
        if ticket.state == State::Active && ticket.owner.trim().is_empty() {
            println!("{name} is active without an owner.");
        }
    }
    for name in layout::names(&folder.path.join("tasks")) {
        if folder.path.join("tasks").join(&name).is_dir() && !tickets.contains_key(&name) {
            println!("tasks/{name} has no ticket record.");
        }
    }
    let mut closed: BTreeSet<_> = tickets
        .iter()
        .filter(|(_, ticket)| ticket.section == Section::Done)
        .map(|(name, _)| name.clone())
        .collect();
    if let Ok(Some(archive)) = folder.read(ARCHIVE)
        && let Ok(rows) = history(&archive)
    {
        closed.extend(
            rows.into_iter()
                .filter_map(|row| row.ticket.map(|(name, _)| name)),
        );
    }
    for name in layout::names(&folder.path.join("worktrees")) {
        if closed.contains(name.as_str()) {
            println!("worktrees/{name} belongs to a closed ticket.");
        }
    }
    let team = folder
        .read("TEAM.md")
        .ok()
        .flatten()
        .map(|bytes| String::from_utf8_lossy(&bytes).into_owned())
        .unwrap_or_default();
    for finding in layout::unexpected(&folder.path, &team) {
        println!("{finding}");
    }
    if let Some(project) = folder.path.parent() {
        warn_worktrees(project, &folder.path);
    }
}

fn warn_worktrees(project: &Path, team: &Path) {
    let Ok(result) = std::process::Command::new("git")
        .current_dir(project)
        .args(["worktree", "list", "--porcelain"])
        .env("GIT_OPTIONAL_LOCKS", "0")
        .output()
    else {
        return;
    };
    if !result.status.success() {
        return;
    }
    let output = String::from_utf8_lossy(&result.stdout);
    let project = project
        .canonicalize()
        .unwrap_or_else(|_| project.to_path_buf());
    let expected = team
        .join("worktrees")
        .canonicalize()
        .unwrap_or_else(|_| project.join(".yolo-team/worktrees"));
    for path in output
        .lines()
        .filter_map(|line| line.strip_prefix("worktree "))
    {
        let path = Path::new(path);
        if path != project && !path.starts_with(&expected) {
            println!("Git worktree {} is outside worktrees/.", path.display());
        }
    }
}
