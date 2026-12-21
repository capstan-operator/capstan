package ui

import (
	"context"

	"github.com/capstan-operator/capstan/console"
)

type Question struct {
	Title       string
	Placeholder string
	Fallback    string
	Check       func(string) error
}

func Ask(ctx context.Context, c *console.Console, q Question) (string, error) {
	if r := active.Load(); r != nil {
		return r.Ask(ctx, q.Title, q.Placeholder, q.Fallback, q.Check)
	}
	options := []console.Option{}
	if q.Fallback != "" {
		options = append(options, console.Default(q.Fallback))
	}
	if q.Check != nil {
		options = append(options, console.Validate(q.Check))
	}

	return c.Ask(ctx, q.Title, options...)
}

func Select(ctx context.Context, c *console.Console, title string, choices []Choice, fallback int, options ...console.Option) (int, error) {
	if r := active.Load(); r != nil {
		return r.Select(ctx, title, choices, fallback)
	}
	items := make([]console.Item[int], len(choices))
	for i, choice := range choices {
		items[i] = console.Item[int]{Value: i, Label: choice.Label, Hint: choice.Hint}
	}

	return c.Select(ctx, title, items, append([]console.Option{console.Default(fallback)}, options...)...)
}

func MultiSelect(ctx context.Context, c *console.Console, title string, choices []Choice, selected []int) ([]int, error) {
	if r := active.Load(); r != nil {
		return r.MultiSelect(ctx, title, choices, selected)
	}
	items := make([]console.Item[int], len(choices))
	for i, choice := range choices {
		items[i] = console.Item[int]{Value: i, Label: choice.Label, Hint: choice.Hint}
	}
	defaults := make([]any, len(selected))
	for i, s := range selected {
		defaults[i] = s
	}

	return c.MultiSelect(ctx, title, items, console.Defaults(defaults...))
}

func Section(c *console.Console, title string) {
	if r := active.Load(); r != nil {
		r.Info(title)
		return
	}
	c.Info(title)
}
