package broken

import "testing"

func TestNeverRuns(t *testing.T) {
	var n int = "text"
	_ = n
}
