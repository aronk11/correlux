package gitops

import "testing"

func TestIdentifiesNeedsTheGroupAsWellAsTheKind(t *testing.T) {
	for _, tt := range []struct {
		api, kind string
		want      bool
	}{
		{"helm.toolkit.fluxcd.io/v2", "HelmRelease", true},
		{"source.toolkit.fluxcd.io/v1", "GitRepository", true},
		{"other.example/v1", "HelmRelease", false},
		{"source.toolkit.fluxcd.io/v1", "HelmRelease", false},
		{"v1", "Pod", false},
	} {
		if got := Identifies(tt.api, tt.kind); got != tt.want {
			t.Errorf("Identifies(%q, %q) = %v", tt.api, tt.kind, got)
		}
	}
}
