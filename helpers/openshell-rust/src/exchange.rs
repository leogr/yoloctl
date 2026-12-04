//! Server half of the single-use authenticated activation exchange.
use crate::activation::{self, Key, Message, Namespace};
use crate::packet::Exchange;
use crate::wire::sha256;
use std::os::fd::BorrowedFd;

pub struct Server<'a> {
    pub connection: Exchange<'a>,
    pub key: &'a Key,
}

pub struct Hello(Message);
pub struct Offer(Message);

impl Server<'_> {
    fn receive(&self) -> Result<activation::Envelope, String> {
        let (bytes, _) = self.connection.receive(0)?;
        activation::decode(&bytes)
    }

    fn send(&self, message: &Message, fd: Option<BorrowedFd<'_>>) -> Result<(), String> {
        let raw = serde_json::to_vec(&self.key.authenticate(message.clone()))
            .map_err(|e| e.to_string())?;
        self.connection.send(&raw, fd)
    }

    /// The record supplies the expectation, using only the caller's nonce
    /// from the received hello. No other received fields acquire authority.
    pub fn hello(
        &self,
        from_record: impl FnOnce(&str) -> Result<Message, String>,
    ) -> Result<Hello, String> {
        let hello = self.receive()?;
        let expected = from_record(&hello.message.client_nonce)?;
        self.key.verify(&hello, &expected)?;
        Ok(Hello(expected))
    }

    pub fn offer(
        &self,
        hello: Hello,
        identity: Namespace,
        own_namespace: BorrowedFd<'_>,
        server_nonce: String,
    ) -> Result<Offer, String> {
        let mut message = hello.0;
        message.kind = "offer".into();
        message.namespace = identity;
        message.server_nonce = server_nonce;
        self.send(&message, Some(own_namespace))?;
        Ok(Offer(message))
    }

    /// Verify the hash of the original proof bytes. Their representation may
    /// differ from the canonical encoding used for the record identity.
    pub fn authorize<P>(
        &self,
        offer: Offer,
        read_selected_proof: impl FnOnce(Namespace) -> Result<(P, Vec<u8>), String>,
    ) -> Result<P, String> {
        let authorization = self.receive()?;
        let mut message = offer.0;
        let (proof, raw) = read_selected_proof(message.namespace)?;
        message.kind = "authorize".into();
        message.proof_sha256 = sha256(&raw);
        self.key.verify(&authorization, &message)?;
        // The send polls cancellation and the exchange deadline before the ACK can be written.
        message.kind = "activated".into();
        self.send(&message, None)?;
        Ok(proof)
    }
}
