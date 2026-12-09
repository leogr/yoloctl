# Gemini CLI removal

Verification: `6b6638c1dd2da0068ff90a9f34d3f19776829055` and accompanying changes.

[FACT] The built-in catalog no longer ships the Gemini CLI adapter or its
install feature. Antigravity (`agy`) remains a built-in adapter.
[1](#source-1) [2](#source-2)

## Sources

1. <a id="source-1"></a> [Built-in agent inventory](../../internal/agentprofile/builtin_test.go#L11-L19) — the exact embedded profile set.
2. <a id="source-2"></a> [Feature registry](../../internal/features/features.go#L177-L212) — the shipped agent install features.
