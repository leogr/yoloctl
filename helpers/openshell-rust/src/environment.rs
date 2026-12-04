//! Environment passed in the sealed boundary payload. Linux environment
//! entries are bytes. Converting to Unicode here can merge distinct names.
use std::collections::BTreeMap;

pub const MAX_CHILD_BYTES: usize = 4 << 20;
const CONTROL_PREFIX: &[u8] = b"OPENSHELL_";
const BOUNDARY_DEFAULTS: &[&[u8]] = &[
    b"PATH=/usr/bin:/bin",
    b"HOME=/home/sandbox",
    b"OPENSHELL_LOG_LEVEL=info",
];
pub const SUPERVISOR: &[&[u8]] = &[
    b"PATH=/usr/bin:/bin",
    b"HOME=/.openshell/supervisor/run",
    b"TMPDIR=/.openshell/supervisor/run/tmp",
    b"OPENSHELL_ADMITTED_ISOLATION_BACKEND=openshell-sandbox",
    b"OPENSHELL_PROXY_TLS_DIR=/.openshell/supervisor/run/proxy-tls",
    b"OPENSHELL_TELEMETRY_ENABLED=false",
    b"OPENSHELL_LOG_LEVEL=info",
];

fn key(entry: &[u8]) -> Option<&[u8]> {
    let equal = entry.iter().position(|b| *b == b'=')?;
    if equal == 0 || entry.contains(&0) {
        return None;
    }
    Some(&entry[..equal])
}

pub fn capture<'a>(
    entries: impl IntoIterator<Item = &'a [u8]>,
) -> Result<Vec<Vec<u8>>, &'static str> {
    let mut total = 0;
    let mut values = BTreeMap::new();
    for entry in entries {
        total += entry.len() + 1;
        if total > MAX_CHILD_BYTES {
            return Err("container environment exceeds private child channel bound");
        }
        let name = key(entry).ok_or("invalid container environment entry")?;
        if !name.starts_with(CONTROL_PREFIX) {
            values.insert(name, entry);
        }
    }
    Ok(values.into_values().map(<[u8]>::to_vec).collect())
}

/// The sealed child payload carries the selected OCI environment as JSON strings.
pub fn child_strings(env: &[Vec<u8>]) -> Vec<String> {
    env.iter()
        .map(|entry| String::from_utf8_lossy(entry).into_owned())
        .collect()
}

pub fn validate(env: &[Vec<u8>]) -> Result<(), &'static str> {
    let mut total = 0;
    let mut previous: &[u8] = b"";
    for entry in env {
        total += entry.len() + 1;
        let error =
            "private child environment is invalid, unordered or contains runtime control state";
        let name = key(entry).ok_or(error)?;
        if name.starts_with(CONTROL_PREFIX) || name <= previous || total > MAX_CHILD_BYTES {
            return Err(error);
        }
        previous = name;
    }
    Ok(())
}

pub fn boundary(env: &[Vec<u8>]) -> Result<Vec<Vec<u8>>, &'static str> {
    validate(env)?;
    let mut values = BTreeMap::new();
    for entry in BOUNDARY_DEFAULTS
        .iter()
        .copied()
        .chain(env.iter().map(Vec::as_slice))
    {
        // The constants and the checked payload both have nonempty names.
        values.insert(key(entry).unwrap(), entry);
    }
    Ok(values.into_values().map(<[u8]>::to_vec).collect())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn capture_override_and_restore() {
        let env = capture([
            b"PATH=/image".as_slice(),
            b"X=1",
            b"OPENSHELL_LOG_LEVEL=trace",
            b"X=a=b",
            b"EMPTY=",
            "Z=gäst".as_bytes(),
        ])
        .unwrap();
        let wire = serde_json::to_vec(&child_strings(&env)).unwrap();
        let entries: Vec<String> = serde_json::from_slice(&wire).unwrap();
        let received: Vec<_> = entries.into_iter().map(String::into_bytes).collect();
        let result = boundary(&received).unwrap();
        assert_eq!(
            result,
            [
                b"EMPTY=".as_slice(),
                b"HOME=/home/sandbox",
                b"OPENSHELL_LOG_LEVEL=info",
                b"PATH=/image",
                b"X=a=b",
                "Z=gäst".as_bytes()
            ]
        );
    }

    #[test]
    fn rejects_before_filtering_and_rejects_unsorted_payload() {
        for entry in [b"X".as_slice(), b"=bad", b"OPENSHELL_FOO=bad\0"] {
            assert!(capture([entry]).is_err());
        }
        for entries in [
            vec![b"X=1".to_vec(), b"X=2".to_vec()],
            vec![b"Z=yes".to_vec(), b"A=yes".to_vec()],
            vec![b"OPENSHELL_ENDPOINT=x".to_vec()],
        ] {
            assert!(boundary(&entries).is_err());
        }
        let mut maximum = b"OPENSHELL_X=".to_vec();
        maximum.resize(MAX_CHILD_BYTES - 1, b'x');
        assert!(capture([maximum.as_slice()]).unwrap().is_empty());
        maximum.push(b'x');
        assert!(capture([maximum.as_slice()]).is_err());
    }
}
