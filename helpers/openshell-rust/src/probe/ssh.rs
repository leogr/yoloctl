//! Answer readiness only after the private supervisor authenticates this generation.
use super::Attempt;
use crate::readiness::Probe;
use rustix::event::PollFlags;
use std::io::{self, BufRead, BufReader, Write};
use std::os::fd::{AsFd, BorrowedFd};
use sunset::{CliEvent, Event, PubKey, Runner};

impl Attempt<'_> {
    /// The caller obtains the Ed25519 key from the verified generation record.
    pub fn authenticate(&self, key: &[u8; 32]) -> Probe {
        match self.handshake(key) {
            Ok(()) => Probe::Answer(true),
            Err(outcome) => outcome,
        }
    }

    fn handshake(&self, key: &[u8; 32]) -> Result<(), Probe> {
        let socket = self.connect()?;
        let mut reader = BufReader::new(&socket);
        let mut writer = &socket;
        // Sunset asks its caller to provide two packet buffers. This is the size
        // used by its owned buffers for RFC 4253 packets, including framing.
        let mut incoming = [0; 35_000];
        let mut outgoing = [0; 35_000];
        let mut ssh = Runner::new_client(&mut incoming, &mut outgoing);
        let unready = || self.classify(&io::ErrorKind::ConnectionAborted.into());

        loop {
            self.active().map_err(|e| self.classify(&e))?;
            match ssh.progress().map_err(|_| unready())? {
                Event::Cli(CliEvent::Hostkey(check)) => {
                    let actual = check.hostkey().map_err(|_| unready())?;
                    if !matches!(actual, PubKey::Ed25519(pk) if &pk.key.0 == key) {
                        return Err(Probe::Invalid("unexpected supervisor host key".into()));
                    }
                    check.accept().map_err(|_| unready())?;
                    continue;
                }
                Event::Cli(CliEvent::Username(user)) => {
                    user.username("sandbox").map_err(|_| unready())?;
                    continue;
                }
                Event::Cli(CliEvent::Authenticated) => break,
                Event::Progressed | Event::Cli(CliEvent::Banner(_) | CliEvent::PollAgain) => {
                    continue;
                }
                Event::None => (),
                _ => return Err(unready()),
            }

            let pending = ssh.output_buf();
            if !pending.is_empty() {
                match writer.write(pending) {
                    Ok(0) => return Err(unready()),
                    Ok(n) => ssh.consume_output(n),
                    Err(e) => self.retry_io(socket.as_fd(), PollFlags::OUT, e)?,
                }
            } else {
                match reader.fill_buf() {
                    Ok([]) => return Err(unready()),
                    Ok(data) => {
                        let consumed = ssh.input(data).map_err(|_| unready())?;
                        reader.consume(consumed);
                    }
                    Err(e) => self.retry_io(socket.as_fd(), PollFlags::IN, e)?,
                }
            }
        }
        // The supervisor counts any further SSH packet as activity. Drop the
        // stream after checking the two names, without sending a disconnect.
        self.active().map_err(|e| self.classify(&e))?;
        self.check_paths()
    }

    fn retry_io(
        &self,
        fd: BorrowedFd<'_>,
        interest: PollFlags,
        err: io::Error,
    ) -> Result<(), Probe> {
        match err.kind() {
            io::ErrorKind::Interrupted => Ok(()),
            io::ErrorKind::WouldBlock => self.wait_io(fd, interest).map_err(|e| self.classify(&e)),
            _ => Err(self.classify(&err)),
        }
    }
}
