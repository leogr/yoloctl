# OpenCode 2

Migration from OpenCode 1 to OpenCode 2 is not guaranteed. Old conversations may be missing.

## Upgrade guide

### Copied profiles

If you copied the OpenCode 1 profile, change `npm_package: opencode-ai` to `npm_package: "@opencode/cli"` and set `default_args: [--standalone, --auto]` before upgrading or recreating the box. Keep the original `command` and `resume_argv`. Change the package even if the profile has no `auth` section.

### Personal arguments

For the full OpenCode 2 screen, remove the old `-m` or `--model` option and its value. Remove `--agent` and its value too if present. You can choose the agent in OpenCode. After the upgrade, if no extra arguments remain, save the model for new conversations with `yoloctl box set BOX --model=PROVIDER/MODEL --agent-extra-args=`. If you keep extra arguments, put only options this screen supports and their values after `--agent-extra-args=` in the same command. Keep their order and CSV quoting. A resume uses OpenCode’s own selection. With `--agent-session=unmanaged`, yoloctl leaves out the saved model and effort.

## Model and effort

When yoloctl requests a new conversation, it gives OpenCode any saved model and usable effort as defaults. OpenCode can still use another model, even for the first message. On resume, OpenCode chooses. If the saved conversation is missing, OpenCode can start a new one with that ID and its own defaults.

## Sign-in

OpenCode 2 stores connections in its account database. The built-in profile
does not import or check a host auth.json file. Sign in to each provider in
OpenCode or set a supported account secret (OPENCODE_API_KEY, ANTHROPIC_API_KEY,
OPENAI_API_KEY, GOOGLE_GENERATIVE_AI_API_KEY or OPENROUTER_API_KEY).
Recreate the box after changing account secrets.

For OpenAI device login, run /connect inside OpenCode and choose OpenAI,
then Codex device code (legacy).

Other providers may need additional network access and a custom profile for
their environment keys.
