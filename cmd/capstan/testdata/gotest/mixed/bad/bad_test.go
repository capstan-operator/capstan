package bad

import (
	"testing"
	"time"
)

func TestTheTotalIsWrong(t *testing.T) {
	t.Errorf("total = %d, want %d", 3, 4)
}

func TestTheOtherOnePasses(t *testing.T) { time.Sleep(15 * time.Millisecond) }
