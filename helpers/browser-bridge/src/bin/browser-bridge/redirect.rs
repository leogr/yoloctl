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
        if !authority.is_empty() {
            return Ok(local(authority, port).then(|| {
                (
                    Self {
                        authority: authority.into(),
                        path: path.into(),
                        query: query.unwrap_or_default().into(),
                    },
                    Some(authority.into()),
                )
            }));
        }
        let mut next = self.clone();
        if path.is_empty() {
            if let Some(query) = query.filter(|query| !query.is_empty()) {
                next.query = query.into();
            }
        } else {
            next.path = merge_path(&self.path, path);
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
        value.parse::<u16>().ok().filter(|&port| port != 0)
    } else {
        None
    };
    host == "127.0.0.1" && parsed == Some(port)
}

fn merge_path(base: &str, path: &str) -> String {
    let path = if path.starts_with('/') {
        path.to_owned()
    } else {
        let parent = base.rsplit_once('/').map_or("", |(parent, _)| parent);
        format!("{parent}/{path}")
    };
    let mut resolved = Vec::new();
    for part in path[1..].split('/') {
        match part {
            ".." => {
                resolved.pop();
            }
            "." => {}
            _ => resolved.push(part),
        }
    }
    if path.ends_with("/.") || path.ends_with("/..") {
        resolved.push("");
    }
    format!("/{}", resolved.join("/"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_approved_http_port_is_local() {
        let start = Address::initial(80, "/cb");
        for (port, local) in [("", true), (":80", true), (":0", false), (":8080", false)] {
            let location = format!("http://127.0.0.1{port}/next");
            assert_eq!(start.follow(&location, 80).unwrap().is_some(), local);
        }
    }
}
