use anyhow::{Context, Result, bail};
use rustix::fs::{self, AtFlags, Dir, FileType, Mode, OFlags};
use rustix::io::Errno;
use std::ffi::CStr;
use std::fs::File;
use std::io::{Read, Write};
use std::ops::Deref;
use std::path::{Path, PathBuf};
use std::time::{SystemTime, UNIX_EPOCH};

const TEAM: &str = ".yolo-team";
const LOCK: &str = ".board-lock";
const DIRECTORY: OFlags = OFlags::RDONLY
    .union(OFlags::DIRECTORY)
    .union(OFlags::NOFOLLOW)
    .union(OFlags::CLOEXEC);

pub struct Document {
    bytes: Vec<u8>,
    pub mode: Mode,
    /// The opened file's own status, taken before its bytes were read.
    pub stat: fs::Stat,
}

impl Deref for Document {
    type Target = [u8];

    fn deref(&self) -> &[u8] {
        &self.bytes
    }
}

pub struct Folder {
    file: File,
    pub path: PathBuf,
}

impl Folder {
    // Search only from cwd. An explicit project is exact, even from a worktree.
    pub fn project(project: Option<&Path>) -> Result<Self> {
        let cwd = std::env::current_dir()?;
        let start = project.map_or_else(|| cwd.clone(), |path| cwd.join(path));
        for path in start.ancestors() {
            let root = Self {
                file: fs::open(path, DIRECTORY, Mode::empty())
                    .with_context(|| format!("open project {}", path.display()))?
                    .into(),
                path: path.to_owned(),
            };
            if let Some(team) = root.folder(TEAM)? {
                return Ok(team);
            }
            if project.is_some() {
                break;
            }
        }
        bail!(
            "no .yolo-team directory found from {}. Run in the shared project or pass --project DIR",
            start.display()
        )
    }

    /// Opens exactly this directory, refusing a link in its last component.
    pub fn open(path: &Path) -> Result<Self> {
        let file = fs::open(path, DIRECTORY, Mode::empty())
            .with_context(|| format!("open directory {}", path.display()))?;
        Ok(Self {
            file: file.into(),
            path: path.to_owned(),
        })
    }

    /// The entry's own status, without following a link; `None` when absent.
    pub fn stat(&self, name: &str) -> Result<Option<fs::Stat>> {
        match fs::statat(&self.file, name, AtFlags::SYMLINK_NOFOLLOW) {
            Ok(stat) => Ok(Some(stat)),
            Err(Errno::NOENT) => Ok(None),
            Err(err) => {
                Err(err).with_context(|| format!("inspect {}", self.path.join(name).display()))
            }
        }
    }

    /// Removes a file if present. Syncing the folder afterwards is best
    /// effort: the entry is already gone for every later reader.
    pub fn remove(&self, name: &str) -> Result<()> {
        match fs::unlinkat(&self.file, name, AtFlags::empty()) {
            Ok(()) => (),
            Err(Errno::NOENT) => return Ok(()),
            Err(err) => {
                return Err(err)
                    .with_context(|| format!("remove {}", self.path.join(name).display()));
            }
        }
        let _ = self.file.sync_all();
        Ok(())
    }

    pub fn folder(&self, name: &str) -> Result<Option<Self>> {
        let path = self.path.join(name);
        let file = match fs::openat(&self.file, name, DIRECTORY, Mode::empty()) {
            Ok(fd) => fd.into(),
            Err(Errno::NOENT) => return Ok(None),
            Err(err) => {
                return Err(err).with_context(|| format!("open directory {}", path.display()));
            }
        };
        Ok(Some(Self { file, path }))
    }

    pub fn ensure_folder(&self, name: &str) -> Result<Self> {
        match fs::mkdirat(&self.file, name, Mode::from_bits_truncate(0o777)) {
            Ok(()) | Err(Errno::EXIST) => (),
            Err(err) => {
                return Err(err)
                    .with_context(|| format!("create {}", self.path.join(name).display()));
            }
        }
        self.folder(name)?
            .with_context(|| format!("directory {} disappeared", self.path.join(name).display()))
    }

    pub fn ticket_ids(&self) -> Result<Vec<String>> {
        let mut names = Vec::new();
        for entry in Dir::read_from(&self.file)? {
            let entry = entry?;
            let Ok(name) = entry.file_name().to_str() else {
                continue;
            };
            if name == "." || name == ".." {
                continue;
            }
            // Some project filesystem drivers leave the dirent type unknown.
            let stat = fs::statat(&self.file, name, AtFlags::SYMLINK_NOFOLLOW)
                .with_context(|| format!("inspect {}", self.path.join(name).display()))?;
            match FileType::from_raw_mode(stat.st_mode) {
                FileType::Directory => names.push(name.to_owned()),
                FileType::Symlink => bail!(
                    "{} is a symlink. Move it outside the managed tasks directory",
                    self.path.join(name).display()
                ),
                _ => (),
            }
        }
        names.sort_unstable();
        Ok(names)
    }

    pub fn read(&self, name: &str) -> Result<Option<Document>> {
        self.read_file(name)
            .with_context(|| format!("read {}", self.path.join(name).display()))
    }

    fn read_file(&self, name: &str) -> Result<Option<Document>> {
        let flags = OFlags::RDONLY | OFlags::NOFOLLOW | OFlags::NONBLOCK | OFlags::CLOEXEC;
        let mut file: File = match fs::openat(&self.file, name, flags, Mode::empty()) {
            Ok(fd) => fd.into(),
            Err(Errno::NOENT) => return Ok(None),
            Err(err) => return Err(err.into()),
        };
        let stat = fs::fstat(&file)?;
        if FileType::from_raw_mode(stat.st_mode) != FileType::RegularFile {
            bail!("replace this entry with a regular file");
        }
        let mode = Mode::from_bits_truncate(stat.st_mode & 0o777);
        let mut bytes = Vec::new();
        file.read_to_end(&mut bytes)?;
        Ok(Some(Document { bytes, mode, stat }))
    }

    fn write_new(&self, name: &str, content: &[u8], mode: Option<Mode>) -> Result<()> {
        let flags =
            OFlags::WRONLY | OFlags::CREATE | OFlags::EXCL | OFlags::NOFOLLOW | OFlags::CLOEXEC;
        let mut file = File::from(fs::openat(
            &self.file,
            name,
            flags,
            mode.unwrap_or(Mode::from_bits_truncate(0o666)),
        )?);
        let mut write = || -> Result<()> {
            // A source mode can be more restrictive than the current umask.
            // Set the final access bits before any bytes enter the stage file.
            if let Some(mode) = mode {
                fs::fchmod(&file, mode)?;
            }
            file.write_all(content)?;
            file.sync_all()?;
            Ok(())
        };
        if let Err(err) = write() {
            fs::unlinkat(&self.file, name, AtFlags::empty()).with_context(|| {
                format!(
                    "write failed ({err}); remove incomplete {}",
                    self.path.join(name).display()
                )
            })?;
            return Err(err);
        }
        Ok(())
    }

    pub fn create(&self, name: &str, content: &[u8], mode: Option<Mode>) -> Result<()> {
        self.publish(name, content, mode, true)
    }

    pub fn replace(&self, name: &str, content: &[u8], mode: Option<Mode>) -> Result<()> {
        self.publish(name, content, mode, false)
    }

    fn publish(
        &self,
        name: &str,
        content: &[u8],
        mode: Option<Mode>,
        exclusive: bool,
    ) -> Result<()> {
        let stamp = SystemTime::now().duration_since(UNIX_EPOCH)?.as_nanos();
        let temporary = format!(".yolo-team-{}-{stamp}.tmp", std::process::id());
        self.write_new(&temporary, content, mode)
            .with_context(|| format!("stage {}", self.path.join(name).display()))?;
        let publish = if exclusive {
            // linkat publishes the complete file only if the destination is absent.
            fs::linkat(&self.file, &temporary, &self.file, name, AtFlags::empty())
        } else {
            fs::renameat(&self.file, &temporary, &self.file, name)
        };
        if exclusive || publish.is_err() {
            fs::unlinkat(&self.file, &temporary, AtFlags::empty()).with_context(|| {
                format!(
                    "remove staging file {}",
                    self.path.join(&temporary).display()
                )
            })?;
        }
        publish.with_context(|| format!("publish {}", self.path.join(name).display()))?;
        self.file.sync_all()?;
        Ok(())
    }

    // mkdir is atomic on the project share and across callers in separate boxes.
    pub fn lock(&self) -> Result<Lock<'_>> {
        match fs::mkdirat(&self.file, LOCK, Mode::from_bits_truncate(0o777)) {
            Ok(()) => Ok(Lock(self)),
            Err(Errno::EXIST) => bail!(
                "board lock {} exists. Retry after the writer exits, or remove that empty directory after verifying the writer has exited",
                self.path.join(LOCK).display()
            ),
            Err(err) => Err(err)
                .with_context(|| format!("take board lock {}", self.path.join(LOCK).display())),
        }
    }
}

pub struct Lock<'a>(&'a Folder);

impl Drop for Lock<'_> {
    fn drop(&mut self) {
        if let Err(err) = fs::unlinkat(&self.0.file, LOCK, AtFlags::REMOVEDIR) {
            eprintln!(
                "yolo-team: remove board lock {}: {err}",
                self.0.path.join(LOCK).display()
            );
        }
    }
}

pub struct Clock {
    pub date: String,
    pub time: String,
}

impl Clock {
    pub fn local() -> Result<Self> {
        let mut value = std::mem::MaybeUninit::uninit();
        // localtime_r initializes the caller-owned tm when it returns non-null.
        let current = unsafe { libc::time(std::ptr::null_mut()) };
        let result = unsafe { libc::localtime_r(&current, value.as_mut_ptr()) };
        if result.is_null() {
            bail!("read the local calendar date");
        }
        let value = unsafe { value.assume_init() };
        let format = |pattern: &CStr| -> Result<String> {
            let mut out = [0; 128];
            let length =
                unsafe { libc::strftime(out.as_mut_ptr(), out.len(), pattern.as_ptr(), &value) };
            if length == 0 {
                bail!("format the local calendar date");
            }
            Ok(unsafe { CStr::from_ptr(out.as_ptr()) }
                .to_string_lossy()
                .into_owned())
        };
        Ok(Self {
            date: format(c"%Y-%m-%d")?,
            time: format(c"%H:%M %Z")?,
        })
    }
}
