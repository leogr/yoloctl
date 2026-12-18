# Shared terms

| Term | Meaning |
|---|---|
| Ticket | One piece of work with a stable, short descriptive `<type>-<topic>` ID, outcome and owner. Examples are `feat-agent-metadata` and `fix-participant-panel`, not new assignments. |
| Stage / state | The stage is where the ticket is in the flow: Plan → Build → Review → QA → Merge ([workflow.md](workflow.md)). The state is separate: ⚪ unstarted, ▶️ active, ⛔ blocked, ⏸ postponed, ✅ completed (that stage is completed). On the board and in recaps the icon comes first (`▶️ Build`). A step inside a stage, such as a second review round, is not a stage. A cancelled ticket goes to Done with its reason ([team.md](team.md#the-board-format)), not to a made-up stage. |
| Stage environment | Where a build, test or demo runs: the project's stage box by default, or a privileged box, a remote host or lab device, or a throwaway space ([stage.md](stage.md)). It is not a workflow stage. |
| Plan | The scope, what "done" means and how it will be checked, written by the architect and accepted before Build. |
| Candidate | Exact proposed source content, identified by commit/tree or complete patch hash, not a moving branch name alone. |
| QA | Running the checks the plan names, on the exact candidate. Reading the code is not QA. |
| Gate | The condition, with its evidence, for moving a ticket to its next stage ([workflow.md](workflow.md)); not another permission request. |
| Handoff / receipt | A handoff assigns the next action/owner. The done receipt ([chat.md](chat.md#every-chat-message)) names the result, the candidate, what was run and not run, and where the details are; transport acceptance alone is not completion. |
| Evidence / attestation | Evidence supports a claim. An attestation is an attributed report, not automatically an inference or independent verification. A hash proves artifact identity, not every claim inside it. |
| Frozen | An identified review artifact is preserved; corrections get a new identity. Reopen only affected acceptance, not every unchanged stage. |
| Slot | Named ownership of a competing shared build/runtime resource. Unrelated source work need not wait. |
| Blocked / postponed / hold | Blocked: the ticket cannot take its next step. Postponed: set aside on purpose until a stated condition. Hold: an explicit order not to proceed; it names who set it, and only they or the person lift it. |
| Unknown / unsupported / deferred | Unknown lacks sufficient evidence; unsupported has an established mechanism/capability boundary; deferred coverage was intentionally left unrun. None means PASS. |

## Importance and urgency

The person decides what is worked on and in which order. The coordinator may
recommend: write the recommendation beside the person's decision, never in
its place, with a one-line reason.

- **Important:** it matters for an agreed goal, for correctness or for
  reliability, also through what depends on it. Size or effort does not make
  work important.
- **Urgent:** there is a real deadline or a concrete cost of waiting; name
  it. Importance alone does not make work urgent.
- When you do not know, leave it unclassified.

| Important | Urgent | Recommend |
|---|---|---|
| Yes | Yes | do it next |
| Yes | No | schedule it |
| No | Yes | keep it small: batch it or give it to another owner |
| No | No | backlog: revisit when it becomes relevant |

"Backlog" means only the last row, not the whole board. A priority never
lifts a hold and never assigns work.

**Grouping related tickets** is a recommendation too: name the tickets, what
they share (a dependency, a cause, the same setup) and what grouping gains
and costs. The person decides. Grouped tickets keep their own scope and
acceptance criteria.
