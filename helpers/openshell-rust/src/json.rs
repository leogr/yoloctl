//! Check authority records for duplicate keys and the existing depth bound
//! before handing the typed record to serde.
use serde::de::{self, DeserializeOwned, DeserializeSeed, MapAccess, SeqAccess, Visitor};
use std::collections::BTreeSet;
use std::fmt;

struct AtDepth(usize);

impl<'de> DeserializeSeed<'de> for AtDepth {
    type Value = ();
    fn deserialize<D: de::Deserializer<'de>>(self, deserializer: D) -> Result<(), D::Error> {
        if self.0 > 32 {
            return Err(de::Error::custom("OpenShell JSON exceeds nesting bound"));
        }
        deserializer.deserialize_any(self)
    }
}

impl<'de> Visitor<'de> for AtDepth {
    type Value = ();
    fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("a JSON value")
    }
    fn visit_unit<E>(self) -> Result<(), E> {
        Ok(())
    }
    fn visit_bool<E>(self, _: bool) -> Result<(), E> {
        Ok(())
    }
    fn visit_i64<E>(self, _: i64) -> Result<(), E> {
        Ok(())
    }
    fn visit_u64<E>(self, _: u64) -> Result<(), E> {
        Ok(())
    }
    fn visit_f64<E>(self, _: f64) -> Result<(), E> {
        Ok(())
    }
    fn visit_str<E>(self, _: &str) -> Result<(), E> {
        Ok(())
    }
    fn visit_seq<A: SeqAccess<'de>>(self, mut seq: A) -> Result<(), A::Error> {
        while seq.next_element_seed(AtDepth(self.0 + 1))?.is_some() {}
        Ok(())
    }
    fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<(), A::Error> {
        let mut names = BTreeSet::new();
        while let Some(key) = map.next_key::<String>()? {
            if !names.insert(key) {
                return Err(de::Error::custom("duplicate OpenShell JSON object field"));
            }
            map.next_value_seed(AtDepth(self.0 + 1))?;
        }
        Ok(())
    }
}

pub fn decode<T: DeserializeOwned>(raw: &[u8]) -> Result<T, String> {
    let mut decoder = serde_json::Deserializer::from_slice(raw);
    AtDepth(0)
        .deserialize(&mut decoder)
        .map_err(|e| e.to_string())?;
    decoder.end().map_err(|e| e.to_string())?;
    serde_json::from_slice(raw).map_err(|e| e.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn rejects_duplicates_depth_truncation_and_trailing_values() {
        for raw in [
            br#"{"key":0,"k\u0065y":1}"#.as_slice(),
            b"{} []",
            b"{",
            b"[null,]",
        ] {
            assert!(decode::<serde_json::Value>(raw).is_err());
        }
        for depth in [32, 33] {
            let nested = format!("{}0{}", "[".repeat(depth), "]".repeat(depth));
            assert_eq!(
                decode::<serde_json::Value>(nested.as_bytes()).is_ok(),
                depth == 32
            );
        }
    }
}
