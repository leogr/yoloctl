use std::collections::HashSet;
use std::io::{self, BufReader, Write};
use std::net::{Ipv4Addr, Shutdown, SocketAddr, TcpStream};
use std::sync::mpsc::{self, Receiver, Sender};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};
use std::time::{Duration, Instant};

use base64::Engine;
use serde::Deserialize;
use serde_json::{json, Value};

use crate::{
    emit,
    redirect::Address,
    response::{read_status, Response, ANSWER_LIMIT},
};

const WAIT: Duration = Duration::from_secs(120);
const CHUNK: usize = 8192;
const MAX_LOCAL_HOPS: usize = 10;

#[derive(Deserialize)]
pub(crate) struct Request {
    pub(crate) id: String,
    pub(crate) port: u16,
    target: String,
    authority: String,
}

#[derive(Default)]
struct Control {
    cancelled: bool,
    socket: Option<TcpStream>,
}

enum Command {
    Verdict { conn: u64, approved: bool },
    Cancel,
}

pub(crate) struct Delivery {
    pub(crate) id: String,
    control: Arc<Mutex<Control>>,
    commands: Sender<Command>,
    worker: JoinHandle<()>,
}

impl Delivery {
    pub(crate) fn start(request: Request) -> io::Result<Self> {
        let id = request.id.clone();
        let control = Arc::new(Mutex::new(Control::default()));
        let (commands, receiver) = mpsc::channel();
        let mut transfer = Transfer {
            request,
            control: control.clone(),
            commands: receiver,
            conn: 0,
            sent: false,
            answered: false,
        };
        let worker = thread::Builder::new().spawn(move || transfer.run())?;
        Ok(Self {
            id,
            control,
            commands,
            worker,
        })
    }

    pub(crate) fn running(&self) -> bool {
        !self.worker.is_finished()
    }

    pub(crate) fn verdict(&self, conn: u64, approved: bool) {
        let _ = self.commands.send(Command::Verdict { conn, approved });
    }

    pub(crate) fn cancel(&self) {
        let mut control = self.control.lock().unwrap();
        control.cancelled = true;
        if let Some(socket) = &control.socket {
            let _ = socket.shutdown(Shutdown::Both);
        }
        let _ = self.commands.send(Command::Cancel);
    }
}

impl Drop for Delivery {
    fn drop(&mut self) {
        self.cancel();
    }
}

#[derive(Debug)]
enum Failed {
    Refused,
    Exchange,
}

impl From<io::Error> for Failed {
    fn from(_: io::Error) -> Self {
        Self::Exchange
    }
}

struct Transfer {
    request: Request,
    control: Arc<Mutex<Control>>,
    commands: Receiver<Command>,
    conn: u64,
    sent: bool,
    answered: bool,
}

impl Transfer {
    fn run(&mut self) {
        let mut result = match self.exchange() {
            Ok(result) => result,
            Err(Failed::Refused) => json!({
                "kind": if self.answered { "unshown" } else { "error" },
                "reason": if self.control.lock().unwrap().cancelled { "cancelled" } else { "not verified" },
            }),
            Err(Failed::Exchange) if self.answered => {
                json!({"kind":"unshown", "reason":"the program's next page could not be read"})
            }
            Err(Failed::Exchange) if self.sent => {
                json!({"kind":"unknown", "reason":"the program's answer could not be read"})
            }
            Err(Failed::Exchange) => {
                json!({"kind":"error", "reason":"the request could not be sent to the program"})
            }
        };
        result["op"] = json!("done");
        result["id"] = json!(self.request.id);
        let _ = emit(&result);
    }

    fn connect(&mut self) -> Result<TcpStream, Failed> {
        if self.control.lock().unwrap().cancelled {
            return Err(Failed::Refused);
        }
        let addr = SocketAddr::from((Ipv4Addr::LOCALHOST, self.request.port));
        let stream = TcpStream::connect_timeout(&addr, WAIT)?;
        stream.set_read_timeout(Some(WAIT))?;
        stream.set_write_timeout(Some(WAIT))?;
        {
            let mut control = self.control.lock().unwrap();
            if control.cancelled {
                return Err(Failed::Refused);
            }
            control.socket = Some(stream.try_clone()?);
        }
        self.conn += 1;
        emit(
            &json!({"op":"connect", "id":self.request.id, "conn":self.conn,
                    "port":self.request.port, "local":stream.local_addr()?.port()}),
        )?;
        let deadline = Instant::now() + WAIT;
        loop {
            match self
                .commands
                .recv_timeout(deadline.saturating_duration_since(Instant::now()))
            {
                Ok(Command::Verdict { conn, approved }) if conn == self.conn => {
                    return if approved && !self.control.lock().unwrap().cancelled {
                        Ok(stream)
                    } else {
                        Err(Failed::Refused)
                    };
                }
                Ok(Command::Verdict { .. }) if Instant::now() < deadline => {}
                _ => return Err(Failed::Refused),
            }
        }
    }

    fn get(
        &mut self,
        target: &str,
        authority: &str,
    ) -> Result<(Response, String, Vec<u8>), Failed> {
        if !request_target(target) || !request_token(authority) {
            return Err(Failed::Exchange);
        }
        let stream = self.connect();
        let result = stream.and_then(|mut stream| {
            self.sent = true;
            write!(
                stream,
                "GET {target} HTTP/1.1\r\nHost: {authority}\r\nConnection: close\r\n\r\n"
            )?;
            let mut input = BufReader::new(stream);
            let response = loop {
                let status = read_status(&mut input)?;
                if status != 100 {
                    self.answered = true;
                    break Response::read_headers(status, &mut input)?;
                }
                Response::read_headers(status, &mut input)?;
            };
            let location = if redirect(response.status) {
                response.header("Location")?
            } else {
                String::new()
            };
            let body = if !location.is_empty() {
                Vec::new()
            } else {
                response.body(&mut input)?
            };
            Ok((response, location, body))
        });
        self.control.lock().unwrap().socket = None;
        result
    }

    fn exchange(&mut self) -> Result<Value, Failed> {
        if !request_target(&self.request.target) || !request_token(&self.request.authority) {
            return Err(Failed::Exchange);
        }
        let port = self.request.port;
        let mut authority = self.request.authority.clone();
        let mut address = Address::initial(port, &self.request.target);
        let mut visited = HashSet::from([address.clone()]);
        let mut hops = 0;
        loop {
            let (response, location, body) = self.get(&address.target(), &authority)?;
            let status = response.status;
            if status < 200 {
                return Ok(
                    json!({"kind":"unshown", "reason":"the program answered with an unusable status"}),
                );
            }
            if !location.is_empty() {
                let Some((next, new_authority)) = address.follow(&location, port)? else {
                    if !request_token(&location) {
                        return Ok(
                            json!({"kind":"unshown", "reason":"the program redirected to an address the browser may not open"}),
                        );
                    }
                    return Ok(json!({"kind":"outward", "status":status, "location":location}));
                };
                if visited.contains(&next) {
                    return Ok(
                        json!({"kind":"unshown", "reason":"the program redirected in a loop"}),
                    );
                }
                if hops == MAX_LOCAL_HOPS {
                    return Ok(
                        json!({"kind":"unshown", "reason":"the program redirected more than ten times"}),
                    );
                }
                hops += 1;
                visited.insert(next.clone());
                if let Some(new_authority) = new_authority {
                    authority = new_authority;
                }
                address = next;
                continue;
            }
            if body.len() > ANSWER_LIMIT {
                return Ok(
                    json!({"kind":"page", "status":status, "content_type":"", "too_large":true}),
                );
            }
            let content_type: String = response.header("Content-Type")?.chars().take(256).collect();
            for chunk in body.chunks(CHUNK) {
                emit(
                    &json!({"op":"body", "id":self.request.id, "data":base64::engine::general_purpose::STANDARD.encode(chunk)}),
                )?;
            }
            return Ok(json!({"kind":"page", "status":status, "content_type":content_type}));
        }
    }
}

fn redirect(code: u16) -> bool {
    matches!(code, 301 | 302 | 303 | 307 | 308)
}

fn request_token(input: &str) -> bool {
    !input.is_empty()
        && input.len() <= 8192
        && input.bytes().all(|byte| matches!(byte, b'!'..=b'~'))
}

fn request_target(target: &str) -> bool {
    target.starts_with('/') && request_token(target)
}
