package tbtest_test

import (
	"testing"

	"github.com/capstan-operator/capstan/operatortest/internal/tbtest"
)

func TestCleanupsRegisteredOnTheFakeRunWhenTheParentTestEnds(t *testing.T) {
	ran := 0

	t.Run("parent", func(t *testing.T) {
		ft := tbtest.New(t)
		ft.Cleanup(func() { ran++ })
	})

	if ran != 1 {
		t.Fatalf("cleanup ran %d times, want 1", ran)
	}
}

func TestCleanupsDoNotRunTwiceWhenFinishIsCalledBeforeTheParentEnds(t *testing.T) {
	ran := 0

	t.Run("parent", func(t *testing.T) {
		ft := tbtest.New(t)
		ft.Cleanup(func() { ran++ })
		ft.Finish()
		ft.Finish()
	})

	if ran != 1 {
		t.Fatalf("cleanup ran %d times, want 1", ran)
	}
}
