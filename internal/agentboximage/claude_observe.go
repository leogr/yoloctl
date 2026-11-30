package agentboximage

import (
	_ "embed"

	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

const claudeObserveFeature = "yolo.agent.observe"

//go:embed claude-observe.py
var claudeObserveHook string

// The stock feature has selected the Python interpreter and installed the
// writer and settings. Reuse its launcher for Claude while leaving other
// agents and the status line on the shared writer.
func claudeObserveFragment() string {
	return `RUN <<'YOLOCTL_CLAUDE_OBSERVE'
#!/bin/sh
set -eu
cat > /usr/local/lib/yoloctl/claude-observe.py <<'CLAUDE_OBSERVE_SOURCE'
` + claudeObserveHook + `CLAUDE_OBSERVE_SOURCE
launcher=/usr/local/libexec/yoloctl/agent-observe
sed 's| /usr/local/lib/yoloctl/agent-observe.py$| /usr/local/lib/yoloctl/claude-observe.py "$@"|' "$launcher" > "$launcher.claude"
if ! grep -qF ' /usr/local/lib/yoloctl/claude-observe.py "$@"' "$launcher.claude"; then
    echo 'unexpected Claude observation launcher' >&2
    exit 1
fi
chmod 0755 "$launcher.claude"
"$launcher.claude" --configure
mv "$launcher.claude" "$launcher"
YOLOCTL_CLAUDE_OBSERVE
`
}

func imageRenderer(names []string) features.ImageRenderer {
	last := -1
	for i, name := range names {
		if name == claudeObserveFeature {
			last = i
		}
	}
	if last < 0 {
		return features.ImageRenderer{}
	}
	return features.ImageRenderer{
		DecorateFeature: func(index int, feature features.Feature) features.Feature {
			if index == last {
				return EffectiveFeature(feature)
			}
			return feature
		},
	}
}

// GenerateDockerfile is the manual image build recipe, including the same
// reporter fragment as controller-owned composition.
func GenerateDockerfile(base string, names []string, plans ...ocifeature.Plan) (string, error) {
	return imageRenderer(names).GenerateDockerfile(base, names, plans...)
}

// EffectiveFeature includes the installer that image composition uses when a
// person inspects or copies the built-in Claude reporter.
func EffectiveFeature(feature features.Feature) features.Feature {
	if feature.Name == claudeObserveFeature && feature.Install != nil {
		install := *feature.Install
		install.Dockerfile += "\n\n" + claudeObserveFragment()
		feature.Install = &install
	}
	return feature
}
