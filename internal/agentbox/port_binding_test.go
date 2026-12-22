package agentbox

import "testing"

func TestCheckPortBindings(t *testing.T) {
	plain := Port{Published: 3000, Target: 3000}
	defaults := Port{Published: 3001, Target: 3001, Protocol: "tcp", HostIP: "127.0.0.1"}
	udp := Port{Published: 53, Target: 53, Protocol: "udp"}
	open := Port{Published: 8080, Target: 80, HostIP: "0.0.0.0"}
	const refusal = "ports[1]: a box port is always TCP on 127.0.0.1; remove protocol and host_ip from this entry"
	for name, tc := range map[string]struct {
		saved *Config
		ports []Port
		want  string
	}{
		"defaults":           {nil, []Port{plain, defaults}, ""},
		"new box, udp":       {nil, []Port{plain, udp}, refusal},
		"new box, address":   {nil, []Port{plain, open}, refusal},
		"added":              {&Config{Ports: []Port{plain}}, []Port{plain, udp}, refusal},
		"already saved":      {&Config{Ports: []Port{udp}}, []Port{plain, udp}, ""},
		"saved, but changed": {&Config{Ports: []Port{udp}}, []Port{plain, {Published: 53, Target: 54, Protocol: "udp"}}, refusal},
		"corrected":          {&Config{Ports: []Port{udp}}, []Port{plain, {Published: 53, Target: 53}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := ""
			if err := CheckPortBindings(tc.saved, &Config{Ports: tc.ports}); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
