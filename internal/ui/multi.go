package ui

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type multiPrompt struct {
	frame
	choices []Choice
	picked  []bool
	index   int
}

func (m *multiPrompt) Init() tea.Cmd { return nil }

func (m *multiPrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
	case "space", "x":
		m.picked[m.index] = !m.picked[m.index]
	}

	return m, nil
}

func (m *multiPrompt) chosen() []int {
	var out []int
	for i, on := range m.picked {
		if on {
			out = append(out, i)
		}
	}

	return out
}

func (m *multiPrompt) rows() []string {
	colors := m.rail.colors
	if m.state == answered || m.state == cancelled {
		labels := make([]string, 0, len(m.picked))
		for _, i := range m.chosen() {
			labels = append(labels, m.choices[i].Label)
		}
		if len(labels) == 0 {
			return []string{Dim.Paint("none", colors)}
		}

		return []string{strings.Join(labels, ", ")}
	}
	room := m.rail.boxWidth() - 1
	rows := make([]string, len(m.choices))
	for i, choice := range m.choices {
		mark := "○ "
		if m.picked[i] {
			mark = "● "
		}
		if i != m.index {
			rows[i] = Dim.Paint("  "+mark+choice.Label, colors)
			continue
		}
		option := Accent.Paint("› "+mark, colors) + choice.Label
		free := room - lipgloss.Width(option) - 2
		if choice.Hint != "" && lipgloss.Width(choice.Hint) <= free {
			option += strings.Repeat(" ", free-lipgloss.Width(choice.Hint)) + Dim.Paint(choice.Hint, colors)
		}
		rows[i] = option
	}

	return rows
}

func (m *multiPrompt) View() tea.View { return tea.NewView(m.render(m.rows())) }

func (r *Rail) MultiSelect(ctx context.Context, title string, choices []Choice, selected []int) ([]int, error) {
	if len(choices) == 0 {
		return nil, nil
	}
	m := &multiPrompt{rail: r, title: title, choices: choices, picked: make([]bool, len(choices))}
	for _, i := range selected {
		if i >= 0 && i < len(choices) {
			m.picked[i] = true
		}
	}
	final, err := r.run(ctx, m)
	if err != nil {
		return nil, err
	}
	p := final.(*multiPrompt)
	if p.state == cancelled {
		return nil, ErrCancelled
	}

	return slices.Clone(p.chosen()), nil
}
