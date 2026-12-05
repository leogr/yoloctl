use std::{io, net::Ipv6Addr};

// Resolve only the URL reference used for a potential next loopback GET.
// Keep the raw Location for the host, and preserve escaped path and query bytes
// when making a local request. Generic URL canonicalization can change both.
#[derive(Clone, Eq, Hash, PartialEq)]
pub(crate) struct Address {
    authority: String,
    path: String,
    query: String,
}

impl Address {
    pub(crate) fn initial(port: u16, target: &str) -> Self {
        let (path, query) = path_query(target);
        Self {
            authority: format!("127.0.0.1:{port}"),
            path: path.into(),
            query: query.unwrap_or_default().into(),
        }
    }

    pub(crate) fn target(&self) -> String {
        let path = if self.path.is_empty() {
            "/"
        } else {
            &self.path
        };
        if self.query.is_empty() {
            path.into()
        } else {
            format!("{path}?{}", self.query)
        }
    }

    pub(crate) fn follow(
        &self,
        location: &str,
        port: u16,
    ) -> io::Result<Option<(Self, Option<String>)>> {
        let location = location
            .trim_start_matches(|c: char| c <= ' ')
            .replace(['\t', '\n', '\r'], "");
        let (scheme, rest) = scheme(&location).unwrap_or(("http", location.as_str()));
        let (authority, tail) = if let Some(rest) = rest.strip_prefix("//") {
            let end = rest.find(['/', '?', '#']).unwrap_or(rest.len());
            (&rest[..end], &rest[end..])
        } else {
            ("", rest)
        };
        check_authority(authority)?;
        if !scheme.eq_ignore_ascii_case("http") {
            return Ok(None);
        }
        let (path, query) = path_query(tail);
        let (path, params) = path_params(path);
        if !authority.is_empty() {
            return Ok(local(authority, port).then(|| {
                (
                    Self {
                        authority: authority.into(),
                        path: with_params(path.into(), params),
                        query: query.unwrap_or_default().into(),
                    },
                    Some(authority.into()),
                )
            }));
        }
        let (base_path, base_params) = path_params(&self.path);
        let mut next = self.clone();
        if path.is_empty() && params.is_empty() {
            next.path = with_params(base_path.into(), base_params);
            if let Some(query) = query.filter(|query| !query.is_empty()) {
                next.query = query.into();
            }
        } else {
            next.path = with_params(merge_path(base_path, path), params);
            next.query = query.unwrap_or_default().into();
        }
        Ok(Some((next, None)))
    }
}

fn scheme(url: &str) -> Option<(&str, &str)> {
    let (name, rest) = url.split_once(':')?;
    (name.as_bytes().first()?.is_ascii_alphabetic()
        && name
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'+' | b'-' | b'.')))
    .then_some((name, rest))
}

fn path_query(url: &str) -> (&str, Option<&str>) {
    let url = url.split('#').next().unwrap_or_default();
    match url.split_once('?') {
        Some((path, query)) => (path, Some(query)),
        None => (url, None),
    }
}

// urljoin separates the last segment's legacy path parameters before resolving
// dot segments. An empty parameter list does not reproduce the delimiter.
fn path_params(path: &str) -> (&str, &str) {
    let start = path.rfind('/').map_or(0, |slash| slash + 1);
    match path[start..].find(';') {
        Some(offset) => (&path[..start + offset], &path[start + offset + 1..]),
        None => (path, ""),
    }
}

fn with_params(mut path: String, params: &str) -> String {
    if !params.is_empty() {
        path.push(';');
        path.push_str(params);
    }
    path
}

fn check_authority(authority: &str) -> io::Result<()> {
    if authority.contains(['[', ']']) && !valid_ipv6_authority(authority) {
        return Err(io::Error::other("invalid bracketed redirect host"));
    }
    Ok(())
}

fn valid_ipv6_authority(authority: &str) -> bool {
    if !authority.contains('[') || !authority.contains(']') {
        return false;
    }
    let host_port = authority.rsplit('@').next().unwrap_or_default();
    let hostname = if let Some((before, bracketed)) = host_port.split_once('[') {
        let Some((hostname, tail)) = bracketed.split_once(']') else {
            return false;
        };
        if !before.is_empty() || !(tail.is_empty() || tail.starts_with(':')) {
            return false;
        }
        hostname
    } else {
        host_port.split(':').next().unwrap_or_default()
    };
    if let Some(future) = hostname.strip_prefix(['v', 'V']) {
        return future.split_once('.').is_some_and(|(version, rest)| {
            !version.is_empty()
                && version.bytes().all(|byte| byte.is_ascii_hexdigit())
                && !rest.is_empty()
        });
    }
    let address = match hostname.split_once('%') {
        Some((address, zone)) if !zone.is_empty() && !zone.contains('%') => address,
        Some(_) => return false,
        None => hostname,
    };
    address.parse::<Ipv6Addr>().is_ok()
}

fn local(authority: &str, port: u16) -> bool {
    let host_port = authority.rsplit('@').next().unwrap_or_default();
    let (host, value) = host_port.split_once(':').unwrap_or((host_port, ""));
    let parsed = if value.is_empty() {
        Some(80)
    } else if value.bytes().all(|byte| byte.is_ascii_digit()) {
        value
            .parse::<u16>()
            .ok()
            .map(|value| if value == 0 { 80 } else { value })
    } else {
        None
    };
    host == "127.0.0.1" && parsed == Some(port)
}

fn merge_path(base: &str, path: &str) -> String {
    let mut segments: Vec<_> = if path.starts_with('/') {
        path.split('/').collect()
    } else {
        let mut segments: Vec<_> = base.split('/').collect();
        segments.pop();
        segments.extend(path.split('/'));
        let last = segments.len() - 1;
        let mut i = 0;
        segments.retain(|part| {
            i += 1;
            i == 1 || i > last || !part.is_empty()
        });
        segments
    };
    let ends_directory = matches!(segments.last(), Some(&"." | &".."));
    let mut resolved = Vec::new();
    for part in segments.drain(..) {
        match part {
            ".." => {
                resolved.pop();
            }
            "." => {}
            _ => resolved.push(part),
        }
    }
    if ends_directory {
        resolved.push("");
    }
    let path = resolved.join("/");
    if path.is_empty() {
        "/".into()
    } else if path.starts_with('/') {
        path
    } else {
        format!("/{path}")
    }
}
