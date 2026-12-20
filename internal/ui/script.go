package ui

import (
	"errors"
	"io"

	tea "charm.land/bubbletea/v2"
)

var errScriptEnded = errors.New("the scripted answers ended")

var namedKeys = map[string]tea.KeyPressMsg{
	"enter": {Code: tea.KeyEnter},
	"esc":   {Code: tea.KeyEscape},
	"down":  {Code: tea.KeyDown},
	"up":    {Code: tea.KeyUp},
	"space": {Code: tea.KeySpace, Text: " "},
}

func (r *Rail) Script(answers ...[]string) *Rail {
	r.scripted = true
	r.script = append(r.script, answers...)

	return r
}

func (r *Rail) replay(m tea.Model) (tea.Model, error) {
	if len(r.script) == 0 {
		return m, errScriptEnded
	}
	keys := r.script[0]
	r.script = r.script[1:]
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = io.WriteString(r.w, r.begin())
	for _, key := range keys {
		if named, ok := namedKeys[key]; ok {
			m, _ = m.Update(named)
			continue
		}
		for _, char := range key {
			m, _ = m.Update(tea.KeyPressMsg{Code: char, Text: string(char)})
		}
	}
	_, _ = io.WriteString(r.w, m.View().Content)

	return m, nil
}
