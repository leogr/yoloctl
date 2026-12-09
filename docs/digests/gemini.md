# Gemini CLI removal

Verification: `a88eb0457ee82fc25a5e4f0745a4ef21ea412bac` (removal commit).

[FACT] The built-in catalog no longer ships the Gemini CLI adapter or its
install feature. Antigravity (`agy`) remains a built-in adapter.
[1](#source-1) [2](#source-2)

To resume work on the adapter, start with the parent of the removal commit.
It contains the former profile, installer, policy fixtures, and auth and
runtime notes.

## Sources

1. <a id="source-1"></a> [Built-in agent inventory](../../internal/agentprofile/builtin_test.go#L11-L19) — the exact embedded profile set.
2. <a id="source-2"></a> [Feature registry](../../internal/features/features.go#L171-L201) — the shipped agent install features.
