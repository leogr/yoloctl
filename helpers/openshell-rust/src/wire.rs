//! Byte encoding shared with the Go controller. Protocol structures use field
//! declaration order, and protocol string maps use BTreeMap for sorted keys.
use serde::Serialize;
use serde_json::ser::{Formatter, Serializer};
use sha2::{Digest, Sha256};
use std::io::{self, Write};

struct WireFormatter;

impl Formatter for WireFormatter {
    fn write_string_fragment<W: Write + ?Sized>(
        &mut self,
        w: &mut W,
        value: &str,
    ) -> io::Result<()> {
        let mut start = 0;
        for (i, ch) in value.char_indices() {
            let replacement: &[u8] = match ch {
                '<' => br"\u003c",
                '>' => br"\u003e",
                '&' => br"\u0026",
                '\u{2028}' => br"\u2028",
                '\u{2029}' => br"\u2029",
                _ => continue,
            };
            w.write_all(&value.as_bytes()[start..i])?;
            w.write_all(replacement)?;
            start = i + ch.len_utf8();
        }
        w.write_all(&value.as_bytes()[start..])
    }
}

pub fn marshal(value: &impl Serialize) -> Result<Vec<u8>, serde_json::Error> {
    let mut output = Vec::new();
    value.serialize(&mut Serializer::with_formatter(&mut output, WireFormatter))?;
    Ok(output)
}

pub fn sha256(bytes: &[u8]) -> String {
    hex(&Sha256::digest(bytes))
}

pub(crate) fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|byte| format!("{byte:02x}")).collect()
}

pub fn lower_hex(value: &str, bytes: usize) -> bool {
    value.len() == bytes * 2
        && value
            .bytes()
            .all(|c| c.is_ascii_digit() || (b'a'..=b'f').contains(&c))
}

pub(crate) fn random_bytes<const N: usize>() -> io::Result<[u8; N]> {
    use rustix::rand::{GetRandomFlags, getrandom};
    let mut raw = [0u8; N];
    let mut remaining = &mut raw[..];
    while !remaining.is_empty() {
        match getrandom(&mut *remaining, GetRandomFlags::empty()) {
            Ok(0) => return Err(io::Error::other("empty kernel random read")),
            Ok(n) => remaining = &mut remaining[n..],
            Err(rustix::io::Errno::INTR) => continue,
            Err(e) => return Err(e.into()),
        }
    }
    Ok(raw)
}

pub(crate) fn random_hex<const N: usize>() -> io::Result<String> {
    use std::fmt::Write;
    let raw = random_bytes::<N>()?;
    let mut text = String::with_capacity(raw.len() * 2);
    for b in raw {
        write!(&mut text, "{b:02x}").unwrap();
    }
    Ok(text)
}
