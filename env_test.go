package operator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnvReadsTypedValuesAndUsesTheFallbackWhenUnset(t *testing.T) {
	env := NewEnv(map[string]string{"N": "7", "ON": "true", "WAIT": "1m30s", "NAME": "x", "EMPTY": ""})

	if env.Int("N", 1) != 7 || !env.Bool("ON", false) || env.Duration("WAIT", 0) != 90*time.Second || env.String("NAME", "y") != "x" {
		t.Fatal("a set value was not read")
	}
	if env.Int("MISSING", 3) != 3 || env.String("EMPTY", "fallback") != "fallback" || env.Duration("MISSING", time.Second) != time.Second {
		t.Fatal("an unset value did not give the fallback")
	}
	if err := env.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
}

func TestEnvReportsEveryBadValueTogetherAndReturnsTheFallback(t *testing.T) {
	env := NewEnv(map[string]string{"TIMEOUT": "soon", "REPLICAS": "many", "DEBUG": "perhaps", "WAIT": "later"})

	got := []any{env.Int("TIMEOUT", 10), env.Int("REPLICAS", 2), env.Bool("DEBUG", true), env.Duration("WAIT", time.Minute)}

	if got[0] != 10 || got[1] != 2 || got[2] != true || got[3] != time.Minute {
		t.Fatalf("fallbacks = %v", got)
	}
	err := env.Err()
	for _, name := range []string{"TIMEOUT", "REPLICAS", "DEBUG", "WAIT"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("Err = %v, want it to name %s", err, name)
		}
	}
}

func TestEnvFileReturnsTheTrimmedContentOfTheFileNamedByTheVariable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("  s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := NewEnv(map[string]string{"TOKEN_FILE": path})

	if got := env.File("TOKEN_FILE"); got != "s3cret" {
		t.Fatalf("File = %q", got)
	}
	if err := env.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
}

func TestEnvFileRecordsAnUnsetVariableAMissingFileAndAnEmptyFileByKey(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := NewEnv(map[string]string{"GONE_FILE": filepath.Join(t.TempDir(), "gone"), "EMPTY_FILE": empty})

	env.File("UNSET_FILE")
	env.File("GONE_FILE")
	env.File("EMPTY_FILE")

	err := env.Err()
	for _, name := range []string{"UNSET_FILE", "GONE_FILE", "EMPTY_FILE"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("Err = %v, want it to name %s", err, name)
		}
	}
}
