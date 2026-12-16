package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSource(t *testing.T, shader string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ascii-capstan.ts")
	if err := os.WriteFile(path, []byte("const FS_SCENE = `"+shader+"`;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	return path
}

func targets() string {
	var b strings.Builder
	for _, p := range patches {
		b.WriteString(p.from + "\n")
	}

	return b.String()
}

func TestEveryPatchTargetIsReplacedInTheScene(t *testing.T) {
	got, err := loadShader(writeSource(t, targets()))
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range patches {
		if !strings.Contains(got, p.to) {
			t.Errorf("patch %q was not applied", p.from)
		}
	}
}

func TestAnUpstreamChangeThatMovesAPatchTargetFailsTheGenerator(t *testing.T) {
	changed := strings.Replace(targets(), patches[1].from, "vec2 center = vec2(0.5);", 1)

	if _, err := loadShader(writeSource(t, changed)); err == nil {
		t.Fatal("loadShader accepted a shader without the patch target")
	}
}
