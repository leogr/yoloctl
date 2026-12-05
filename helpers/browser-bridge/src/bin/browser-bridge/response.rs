use std::io::{self, BufRead, Read};

const MAX_LINE: u64 = 65_536;
const MAX_HEADERS: usize = 100;
const LIMIT: usize = (1 << 20) + 1;

pub(crate) struct Response {
    pub(crate) status: u16,
    headers: Vec<(String, String)>,
}

impl Response {
    pub(crate) fn read(input: &mut impl BufRead) -> io::Result<Self> {
        loop {
            let line = http_line(input)?;
            let mut fields = line.split_ascii_whitespace();
            match fields.next() {
                Some("HTTP/0.9") | Some("HTTP/1.0") => {}
                Some(version) if version.starts_with("HTTP/1.") => {}
                _ => return Err(io::Error::other("invalid HTTP version")),
            }
            let status = fields
                .next()
                .and_then(|field| field.parse().ok())
                .filter(|status| (100..=999).contains(status))
                .ok_or_else(|| io::Error::other("invalid HTTP status"))?;
            let headers = read_headers(input)?;
            // HTTPResponse skips 100 Continue. Other informational responses
            // end the delivery without a body.
            if status != 100 {
                return Ok(Self { status, headers });
            }
        }
    }

    fn values<'a>(&'a self, key: &'a str) -> impl Iterator<Item = &'a str> {
        self.headers.iter().filter_map(move |(name, value)| {
            name.eq_ignore_ascii_case(key).then_some(value.as_str())
        })
    }

    pub(crate) fn header(&self, key: &str) -> String {
        self.values(key).collect::<Vec<_>>().join(", ")
    }

    pub(crate) fn body(&self, input: &mut impl BufRead) -> io::Result<Vec<u8>> {
        if self.status < 200 || matches!(self.status, 204 | 304) {
            return Ok(Vec::new());
        }
        if self
            .values("Transfer-Encoding")
            .next()
            .is_some_and(|value| value.eq_ignore_ascii_case("chunked"))
        {
            return read_chunked(input);
        }
        let count = self
            .values("Content-Length")
            .next()
            .and_then(|value| value.trim().parse::<u64>().ok())
            .unwrap_or(LIMIT as u64)
            .min(LIMIT as u64);
        let mut body = Vec::new();
        input.take(count).read_to_end(&mut body)?;
        Ok(body)
    }
}

fn http_line(input: &mut impl BufRead) -> io::Result<String> {
    let mut line = Vec::new();
    input.take(MAX_LINE + 1).read_until(b'\n', &mut line)?;
    if line.len() as u64 > MAX_LINE {
        return Err(io::Error::other("HTTP line too long"));
    }
    Ok(line.into_iter().map(char::from).collect())
}

fn read_headers(input: &mut impl BufRead) -> io::Result<Vec<(String, String)>> {
    let mut headers: Vec<(String, String)> = Vec::new();
    let mut ending = "";
    let mut parse = true;
    for _ in 0..MAX_HEADERS {
        let line = http_line(input)?;
        if matches!(line.as_str(), "" | "\r\n" | "\n") {
            return Ok(headers);
        }
        let bytes = line.trim_end_matches(['\r', '\n']);
        if parse {
            if bytes.starts_with([' ', '\t']) {
                if let Some((_, value)) = headers.last_mut() {
                    value.push_str(ending);
                    value.push_str(bytes);
                }
            } else if let Some((name, value)) = bytes.split_once(':').filter(|(name, _)| {
                !name.is_empty() && name.bytes().all(|byte| matches!(byte, b'!'..=b'~'))
            }) {
                headers.push((
                    name.to_owned(),
                    value.trim_start_matches([' ', '\t']).to_owned(),
                ));
            } else {
                parse = false;
            }
        }
        ending = if line.ends_with("\r\n") { "\r\n" } else { "\n" };
    }
    Err(io::Error::other("too many HTTP headers"))
}

fn read_chunked(input: &mut impl BufRead) -> io::Result<Vec<u8>> {
    let mut body = Vec::new();
    loop {
        let line = http_line(input)?;
        let size = line.split(';').next().unwrap_or_default().trim();
        let count = u64::from_str_radix(size, 16).map_err(io::Error::other)?;
        if count == 0 {
            loop {
                if matches!(http_line(input)?.as_str(), "" | "\r\n" | "\n") {
                    return Ok(body);
                }
            }
        }
        let take = count.min((LIMIT - body.len()) as u64) as usize;
        let start = body.len();
        body.resize(start + take, 0);
        input.read_exact(&mut body[start..])?;
        if body.len() == LIMIT {
            return Ok(body);
        }
        // The delimiter belongs to the framing. It does not enter the page.
        input.read_exact(&mut [0; 2])?;
    }
}
