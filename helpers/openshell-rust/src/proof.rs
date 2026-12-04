//! Verify the native activation proof against the record, namespace, and
//! canonical objects that the unchanged Go client requires in its readback.
use crate::activation::Namespace;
use crate::wire::{lower_hex, marshal, sha256};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::net::IpAddr;

const TABLE: &str = "yoloctl_egress";
const SPECIAL: &[&str] = &[
    "0.0.0.0/8",
    "10.0.0.0/8",
    "100.64.0.0/10",
    "127.0.0.0/8",
    "169.254.0.0/16",
    "172.16.0.0/12",
    "192.168.0.0/16",
    "224.0.0.0/4",
    "240.0.0.0/4",
    "::/96",
    "::ffff:0:0/96",
    "fc00::/7",
    "fe80::/10",
    "ff00::/8",
];

#[derive(Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(try_from = "String")]
pub struct Prefix {
    pub address: IpAddr,
    pub bits: u8,
}

impl TryFrom<String> for Prefix {
    type Error = &'static str;

    fn try_from(text: String) -> Result<Self, Self::Error> {
        let (address, bits) = text.split_once('/').ok_or("missing prefix length")?;
        Ok(Self {
            address: address.parse().map_err(|_| "invalid prefix address")?,
            bits: bits.parse().map_err(|_| "invalid prefix length")?,
        })
    }
}

impl Prefix {
    fn width(self) -> u8 {
        if self.address.is_ipv4() { 32 } else { 128 }
    }

    fn masked(self, bits: u8) -> Option<u128> {
        if bits > self.width() {
            return None;
        }
        let number = match self.address {
            IpAddr::V4(a) => u128::from(u32::from(a)),
            IpAddr::V6(a) => u128::from(a),
        };
        let mask = u128::MAX
            .checked_shl((self.width() - bits).into())
            .unwrap_or(0);
        Some(number & mask)
    }

    fn covers(self, p: Prefix) -> bool {
        self.width() == p.width()
            && self.bits <= p.bits
            && self.masked(self.bits) == p.masked(self.bits)
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Inputs {
    pub owner_sha256: String,
    #[serde(rename = "trusted_resolvers")]
    pub resolvers: Vec<IpAddr>,
    #[serde(rename = "local_prefixes")]
    pub prefixes: Vec<Prefix>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Proof {
    pub schema: i64,
    pub record_sha256: String,
    pub namespace: Namespace,
    pub mode: String,
    pub inputs: Option<Inputs>,
    pub rules_sha256: String,
}

impl Proof {
    pub fn validate(
        &self,
        record_hash: &str,
        namespace: Namespace,
        unconfined: bool,
    ) -> Result<(), String> {
        if self.schema != 2
            || self.record_sha256 != record_hash
            || self.namespace != namespace
            || namespace.inode == 0
        {
            return Err("activation proof belongs to another runtime or namespace".into());
        }
        if !unconfined {
            return if self.mode == "confined"
                && self.inputs.is_none()
                && self.rules_sha256.is_empty()
            {
                Ok(())
            } else {
                Err("confined activation proof contains an unconfined policy".into())
            };
        }
        let owner = sha256(
            &[
                b"yoloctl-openshell-egress-v2\0".as_slice(),
                record_hash.as_bytes(),
            ]
            .concat(),
        );
        let Some(inputs) = self
            .inputs
            .as_ref()
            .filter(|v| self.mode == "unconfined" && v.owner_sha256 == owner)
        else {
            return Err(
                "unconfined activation proof lacks this runtime's exact owned table".into(),
            );
        };
        if sha256(&inputs.canonical_rules()?) != self.rules_sha256 {
            return Err(
                "activation proof does not identify the complete selected egress table".into(),
            );
        }
        Ok(())
    }
}

fn encode(v: &Value) -> String {
    String::from_utf8(marshal(v).expect("JSON value")).expect("serialized JSON is UTF-8")
}

fn prefix(address: IpAddr, bits: u8) -> Value {
    json!({"prefix":{"addr":address.to_string(),"len":bits}})
}
fn member(kind: &str, mut body: Value) -> Value {
    body["family"] = json!("inet");
    if kind != "table" {
        body["table"] = json!(TABLE);
    }
    json!({(kind):body})
}
fn set(name: &str, kind: &str, elements: Vec<Value>, interval: bool) -> Value {
    let mut strings: Vec<_> = elements.iter().map(encode).collect();
    strings.sort();
    let mut body = json!({"name":name,"type":kind,"elem":strings});
    if interval {
        body["flags"] = json!(["interval"]);
    }
    member("set", body)
}
fn compare(left: Value, right: Value, op: &str) -> Value {
    json!({"match":{"left":left,"right":right,"op":op}})
}
fn meta(key: &str) -> Value {
    json!({"meta":{"key":key}})
}
fn payload(protocol: &str, field: &str) -> Value {
    json!({"payload":{"protocol":protocol,"field":field}})
}
fn rule(expressions: Vec<Value>) -> Value {
    json!({"family":"inet","table":TABLE,"chain":"output","expr":expressions})
}

impl Inputs {
    pub fn canonical_rules(&self) -> Result<Vec<u8>, String> {
        if !lower_hex(&self.owner_sha256, 32) {
            return Err("unconfined egress requires an exact runtime ownership marker".into());
        }
        if self.resolvers.is_empty()
            || self.resolvers.len() > 16
            || self.prefixes.is_empty()
            || self.prefixes.len() > 4096
        {
            return Err("unconfined egress requires bounded trusted resolvers and verified infrastructure routes".into());
        }
        let mut resolvers = [Vec::new(), Vec::new()];
        for ip in &self.resolvers {
            if matches!(ip,IpAddr::V6(v) if v.to_ipv4_mapped().is_some())
                || ip.is_unspecified()
                || ip.is_loopback()
                || ip.is_multicast()
            {
                return Err("invalid trusted unconfined resolver address".into());
            }
            resolvers[usize::from(ip.is_ipv6())].push(ip.to_string());
        }
        let mut prefixes = Vec::new();
        for entry in SPECIAL {
            let (ip, bits) = entry.split_once('/').unwrap();
            prefixes.push(Prefix {
                address: ip.parse().unwrap(),
                bits: bits.parse().unwrap(),
            });
        }
        for &p in &self.prefixes {
            if p.bits == 0 || p.masked(p.bits).is_none() || p.masked(p.bits) != p.masked(p.width())
            {
                return Err("invalid infrastructure prefix".into());
            }
            prefixes.push(p);
        }
        prefixes.sort_by_key(|p| (p.width(), p.bits, p.address));
        let mut compact: Vec<Prefix> = Vec::new();
        for p in prefixes {
            if !compact.iter().any(|parent| parent.covers(p)) {
                compact.push(p);
            }
        }
        let mut objects = vec![
            member(
                "table",
                json!({"name":TABLE,"comment":format!("yoloctl:{}",self.owner_sha256)}),
            ),
            member(
                "chain",
                json!({"name":"output","type":"filter","hook":"output","prio":0,"policy":"drop"}),
            ),
        ];
        for (i, (family, kind)) in [("v4", "ipv4_addr"), ("v6", "ipv6_addr")]
            .into_iter()
            .enumerate()
        {
            let addresses = compact
                .iter()
                .filter(|p| usize::from(p.address.is_ipv6()) == i)
                .map(|p| prefix(p.address, p.bits))
                .collect();
            objects.push(set(&format!("denied_{family}"), kind, addresses, true));
            resolvers[i].sort();
            resolvers[i].dedup();
            if !resolvers[i].is_empty() {
                objects.push(set(
                    &format!("resolver_{family}"),
                    kind,
                    resolvers[i].iter().map(|s| json!(s)).collect(),
                    false,
                ));
            }
        }
        for name in ["denied_ipv4", "denied_ipv6"] {
            objects.push(member("counter", json!({"name":name})));
        }
        let accept = || json!({"accept":null});
        let loopback = || compare(meta("oifname"), json!("lo"), "==");
        let mut rules = vec![
            rule(vec![
                loopback(),
                compare(
                    payload("ip", "daddr"),
                    prefix("127.0.0.0".parse().unwrap(), 8),
                    "==",
                ),
                accept(),
            ]),
            rule(vec![
                loopback(),
                compare(payload("ip6", "daddr"), json!("::1"), "=="),
                accept(),
            ]),
            rule(vec![
                compare(json!({"ct":{"key":"direction"}}), json!("reply"), "=="),
                compare(
                    json!({"ct":{"key":"state"}}),
                    json!(["established", "related"]),
                    "in",
                ),
                accept(),
            ]),
        ];
        for protocol in ["udp", "tcp"] {
            for (i, (ip, resolver)) in [("ip", "@resolver_v4"), ("ip6", "@resolver_v6")]
                .into_iter()
                .enumerate()
            {
                if !resolvers[i].is_empty() {
                    rules.push(rule(vec![
                        compare(payload(ip, "daddr"), json!(resolver), "=="),
                        compare(payload(protocol, "dport"), json!(53), "=="),
                        accept(),
                    ]));
                }
            }
        }
        for (ip, name, counter) in [
            ("ip", "@denied_v4", "denied_ipv4"),
            ("ip6", "@denied_v6", "denied_ipv6"),
        ] {
            rules.push(rule(vec![
                compare(payload(ip, "daddr"), json!(name), "=="),
                json!({"counter":counter}),
                json!({"drop":null}),
            ]));
        }
        for family in ["ipv4", "ipv6"] {
            rules.push(rule(vec![
                compare(meta("nfproto"), json!(family), "=="),
                accept(),
            ]));
        }
        let mut unordered: Vec<_> = objects.iter().map(encode).collect();
        unordered.sort();
        #[derive(Serialize)]
        struct Canonical {
            #[serde(rename = "Objects")]
            objects: String,
            #[serde(rename = "Rules")]
            rules: Vec<Value>,
        }
        marshal(&Canonical {
            objects: unordered.join("\n"),
            rules,
        })
        .map_err(|e| e.to_string())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn inputs() -> Inputs {
        serde_json::from_value(json!({
            "owner_sha256": "d".repeat(64),
            "trusted_resolvers": ["192.168.127.1", "2001:db8::53"],
            "local_prefixes": ["10.4.0.0/24", "2001:db8::1/128"]
        }))
        .unwrap()
    }
    #[test]
    fn canonical_policy_with_both_address_families() {
        let mut in_ = inputs();
        assert_eq!(
            in_.canonical_rules().unwrap(),
            include_bytes!("../tests/egress.json").as_slice()
        );
        in_.resolvers.reverse();
        in_.resolvers.push("192.168.127.1".parse().unwrap());
        in_.prefixes.reverse();
        in_.prefixes
            .push(Prefix::try_from("10.4.0.0/25".to_owned()).unwrap());
        assert_eq!(
            in_.canonical_rules().unwrap(),
            include_bytes!("../tests/egress.json").as_slice()
        );
        in_.prefixes
            .push(Prefix::try_from("10.4.0.7/24".to_owned()).unwrap());
        assert!(in_.canonical_rules().is_err());
    }

    #[test]
    fn policy_inputs_require_an_address_or_prefix_for_each_element() {
        for field in ["trusted_resolvers", "local_prefixes"] {
            let mut input = json!({
                "owner_sha256": "d".repeat(64),
                "trusted_resolvers": ["192.168.127.1"],
                "local_prefixes": ["10.4.0.0/24"]
            });
            input[field][0] = Value::Null;
            assert!(serde_json::from_value::<Inputs>(input).is_err());
        }
    }

    #[test]
    fn generation_namespace_mode_and_complete_table_are_bound() {
        let record = "a".repeat(64);
        let ns = Namespace {
            device: 2,
            inode: 8,
        };
        let mut p = Proof {
            schema: 2,
            record_sha256: record.clone(),
            namespace: ns,
            mode: "confined".into(),
            inputs: None,
            rules_sha256: String::new(),
        };
        assert!(p.validate(&record, ns, false).is_ok());
        assert!(p.validate(&record, Namespace::default(), false).is_err());
        p.mode = "unconfined".into();
        let mut selected = inputs();
        selected.owner_sha256 = sha256(
            &[
                b"yoloctl-openshell-egress-v2\0".as_slice(),
                record.as_bytes(),
            ]
            .concat(),
        );
        p.rules_sha256 = sha256(&selected.canonical_rules().unwrap());
        p.inputs = Some(selected);
        assert!(p.validate(&record, ns, true).is_ok());
        assert!(p.validate(&record, ns, false).is_err());
        p.rules_sha256 = "b".repeat(64);
        assert!(p.validate(&record, ns, true).is_err());
    }
}
