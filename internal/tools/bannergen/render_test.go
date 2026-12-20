package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderReturnsAnErrorWhenChromeExitsBeforeThePageFinishes(t *testing.T) {
	chrome := filepath.Join(t.TempDir(), "chrome")
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err := render(ctx, chrome, "", t.TempDir(), renderConfig{})

	if err == nil || !strings.Contains(err.Error(), "chrome exited") {
		t.Fatalf("err = %v", err)
	}
}
