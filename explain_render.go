package operator

import (
	"cmp"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/capstan-operator/capstan/console"
)

func renderExplanation(c *console.Console, source string, found Explanation) {
	c.Linef("source: %s", source)
	var latest *Trace
	if len(found.Traces) > 0 {
		latest = &found.Traces[0]
	}
	c.Line(headerOf(c, found, latest))
	if latest == nil {
		c.Line("  no reconcile recorded")

		return
	}
	c.Line("  " + summaryOf(found, latest))
	section(c, "Read", readRows(latest))
	section(c, "Applied", objectRows(latest.Applied, appliedColumns))
	section(c, "Pruned", objectRows(latest.Pruned, prunedColumns))
	section(c, "Members", memberRows(latest))
	section(c, "Ready", readySection(latest))
	section(c, "Errors", errorLines(found))
}

func headerOf(c *console.Console, found Explanation, latest *Trace) string {
	subject := found.Subject
	head := fmt.Sprintf("%s %s", subject.Kind, subjectLabel(subject.Namespace, subject.Name))
	if latest == nil || latest.Ready == nil {
		return head + "  no Ready condition"
	}
	ready := latest.Ready
	line := fmt.Sprintf("%-44s %s  %s", head, c.Paint(toneOf(ready.Status), "Ready="+ready.Status), ready.Reason)
	if ready.Since != nil && !ready.Since.IsZero() {
		line += fmt.Sprintf("  (%s ago)", humanDuration(found.Now.Sub(ready.Since.Time)))
	}

	return line
}

func toneOf(status string) console.Tone {
	switch status {
	case "True":
		return console.Success
	case "False":
		return console.Error
	}

	return console.Warning
}

func summaryOf(found Explanation, t *Trace) string {
	parts := []string{
		fmt.Sprintf("generation %d, observed %d", t.Generation, t.ObservedGeneration),
		fmt.Sprintf("last reconcile %s ago", humanDuration(found.Now.Sub(t.Started))),
		fmt.Sprintf("took %s", (time.Duration(t.DurationMillis) * time.Millisecond).String()),
		nextText(t),
	}
	if t.Phase != PhaseReconcile {
		parts = append([]string{"phase " + t.Phase}, parts...)
	}
	if t.Retries > 0 {
		parts = append(parts, fmt.Sprintf("retry %d", t.Retries))
	}

	return strings.Join(parts, ", ")
}

func nextText(t *Trace) string {
	switch {
	case t.Next == nil:
		return "next on the next change"
	case t.Next.Cause == NextError:
		return "next by backoff after the error"
	}

	return fmt.Sprintf("next in %s (%s)", humanDuration(time.Duration(t.Next.AfterMillis)*time.Millisecond), t.Next.Cause)
}

func humanDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", max(d.Milliseconds(), 0))
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}

	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

func section(c *console.Console, title string, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	c.Line(title)
	var out strings.Builder
	w := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		_, _ = fmt.Fprintln(w, "  "+strings.Join(row, "\t"))
	}
	_ = w.Flush()
	c.Line(strings.TrimRight(out.String(), "\n"))
}

func where(member string, anyMember bool) []string {
	switch {
	case member != "":
		return []string{member}
	case anyMember:
		return []string{"hub"}
	}

	return nil
}

func readRows(t *Trace) [][]string {
	anyMember := false
	for _, r := range t.Reads {
		anyMember = anyMember || r.Member != ""
	}
	for _, p := range t.Pods {
		anyMember = anyMember || p.Member != ""
	}
	var rows [][]string
	for _, r := range t.Reads {
		target := subjectLabel(r.Namespace, r.Name)
		state := "missing"
		switch {
		case r.Error != "":
			state = "error: " + r.Error
		case r.List:
			target = subjectLabel(r.Namespace, cmp.Or(r.Name, "*"))
			state = fmt.Sprintf("%d found", r.Count)
		case r.Found:
			state = "found"
		}
		rows = append(rows, append(where(r.Member, anyMember), r.Kind, target, state, readNote(r)))
	}
	for _, p := range t.Pods {
		state := fmt.Sprintf("%d pods", p.Count)
		if p.Error != "" {
			state = "error: " + p.Error
		}
		rows = append(rows, append(where(p.Member, anyMember), "PodsOf", p.Workload+" "+subjectLabel(p.Namespace, p.Name), state, ""))
	}
	if t.ReadsTruncated {
		rows = append(rows, []string{"more reads were left out"})
	}

	return rows
}

func readNote(r TraceRead) string {
	declared := r.Declared
	if declared == "" {
		declared = "not declared"
	}
	if r.Via == "Require" && !r.Found {
		if strings.HasPrefix(declared, "Watches") || strings.HasPrefix(declared, "Owns") {
			return fmt.Sprintf("(Require, %s: creating it runs this again)", declared)
		}

		return fmt.Sprintf("(Require, %s: creating it does not run this again)", declared)
	}
	if r.Via == "Require" || r.Via == "Exists" {
		return fmt.Sprintf("(%s, %s)", r.Via, declared)
	}

	return "(" + declared + ")"
}

type columns func(o TraceObject) []string

func appliedColumns(o TraceObject) []string {
	status := cmp.Or(o.Status, "applied")
	if o.Error != "" {
		status = "error: " + o.Error
	}
	note := o.Message
	if o.Mode == "patch" || o.Mode == "detached" {
		note = strings.TrimSpace(note + " (" + o.Mode + ")")
	}

	return []string{o.Kind, subjectLabel(o.Namespace, o.Name), status, note}
}

func prunedColumns(o TraceObject) []string {
	return []string{o.Kind, subjectLabel(o.Namespace, o.Name), o.Mode, "(" + o.Reason + ")"}
}

func objectRows(objs []TraceObject, columnsOf columns) [][]string {
	anyMember := false
	for _, o := range objs {
		anyMember = anyMember || o.Member != ""
	}
	var rows [][]string
	for _, o := range objs {
		rows = append(rows, append(where(o.Member, anyMember), columnsOf(o)...))
	}

	return rows
}

func memberRows(t *Trace) [][]string {
	var rows [][]string
	for _, m := range t.Members {
		rows = append(rows, []string{m.Name, "Ready=" + m.Status, m.Reason, m.Message})
	}

	return rows
}

func readySection(t *Trace) [][]string {
	ready := t.Ready
	if ready == nil {
		return [][]string{{"no Ready condition on the object"}}
	}
	line := ready.Reason
	if ready.Message != "" {
		line += ": " + ready.Message
	}
	switch ready.Source {
	case ReadySourceOverride:
		line += ", set by the handler"
		if ready.Computed != nil && ready.Computed.Reason != "" {
			line += fmt.Sprintf(" (kstatus said %s)", ready.Computed.Reason)
		}
	case ReadySourceUnchanged:
		line += ", not changed by this reconcile"
	default:
		line += ", computed by kstatus"
	}

	return [][]string{{line}}
}

func errorLines(found Explanation) [][]string {
	var rows [][]string
	for _, t := range found.Traces {
		if t.Error != "" {
			rows = append(rows, []string{fmt.Sprintf("%s ago", humanDuration(found.Now.Sub(t.Started))), t.Error})
		}
	}
	if len(rows) == 0 {
		return [][]string{{fmt.Sprintf("none in the last %d reconciles", len(found.Traces))}}
	}

	return rows
}
