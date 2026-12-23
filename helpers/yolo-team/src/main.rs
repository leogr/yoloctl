mod board;
mod facts;
mod findings;
mod layout;
mod storage;
mod ticket;

use anyhow::{Context, Result, bail};
use board::{Header, Views, read_tickets};
use serde::de::DeserializeOwned;
use std::collections::BTreeMap;
use std::path::PathBuf;
use storage::{Clock, Folder};
use ticket::{Section, State, Ticket, row_field, validate_date, validate_id};

const HELP: &str = "Manage the shared project's Markdown tickets and board.\n\n\
Usage\n  yolo-team [--project DIR] board [--main REV] [--pushed REV]\n\
  yolo-team [--project DIR] board --adopt\n\
  yolo-team [--project DIR] ticket new NAME [FIELDS]\n\
  yolo-team [--project DIR] ticket set NAME FIELDS\n\
  yolo-team [--project DIR] ticket done NAME (--commit REV | --cancelled REASON | --no-commit) [--date YYYY-MM-DD] [--notes TEXT]\n\n\
Fields\n  --section in-progress|todo|done\n  --state unstarted|active|blocked|postponed|completed\n\
  --stage NAME  --owner NAME  --waits-on TEXT  --next TEXT\n\
  --commit REV  --date YYYY-MM-DD  --notes TEXT  --order NUMBER  --pushed-in REV\n\n\
Use ticket set to register an existing task file. Pass an empty string to clear an optional field.\n\
Record --pushed-in after verifying that\n\
its commit was included in a push. An archived or cancelled ticket keeps its TASK.md.\n\
Run board --adopt for an existing board to adopt the rows into ticket records.\n";

const FIELDS: &[&str] = &[
    "section",
    "state",
    "stage",
    "owner",
    "waits-on",
    "next",
    "commit",
    "date",
    "notes",
    "order",
    "pushed-in",
];

type Flags = BTreeMap<String, String>;

#[derive(PartialEq, Eq)]
enum Action {
    New,
    Set,
    Done,
}

enum Command {
    Help,
    Adopt,
    Board(Flags),
    Ticket(Action, String, Flags),
}

fn parse(mut args: Vec<String>) -> Result<(Option<PathBuf>, Command)> {
    let mut project = None;
    if args.first().is_some_and(|arg| arg == "--project") {
        if args.len() < 2 {
            bail!("--project needs a directory. Run yolo-team --help")
        }
        project = Some(PathBuf::from(args.remove(1)));
        args.remove(0);
    } else if let Some(directory) = args.first().and_then(|arg| arg.strip_prefix("--project=")) {
        project = Some(PathBuf::from(directory));
        args.remove(0);
    }
    if matches!(args.as_slice(), [])
        || matches!(args.as_slice(), [arg] if help(arg))
        || matches!(args.as_slice(), [command, arg] if command == "board" && help(arg))
        || matches!(args.as_slice(), [command, _, arg] if command == "ticket" && help(arg))
    {
        return Ok((project, Command::Help));
    }
    let command = match args.as_slice() {
        [command, rest @ ..] if command == "board" => {
            if rest == ["--adopt"] {
                Command::Adopt
            } else {
                flags(rest, &["main", "pushed"])?.map_or(Command::Help, Command::Board)
            }
        }
        // A new name that looks like a flag is a forgotten name.
        [command, action, name, rest @ ..]
            if command == "ticket" && !(action == "new" && name.starts_with('-')) =>
        {
            validate_id(name)?;
            let (action, allowed) = match action.as_str() {
                "new" => (Action::New, FIELDS),
                "set" => (Action::Set, FIELDS),
                "done" => (
                    Action::Done,
                    &["commit", "cancelled", "no-commit", "date", "notes"][..],
                ),
                _ => bail!("unknown ticket command {action:?}. Run yolo-team --help"),
            };
            flags(rest, allowed)?.map_or(Command::Help, |fields| {
                Command::Ticket(action, name.clone(), fields)
            })
        }
        _ => bail!("expected board or ticket new/set/done. Run yolo-team --help"),
    };
    Ok((project, command))
}

fn help(arg: &str) -> bool {
    matches!(arg, "-h" | "--help")
}

/// Reads the field flags, or nothing when help is asked in a flag's place.
fn flags(args: &[String], allowed: &[&str]) -> Result<Option<Flags>> {
    let mut fields = Flags::new();
    let mut args = args.iter();
    while let Some(arg) = args.next() {
        if help(arg) {
            return Ok(None);
        }
        let option = arg
            .strip_prefix("--")
            .with_context(|| format!("expected a field flag, got {arg:?}"))?;
        let (key, value) = match option.split_once('=') {
            Some(pair) if pair.0 != "no-commit" => pair,
            Some(_) => bail!("--no-commit does not take a value"),
            None if option == "no-commit" => (option, "true"),
            None => (
                option,
                args.next()
                    .with_context(|| format!("--{option} needs a value"))?
                    .as_str(),
            ),
        };
        if !allowed.contains(&key) {
            bail!("unknown flag --{key}. Run yolo-team --help")
        }
        row_field(key, value)?;
        if fields.insert(key.into(), value.into()).is_some() {
            bail!("--{key} was supplied twice")
        }
    }
    Ok(Some(fields))
}

fn set<T: DeserializeOwned>(value: String, name: &str) -> Result<T> {
    serde_yaml_ng::from_value(serde_yaml_ng::Value::String(value))
        .with_context(|| format!("invalid --{name}. See yolo-team --help"))
}

fn update(row: &mut Ticket, mut flags: Flags) -> Result<()> {
    let section = flags.remove("section");
    if let Some(state) = flags.remove("state") {
        row.state = set::<State>(state, "state")?;
    }
    if let Some(order) = flags.remove("order") {
        row.order = order
            .parse()
            .context("--order needs a nonnegative integer")?;
    }
    if let Some(commit) = flags.remove("commit") {
        if commit != row.commit {
            row.pushed_in.clear();
            row.archive_index = None;
            row.no_commit = false;
        }
        row.commit = commit;
        if !row.commit.is_empty() {
            row.cancelled.clear();
        }
    }
    if let Some(section) = section {
        row.section = set::<Section>(section, "section")?;
        if row.section != Section::Done {
            row.pushed_in.clear();
            row.cancelled.clear();
            row.archive_index = None;
            row.no_commit = false;
        }
    }
    for (name, value) in flags {
        *match name.as_str() {
            "stage" => &mut row.stage,
            "owner" => &mut row.owner,
            "waits-on" => &mut row.waits_on,
            "next" => &mut row.next,
            "date" => &mut row.date,
            "notes" => &mut row.notes,
            "pushed-in" => &mut row.pushed_in,
            _ => unreachable!("checked field"),
        } = value;
    }
    row.freeze_completion();
    row.validate()
}

fn complete(row: &mut Ticket, mut flags: Flags, today: &str) -> Result<()> {
    let commit = flags.remove("commit");
    let cancelled = flags.remove("cancelled");
    let no_commit = flags.remove("no-commit").is_some();
    if usize::from(commit.is_some()) + usize::from(cancelled.is_some()) + usize::from(no_commit)
        != 1
        || commit
            .iter()
            .chain(cancelled.iter())
            .any(|value| value.trim().is_empty() || value == "—")
    {
        bail!("pass exactly one of --commit REV, --cancelled REASON or --no-commit");
    }
    let (commit, cancelled) = (commit.unwrap_or_default(), cancelled.unwrap_or_default());
    let same = row.section == Section::Done
        && row.commit == commit
        && row.cancelled == cancelled
        && row.no_commit == no_commit;
    if !same {
        row.archive_index = None;
        row.pushed_in.clear();
        row.date = today.into();
    }
    if let Some(date) = flags.remove("date") {
        validate_date(&date)?;
        row.date = date;
    }
    if let Some(notes) = flags.remove("notes") {
        row.notes = notes;
    }
    row.section = Section::Done;
    row.state = State::Completed;
    row.commit = commit;
    row.cancelled = cancelled;
    row.no_commit = no_commit;
    row.freeze_completion();
    row.validate()
}

fn execute(folder: &Folder, command: Command, clock: &Clock) -> Result<()> {
    let _locked = folder.lock()?;
    let views = Views::read(folder)?;
    if matches!(command, Command::Adopt) {
        return views.adopt(&clock.time);
    }
    let tasks = folder.folder("tasks")?;
    let mut tickets = read_tickets(tasks.as_ref())?;
    // A damaged record can be repaired with its own ticket command, also beside
    // another damaged one. Any other command stops before its first write.
    let repairs = matches!(&command, Command::Ticket(_, name, _)
        if tickets.get(name).is_some_and(|ticket| ticket.validate().is_err()));
    if !repairs {
        board::validate(&tickets)?;
    }
    let mut header: Header = views.normal(&tickets)?;
    match command {
        Command::Board(flags) => {
            for (field, revision) in flags {
                if revision.chars().any(char::is_whitespace) {
                    bail!("--{field} needs a single revision");
                }
                match field.as_str() {
                    "main" => header.main = revision,
                    "pushed" => header.pushed = revision,
                    _ => unreachable!("checked field"),
                }
            }
        }
        Command::Ticket(action, name, changes) => {
            let existing = tasks
                .as_ref()
                .map(|directory| directory.folder(&name))
                .transpose()?
                .flatten();
            let file = existing
                .as_ref()
                .map(|directory| directory.read("TASK.md"))
                .transpose()?
                .flatten();
            if action == Action::New && file.is_some() {
                bail!("ticket {name:?} already exists. Use yolo-team ticket set");
            }
            let heading = format!("# {name}\n");
            let (record, body) = match file.as_deref() {
                Some(content) => Ticket::split(content)?,
                None if action == Action::New => (None, heading.as_bytes().into()),
                None => bail!("ticket {name:?} is missing. Run yolo-team ticket new"),
            };
            if action == Action::Done && record.is_none() {
                bail!("ticket {name:?} is unmanaged. Register it with yolo-team ticket set");
            }
            let mut row = if let Some(record) = record {
                record
            } else {
                Ticket {
                    order: tickets
                        .values()
                        .map(|ticket| ticket.order)
                        .max()
                        .unwrap_or(0)
                        .checked_add(1)
                        .context("set --order below the largest existing ticket order")?,
                    ..Ticket::default()
                }
            };
            if action == Action::Done {
                complete(&mut row, changes, &clock.date)?;
            } else {
                update(&mut row, changes)?;
            }
            let contents = row.encode(&body)?;
            let leaf = match existing {
                Some(directory) => directory,
                None => folder.ensure_folder("tasks")?.ensure_folder(&name)?,
            };
            if let Some(file) = file {
                leaf.replace("TASK.md", &contents, Some(file.mode))?;
            } else {
                leaf.create("TASK.md", &contents, None)?;
            }
            if action == Action::Done {
                for (other, ticket) in &tickets {
                    if other != &name
                        && (layout::names_ticket(&ticket.next, &name)
                            || layout::names_ticket(&ticket.waits_on, &name))
                    {
                        println!("{other} names {name} in Next or Waits on.");
                    }
                }
            }
            tickets.insert(name, row);
            return board::validate(&tickets)
                .and_then(|()| views.render(&header, &tickets, &clock.time))
                .with_context(|| {
                    format!(
                        "saved {}. Run yolo-team board to regenerate the views",
                        leaf.path.join("TASK.md").display()
                    )
                });
        }
        Command::Help | Command::Adopt => unreachable!(),
    }
    views.render(&header, &tickets, &clock.time)?;
    board::warnings(folder, &tickets);
    Ok(())
}

fn run() -> Result<()> {
    let argv: Vec<_> = std::env::args_os()
        .skip(1)
        .map(|arg| {
            arg.into_string()
                .map_err(|_| anyhow::anyhow!("arguments must be UTF-8"))
        })
        .collect::<Result<_>>()?;
    let (project, command) = parse(argv)?;
    if matches!(command, Command::Help) {
        print!("{HELP}");
        return Ok(());
    }
    execute(
        &Folder::project(project.as_deref())?,
        command,
        &Clock::local()?,
    )
}

fn main() -> std::process::ExitCode {
    // The internal prompt hook never looks up, locks or changes a project and
    // never writes a diagnostic: its launch selector names the project.
    let mut args = std::env::args_os().skip(1);
    if args.next().is_some_and(|arg| arg == "facts") {
        return facts::main(&args.collect::<Vec<_>>());
    }
    match run() {
        Ok(()) => std::process::ExitCode::SUCCESS,
        Err(err) => {
            eprintln!("yolo-team: {err:#}");
            std::process::ExitCode::FAILURE
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::fs;

    #[test]
    fn an_interrupted_archive_publish_recovers_from_the_saved_ticket() {
        let project = tempfile::tempdir().unwrap();
        let team = project.path().join(".yolo-team");
        fs::create_dir(&team).unwrap();
        let root = Folder::project(Some(project.path())).unwrap();
        let clock = Clock {
            date: "2026-12-10".into(),
            time: "18:20 UTC".into(),
        };
        let command = |args: &[&str]| {
            parse(args.iter().map(|arg| (*arg).into()).collect())
                .unwrap()
                .1
        };
        execute(&root, command(&["ticket", "new", "sample"]), &clock).unwrap();
        execute(
            &root,
            command(&["ticket", "done", "sample", "--commit", "aaa"]),
            &clock,
        )
        .unwrap();
        {
            let _lock = root.lock().unwrap();
            let views = Views::read(&root).unwrap();
            let tasks = root.folder("tasks").unwrap().unwrap();
            let mut rows = read_tickets(Some(&tasks)).unwrap();
            let row = rows.get_mut("sample").unwrap();
            update(row, [("pushed-in".into(), "pushA".into())].into()).unwrap();
            let directory = tasks.folder("sample").unwrap().unwrap();
            directory
                .replace("TASK.md", &row.encode(b"# sample\n").unwrap(), None)
                .unwrap();
            let archive = team.join("ARCHIVED.md");
            fs::remove_file(&archive).unwrap();
            fs::create_dir(&archive).unwrap();
            assert!(
                views
                    .render(&Header::default(), &rows, &clock.time)
                    .is_err()
            );
            fs::remove_dir(archive).unwrap();
        }
        execute(&root, command(&["board"]), &clock).unwrap();
        execute(&root, command(&["board"]), &clock).unwrap();
        let archive = fs::read_to_string(team.join("ARCHIVED.md")).unwrap();
        assert_eq!(archive.matches("| aaa | 2026-12-10 |").count(), 1);
        let board = fs::read_to_string(team.join("BOARD.md")).unwrap();
        assert_eq!(
            board,
            "Main: — · pushed: — · updated 18:20 UTC\n\n## In progress\n| Ticket | Stage | Owner | Waits on | Next |\n|---|---|---|---|---|\n\n## To do\n| Ticket | Stage | Why / reopens when |\n|---|---|---|\n\n## Done\n| Ticket | Commit | Date | Notes |\n|---|---|---|---|\n"
        );
    }

    #[test]
    fn competing_writers_keep_the_fields_of_each_successful_update() {
        let project = tempfile::tempdir().unwrap();
        let team = project.path().join(".yolo-team");
        fs::create_dir(&team).unwrap();
        let first = Folder::project(Some(project.path())).unwrap();
        let second = Folder::project(Some(project.path())).unwrap();
        let clock = Clock {
            date: "2026-12-10".into(),
            time: "18:20 UTC".into(),
        };
        let command = |args: &[&str]| {
            parse(args.iter().map(|arg| (*arg).into()).collect())
                .unwrap()
                .1
        };
        execute(&first, command(&["ticket", "new", "sample"]), &clock).unwrap();
        {
            let _guard = first.lock().unwrap();
            let occupied = execute(
                &second,
                command(&["ticket", "set", "sample", "--stage", "QA"]),
                &clock,
            )
            .unwrap_err();
            assert!(occupied.to_string().contains(".board-lock"));
        }
        execute(
            &first,
            command(&["ticket", "set", "sample", "--owner", "dev"]),
            &clock,
        )
        .unwrap();
        execute(
            &second,
            command(&["ticket", "set", "sample", "--stage", "QA"]),
            &clock,
        )
        .unwrap();
        let tasks = first.folder("tasks").unwrap().unwrap();
        let rows = read_tickets(Some(&tasks)).unwrap();
        assert_eq!(rows["sample"].owner, "dev");
        assert_eq!(rows["sample"].stage, "QA");
    }
}
