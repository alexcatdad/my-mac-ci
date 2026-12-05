package version

import (
	"runtime/debug"
	"testing"
)

func TestStringPrefersTheReleaseVersion(t *testing.T) {
	t.Cleanup(func() { Value = "" })
	Value = "2026.12.05.0"
	if got := String(); got != "2026.12.05.0" {
		t.Fatalf("got %q", got)
	}
}

func TestLocalBuildNamesTheCommit(t *testing.T) {
	cases := []struct {
		settings []debug.BuildSetting
		want     string
	}{
		{nil, "dev"},
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: "a525d7492f5bb40a031eddeb9ce9e32e199fb892"}}, "dev-a525d74"},
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: "a525d74"}, {Key: "vcs.modified", Value: "true"}}, "dev-a525d74-dirty"},
	}
	for _, c := range cases {
		if got := fromBuildInfo(c.settings); got != c.want {
			t.Errorf("fromBuildInfo(%v) = %q, want %q", c.settings, got, c.want)
		}
	}
}
