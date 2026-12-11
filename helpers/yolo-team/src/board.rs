use crate::storage::{Document, Folder};
use crate::ticket::{Section, State, Ticket, row_field, validate_date, validate_id};
use anyhow::{Context, Result, bail};
use std::collections::BTreeMap;
use std::fmt::Write as _;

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
}

impl Board {
    fn parse(board: &[u8]) -> Result<Self> {
        let board = std::str::from_utf8(board).context("read BOARD.md as UTF-8")?;
        let header = Header::parse(board)?;
        let mut tickets = Tickets::new();
        let mut order = 0;
        let mut lines = board.lines();
        for (heading, layout, count, section) in [
            ("## In progress", IN_PROGRESS, 5, Section::InProgress),
            ("## To do", TODO, 3, Section::Todo),
            ("## Done", DONE, 4, Section::Done),
        ] {
            lines
                .by_ref()
                .find(|line| *line == heading)
                .with_context(|| format!("BOARD.md needs its {heading} section"))?;
            let table_header = lines.by_ref().find(|line| !line.trim().is_empty());
            let expected = layout.lines().next();
            if table_header != expected {
                bail!("BOARD.md {heading} needs the fixed table columns");
            }
            separator(lines.next(), count)?;
            // A non-row line ends the table. Preserve its text in the snapshot.
            let mut rows = lines.clone();
            for line in rows.by_ref().take_while(|line| line.starts_with('|')) {
                let columns = cells(line, count)?;
                let (name, label) = ticket_link(columns[0])?;
                order += 1;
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
                        // A cancellation from the old board is archived at the next render.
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
                if tickets.insert(name.clone(), ticket).is_some() {
                    bail!("BOARD.md has two rows for {name}. Keep one row before adoption");
                }
            }
        }
        Ok(Self { header, tickets })
    }
}

struct ArchiveRow {
    link: String,
    commit: String,
    date: String,
    notes: String,
}

fn history(contents: &[u8]) -> Result<Vec<ArchiveRow>> {
    if contents.is_empty() {
        return Ok(Vec::new());
    }
    let mut lines = std::str::from_utf8(contents)
        .context("read ARCHIVED.md as UTF-8")?
        .lines();
    lines
        .by_ref()
        .find(|line| Some(*line) == DONE.lines().next())
        .context("ARCHIVED.md needs the fixed Done columns")?;
    separator(lines.next(), 4)?;
    lines
        .take_while(|line| line.starts_with('|'))
        .map(|line| {
            let row = cells(line, 4)?;
            let (date, notes) = legacy_date(row[2], row[3])?;
            Ok(ArchiveRow {
                link: row[0].to_owned(),
                commit: optional(row[1]),
                date,
                notes,
            })
        })
        .collect()
}

pub struct Views<'a> {
    folder: &'a Folder,
    board: Option<Document>,
    archive: Option<Document>,
    board_snapshot: Option<Document>,
    archive_snapshot: Option<Document>,
}

impl<'a> Views<'a> {
    pub fn read(folder: &'a Folder) -> Result<Self> {
        Ok(Self {
            folder,
            board: folder.read(BOARD)?,
            archive: folder.read(ARCHIVE)?,
            board_snapshot: folder.read(BOARD_SNAPSHOT)?,
            archive_snapshot: folder.read(ARCHIVE_SNAPSHOT)?,
        })
    }

    pub fn normal(&self, tickets: &Tickets) -> Result<Header> {
        let board = self
            .board
            .as_deref()
            .map(Board::parse)
            .transpose()?
            .unwrap_or_default();
        if board.tickets.keys().any(|name| !tickets.contains_key(name))
            || self.archive_snapshot.is_none()
                && !history(self.archive.as_deref().unwrap_or_default())?.is_empty()
        {
            bail!(
                "existing board or archive rows are outside the ticket records. Run yolo-team board --adopt first"
            );
        }
        Ok(board.header)
    }

    pub fn render(&self, header: &Header, tickets: &Tickets, time: &str) -> Result<()> {
        let archived = self
            .archive_snapshot
            .as_deref()
            .or(self.archive.as_deref())
            .unwrap_or_default();
        let past = history(archived)?;
        if self.archive_snapshot.is_none() {
            self.folder.create(
                ARCHIVE_SNAPSHOT,
                archived,
                self.archive.as_ref().map(|file| file.mode),
            )?;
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
        let archive_mode = self
            .archive
            .as_ref()
            .or(self.archive_snapshot.as_ref())
            .map(|file| file.mode);
        let board_mode = self
            .board
            .as_ref()
            .or(self.board_snapshot.as_ref())
            .map(|file| file.mode);
        self.folder
            .replace(ARCHIVE, archive.as_bytes(), archive_mode)?;
        self.folder.replace(BOARD, board.as_bytes(), board_mode)?;
        Ok(())
    }

    pub fn adopt(&self, time: &str) -> Result<()> {
        let empty_board = render(&Header::default(), &Tickets::new(), &[], time).0;
        let original = self
            .board_snapshot
            .as_deref()
            .or(self.board.as_deref())
            .unwrap_or(empty_board.as_bytes());
        let archived = self
            .archive_snapshot
            .as_deref()
            .or(self.archive.as_deref())
            .unwrap_or_default();
        let source = Board::parse(original)?;
        // An already published board may have since recorded newer tips.
        let current = self.board.as_deref().map(Board::parse).transpose()?;
        let header = current
            .as_ref()
            .map_or(&source.header, |board| &board.header);
        let past = history(archived)?;
        let tasks = self.folder.folder("tasks")?;
        let mut tickets = read_tickets(tasks.as_ref())?;
        let mut pending = Vec::new();
        for (name, desired) in &source.tickets {
            if tickets.contains_key(name) {
                continue;
            }
            let folder = tasks
                .as_ref()
                .map(|directory| directory.folder(name))
                .transpose()?
                .flatten();
            let body = folder
                .as_ref()
                .map(|directory| directory.read("TASK.md"))
                .transpose()?
                .flatten();
            let contents = match &body {
                Some(bytes) => desired.encode(bytes)?,
                None => desired.encode(format!("# {name}\n").as_bytes())?,
            };
            pending.push((name, body.as_ref().map(|file| file.mode), contents));
            tickets.insert(name.clone(), desired.clone());
        }
        println!(
            "Adopting {} board rows and {} archive rows ({} ticket files to write).",
            source.tickets.len(),
            past.len(),
            pending.len()
        );
        // Both immutable sources precede ticket writes. Even on a retry,
        // generated archive rows never become historical inputs.
        if self.archive_snapshot.is_none() {
            self.folder.create(
                ARCHIVE_SNAPSHOT,
                archived,
                self.archive.as_ref().map(|file| file.mode),
            )?;
        }
        if self.board_snapshot.is_none() {
            self.folder.create(
                BOARD_SNAPSHOT,
                original,
                self.board.as_ref().map(|file| file.mode),
            )?;
        }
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
        self.publish(header, &tickets, &past, time)
            .context("ticket adoption saved. Run yolo-team board --adopt to retry publication")
    }
}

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

fn render(header: &Header, tickets: &Tickets, past: &[ArchiveRow], time: &str) -> (String, String) {
    let mut board = format!(
        "Main: {} · pushed: {} · updated {time}\n\n",
        display(&header.main),
        display(&header.pushed)
    );
    let mut archive = format!("# Archived tickets\n\n{DONE}\n");
    let mut sorted: Vec<_> = tickets.iter().collect();
    sorted.sort_by_key(|(name, row)| (row.order, name.as_str()));
    writeln!(board, "## In progress\n{IN_PROGRESS}").unwrap();
    for (name, row) in &sorted {
        if row.section == Section::InProgress {
            write_row(
                &mut board,
                &[
                    &link(name, &row.label),
                    &stage(row),
                    &row.owner,
                    &row.waits_on,
                    &row.next,
                ],
            );
        }
    }
    writeln!(board, "\n## To do\n{TODO}").unwrap();
    for (name, row) in &sorted {
        if row.section == Section::Todo {
            write_row(
                &mut board,
                &[&link(name, &row.label), &stage(row), &row.notes],
            );
        }
    }
    writeln!(board, "\n## Done\n{DONE}").unwrap();
    for (name, row) in sorted {
        if row.section == Section::Done && !row.archived() {
            write_row(
                &mut board,
                &[&link(name, &row.label), &row.commit, &row.date, &row.notes],
            );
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
        let notes = if entry.cancelled.is_empty() {
            entry.notes.clone()
        } else {
            joined(&format!("Cancelled: {}", entry.cancelled), &entry.notes)
        };
        write_row(
            &mut archive,
            &[&link(name, label), &entry.commit, &entry.date, &notes],
        );
    }
    for row in past {
        write_row(
            &mut archive,
            &[&row.link, &row.commit, &row.date, &row.notes],
        );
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

fn ticket_link(cell: &str) -> Result<(String, String)> {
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

fn write_row(output: &mut String, fields: &[&str]) {
    output.push('|');
    for &field in fields {
        output.push(' ');
        let mut escaped = false;
        for ch in display(field).chars() {
            if ch == '|' && !escaped {
                output.push('\\');
            }
            output.push(ch);
            escaped = ch == '\\' && !escaped;
        }
        output.push_str(" |");
    }
    output.push('\n');
}

fn cells(line: &str, count: usize) -> Result<Vec<&str>> {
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
