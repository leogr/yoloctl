# rc.5 managed chat room snapshot

`rc5-room.json` is a credential-free snapshot of a managed chat room as the
predecessor build left it: a schema-1 room with no `backend` (served by its
`chat` server box), the saved server box declaration, and the names of the
server's box-data folders (`airc`, `chat-member`).

| Fact | Value |
|---|---|
| Producer tree | `78cd69049526ca12a90932120a7e6fee5290a47e` |
| AIRC pin of that tree | v0.4.0-rc.5 (`47afbb80c6691a9d2e5e7bdf0f18c84febf907d2`) |
| SHA-256 | `8fb5b58b19133662a3ac7f87932347a219a0cd357582c08dfbc9f6cdbc7f598e` |

The real producer of that tree created the room and resolved the folders.
The identities are synthetic and the snapshot holds no credentials.
`TestRC5LegacyRoomJourney` instantiates it on a fresh native disk.
