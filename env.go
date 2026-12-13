package operator

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Env reads typed settings from environment variables.
// A bad value gives the fallback and is recorded, and Boot stops the operator with every problem found.
// An empty value counts as unset.
type Env struct {
	vars     map[string]string
	problems []error
}

// NewEnv returns an Env that reads only vars, for tests.
func NewEnv(vars map[string]string) *Env {
	return &Env{vars: vars}
}

// ReadEnv returns an Env over the process environment.
func ReadEnv() *Env {
	vars := map[string]string{}
	for _, pair := range os.Environ() {
		if name, value, ok := strings.Cut(pair, "="); ok {
			vars[name] = value
		}
	}

	return &Env{vars: vars}
}

// Lookup returns the value of name, and false when it is unset or empty.
func (e *Env) Lookup(name string) (string, bool) {
	value, ok := e.vars[name]

	return value, ok && value != ""
}

// String returns the value of name, or fallback when it is unset.
func (e *Env) String(name, fallback string) string {
	if value, ok := e.Lookup(name); ok {
		return value
	}

	return fallback
}

// Int returns the value of name as an integer, or fallback when it is unset.
func (e *Env) Int(name string, fallback int) int {
	return parseEnv(e, name, fallback, "an integer", strconv.Atoi)
}

// Bool returns the value of name as a boolean, or fallback when it is unset.
func (e *Env) Bool(name string, fallback bool) bool {
	return parseEnv(e, name, fallback, "a boolean", strconv.ParseBool)
}

// Duration returns the value of name as a duration such as 30s, or fallback when it is unset.
func (e *Env) Duration(name string, fallback time.Duration) time.Duration {
	return parseEnv(e, name, fallback, "a duration such as 30s", time.ParseDuration)
}

// File returns the trimmed content of the file whose path is in the variable name.
// An unset variable, a missing file and an empty file are recorded, and the result is empty.
func (e *Env) File(name string) string {
	path, ok := e.Lookup(name)
	if !ok {
		e.problems = append(e.problems, fmt.Errorf("%s is not set, want the path of a file", name))

		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		e.problems = append(e.problems, fmt.Errorf("%s: cannot read %s: %w", name, path, err))

		return ""
	}
	content := strings.TrimSpace(string(data))
	if content == "" {
		e.problems = append(e.problems, fmt.Errorf("%s: %s is empty", name, path))
	}

	return content
}

// Err reports every bad value read so far, or nil.
func (e *Env) Err() error { return errors.Join(e.problems...) }

func parseEnv[T any](e *Env, name string, fallback T, want string, parse func(string) (T, error)) T {
	raw, ok := e.Lookup(name)
	if !ok {
		return fallback
	}
	value, err := parse(raw)
	if err != nil {
		e.problems = append(e.problems, fmt.Errorf("%s is %q, want %s", name, raw, want))

		return fallback
	}

	return value
}
