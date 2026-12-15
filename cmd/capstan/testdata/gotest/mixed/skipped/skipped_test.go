package skipped

import "testing"

func TestNeedsACluster(t *testing.T) {
	t.Skip("no cluster")
}
