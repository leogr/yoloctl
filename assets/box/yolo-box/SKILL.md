---
name: yolo-box
description: "What differs from an ordinary computer when you run in a yoloctl box: which files survive, refusals, terminals, installs, ports. Read it when something fails or before you rely on one of these."
---

# Your yoloctl box

You run in a box: a container in a virtual machine on the person's host. Most
things work as on an ordinary computer. These do not.

- **Files.** Keep results in the project under `/workdir`. A host workdir
  and host binds survive recreation. An ephemeral workdir (private to this box, inside the VM) survives box
  recreation but is lost on box destruction or VM replacement. Declared
  box data survives recreation and is removed on either form of box destroy.
  Your agent's own folder (`~/.claude`, `~/.codex`, …) is shared by boxes
  using the same account and agent in this space.
- **Temporary files.** Use temporary folders as your project allows.
  A declared `tmpfs` is private to one run. Its contents disappear on
  stop, restart or recreation, even when the container ID stays the same.
  Save anything you need in the project before the box stops. The rest
  of the container's writable layer, including an ordinary unmounted
  `/tmp`, is lost when the container is replaced.
- **Refusals.** An ordinary box reaches only the files, programs and
  addresses it was granted; a network grant names the programs that may use
  it. A failed file, command or connection may be a refusal: quote the
  message and say what you needed. Do not try another tool, a proxy or a
  tunnel. The rules in force are at `/etc/openshell/policy.yaml`. Paths and
  variables never prove what you were granted.
- **New terminals.** Programs that open a new terminal (tmux, `script`,
  `expect`) fail unless the box was given `fs.pty.allocate`.
- **Installs.** Ordinary boxes cannot install system packages. Leave agent
  updates to yoloctl. Automatic updates at start can be disabled.
- **Servers you start** are reachable from the person's host only through a
  port the box declares, at `127.0.0.1` on their side, possibly with another
  number.
- **A privileged box** has root in the virtual machine. Host share boundaries
  and read-only mounts still apply. Ask before anything that cannot be undone.
