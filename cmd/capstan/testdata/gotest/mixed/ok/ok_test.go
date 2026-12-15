package ok

import (
	"testing"
	"time"
)

func TestAddingTwoNumbersGivesTheirSum(t *testing.T) {
	if Add(1, 1) != 2 {
		t.Fatal("sum")
	}
}

func TestSubtestsPass(t *testing.T) {
	t.Run("one", func(t *testing.T) { time.Sleep(30 * time.Millisecond) })
}
