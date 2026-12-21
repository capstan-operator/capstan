package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestVetPrintsFileLineColumnRuleAndFixAndExitsOne(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	code, err := runVet(root, []string{"./vet/testdata/clock"}, &out)

	if err != nil || code != 1 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	first, _, _ := strings.Cut(out.String(), "\n")
	want := "vet/testdata/clock/clock.go:11:6: capstan/clock: time.Now in a handler: use date.Now(r)"
	if first != want {
		t.Errorf("first line:\n got %q\nwant %q", first, want)
	}
}

func TestVetExitsZeroAndPrintsNothingWhenNoRuleIsBroken(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer

	code, err := runVet(root, []string{"./date"}, &out)

	if err != nil || code != 0 || out.Len() != 0 {
		t.Fatalf("code=%d err=%v out=%q", code, err, out.String())
	}
}

func TestVetTakesThePackagePatternsAsArguments(t *testing.T) {
	var patterns []string
	cmd := newVetCommand(&patterns, func() {})
	if err := execute(cmd, []string{"./a", "./b"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(patterns, " ") != "./a ./b" {
		t.Errorf("patterns = %v", patterns)
	}
}
