package console_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/capstan-operator/capstan/console"
)

func (s *screen) waitFor(t *testing.T, text string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		found := strings.Contains(s.drawn.String(), text)
		s.mu.Unlock()
		if found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the terminal never showed %q, it shows %q", text, s.output())
}

func (s *screen) answer(t *testing.T, waiting string, keys ...string) {
	go func() {
		s.waitFor(t, waiting)
		for _, key := range keys {
			if text, ok := strings.CutPrefix(key, "?"); ok {
				s.waitFor(t, text)

				continue
			}
			s.typeKeys(key)
		}
	}()
}

func TestSuggestionsCompleteTheAnswerOnATerminal(t *testing.T) {
	for _, tt := range []struct {
		name string
		keys []string
		want string
	}{
		{"Tab takes the first match", []string{"R", "\t", "\r"}, "Rust"},
		{"what's typed wins over no pick", []string{"Zig", "\r"}, "Zig"},
		{"keys that arrive in one read", []string{"R\t\r"}, "Rust"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := openScreen(t)
			c := console.New(s.tty, s.tty, s.tty)
			s.answer(t, "Which language?", tt.keys...)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			answer, err := c.Ask(ctx, "Which language?", console.Suggest("Go", "Rust", "TypeScript"))
			if err != nil || answer != tt.want {
				t.Errorf("Ask returned %q, %v; want %q", answer, err, tt.want)
			}
			if out := s.output(); !strings.HasSuffix(out, "› Which language?\r\n  "+tt.want+"\r\n") {
				t.Errorf("the terminal shows %q, want the question and its answer last", out)
			}
		})
	}
}

func TestMultilineAnswersOnATerminal(t *testing.T) {
	s := openScreen(t)
	c := console.New(s.tty, s.tty, s.tty)
	s.answer(t, "Describe your project", "A blog", "\n", "for cats", "\r")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	answer, err := c.Ask(ctx, "Describe your project", console.Multiline(), console.Required())
	if err != nil || answer != "A blog\nfor cats" {
		t.Errorf("Ask returned %q, %v", answer, err)
	}
	if out := s.output(); !strings.HasSuffix(out, "› Describe your project\r\n  A blog\r\n  for cats\r\n") {
		t.Errorf("the terminal shows %q, want the question and both lines of the answer last", out)
	}
}

func TestMenusOnATerminal(t *testing.T) {
	roles := []string{"admin", "editor", "viewer", "billing"}
	for _, tt := range []struct {
		name    string
		waiting string
		keys    []string
		ask     func(ctx context.Context, c *console.Console) (string, error)
		want    string
		showing string
	}{
		{"a choice with the arrow keys", "Which role", []string{"\x1b[B", "\x1b[B", "\r"}, func(ctx context.Context, c *console.Console) (string, error) {
			return c.Choice(ctx, "Which role?", roles, console.Hint("Pick one."))
		}, "viewer", "Pick one."},
		{"a search that filters the choices", "billing", []string{"bil", "\r"}, func(ctx context.Context, c *console.Console) (string, error) {
			return c.Choice(ctx, "Which role?", roles, console.Searchable())
		}, "billing", "Which role?"},
		{"a choice that Validate rejects", "Which role", []string{"\r", "?Pick a role without full access.", "\x1b[B", "\r"}, func(ctx context.Context, c *console.Console) (string, error) {
			return c.Choice(ctx, "Which role?", roles, console.Validate(func(role string) error {
				if role == "admin" {
					return errors.New("Pick a role without full access.")
				}

				return nil
			}))
		}, "editor", "Pick a role without full access."},
		{"several choices with the space bar", "Which roles", []string{"\x1b[B", " ", "\x1b[A", "\x1b[A", " ", "\r"}, func(ctx context.Context, c *console.Console) (string, error) {
			picked, err := c.MultiChoice(ctx, "Which roles?", roles, console.Defaults("editor"))
			return strings.Join(picked, ", "), err
		}, "admin, editor, viewer", "Which roles?"},
		{"a required choice", "Which roles", []string{"\r", "?Choose at least one option.", " ", "\r"}, func(ctx context.Context, c *console.Console) (string, error) {
			picked, err := c.MultiChoice(ctx, "Which roles?", roles, console.Required())
			return strings.Join(picked, ", "), err
		}, "admin", "Choose at least one option."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := openScreen(t)
			c := console.New(s.tty, s.tty, s.tty)
			s.answer(t, tt.waiting, tt.keys...)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			answer, err := tt.ask(ctx, c)
			if err != nil || answer != tt.want {
				t.Errorf("the menu returned %q, %v; want %q", answer, err, tt.want)
			}
			out := s.output()
			if !strings.Contains(out, tt.showing) || !strings.HasSuffix(out, "\r\n  "+tt.want+"\r\n") {
				t.Errorf("the terminal shows %q, want %q and then the answer", out, tt.showing)
			}
		})
	}
}

func TestSelectShowsLabelsAndHintsOnATerminal(t *testing.T) {
	s := openScreen(t)
	c := console.New(s.tty, s.tty, s.tty)
	s.answer(t, "Which plan?", "\x1b[B", "\r")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type plan struct{ seats int }
	answer, err := c.Select(ctx, "Which plan?", []console.Item[plan]{
		{Value: plan{1}, Label: "Solo", Hint: "One seat"},
		{Value: plan{10}, Label: "Team", Hint: "Ten seats"},
	})
	if err != nil || answer.seats != 10 {
		t.Errorf("Select returned %v, %v; want the Team plan's value", answer, err)
	}
	out := s.output()
	if !strings.Contains(out, "Solo  One seat") || !strings.HasSuffix(out, "› Which plan?\r\n  Team\r\n") {
		t.Errorf("the terminal shows %q, want each label with its hint, then the label picked", out)
	}
}

func TestAPlaceholderShowsInTheEmptyAnswer(t *testing.T) {
	s := openScreen(t)
	c := console.New(s.tty, s.tty, s.tty)
	s.answer(t, "We never share it.", "taylor@laravel.com", "\r")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	answer, err := c.Ask(ctx, "Email?", console.Placeholder("you@example.com"), console.Hint("We never share it."))
	if err != nil || answer != "taylor@laravel.com" {
		t.Errorf("Ask returned %q, %v", answer, err)
	}
	out := s.output()
	if !strings.Contains(out, "ou@example.com") || !strings.Contains(out, "We never share it.") || !strings.HasSuffix(out, "› Email?\r\n  taylor@laravel.com\r\n") {
		t.Errorf("the terminal shows %q", out)
	}
}

func TestCtrlCCancelsAPromptOnATerminal(t *testing.T) {
	s := openScreen(t)
	c := console.New(s.tty, s.tty, s.tty)
	s.answer(t, "Which role?", "\x03")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := c.Choice(ctx, "Which role?", []string{"admin", "editor"})

	if exit, ok := errors.AsType[*console.ExitError](err); !ok || exit.Code != 130 {
		t.Errorf("Choice returned %v, want it to stop with status 130", err)
	}
}

func TestConfirmOnATerminal(t *testing.T) {
	s := openScreen(t)
	c := console.New(s.tty, s.tty, s.tty)
	s.answer(t, "Continue?", "n", "\r")

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	confirmed, err := c.Confirm(ctx, "Continue?", true)
	if err != nil || confirmed {
		t.Fatalf("Confirm returned %t, %v; want false after n", confirmed, err)
	}
	if out := s.output(); !strings.Contains(out, "› Continue?\r\n  No\r\n") {
		t.Errorf("the terminal shows %q, want the answer last", out)
	}
}
