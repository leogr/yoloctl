use std::borrow::Cow;
use std::io::{self, BufRead, Read};

pub(crate) const ANSWER_LIMIT: usize = 1 << 20;
const LIMIT: usize = ANSWER_LIMIT + 1;

pub(crate) struct Response {
    pub(crate) status: u16,
    headers: Vec<(&'static str, Vec<u8>)>,
}

// The transfer records a valid final status before reading fields or framing.
// A failure after that point can still report that the program answered.
pub(crate) fn read_status(input: &mut impl BufRead) -> io::Result<u16> {
    let line = http_line(input)?;
    let mut fields = line
        .split(u8::is_ascii_whitespace)
        .filter(|field| !field.is_empty());
    let version = fields.next().unwrap_or_default();
    if version != b"HTTP/0.9" && !version.starts_with(b"HTTP/1.") {
        return Err(io::Error::other("invalid HTTP version"));
    }
    fields
        .next()
        .and_then(|field| std::str::from_utf8(field).ok())
        .and_then(|field| field.parse().ok())
        .filter(|status| (100..=999).contains(status))
        .ok_or_else(|| io::Error::other("invalid HTTP status"))
}

impl Response {
    pub(crate) fn read_headers(status: u16, input: &mut impl BufRead) -> io::Result<Self> {
        // Bound the whole header section, including fields the bridge ignores.
        let mut input = input.take(ANSWER_LIMIT as u64);
        let mut headers = Vec::new();
        loop {
            let line = http_line(&mut input)?;
            if line.is_empty() {
                return Ok(Self { status, headers });
            }
            let colon = line
                .iter()
                .position(|&b| b == b':')
                .ok_or_else(|| io::Error::other("invalid HTTP header"))?;
            let name = &line[..colon];
            if name.is_empty()
                || !name
                    .iter()
                    .all(|b| b.is_ascii_alphanumeric() || b"!#$%&'*+-.^_`|~".contains(b))
            {
                return Err(io::Error::other("invalid HTTP header name"));
            }
            if let Some(key) = [
                "Location",
                "Content-Type",
                "Content-Length",
                "Transfer-Encoding",
            ]
            .into_iter()
            .find(|key| name.eq_ignore_ascii_case(key.as_bytes()))
            {
                headers.push((key, line[colon + 1..].to_vec()));
            }
        }
    }

    fn values<'a>(&'a self, key: &'a str) -> impl Iterator<Item = io::Result<Cow<'a, str>>> {
        self.headers
            .iter()
            .filter(move |(name, _)| *name == key)
            .map(|(name, raw)| match std::str::from_utf8(raw) {
                Ok(value) => Ok(Cow::Borrowed(value.trim_matches([' ', '\t']))),
                // The media type is usable when only its parameters contain opaque bytes.
                // Keep the remaining text when forwarding the field over JSON.
                Err(err) if *name == "Content-Type" && raw[..err.valid_up_to()].contains(&b';') => {
                    let mut value = String::with_capacity(raw.len());
                    for chunk in raw.utf8_chunks() {
                        value.push_str(chunk.valid());
                        if !chunk.invalid().is_empty() {
                            // One ASCII marker also fits the holder's byte budget.
                            value.push('?');
                        }
                    }
                    Ok(Cow::Owned(value.trim_matches([' ', '\t']).to_owned()))
                }
                Err(err) => Err(io::Error::other(err)),
            })
    }

    pub(crate) fn header(&self, key: &str) -> io::Result<String> {
        Ok(self.values(key).collect::<io::Result<Vec<_>>>()?.join(", "))
    }

    pub(crate) fn body(&self, input: &mut impl BufRead) -> io::Result<Vec<u8>> {
        if self.status < 200 || matches!(self.status, 204 | 304) {
            return Ok(Vec::new());
        }
        if self
            .values("Transfer-Encoding")
            .next()
            .transpose()?
            .is_some_and(|v| v.eq_ignore_ascii_case("chunked"))
        {
            return read_chunked(input);
        }
        let count = self
            .values("Content-Length")
            .next()
            .transpose()?
            .and_then(|value| value.parse::<u64>().ok())
            .unwrap_or(LIMIT as u64)
            .min(LIMIT as u64);
        let mut body = Vec::new();
        input.take(count).read_to_end(&mut body)?;
        Ok(body)
    }
}

fn http_line(input: &mut impl BufRead) -> io::Result<Vec<u8>> {
    let mut line = Vec::new();
    input
        .take(ANSWER_LIMIT as u64)
        .read_until(b'\n', &mut line)?;
    if line.pop() != Some(b'\n') {
        return Err(io::Error::other("incomplete or oversized HTTP line"));
    }
    if line.last() == Some(&b'\r') {
        line.pop();
    }
    Ok(line)
}

fn read_chunked(input: &mut impl BufRead) -> io::Result<Vec<u8>> {
    let mut body = Vec::new();
    loop {
        let line = http_line(input)?;
        let size = line.split(|&byte| byte == b';').next().unwrap_or_default();
        let size = std::str::from_utf8(size).map_err(io::Error::other)?.trim();
        let count = u64::from_str_radix(size, 16).map_err(io::Error::other)?;
        if count == 0 {
            while !http_line(input)?.is_empty() {}
            return Ok(body);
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{BufReader, Cursor};

    #[test]
    fn header_budget_bounds_both_one_long_line_and_many_short_fields() {
        let single = vec![b'x'; ANSWER_LIMIT + 10];
        let field = b"Location: /next\r\n";
        let many = field.repeat(ANSWER_LIMIT / field.len() + 1);
        for bytes in [&single[..], &many[..]] {
            let mut reader = Cursor::new(bytes);
            assert!(Response::read_headers(200, &mut reader).is_err());
            assert!(reader.position() <= ANSWER_LIMIT as u64);
        }
    }

    #[test]
    fn only_selected_fields_need_decoding() {
        let wire = b"X-Local: \xff\r\ncontent-TYPE: text/plain\r\nContent-Length: 2\r\n\r\nok";
        let mut reader = BufReader::new(&wire[..]);
        let response = Response::read_headers(200, &mut reader).unwrap();
        assert_eq!(response.header("Content-Type").unwrap(), "text/plain");
        assert_eq!(response.body(&mut reader).unwrap(), b"ok");
    }
}
