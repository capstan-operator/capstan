package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type cronExpr struct {
	minutes     uint64
	hours       uint64
	daysOfMonth uint64
	months      uint64
	daysOfWeek  uint64
	domAny      bool
	dowAny      bool
}

type fieldSpec struct {
	name        string
	low         int
	high        int
	wildcardMax int
	names       map[string]int
	wrapSeven   bool
}

var (
	cronAliases = map[string]string{
		"@hourly":   "0 * * * *",
		"@daily":    "0 0 * * *",
		"@midnight": "0 0 * * *",
		"@weekly":   "0 0 * * 0",
		"@monthly":  "0 0 1 * *",
		"@yearly":   "0 0 1 1 *",
		"@annually": "0 0 1 1 *",
	}

	monthNames = map[string]int{
		"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4,
		"MAY": 5, "JUN": 6, "JUL": 7, "AUG": 8,
		"SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
	}

	dowNames = map[string]int{
		"SUN": 0, "MON": 1, "TUE": 2, "WED": 3,
		"THU": 4, "FRI": 5, "SAT": 6,
	}

	minuteSpec = fieldSpec{name: "minute", low: 0, high: 59, wildcardMax: 59}
	hourSpec   = fieldSpec{name: "hour", low: 0, high: 23, wildcardMax: 23}
	domSpec    = fieldSpec{name: "day-of-month", low: 1, high: 31, wildcardMax: 31}
	monthSpec  = fieldSpec{name: "month", low: 1, high: 12, wildcardMax: 12, names: monthNames}
	dowSpec    = fieldSpec{
		name:        "day-of-week",
		low:         0,
		high:        7,
		wildcardMax: 6,
		names:       dowNames,
		wrapSeven:   true,
	}
)

func expandAlias(expr string) string {
	trimmed := strings.TrimSpace(expr)
	if expanded, ok := cronAliases[strings.ToLower(trimmed)]; ok {
		return expanded
	}

	return trimmed
}

func parseCron(expr string) (cronExpr, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return cronExpr{}, fmt.Errorf("empty cron expression")
	}
	if strings.HasPrefix(trimmed, "@") {
		expanded, ok := cronAliases[strings.ToLower(trimmed)]
		if !ok {
			return cronExpr{}, fmt.Errorf("unknown cron alias %q", trimmed)
		}
		trimmed = expanded
	}

	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return cronExpr{}, fmt.Errorf("cron expression %q must have 5 fields, got %d", expr, len(fields))
	}

	minutes, err := parseField(fields[0], minuteSpec)
	if err != nil {
		return cronExpr{}, fmt.Errorf("cron expression %q: %w", expr, err)
	}
	hours, err := parseField(fields[1], hourSpec)
	if err != nil {
		return cronExpr{}, fmt.Errorf("cron expression %q: %w", expr, err)
	}
	daysOfMonth, err := parseField(fields[2], domSpec)
	if err != nil {
		return cronExpr{}, fmt.Errorf("cron expression %q: %w", expr, err)
	}
	months, err := parseField(fields[3], monthSpec)
	if err != nil {
		return cronExpr{}, fmt.Errorf("cron expression %q: %w", expr, err)
	}
	daysOfWeek, err := parseField(fields[4], dowSpec)
	if err != nil {
		return cronExpr{}, fmt.Errorf("cron expression %q: %w", expr, err)
	}

	return cronExpr{
		minutes:     minutes,
		hours:       hours,
		daysOfMonth: daysOfMonth,
		months:      months,
		daysOfWeek:  daysOfWeek,
		domAny:      fields[2] == "*",
		dowAny:      fields[4] == "*",
	}, nil
}

func parseField(raw string, spec fieldSpec) (uint64, error) {
	var mask uint64
	for part := range strings.SplitSeq(raw, ",") {
		if part == "" {
			return 0, fmt.Errorf("empty %s entry in %q", spec.name, raw)
		}
		bits, err := parsePart(part, spec)
		if err != nil {
			return 0, err
		}
		mask |= bits
	}

	return mask, nil
}

func parsePart(part string, spec fieldSpec) (uint64, error) {
	rangePart, stepPart, hasStep := strings.Cut(part, "/")
	step := 1
	if hasStep {
		if strings.Contains(stepPart, "/") {
			return 0, fmt.Errorf("invalid %s step in %q", spec.name, part)
		}
		parsed, ok := parseDigits(stepPart)
		if !ok || parsed <= 0 {
			return 0, fmt.Errorf("invalid %s step %q in %q", spec.name, stepPart, part)
		}
		step = parsed
	}

	start, end, err := parseRange(rangePart, hasStep, spec)
	if err != nil {
		return 0, err
	}

	var mask uint64
	for v := start; v <= end; v += step {
		bit := v
		if spec.wrapSeven && bit == 7 {
			bit = 0
		}
		mask |= uint64(1) << bit
		if v > end-step {
			break
		}
	}

	return mask, nil
}

func parseRange(rangePart string, hasStep bool, spec fieldSpec) (int, int, error) {
	if rangePart == "*" {
		return spec.low, spec.wildcardMax, nil
	}
	if strings.Contains(rangePart, "-") {
		lowStr, highStr, _ := strings.Cut(rangePart, "-")
		if strings.Contains(highStr, "-") {
			return 0, 0, fmt.Errorf("invalid %s range %q", spec.name, rangePart)
		}
		start, err := parseAtom(lowStr, spec)
		if err != nil {
			return 0, 0, err
		}
		end, err := parseAtom(highStr, spec)
		if err != nil {
			return 0, 0, err
		}
		if start > end {
			return 0, 0, fmt.Errorf("invalid %s range %q: start %d exceeds end %d", spec.name, rangePart, start, end)
		}

		return start, end, nil
	}

	start, err := parseAtom(rangePart, spec)
	if err != nil {
		return 0, 0, err
	}
	if !hasStep {
		return start, start, nil
	}
	if spec.wrapSeven && start == 7 {
		start = 0
	}

	return start, spec.wildcardMax, nil
}

func parseAtom(raw string, spec fieldSpec) (int, error) {
	if raw == "" {
		return 0, fmt.Errorf("empty %s value", spec.name)
	}
	if spec.names != nil {
		if v, ok := spec.names[strings.ToUpper(raw)]; ok {
			return v, nil
		}
	}
	v, ok := parseDigits(raw)
	if !ok {
		return 0, fmt.Errorf("invalid %s value %q", spec.name, raw)
	}
	if v < spec.low || v > spec.high {
		return 0, fmt.Errorf("%s value %d out of range [%d, %d]", spec.name, v, spec.low, spec.high)
	}

	return v, nil
}

func parseDigits(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	for i := range len(raw) {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}

	return v, true
}

func hasBit(mask uint64, pos int) bool {
	return mask&(uint64(1)<<pos) != 0
}

func (c cronExpr) matches(t time.Time) bool {
	u := t.UTC()
	if !hasBit(c.minutes, u.Minute()) || !hasBit(c.hours, u.Hour()) || !hasBit(c.months, int(u.Month())) {
		return false
	}

	return c.matchesDay(u)
}

func (c cronExpr) matchesDay(u time.Time) bool {
	domMatch := hasBit(c.daysOfMonth, u.Day())
	dowMatch := hasBit(c.daysOfWeek, int(u.Weekday()))
	if !c.domAny && !c.dowAny {
		return domMatch || dowMatch
	}

	return domMatch && dowMatch
}

func (c cronExpr) next(after time.Time) (time.Time, bool) {
	t := after.UTC().Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(5, 0, 0)

	for !t.After(limit) {
		if !hasBit(c.months, int(t.Month())) {
			t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
			continue
		}
		if !c.matchesDay(t) {
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.UTC)
			continue
		}
		if !hasBit(c.hours, t.Hour()) {
			t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, time.UTC)
			continue
		}
		if !hasBit(c.minutes, t.Minute()) {
			t = t.Add(time.Minute)
			continue
		}

		return t, true
	}

	return time.Time{}, false
}
