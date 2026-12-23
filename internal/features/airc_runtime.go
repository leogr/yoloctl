package features

import "strings"

const (
	ChatFeature   = "yolo.chat.skill"
	ChatRuntime   = "yoloctl:chat-client"
	PiChatRuntime = "yoloctl:pi-chat-client"
)

func participantChatRuntimeFeature(name string) (Feature, bool) {
	switch name {
	case ChatRuntime:
		f := registry[ChatFeature]
		launcher := selectedAIRCLauncherScript(aircBinary)
		f.Install = &Install{Kind: InstallDockerfile, Dockerfile: aircInstallRecipe(launcher, openCodeDeliveryRecipeFor(selectedOpenCodeDelivery()))}
		return f, true
	case PiChatRuntime:
		f := registry["pi"]
		f.Install = recipe(func(npm *npmInstaller) string {
			return piInstallWithListener(npm, selectedPiListener())
		})
		return f, true
	default:
		return Feature{}, false
	}
}

// Personal images resolve the store when a listener is armed.
func selectedOpenCodeDelivery() []byte {
	const oldStore = `const storeRoot = process.env.YOLOCTL_CHAT_CONFIG === "@legacy-airc-member-config@" ?
  "@legacy-airc-state-dir@" : "@managed-airc-state-dir@";
const clientState = join(storeRoot, "space");
`
	return []byte(strings.NewReplacer(
		oldStore, "",
		"const aircArgs = [\"--state-dir\", storeRoot];\n", "",
		"realpath(clientState)", `realpath(join(job.store, "space"))`,
		"  async function start(job) {", `  async function start(job) {
    const { stdout } = await run("/usr/local/lib/airc/bin/airc", ["--managed-state-dir"], { signal: job.signal });
    job.store = stdout.trimEnd();
    job.aircArgs = ["--state-dir", job.store];`,
		"...aircArgs", "...job.aircArgs",
	).Replace(string(openCodeDeliveryServer)))
}

func selectedPiListener() []byte {
	const oldStores = `const stores = new Map([
  ["/var/lib/yoloctl/box-data/chat-member/client.toml", "/var/lib/yoloctl/box-data/airc"],
  ["/run/yoloctl/chat/member/client.toml", "/home/sandbox/.local/state/airc"],
]);
`
	return []byte(strings.NewReplacer(
		oldStores, "",
		"  const store = stores.get(process.env.YOLOCTL_CHAT_CONFIG);\n", "",
		"if (store) {", "if (process.env.YOLOCTL_CHAT_CONFIG) {",
		`join(store, "space")`, `join(active.store, "space")`,
		"  async function start(active, ctx) {\n    const signal = active.stop.signal;\n", `  async function start(active, ctx) {
    const signal = active.stop.signal;
    const select = () => exec("/usr/local/lib/airc/bin/airc", ["--managed-state-dir"], { signal });
    let selected;
    try {
      selected = await select();
    } catch {
      // Its diagnostic stays out of the notice, like status output.
      signal.throwIfAborted();
      throw new Error(invalidStatus);
    }
    active.store = selected.stdout.trimEnd();
    const args = ["--state-dir", active.store];
`,
		// A new membership selects another store.
		"const enrolled = () => access(process.env.YOLOCTL_CHAT_CONFIG).then(() => true, () => false);",
		`const enrolled = () => select().then(({ stdout }) => stdout.trimEnd() === active.store, () => {
      signal.throwIfAborted();
      return false;
    });`,
		`exec("airc", ["status", "space"]`, `exec("airc", [...args, "status", "space"]`,
		`spawn("airc", ["subscribe", "space",`, `spawn("airc", [...args, "subscribe", "space",`,
	).Replace(string(piAIRCListener)))
}
