package modelcatalog

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentnpm"
)

func TestPackagedPiChatModels(t *testing.T) {
	files, err := PiFiles([]byte(`{"files":{"z.json":"1","a.json":"2"}}`))
	if err != nil || !slices.Equal(files, []string{"a.json", "z.json"}) {
		t.Fatal(files, err)
	}
	if _, err := PiFiles([]byte(`{"files":{"../a.json":"1"}}`)); err == nil {
		t.Fatal("provider path escaped its directory")
	}
	const raw = `{"api":{"chat:a":{"id":"gpt-6.2-sol","provider":"team","name":"Sol","headers":{"internal":"must be discarded"},"reasoning":true,"thinkingLevelMap":{"high":"HIGH","off":null}},"chat:b":{"id":"gpt-6.10-sol","provider":"team","name":"Sol"},"image:c":{"id":"gpt-7-sol","provider":"team"}}}
 {"other":{"chat:n":{"id":"inner/ID:0","provider":"Team","name":"Nested"},"chat:d":{"id":"gpt-8-sol","provider":"conflict"},"chat:e":{"id":"gemini-9-sol","provider":"conflict"}}}`
	table, err := NormalizePi([]byte(raw), "1.10.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	if got := table.Resolve("pi-ai", "team/sol", ""); got.Key != "team/gpt-6.10-sol" {
		t.Fatal(got)
	}
	if got := table.Resolve("pi-ai", "conflict/sol", ""); got.Key != "" || got.Model != "conflict/sol" {
		t.Fatal(got)
	}
	if got := table.Resolve("pi-ai", "Team/inner/ID:0", ""); got.Key != "Team/inner/ID:0" {
		t.Fatal(got)
	}
	if _, ok := table.Report("team", "Team/inner/ID:0", ""); ok {
		t.Fatal("key from another provider accepted")
	}
	if _, ok := table.Report("team", "", "Sol"); ok {
		t.Fatal("ambiguous name reversed")
	}
	if got := table.Thinking["team/gpt-6.2-sol"]; !got.Reasoning || len(got.Levels) != 2 || *got.Levels["high"] != "HIGH" {
		t.Fatal(got)
	}
	encoded, _ := json.Marshal(table)
	if strings.Contains(string(encoded), "must be discarded") {
		t.Fatal("provider metadata retained")
	}
	reg := Registry{Root: t.TempDir()}
	image := "sha256:" + strings.Repeat("a", 64)
	if err := reg.Save(image, table.Platform, ImageModels{Pi: table}); err != nil {
		t.Fatal(err)
	}
	if err := reg.SavePiUpdate("one", table.Platform, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := reg.Pi(image, "one", table.Platform); err != nil || got != nil {
		t.Fatal("old table after update", got, err)
	}
	if got, err := reg.Pi(image, "two", table.Platform); err != nil || got == nil || got.Version != table.Version {
		t.Fatal(got, err)
	}
}

func TestPiCaptureReadsOnlyInstalledProviderFiles(t *testing.T) {
	for _, fail := range []bool{false, true} {
		read := 0
		unavailable := errors.New("missing provider data")
		c, err := CapturePi("linux/amd64", func(names ...string) ([]byte, error) {
			read++
			switch read {
			case 1:
				if !slices.Equal(names, []string{agentnpm.PiAI + "/package.json"}) {
					t.Fatal(names)
				}
				return []byte(`{"version":"1.10.0"}`), nil
			case 2:
				if !slices.Equal(names, []string{agentnpm.PiProviderData + ".manifest.json"}) {
					t.Fatal(names)
				}
				return []byte(`{"files":{"z.json":"1","a.json":"2"}}`), nil
			case 3:
				if !slices.Equal(names, []string{agentnpm.PiProviderData + "a.json", agentnpm.PiProviderData + "z.json"}) {
					t.Fatal(names)
				}
				if fail {
					return nil, unavailable
				}
				return []byte(`{"api":{"chat:a":{"provider":"q","id":"gpt-6.2-sol"}}}{"api":{"chat:b":{"provider":"q","id":"gpt-6.10-sol"}}}`), nil
			default:
				t.Fatal("unexpected capture read")
				return nil, nil
			}
		})
		if fail {
			if !errors.Is(err, unavailable) || c != nil {
				t.Fatalf("partial table: %+v %v", c, err)
			}
			continue
		}
		if err != nil || c.Version != "1.10.0" || c.Resolve("pi-ai", "q/sol", "").Model != "q/gpt-6.10-sol" {
			t.Fatalf("capture: %+v %v", c, err)
		}
	}
}

func TestPiInvalidIndexCannotSwitchProviderOrExposeOldImage(t *testing.T) {
	const raw = `{"api":{"chat:a":{"id":"gpt-6.2-sol","provider":"team"},"chat:b":{"id":"inner/ID:0","provider":"Team"},"chat:c":{"id":"gpt-6.3-sol","provider":"team"}}}`
	const platform = "linux/amd64"
	const box = "updated"
	registry := Registry{Root: t.TempDir()}
	image := "sha256:" + strings.Repeat("a", 64)
	original, err := NormalizePi([]byte(raw), "1.0", platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(image, platform, ImageModels{Pi: original}); err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"family provider", "exact", "older winner", "broken json"} {
		t.Run(damage, func(t *testing.T) {
			table, err := NormalizePi([]byte(raw), "2.0", platform)
			if err != nil {
				t.Fatal(err)
			}
			model := "team/sol"
			switch damage {
			case "family provider":
				table.Families[model] = table.Models["Team/inner/ID:0"]
			case "exact":
				model = "team/gpt-6.2-sol"
				table.Models[model] = table.Models["Team/inner/ID:0"]
			case "older winner":
				table.Families[model] = table.Models["team/gpt-6.2-sol"]
			}
			if err := registry.SavePiUpdate(box, platform, table); err != nil {
				t.Fatal(err)
			}
			if damage == "broken json" {
				if err := os.WriteFile(filepath.Join(registry.Root, piPath("containers", box, platform)), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := registry.Pi(image, box, platform)
			if err != nil || got != nil {
				t.Fatalf("used a damaged index or the superseded image: %+v, %v", got, err)
			}
		})
	}
	if err := os.Symlink("untrusted", filepath.Join(registry.Root, piPath("containers", "other", platform))); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Pi(image, "other", platform); err == nil {
		t.Fatal("unsafe storage was treated as absent")
	}
}
