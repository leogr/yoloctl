# What your box gives you

## Files

| Place | What it is | After the box is recreated |
|---|---|---|
| `/workdir/<the same path as on the person's computer>` | the person's project, the very files they see. Writable unless the box was made read-only | kept |
| bare `/workdir` | a private workdir: storage inside the virtual machine only | kept; **lost** when the box is destroyed or the space's machine is replaced |
| other mounted folders | extra project folders the person declared, each read-only or writable as declared | kept |
| `/var/lib/yoloctl/box-data/<folder>` | private data for this box, read-only or writable as declared | kept, including when the space keeps its data disk and replaces the VM; **lost** on either form of box destroy |
| your agent's own folder (`~/.claude`, `~/.codex`, `~/.gemini`, `~/.pi`, …) | your sign-in, settings and conversations. Shared by every box that uses the same account **with the same agent** in this space; another agent on that account has its own | kept |
| `~/.cache` | download and build caches (npm, pip, Go, Cargo) and Rust toolchains | kept in an ordinary box; **lost** in a privileged box or one created before caches were kept apart, and when the space's machine is replaced |
| the rest of `/home/sandbox`, `/tmp`, `/var/tmp`, `/run` | scratch space | **lost** |
| `/usr`, `/bin`, `/lib`, `/etc`, … | the system, read-only | rebuilt from the image |

Stopping and starting a box keeps its container and the files in it. A
recreate rebuilds the container. So keep results, notes and anything a
colleague needs in the project folder.

## What was the box granted?

In an ordinary box the rules in force are readable at
`/etc/openshell/policy.yaml` (read-only). They are the compiled result, a clue:
the box's settings and the folders the space may mount are kept elsewhere and
only the person, or an agent with operator authority, can change them.

When something is missing, quote the message, say which tool, path or address
you needed and why. Changing a box's settings sometimes needs a restart and
sometimes a recreate; yoloctl says which. Follow that, do not guess.

## Network

- The box reaches only the addresses it was granted. A grant names the
  programs that may use it: what lets `npm` reach its registry does not let
  `curl` reach it.
- A failed connection may be a refusal (a permission error) or an ordinary
  network failure. Report the program, the host, the port and the message. Do
  not try another tool, a proxy, a mirror or a tunnel.
- Do not build a proxy setting from the environment.
- Some boxes run with open networking. Rules 1 and 4 of the skill stay.

## Terminals

Your own session has a terminal. Programs that open a **new** one (tmux,
`script`, `expect`, a prompt that reads `/dev/tty`) fail with a permission
error unless the box was given `fs.pty.allocate`.

## Tools

- Tools come with the box's image: an agent, and whatever features the person
  chose (for example `github` for `gh`, `npm`, `pip`, `go`, `cargo`, `aws`).
- With the `rust` feature, run `cargo build` in the project. Rustup reads
  `rust-toolchain.toml` and installs the requested tools automatically.
- You run as an ordinary user and cannot install system packages.
- With the `npm` or `pip` feature you may install for yourself
  (`npm install -g`, `pip install --user`, a virtual environment). Those
  installs live in your home and are lost on recreate; a project dependency
  belongs in the project's own files.
- yoloctl normally brings your agent program up to date when the box starts
  (the person can switch that off). Do not update it yourself.

## Services you start

A server you start is reachable from the person's computer only through a port
the box declares, on their side at `127.0.0.1` and possibly under another
port number. Say which port you listen on in the box; they know, or can look
up, the number on their side.

## A privileged box

If you were told the box is privileged, you have root in the space's virtual
machine and the rules above are not enforced. Rule 4 matters more, not less.
