package resource_test

import (
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestPhaseString(t *testing.T) {
	cases := map[resource.Phase]string{
		resource.PhaseUsers:    "users",
		resource.PhaseDirs:     "dirs",
		resource.PhaseFiles:    "files",
		resource.PhasePackages: "packages",
		resource.PhaseServices: "services",
		resource.PhaseExec:     "exec",
		resource.Phase(99):     "unknown",
	}
	for phase, want := range cases {
		if got := phase.String(); got != want {
			t.Errorf("Phase(%d).String() = %q, want %q", phase, got, want)
		}
	}
}
