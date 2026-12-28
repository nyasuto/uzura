package version

import (
	"runtime/debug"
	"testing"
)

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		name, embedded, want string
		info                 *debug.BuildInfo
	}{
		{"embedded release wins", "1.2.3", "1.2.3", &debug.BuildInfo{Main: debug.Module{Version: "v9.9.9"}}},
		{"snapshot stays intact", "0.0.0-SNAPSHOT-abcd", "0.0.0-SNAPSHOT-abcd", nil},
		{"installed module", "", "1.2.3", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}},
		{"installed pseudoversion", "", "0.0.0-20260101000000-abcdef123456", &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20260101000000-abcdef123456"}}},
		{"local build", "", "dev", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}},
		{"missing module version", "", "dev", &debug.BuildInfo{}},
		{"missing build info", "", "dev", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolve(tc.embedded, tc.info); got != tc.want {
				t.Errorf("resolve() = %q, want %q", got, tc.want)
			}
		})
	}
}
