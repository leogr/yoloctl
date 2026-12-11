# Gemini CLI removal

Verification: `a88eb0457ee82fc25a5e4f0745a4ef21ea412bac` (removal commit). The recovery message was verified at `a8a7dd0eb3d008bdb9ab0d8f3fc64d741c354357` and accompanying changes.

[FACT] The built-in catalog no longer ships the Gemini CLI adapter or its
install feature. Antigravity (`agy`) remains a built-in adapter.
[1](#source-1) [2](#source-2)

[FACT] If a saved box references the removed agent or feature, box resolution
explains how to edit the declaration or destroy the box. A free catalog
name can still be used for a custom profile.
[3](#source-3) [4](#source-4)

To resume work on the adapter, start with the parent of the removal commit.
It contains the former profile, installer, policy fixtures, and auth and
runtime notes.

## Sources

1. <a id="source-1"></a> [Built-in agent inventory](../../internal/agentprofile/builtin_test.go#L11-L19) — the exact embedded profile set.
2. <a id="source-2"></a> [Feature registry](../../internal/features/features.go#L183-L213) — the shipped agent install features.
3. <a id="source-3"></a> [Agent lookup](../../internal/agentprofile/profile.go#L973-L981) — box resolution adds the removal message after a missing-file result.
4. <a id="source-4"></a> [Feature lookup](../../internal/features/features.go#L319-L324) — removed Gemini feature and recovery message.
