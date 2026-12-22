# Account storage and authentication

[FACT] The VM controller owns account manifests and secrets on the same dedicated
native data disk as agent state. Account commands require a running controller.
Only the selected account/agent leaf is mounted into a box. Access verifies
ext4, UUID, owner marker and the live bind; the controller does so, and creates
leaves, in Go [11](#source-11). A missing or inconsistent disk is an
error; normal reuse does not format or substitute empty state. Interrupted
initialization permits formatting only through the guarded all-zero check.
An explicit `space set --data-disk` grows the disk offline (Firecracker): the
host extends it while stopped, guest init grows and checks the filesystem
before mounting it, and nothing formats it [6](#source-6). [1](#source-1)

[FACT] Secrets projected at container creation and agent-owned native files
are independent auth paths. Import copies once and refuses active consumers;
status reports presence/unavailability rather than provider validity. Codex's
builtin uses native OpenAI auth; both Claude and Codex additionally declare
optional AWS-key injection. Claude, agy, Pi and OpenCode also declare
their existing API-key injection.
[2](#source-2)

[FACT] Managed Claude sessions relocate the Anthropic profile tree into the
existing selected native leaf alongside legacy state. Bare direct invocations
require explicit config-path environment prefixes. Preserve an existing disposable
profile privately before recreation; selected-profile import retains its config,
credential and active selection. Claude/Codex status reports bounded local
material classifications, never provider validity. Codex keeps its existing
mount; file-store guidance is explicit and no store override is forced.
[8](#source-8) AWS status reports stored presence only, not provider validity or
current-box delivery; provider/egress setup is explicit. [9](#source-9)

[FACT] A box can request account secrets in addition to its agent defaults.
A request records a source key and environment name. Creation uses the
selected account and skips missing or empty values. Changing a mapping or
rotating a value takes effect on explicit box recreation. Restart keeps the
original environment and account state. Account contents do not count as drift.
Forced account destruction stops users and removes native state before its
manifest. [2](#source-2)

[DERIVED] Diagnose missing auth in order: selected space/account, adapter delivery
path, native-root verification or create-time environment, then provider behavior.
A present credential file alone cannot establish a valid login, and a changed
account manifest alone cannot refresh an existing container's environment.
[1](#source-1) [2](#source-2)

[FACT] Synthetic history regressions test reopening/appending across processes
and box/VM replacement. They do not establish provider login or host-share
correctness. Use disposable storage for these checks. [1](#source-1)

[FACT] Antigravity uses the `agy` account leaf for its CLI and shared
configuration. Credential import copies only its native token file.
Optional API-key injection needs a separate provider setting. [3](#source-3)

[FACT] agy reports state only through the status line in the account's own
settings. A new account is seeded with the reporter; for an existing one,
`account observe NAME agy --enable` is the explicit one-time opt-in. Like
import it refuses active consumers, and it refuses an account whose settings
do not exist yet, which the launcher seeds at the first start. It keeps every other setting and saves the
replaced status line, which still runs after each report; `--disable` restores
it. It is never implicit and never runs at launch. [7](#source-7)

[FACT] Pi keeps its own native `.pi` leaf, imports the whole multi-provider
`agent/auth.json` file once, and declares four provider API-key secrets. Stored
Pi credentials take precedence over environment keys. [4](#source-4)

[FACT] Image composition gives sandbox ownership to parent directories of
nested account binds under `/home/sandbox`. OpenCode 2 keeps its database and
managed-session XDG config, cache and state in the selected account leaf.
The built-in profile does not import or check a host auth.json file.
Sign in to each provider in OpenCode or set a supported account secret
(OPENCODE_API_KEY, ANTHROPIC_API_KEY, OPENAI_API_KEY, GOOGLE_GENERATIVE_AI_API_KEY
or OPENROUTER_API_KEY). Recreate the box after changing account secrets. [5](#source-5)

[FACT] yoloctl's skill and prompt binds sit outside the selected account
leaf. The profile may add a startup prompt to the managed session without
writing it into account state. [10](#source-10)

## Sources

1. <a id="source-1"></a> [Native disk, recovery, and regression evidence](../digests/account-storage.md).
2. <a id="source-2"></a> [Authentication and mutation evidence](../digests/auth.md).

3. <a id="source-3"></a> [Antigravity adapter](../digests/agy.md) — native installation, auth and runtime contracts.

4. <a id="source-4"></a> [Pi adapter](../digests/pi.md) — install, state, provider and runtime contracts.

5. <a id="source-5"></a> [OpenCode adapter](../digests/opencode.md) — native runtime, account and validation contracts.
6. <a id="source-6"></a> [Data disk size and offline grow](../digests/data-disk-grow.md).
7. <a id="source-7"></a> [Antigravity status line reporter](../digests/agy-observation.md) — routes A and B.

8. <a id="source-8"></a> [Claude/Codex native credential handling](../digests/claude-auth.md).

9. <a id="source-9"></a> [AWS secrets, CLI and user-owned Bedrock setup](../digests/bedrock.md).

10. <a id="source-10"></a> [Box skills and startup prompt](../digests/box-skills.md).
11. <a id="source-11"></a> [Native account-storage route](../digests/native-account-storage.md).
