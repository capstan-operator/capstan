package console

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"

	"charm.land/bubbles/v2/key"
	"charm.land/huh/v2"

	"github.com/capstan-operator/capstan/internal/terminal"
)

var interrupted = &ExitError{Code: 130}

func (c *Console) width() int {
	return cmp.Or(terminal.Columns(c.stderr), 80)
}

func (c *Console) rows(lines []string) int {
	width := c.width()
	rows := 0
	for _, line := range lines {
		rows += max(1, (terminal.Width(line)+width-1)/width)
	}

	return rows
}

func keys() *huh.KeyMap {
	km := huh.NewDefaultKeyMap()
	km.Input.AcceptSuggestion = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "complete"))
	km.Input.Next = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "next"))

	return km
}

func (c *Console) runForm(ctx context.Context, file *os.File, question string, field huh.Field, answer func() string) error {
	c.spaceAfterPrompt()

	formCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	trapped := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		for {
			select {
			case sig := <-c.Signals:
				if sig == os.Interrupt || sig == syscall.SIGTERM {
					close(trapped)
					cancel()

					return
				}
			case <-formCtx.Done():
				return
			}
		}
	}()

	err := huh.NewForm(huh.NewGroup(field)).
		WithInput(file).
		WithOutput(c.stderr).
		WithKeyMap(keys()).
		WithShowHelp(false).
		WithWidth(c.width()).
		RunWithContext(formCtx)
	cancel()
	<-watched

	select {
	case <-trapped:
		return interrupted
	default:
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, huh.ErrUserAborted):
		return interrupted
	case err != nil:
		return err
	}
	c.echo(question, answer())

	return nil
}

func (c *Console) echo(question, answer string) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", terminal.Muted.Paint("›", c.colors.stderr), question)
	if answer != "" {
		for line := range strings.SplitSeq(answer, "\n") {
			fmt.Fprintf(&b, "  %s\n", terminal.Muted.Paint(line, c.colors.stderr))
		}
	}
	fmt.Fprint(c.stderr, b.String())
	c.answered = true
}

func (c *Console) typeText(ctx context.Context, file *os.File, p *prompt) (string, error) {
	var value string
	invalid := func(answer string) error {
		_, err := p.check(strings.TrimSpace(answer))

		return err
	}
	placeholder := p.placeholder
	if placeholder == "" && p.fallback != nil {
		placeholder = *p.fallback
	}

	var field huh.Field
	if p.multiline {
		field = huh.NewText().Title(p.question).Description(p.hint).Placeholder(placeholder).Value(&value).Validate(invalid)
	} else {
		input := huh.NewInput().Title(p.question).Description(p.hint).Placeholder(placeholder).Value(&value).Validate(invalid)
		if p.secret {
			input.EchoMode(huh.EchoModeNone)
		}
		if p.suggest != nil {
			input.SuggestionsFunc(func() []string { return p.suggest(value) }, &value)
		}
		field = input
	}

	var answer string
	err := c.runForm(ctx, file, p.question, field, func() string {
		answer, _ = p.check(strings.TrimSpace(value))
		if p.secret {
			return ""
		}

		return answer
	})

	return answer, err
}

func (c *Console) pickConfirm(ctx context.Context, file *os.File, question string, fallback bool) (bool, error) {
	yes := fallback
	field := huh.NewConfirm().Title(question).Affirmative("Yes").Negative("No").Value(&yes)
	err := c.runForm(ctx, file, question, field, func() string {
		if yes {
			return "Yes"
		}

		return "No"
	})

	return yes && err == nil, err
}

func (c *Console) pickOne(ctx context.Context, file *os.File, p *prompt, lines []item, at int, accept func([]int) error) (int, error) {
	picked := max(at, 0)
	description := p.hint
	if p.searchable {
		description = strings.TrimSpace(p.question + "\n" + p.hint)
	}
	field := huh.NewSelect[int]().
		Title(p.question).
		Description(description).
		Options(menuOptions(lines)...).
		Filtering(p.searchable).
		Value(&picked).
		Validate(func(i int) error { return accept([]int{i}) })
	err := c.runForm(ctx, file, p.question, field, func() string { return lines[picked].label })

	return picked, err
}

func (c *Console) pickMany(ctx context.Context, file *os.File, p *prompt, lines []item, starting []int, accept func([]int) error) ([]int, error) {
	options := menuOptions(lines)
	for _, i := range starting {
		options[i] = options[i].Selected(true)
	}
	var picked []int
	field := huh.NewMultiSelect[int]().
		Title(p.question).
		Description(p.hint).
		Options(options...).
		Filterable(p.searchable).
		Value(&picked).
		Validate(func(indexes []int) error { return accept(sorted(indexes)) })
	err := c.runForm(ctx, file, p.question, field, func() string {
		names := make([]string, len(picked))
		for i, index := range sorted(picked) {
			names[i] = lines[index].label
		}

		return strings.Join(names, ", ")
	})

	return sorted(picked), err
}

func sorted(indexes []int) []int {
	indexes = slices.Clone(indexes)
	slices.Sort(indexes)

	return indexes
}

func menuOptions(lines []item) []huh.Option[int] {
	options := make([]huh.Option[int], len(lines))
	for i, line := range lines {
		label := line.label
		if line.hint != "" {
			label += "  " + line.hint
		}
		options[i] = huh.NewOption(label, i)
	}

	return options
}
