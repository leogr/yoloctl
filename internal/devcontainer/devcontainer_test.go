package devcontainer

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestParseForwardPorts(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []PortMapping
	}{
		{
			name: "ints",
			src:  `{"forwardPorts": [3000, 8080]}`,
			want: []PortMapping{{Published: 3000, Target: 3000}, {Published: 8080, Target: 8080}},
		},
		{
			name: "host_container_strings",
			src:  `{"forwardPorts": ["8080:80", "443:443"]}`,
			want: []PortMapping{{Published: 8080, Target: 80}, {Published: 443, Target: 443}},
		},
		{
			name: "mixed",
			src:  `{"forwardPorts": [3000, "8080:80"]}`,
			want: []PortMapping{{Published: 3000, Target: 3000}, {Published: 8080, Target: 80}},
		},
		{
			name: "absent",
			src:  `{"name": "test"}`,
			want: nil,
		},
		{
			name: "jsonc_line_comments_trailing_comma",
			src: `{
				// This is a comment
				"forwardPorts": [3000, 8080,],
				"name": "test", /* trailing block comment */
			}`,
			want: []PortMapping{{Published: 3000, Target: 3000}, {Published: 8080, Target: 8080}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse(tt.name, []byte(tt.src))
			if err != nil {
				t.Fatalf("Parse(%s) error: %v", tt.name, err)
			}
			if !reflect.DeepEqual(cfg.ForwardPorts, tt.want) {
				t.Errorf("ForwardPorts = %v, want %v", cfg.ForwardPorts, tt.want)
			}
		})
	}
}

func TestFindForWorkdir(t *testing.T) {
	files := map[string]string{}
	read := func(rel string) ([]byte, error) {
		if raw, ok := files[rel]; ok {
			return []byte(raw), nil
		}
		return nil, os.ErrNotExist
	}
	if cfg, err := FindForWorkdir(read); err != nil || cfg != nil {
		t.Fatalf("without a file: %+v, %v", cfg, err)
	}
	// The one in the folder comes before the one beside it.
	for _, step := range []struct {
		file string
		port int
	}{{".devcontainer.json", 3000}, {".devcontainer/devcontainer.json", 5173}} {
		files[step.file] = fmt.Sprintf(`{"forwardPorts": [%d]}`, step.port)
		if cfg, err := FindForWorkdir(read); err != nil || cfg == nil || !slices.Equal(cfg.ForwardPorts, []PortMapping{{Published: step.port, Target: step.port}}) {
			t.Errorf("with %s: %+v, %v", step.file, cfg, err)
		}
	}
}

// One entry this box can't serve, such as another container's port, no longer
// costs the other ports.
func TestParseSkipsUnusablePortEntries(t *testing.T) {
	for _, tt := range []struct {
		name string
		src  string
	}{
		{"object_entry", `{"forwardPorts": [3000, {"port": 5432}, "8080:80"]}`},
		{"invalid_string", `{"forwardPorts": [3000, "db:5432", "8080:80"]}`},
		{"invalid_pair", `{"forwardPorts": [3000, "3000:abc", "8080:80"]}`},
		{"target_zero", `{"forwardPorts": [3000, "9090:0", "8080:80"]}`},
		{"published_zero", `{"forwardPorts": [3000, "0:9090", "8080:80"]}`},
		{"published_too_high", `{"forwardPorts": [3000, "65536:9090", "8080:80"]}`},
		{"negative_number", `{"forwardPorts": [3000, -1, "8080:80"]}`},
		{"null", `{"forwardPorts": [3000, null, "8080:80"]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse(tt.name, []byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if want := []PortMapping{{3000, 3000}, {8080, 80}}; !slices.Equal(cfg.ForwardPorts, want) || !slices.Equal(cfg.SkippedPorts, []int{1}) {
				t.Errorf("ports %v, skipped %v", cfg.ForwardPorts, cfg.SkippedPorts)
			}
		})
	}
}
