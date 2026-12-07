package isolation

import (
	"slices"
	"testing"
)

func TestDescribeKeysHidesServiceIdentifiers(t *testing.T) {
	got := describeKeys([]string{
		"State:/Network/Service/0A1B-2C/IPv4",
		"Setup:/Network/Service/0A1B-2C/DNS",
		"State:/Network/Interface/bridge100/Link",
		"State:/Network/Global/IPv4",
	})
	want := []string{
		"State:/Network/Service/*/IPv4",
		"Setup:/Network/Service/*/DNS",
		"State:/Network/Interface/bridge100/Link",
		"State:/Network/Global/IPv4",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
