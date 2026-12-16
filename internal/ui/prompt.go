package ui

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

var ErrCancelled = errors.New("cancelled")

type promptState int

const (
	asking promptState = iota
	invalid
	answered
	cancelled
)

type Choice struct {
	Label string
	Hint  string
}

type frame struct {
	rail  *Rail
	title string
	state promptState
	err   string
}

func (f frame) symbol() string {
	switch f.state {
	case answered:
		return Success.Paint("✔", f.rail.colors)
	case invalid:
		return Warning.Paint("▲", f.rail.colors)
	case cancelled:
		return Error.Paint("✘", f.rail.colors)
	}

	return Accent.Paint("◆", f.rail.colors)
}

func (f frame) heading() string {
	switch f.state {
	case invalid:
		return Warning.Paint(f.title, f.rail.colors)
	case cancelled:
		return Error.Paint(f.title, f.rail.colors)
	}

	return Dim.Paint(f.title, f.rail.colors)
}

func (f frame) render(rows []string) string {
	box := f.rail.titledBox(f.symbol(), f.heading(), rows, "")
	lines := box
	switch {
	case f.state == invalid && f.err != "":
		lines = append(lines, f.rail.rail()+"  "+Warning.Paint(f.err, f.rail.colors))
	case f.state == cancelled:
		lines = append(lines, f.rail.rail()+"  "+Error.Paint("Canceled.", f.rail.colors))
	}

	return strings.Join(lines, "\n") + "\n"
}

func isCancel(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.InterruptMsg:
		return true
	case tea.KeyPressMsg:
		return slices.Contains([]string{"ctrl+c", "esc"}, msg.String())
	}

	return false
}

type textPrompt struct {
	frame
	placeholder string
	fallback    string
	check       func(string) error
	value       []rune
	cursor      int
	result      string
}

func (m *textPrompt) Init() tea.Cmd { return nil }

func (m *textPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if isCancel(msg) {
		m.state = cancelled

		return m, tea.Quit
	}
	switch msg := msg.(type) {
	case tea.PasteMsg:
		m.insert([]rune(strings.NewReplacer("\r", "", "\n", " ").Replace(msg.Content)))
	case tea.KeyPressMsg:
		return m.key(msg)
	}

	return m, nil
}

func (m *textPrompt) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key := msg.String(); key {
	case "enter":
		return m.submit()
	case "backspace":
		if m.cursor > 0 {
			m.value = slices.Delete(m.value, m.cursor-1, m.cursor)
			m.cursor--
		}
	case "delete", "ctrl+d":
		if m.cursor < len(m.value) {
			m.value = slices.Delete(m.value, m.cursor, m.cursor+1)
		}
	case "left", "ctrl+b":
		m.cursor = max(0, m.cursor-1)
	case "right", "ctrl+f":
		m.cursor = min(len(m.value), m.cursor+1)
	case "home", "ctrl+a":
		m.cursor = 0
	case "end", "ctrl+e":
		m.cursor = len(m.value)
	case "ctrl+u":
		m.value, m.cursor = nil, 0
	default:
		if msg.Text != "" && !msg.Mod.Contains(tea.ModCtrl) {
			m.insert([]rune(msg.Text))
		}
	}
	m.state, m.err = asking, ""

	return m, nil
}

func (m *textPrompt) insert(text []rune) {
	m.value = slices.Insert(m.value, m.cursor, text...)
	m.cursor += len(text)
	m.state, m.err = asking, ""
}

func (m *textPrompt) submit() (tea.Model, tea.Cmd) {
	answer := string(m.value)
	if answer == "" {
		answer = m.fallback
	}
	if err := m.check(answer); err != nil {
		m.state, m.err = invalid, err.Error()

		return m, nil
	}
	m.state, m.result = answered, answer

	return m, tea.Quit
}

func (m *textPrompt) input() string {
	colors := m.rail.colors
	reverse := func(s string) string {
		if !colors {
			return s
		}

		return "\x1b[7m" + s + "\x1b[0m"
	}
	if len(m.value) == 0 {
		hint := []rune(m.placeholder)
		if len(hint) == 0 {
			return reverse(" ")
		}

		return reverse(string(hint[0])) + Dim.Paint(string(hint[1:]), colors)
	}
	left, right := string(m.value[:m.cursor]), m.value[m.cursor:]
	if len(right) == 0 {
		return left + reverse(" ")
	}

	return left + reverse(string(right[0])) + string(right[1:])
}

func (m *textPrompt) View() tea.View {
	var row string
	switch m.state {
	case answered:
		row = m.result
		if row == "" {
			row = Dim.Paint("Skipped", m.rail.colors)
		}
	case cancelled:
		row = Struck(string(m.value), m.rail.colors)
	default:
		row = m.input()
	}

	return tea.NewView(m.render([]string{row}))
}

type confirmPrompt struct {
	frame
	yes bool
}

func (m *confirmPrompt) Init() tea.Cmd { return nil }

func (m *confirmPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if isCancel(msg) {
		m.state = cancelled

		return m, tea.Quit
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "enter":
		m.state = answered

		return m, tea.Quit
	case "y", "Y":
		m.yes = true
	case "n", "N":
		m.yes = false
	case "left", "right", "h", "l", "tab", "space", "up", "down":
		m.yes = !m.yes
	}

	return m, nil
}

func (m *confirmPrompt) View() tea.View {
	colors := m.rail.colors
	dot := Accent.Paint("● ", colors)
	row := Dim.Paint("○ Yes / ", colors) + dot + "No"
	if m.yes {
		row = dot + "Yes" + Dim.Paint(" / ○ No", colors)
	}
	if m.state == answered || m.state == cancelled {
		row = map[bool]string{true: "Yes", false: "No"}[m.yes]
	}

	return tea.NewView(m.render([]string{row}))
}

type selectPrompt struct {
	frame
	choices []Choice
	index   int
}

func (m *selectPrompt) Init() tea.Cmd { return nil }

func (m *selectPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if isCancel(msg) {
		m.state = cancelled

		return m, tea.Quit
	}
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "enter":
		m.state = answered

		return m, tea.Quit
	case "up", "k", "shift+tab":
		m.index = (m.index + len(m.choices) - 1) % len(m.choices)
	case "down", "j", "tab":
		m.index = (m.index + 1) % len(m.choices)
	}

	return m, nil
}

func (m *selectPrompt) rows() []string {
	colors := m.rail.colors
	if m.state == answered || m.state == cancelled {
		return []string{m.choices[m.index].Label}
	}
	room := m.rail.boxWidth() - 1
	rows := make([]string, len(m.choices))
	for i, choice := range m.choices {
		if i != m.index {
			rows[i] = Dim.Paint("  ○ "+choice.Label, colors)
			continue
		}
		option := Accent.Paint("› ● ", colors) + choice.Label
		free := room - lipgloss.Width(option) - 2
		if choice.Hint != "" && lipgloss.Width(choice.Hint) <= free {
			option += strings.Repeat(" ", free-lipgloss.Width(choice.Hint)) + Dim.Paint(choice.Hint, colors)
		}
		rows[i] = option
	}

	return rows
}

func (m *selectPrompt) View() tea.View { return tea.NewView(m.render(m.rows())) }

func (r *Rail) run(ctx context.Context, m tea.Model) (tea.Model, error) {
	if r.scripted {
		return r.replay(m)
	}
	r.mu.Lock()
	_, _ = io.WriteString(r.w, r.begin())
	r.mu.Unlock()
	opts := []tea.ProgramOption{tea.WithOutput(r.w), tea.WithContext(ctx)}
	if r.in != nil {
		opts = append(opts, tea.WithInput(r.in))
	}
	final, err := tea.NewProgram(m, opts...).Run()
	if err != nil {
		if errors.Is(err, tea.ErrInterrupted) {
			return final, ErrCancelled
		}

		return final, err
	}

	return final, nil
}

func (r *Rail) Ask(ctx context.Context, title, placeholder, fallback string, check func(string) error) (string, error) {
	if check == nil {
		check = func(string) error { return nil }
	}
	m := &textPrompt{rail: r, title: title, placeholder: placeholder, fallback: fallback, check: check}
	final, err := r.run(ctx, m)
	if err != nil {
		return "", err
	}
	p := final.(*textPrompt)
	if p.state == cancelled {
		return "", ErrCancelled
	}

	return p.result, nil
}

func (r *Rail) Confirm(ctx context.Context, title string, fallback bool) (bool, error) {
	final, err := r.run(ctx, &confirmPrompt{rail: r, title: title, yes: fallback})
	if err != nil {
		return false, err
	}
	p := final.(*confirmPrompt)
	if p.state == cancelled {
		return false, ErrCancelled
	}

	return p.yes, nil
}

func (r *Rail) Select(ctx context.Context, title string, choices []Choice, fallback int) (int, error) {
	if len(choices) == 0 {
		return 0, errors.New("select needs at least one choice")
	}
	final, err := r.run(ctx, &selectPrompt{rail: r, title: title, choices: choices, index: fallback})
	if err != nil {
		return 0, err
	}
	p := final.(*selectPrompt)
	if p.state == cancelled {
		return 0, ErrCancelled
	}

	return p.index, nil
}
