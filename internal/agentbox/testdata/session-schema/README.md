# Box session defaults from earlier writers

These synthetic files came from Config.Save followed by Load in disposable
Linux amd64 clones with Go 1.27.5 and isolated configuration directories.

| Directory | Writer |
|---|---|
| v0.5.0 | cf438cae7e03d2ab30246241b487dfb4dfba0a23 |
| c002090ed | c002090eddcdca313757a08ecf853fbffc5779d6 |

Each writer saved four Pi declarations for a fictional account, with
NewEphemeralWorkdir and the resume field omitted or set to last, never and
manual. The later writer includes fixed IDs and a bare model on the keep
fixture. The release had no model field. TestSessionSchemaWrittenByPreviousBuilds
checks conversion, validation and strict decoding of the saved result.
