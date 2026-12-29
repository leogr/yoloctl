package agentbox

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/imagename"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestDeclarationTakesTheCurrentBaseName(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	for stored, want := range map[string]string{
		"yoloctl/agentbox:ubuntu-24.04":           imagename.Base,
		"docker.io/yoloctl/agentbox:ubuntu-24.04": imagename.Base,
		imagename.Base:                           imagename.Base,
		"yoloctl/agentbox:mine":                  "yoloctl/agentbox:mine",
		"yoloctl/agentbox:ubuntu-24.04" + digest: "yoloctl/agentbox:ubuntu-24.04" + digest,
		"ubuntu:24.04":                           "ubuntu:24.04",
	} {
		t.Run(stored, func(t *testing.T) {
			raw := []byte("schema_version: 2\nname: dev\nspace: prod\nagent: none\naccount: none\nimage: " + stored + "\nworkdir:\n    mode: ephemeral\n")
			c, err := ParseManifest(raw)
			if err != nil || c.Image != want {
				t.Fatalf("image %+v: %v", c, err)
			}
			for name, raw := range map[string][]byte{"strict": raw, "tolerant": append(raw, "retired_setting: true\n"...)} {
				projection, err := ProjectUpgradeManifest(raw, nil, false)
				if err != nil || projection.Config.Image != want {
					t.Fatalf("%s projection %+v: %v", name, projection, err)
				}
				if name == "strict" && projection.Changed != (stored != want) {
					t.Fatalf("changed = %t for stored %s", projection.Changed, stored)
				}
				next, err := strictyaml.Marshal(projection.Config)
				if err != nil || !strings.Contains(string(next), "image: "+want+"\n") {
					t.Fatalf("%s: next save (%v):\n%s", name, err, next)
				}
				again, err := ProjectUpgradeManifest(next, nil, false)
				if err != nil || again.Changed {
					t.Fatalf("%s: second upgrade %+v: %v", name, again, err)
				}
			}
		})
	}
}
