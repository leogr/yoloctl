use anyhow::{Context, Result, bail};
use serde::{Deserialize, Serialize};
use std::borrow::Cow;

const FENCE: &[u8] = b"```yolo-team-ticket\n";

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(rename_all = "kebab-case")]
pub enum Section {
    InProgress,
    #[default]
    Todo,
    Done,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(rename_all = "kebab-case")]
pub enum State {
    #[default]
    Unstarted,
    Active,
    Blocked,
    Postponed,
    Completed,
}

impl State {
    pub fn icon(self) -> &'static str {
        match self {
            Self::Unstarted => "⚪",
            Self::Active => "▶️",
            Self::Blocked => "⛔",
            Self::Postponed => "⏸",
            Self::Completed => "✅",
        }
    }

    pub fn from_stage(value: &str) -> Result<(Self, String)> {
        for state in [
            Self::Unstarted,
            Self::Active,
            Self::Blocked,
            Self::Postponed,
            Self::Completed,
        ] {
            if let Some(stage) = value
                .strip_prefix(state.icon())
                .and_then(|rest| rest.strip_prefix(' '))
            {
                return Ok((state, stage.to_owned()));
            }
        }
        bail!("invalid Stage cell {value:?}. Use a state icon followed by the stage name")
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Ticket {
    #[serde(skip_serializing_if = "is_false")]
    pub no_commit: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub label: String,
    pub section: Section,
    pub state: State,
    pub stage: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub owner: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub waits_on: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub next: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub commit: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub date: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub notes: String,
    pub order: u64,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub pushed_in: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub cancelled: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub archive_index: Option<usize>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub archive_history: Vec<Completion>,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(default, deny_unknown_fields)]
pub struct Completion {
    #[serde(skip_serializing_if = "is_false")]
    pub no_commit: bool,
    #[serde(skip_serializing_if = "is_false")]
    pub adopted: bool,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub commit: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub date: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub notes: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub pushed_in: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub cancelled: String,
}

fn is_false(value: &bool) -> bool {
    !*value
}

impl Completion {
    fn validate(&self) -> Result<()> {
        for (name, value) in [
            ("commit", &self.commit),
            ("date", &self.date),
            ("notes", &self.notes),
            ("pushed_in", &self.pushed_in),
            ("cancelled", &self.cancelled),
        ] {
            row_field(name, value)?;
        }
        if self.adopted {
            if self.no_commit || !self.pushed_in.is_empty() || !self.cancelled.is_empty() {
                bail!(
                    "adopted history cannot have a push receipt, cancellation or no-commit marker"
                );
            }
            return Ok(());
        }
        if !self.date.is_empty() {
            validate_date(&self.date)?;
        }
        if self.no_commit {
            if !self.commit.is_empty()
                || !self.pushed_in.is_empty()
                || !self.cancelled.is_empty()
                || self.notes.trim().is_empty()
            {
                bail!("a no-commit result needs notes and no commit, push receipt or cancellation");
            }
        } else if if self.cancelled.is_empty() {
            self.commit.is_empty() || self.pushed_in.is_empty()
        } else {
            !self.commit.is_empty() || !self.pushed_in.is_empty()
        } {
            bail!(
                "archived completion needs a commit and push receipt, a cancellation or a no-commit result"
            );
        }
        Ok(())
    }
}

impl Default for Ticket {
    fn default() -> Self {
        Self {
            no_commit: false,
            label: String::new(),
            section: Section::Todo,
            state: State::Unstarted,
            stage: "Plan".into(),
            owner: String::new(),
            waits_on: String::new(),
            next: String::new(),
            commit: String::new(),
            date: String::new(),
            notes: String::new(),
            order: 0,
            pushed_in: String::new(),
            cancelled: String::new(),
            archive_index: None,
            archive_history: Vec::new(),
        }
    }
}

impl Ticket {
    pub fn archived(&self) -> bool {
        self.archive_index.is_some()
    }

    pub fn freeze_completion(&mut self) {
        if self.section == Section::Done
            && !self.archived()
            && (!self.pushed_in.is_empty() || !self.cancelled.is_empty() || self.no_commit)
        {
            self.archive_index = Some(self.archive_history.len());
            self.archive_history.push(Completion {
                no_commit: self.no_commit,
                adopted: false,
                commit: self.commit.clone(),
                date: self.date.clone(),
                notes: self.notes.clone(),
                pushed_in: self.pushed_in.clone(),
                cancelled: self.cancelled.clone(),
            });
        }
    }

    pub fn encode(&self, body: &[u8]) -> Result<Vec<u8>> {
        self.validate()?;
        let mut contents = FENCE.to_vec();
        contents.extend(serde_yaml_ng::to_string(self)?.bytes());
        contents.extend(b"```\n\n");
        contents.extend(body);
        Ok(contents)
    }

    /// Reads the record, not yet validated, and the rest of the file. The record
    /// is the file's first code block: a hand edit can put a title above it.
    pub fn split(contents: &[u8]) -> Result<(Option<Self>, Cow<'_, [u8]>)> {
        let text = contents
            .strip_prefix("\u{feff}".as_bytes())
            .unwrap_or(contents);
        let mut start = 0;
        for line in text.split_inclusive(|byte| *byte == b'\n') {
            if line.starts_with(b"```") || line.starts_with(b"~~~") {
                break;
            }
            start += line.len();
        }
        let (above, block) = text.split_at(start);
        let end = block.iter().position(|byte| *byte == b'\n');
        let (fence, rest) = block.split_at(end.map_or(block.len(), |index| index + 1));
        if fence.trim_ascii_end() != FENCE.trim_ascii_end() {
            return Ok((None, contents.into()));
        }
        let mut start = 0;
        for line in rest.split_inclusive(|byte| *byte == b'\n') {
            if line.trim_ascii_end() == b"```" {
                let ticket: Self = serde_yaml_ng::from_slice(&rest[..start])
                    .context("read yolo-team-ticket fields")?;
                let body = &rest[start + line.len()..];
                let body = body
                    .strip_prefix(b"\n")
                    .or_else(|| body.strip_prefix(b"\r\n"))
                    .unwrap_or(body);
                let body = if above.trim_ascii().is_empty() {
                    body.into()
                } else {
                    [above, body].concat().into()
                };
                return Ok((Some(ticket), body));
            }
            start += line.len();
        }
        bail!("close the yolo-team-ticket fence with three backticks on their own line")
    }

    pub fn validate(&self) -> Result<()> {
        for (name, value) in [
            ("label", &self.label),
            ("stage", &self.stage),
            ("owner", &self.owner),
            ("waits_on", &self.waits_on),
            ("next", &self.next),
            ("commit", &self.commit),
            ("date", &self.date),
            ("notes", &self.notes),
            ("pushed_in", &self.pushed_in),
            ("cancelled", &self.cancelled),
        ] {
            row_field(name, value)?;
        }
        if self.stage.trim().is_empty() {
            bail!("Stage requires a name. Set --stage NAME");
        }
        if !self.date.is_empty() {
            validate_date(&self.date)?;
        }
        if !self.pushed_in.is_empty() && (self.section != Section::Done || self.commit.is_empty()) {
            bail!(
                "a push receipt needs a Done ticket with a commit. Set --commit and --section done first"
            );
        }
        if !self.cancelled.is_empty() && (self.section != Section::Done || !self.commit.is_empty())
        {
            bail!(
                "a cancelled ticket must be Done with an empty commit. Use ticket done --cancelled REASON"
            );
        }
        if self.no_commit
            && (self.section != Section::Done
                || !self.commit.is_empty()
                || !self.pushed_in.is_empty()
                || !self.cancelled.is_empty()
                || self.notes.trim().is_empty())
        {
            bail!(
                "a no-commit result must be Done with notes and no commit, push receipt or cancellation"
            );
        }
        for entry in &self.archive_history {
            entry.validate()?;
        }
        if let Some(index) = self.archive_index {
            let entry = self
                .archive_history
                .get(index)
                .context("archive_index has no saved completion")?;
            if self.section != Section::Done
                || entry.commit != self.commit
                || entry.cancelled != self.cancelled
                || entry.no_commit != self.no_commit
            {
                bail!("archive_index does not refer to the current completion");
            }
        } else if !self.pushed_in.is_empty() || !self.cancelled.is_empty() || self.no_commit {
            bail!("a push receipt or cancellation needs its saved archive entry");
        }
        Ok(())
    }
}

pub fn validate_id(name: &str) -> Result<()> {
    if name.is_empty()
        || name == "."
        || name == ".."
        || name.contains(['/', '\\'])
        || name.chars().any(char::is_control)
    {
        bail!("ticket name {name:?} must be a single path component");
    }
    Ok(())
}

pub fn row_field(name: &str, value: &str) -> Result<()> {
    if value.contains(['\n', '\r', '\0', '\u{2028}', '\u{2029}']) {
        bail!("{name} must fit on one line");
    }
    Ok(())
}

pub fn validate_date(date: &str) -> Result<()> {
    let bad =
        || anyhow::anyhow!("invalid date {date:?}. Use YYYY-MM-DD with a valid calendar date");
    if date.len() != 10
        || !date.bytes().enumerate().all(|(i, b)| {
            if i == 4 || i == 7 {
                b == b'-'
            } else {
                b.is_ascii_digit()
            }
        })
    {
        return Err(bad());
    }
    let year: u32 = date[..4].parse()?;
    let month: u32 = date[5..7].parse()?;
    let day: u32 = date[8..].parse()?;
    let leap = year.is_multiple_of(4) && (!year.is_multiple_of(100) || year.is_multiple_of(400));
    let max = match month {
        1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
        4 | 6 | 9 | 11 => 30,
        2 if leap => 29,
        2 => 28,
        _ => return Err(bad()),
    };
    if year == 0 || day == 0 || day > max {
        return Err(bad());
    }
    Ok(())
}
