---
name: yolo-dev
description: Extend yolo-team for yoloctl development. Use for source changes, review, QA, integration and companion builds on the host or in a box.
---

# yoloctl development

Before following links, resolve the loaded `SKILL.md` to its physical path
(for example, Python `Path(loaded_skill_md).resolve(strict=True)`). Its parent
is `<checkout>/skills/yolo-dev`. Resolve this file's and every role/glossary
reference's links from their respective **physical file directories**, never
by normalizing `..` against the discovery symlink. Repository targets are
`<checkout>/AGENTS.md` and `<checkout>/docs/...`, not an account's global guide
or docs directory. If resolution or a target is unavailable, report that
boundary rather than substituting another file. This rule applies throughout
the references below.

Follow [AGENTS.md](../../AGENTS.md) for engineering, documentation and repository
checks. This skill supplies operations and role boundaries; it grants no runtime
authority. Install through its AGENTS.md bootstrap, checking shared installations
before creating a symlink. Read the [glossary](references/glossary.md) when a term
is unclear; **Build** is implementation, **binary build** is compilation.

## Enter the task

1. Verify whether the current executor is a yoloctl box, a host, or unknown.
   A path or a local binary alone does not establish that context or grant
   operator authority. Verify the actual executor before a live operation.
2. In a box, load the installed `yolo-team` skill if it is not already loaded.
   On the host, read the [shared team guidance](../../assets/team/yolo-team/references/team.md)
   in this checkout and follow its references for the assigned work. The
   mounted box entry page and startup prompt apply inside a box.
3. Read the ticket, its accepted plan and the relevant [knowledge base](../../docs/README.md).
   Use the [project team note](../../TEAM.md) for local practices. The
   repository guide governs yoloctl source, validation and integration.

## Read your assigned role

| Role | yoloctl-specific guidance |
|---|---|
| Coordinator | [Coordinator](references/coordinator.md) |
| Architect | [Architect](references/architect.md) |
| Developer | [Dev](references/dev.md) |
| Researcher | [Researcher](references/researcher.md) |
| DevOps | [DevOps](references/devops.md) |

[Every chat message](../../assets/team/yolo-team/SKILL.md#every-chat-message)
covers routing and quick replies. The [chat reference](../../assets/team/yolo-team/references/chat.md)
covers restarts and Mermaid. The installed `airc` skill owns the listener and
transport procedures. Authorized operator work uses the installed
`yolo-space-operator` skill and the [operator contract](../../docs/digests/operator.md).

Keep native VM/account state and necessary caches in their supported native
locations. Retain development evidence in the coordinator's canonical task
folder. Use the repository's [evidence conventions](../../docs/README.md#evidence-conventions).
See the [storage remedies](references/storage.md) when the VM disk is full.
See the [yoloctl build terms](references/glossary.md) for companion provenance.
