package agentbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestUpgradeSessionDefaults(t *testing.T) {
	const base = "schema_version: 1\nname: coder\nspace: work\nagent: codex\naccount: dev\nimage: example\n"
	for _, tc := range []struct{ old, want string }{{"", ""}, {"last", "keep"}, {"never", "new"}, {"manual", "unmanaged"}} {
		raw := []byte(base)
		if tc.old != "" {
			raw = append(raw, fmt.Appendf(nil, "agent_session: {resume: %s}\n", tc.old)...)
		}
		if _, err := ParseManifest(raw); !errors.Is(err, ErrSchemaOne) {
			t.Fatalf("strict old %q: %v", tc.old, err)
		}
		projected, err := ProjectUpgradeManifest(raw, nil, false)
		if err != nil || !projected.Changed || projected.UnknownSettings || projected.Config.SessionDefault() != tc.want || projected.Config.SchemaVersion != 2 {
			t.Fatalf("%q: %#v %v", tc.old, projected, err)
		}
		current, err := strictyaml.Marshal(projected.Config)
		if err != nil {
			t.Fatal(err)
		}
		next, err := ProjectUpgradeManifest(current, nil, false)
		if err != nil || next.Changed || next.Config.SessionDefault() != tc.want {
			t.Fatalf("retry: %s %v", current, err)
		}
	}
	for _, invalid := range []string{"{resume: other}", "{resume: last, default: new}", "{resume: null}", "{resume: [last]}", "{resume: last, resume: never}", "{default: keep}", "{}", "null"} {
		if _, err := ProjectUpgradeManifest([]byte(base+"agent_session: "+invalid+"\n"), nil, false); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	for _, invalid := range []string{"{resume: last}", "{resume: other}", "{resume: last, default: keep}", "{default: last}"} {
		raw := []byte("schema_version: 2\nagent_session: " + invalid + "\n")
		var retired *RetiredSessionError
		if _, err := ParseManifest(raw); !errors.As(err, &retired) || !strings.Contains(err.Error(), "agent_session.default") {
			t.Errorf("%s: %v", invalid, err)
		}
		if _, err := ProjectUpgradeManifest(raw, nil, false); err == nil {
			t.Errorf("silently upgraded schema 2: %s", invalid)
		}
	}
}

func TestSessionSchemaWrittenByPreviousBuilds(t *testing.T) {
	for _, build := range []string{"v0.5.0", "c002090ed"} {
		for _, name := range []string{"unset", "keep", "new", "unmanaged"} {
			t.Run(build+"/"+name, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join("testdata", "session-schema", build, name+".yaml"))
				if err != nil {
					t.Fatal(err)
				}
				id, err := UpgradeManifestIdentity(raw, "work", name)
				if err != nil {
					t.Fatal(err)
				}
				p, err := ProjectUpgradeManifest(raw, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				want := name
				if name == "unset" {
					want = ""
				}
				model := ""
				if build == "c002090ed" && name == "keep" {
					model = "opus"
				}
				if !p.Changed || p.UnknownSettings || p.Config.SessionDefault() != want || p.Config.ID != id.ID || p.Config.Model != model || p.Config.Validate() != nil {
					t.Fatalf("projected %#v", p)
				}
				data, err := strictyaml.Marshal(p.Config)
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := ParseManifest(data)
				if err != nil || cfg.SessionDefault() != want || cfg.Model != model {
					t.Fatalf("round trip: %s %v", data, err)
				}
			})
		}
	}
}
