package inventory

import (
	"slices"
	"testing"
)

// TestAddClusterDropsRepeatedHosts: a host listed twice used to be pushed
// twice at the same time.
func TestAddClusterDropsRepeatedHosts(t *testing.T) {
	Reset()
	t.Cleanup(Reset)
	for _, name := range []string{"a", "b"} {
		if _, err := AddHost(name); err != nil {
			t.Fatal(err)
		}
	}
	c, err := AddCluster("c", []string{"b", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"b", "a"}; !slices.Equal(c.Hosts, want) {
		t.Errorf("Hosts = %q, want %q", c.Hosts, want)
	}
}
