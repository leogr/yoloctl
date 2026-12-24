use crate::wire::{hex, lower_hex, marshal};
use hmac::{Hmac, KeyInit, Mac};
use serde::{Deserialize, Serialize};
use sha2::Sha256;

const MAC_DOMAIN: &[u8] = b"yoloctl-openshell-native-activation-v2\0";

#[derive(Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Namespace {
    pub device: u64,
    pub inode: u64,
}

#[derive(Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Message {
    pub kind: String,
    pub schema: i64,
    pub record_sha256: String,
    pub client_nonce: String,
    pub server_nonce: String,
    pub namespace: Namespace,
    pub proof_sha256: String,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Envelope {
    pub message: Message,
    pub mac: String,
}

pub fn decode(bytes: &[u8]) -> Result<Envelope, String> {
    crate::json::decode(bytes)
}

/// Never format generation keys in logs.
pub struct Key([u8; 32]);

impl Key {
    pub fn from_bytes(bytes: [u8; 32]) -> Self {
        Self(bytes)
    }

    fn mac(&self, message: &Message) -> Hmac<Sha256> {
        let mut mac = Hmac::<Sha256>::new_from_slice(&self.0).expect("fixed HMAC key size");
        mac.update(MAC_DOMAIN);
        // Message contains only primitive integers, strings and a struct.
        mac.update(&marshal(message).expect("fixed activation message schema"));
        mac
    }

    pub fn authenticate(&self, message: Message) -> Envelope {
        let mac = hex(&self.mac(&message).finalize().into_bytes());
        Envelope { message, mac }
    }

    pub fn verify(&self, envelope: &Envelope, expected: &Message) -> Result<(), &'static str> {
        if envelope.message != *expected || !lower_hex(&envelope.mac, 32) {
            return Err("activation phase, generation or peer challenge mismatch");
        }
        let mut received = [0; 32];
        for (pair, slot) in envelope.mac.as_bytes().chunks_exact(2).zip(&mut received) {
            let digit = |n: u8| if n <= b'9' { n - b'0' } else { n - b'a' + 10 };
            *slot = digit(pair[0]) << 4 | digit(pair[1]);
        }
        self.mac(expected)
            .verify_slice(&received)
            .map_err(|_| "activation peer authentication failed")
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn authenticates_reference_offer_and_rejects_replay_and_wrong_mac() {
        let message = Message {
            kind: "offer".into(),
            schema: 2,
            record_sha256: "a".repeat(64),
            client_nonce: "b".repeat(64),
            server_nonce: "c".repeat(64),
            namespace: Namespace {
                device: 4,
                inode: 9876543210,
            },
            proof_sha256: String::new(),
        };
        let key = Key::from_bytes([0x42; 32]);
        let mut offer = key.authenticate(message.clone());
        let reference = decode(include_bytes!("../tests/offer.json")).unwrap();
        assert_eq!(reference.mac, offer.mac);
        assert!(reference.message == offer.message);
        assert_eq!(key.verify(&reference, &message), Ok(()));
        let mut replay = message.clone();
        replay.kind = "authorize".into();
        assert!(key.verify(&offer, &replay).is_err());
        offer.mac = "0".repeat(64);
        assert!(key.verify(&offer, &message).is_err());
        offer.mac = "A".repeat(64);
        assert!(key.verify(&offer, &message).is_err());
    }
}

#[cfg(test)]
mod decode_tests {
    use super::*;
    #[test]
    fn rejects_invalid_envelopes() {
        for wire in [
            br#"{"unknown":null}"#.as_slice(),
            br#"{"message":{"namespace":{"inode":-1}}}"#,
            br#"{"message":{"schema":2.5}}"#,
            br#"{"mac":2}"#,
            br#"{"mac":"a","mac":"b"}"#,
        ] {
            assert!(decode(wire).is_err());
        }
    }
}
