package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron sets the full 5-field UTC cron expression or alias for the task.
func (t *Task) Cron(expr string) *Task {
	t.expression = strings.TrimSpace(expr)

	return t
}

// EveryMinute schedules the task to run every minute.
func (t *Task) EveryMinute() *Task { return t.splice(0, "*") }

// EveryTwoMinutes schedules the task to run every two minutes.
func (t *Task) EveryTwoMinutes() *Task { return t.splice(0, "*/2") }

// EveryFiveMinutes schedules the task to run every five minutes.
func (t *Task) EveryFiveMinutes() *Task { return t.splice(0, "*/5") }

// EveryTenMinutes schedules the task to run every ten minutes.
func (t *Task) EveryTenMinutes() *Task { return t.splice(0, "*/10") }

// EveryFifteenMinutes schedules the task to run every fifteen minutes.
func (t *Task) EveryFifteenMinutes() *Task { return t.splice(0, "*/15") }

// EveryThirtyMinutes schedules the task to run every thirty minutes.
func (t *Task) EveryThirtyMinutes() *Task { return t.splice(0, "*/30") }

// Hourly schedules the task to run on the hour.
func (t *Task) Hourly() *Task { return t.splice(0, "0") }

// HourlyAt schedules the task to run at the given minute of every hour.
func (t *Task) HourlyAt(minute int) *Task {
	if minute < 0 || minute > 59 {
		t.errs = append(t.errs, fmt.Errorf("hourly minute %d out of range [0, 59]", minute))

		return t
	}

	return t.splice(0, strconv.Itoa(minute))
}

// EveryTwoHours schedules the task to run every two hours on the hour.
func (t *Task) EveryTwoHours() *Task { return t.splice(0, "0").splice(1, "*/2") }

// EveryThreeHours schedules the task to run every three hours on the hour.
func (t *Task) EveryThreeHours() *Task { return t.splice(0, "0").splice(1, "*/3") }

// EveryFourHours schedules the task to run every four hours on the hour.
func (t *Task) EveryFourHours() *Task { return t.splice(0, "0").splice(1, "*/4") }

// EverySixHours schedules the task to run every six hours on the hour.
func (t *Task) EverySixHours() *Task { return t.splice(0, "0").splice(1, "*/6") }

// Daily schedules the task to run once per day at 00:00 UTC.
func (t *Task) Daily() *Task { return t.splice(0, "0").splice(1, "0") }

// DailyAt schedules the task to run once per day at the given HH:MM UTC time.
func (t *Task) DailyAt(hhmm string) *Task { return t.At(hhmm) }

// At sets the HH:MM UTC time of day on the task's cron expression.
func (t *Task) At(hhmm string) *Task {
	hour, minute, err := parseTimeOfDay(hhmm)
	if err != nil {
		t.errs = append(t.errs, err)

		return t
	}

	return t.splice(0, strconv.Itoa(minute)).splice(1, strconv.Itoa(hour))
}

// TwiceDaily schedules the task to run at the two given UTC hours on the hour.
func (t *Task) TwiceDaily(first, second int) *Task {
	if first < 0 || first > 23 || second < 0 || second > 23 {
		t.errs = append(t.errs, fmt.Errorf("twice daily hours (%d, %d) out of range [0, 23]", first, second))

		return t
	}

	return t.splice(0, "0").splice(1, fmt.Sprintf("%d,%d", first, second))
}

// Weekly schedules the task to run on Sunday at 00:00 UTC.
func (t *Task) Weekly() *Task { return t.splice(0, "0").splice(1, "0").splice(4, "0") }

// WeeklyOn schedules the task to run on day at the given HH:MM UTC time.
func (t *Task) WeeklyOn(day time.Weekday, hhmm string) *Task {
	if day < time.Sunday || day > time.Saturday {
		t.errs = append(t.errs, fmt.Errorf("weekday %d out of range [0, 6]", day))

		return t
	}
	hour, minute, err := parseTimeOfDay(hhmm)
	if err != nil {
		t.errs = append(t.errs, err)

		return t
	}

	return t.splice(0, strconv.Itoa(minute)).splice(1, strconv.Itoa(hour)).splice(4, strconv.Itoa(int(day)))
}

// Monthly schedules the task to run on the first day of every month at 00:00 UTC.
func (t *Task) Monthly() *Task { return t.splice(0, "0").splice(1, "0").splice(2, "1") }

// MonthlyOn schedules the task to run on the given day of every month at the given HH:MM UTC time.
func (t *Task) MonthlyOn(day int, hhmm string) *Task {
	if day < 1 || day > 31 {
		t.errs = append(t.errs, fmt.Errorf("day of month %d out of range [1, 31]", day))

		return t
	}
	hour, minute, err := parseTimeOfDay(hhmm)
	if err != nil {
		t.errs = append(t.errs, err)

		return t
	}

	return t.splice(0, strconv.Itoa(minute)).splice(1, strconv.Itoa(hour)).splice(2, strconv.Itoa(day))
}

// Weekdays restricts the task to Monday through Friday.
func (t *Task) Weekdays() *Task { return t.splice(4, "1-5") }

// Weekends restricts the task to Saturday and Sunday.
func (t *Task) Weekends() *Task { return t.splice(4, "0,6") }

// Mondays restricts the task to Mondays.
func (t *Task) Mondays() *Task { return t.splice(4, "1") }

// Tuesdays restricts the task to Tuesdays.
func (t *Task) Tuesdays() *Task { return t.splice(4, "2") }

// Wednesdays restricts the task to Wednesdays.
func (t *Task) Wednesdays() *Task { return t.splice(4, "3") }

// Thursdays restricts the task to Thursdays.
func (t *Task) Thursdays() *Task { return t.splice(4, "4") }

// Fridays restricts the task to Fridays.
func (t *Task) Fridays() *Task { return t.splice(4, "5") }

// Saturdays restricts the task to Saturdays.
func (t *Task) Saturdays() *Task { return t.splice(4, "6") }

// Sundays restricts the task to Sundays.
func (t *Task) Sundays() *Task { return t.splice(4, "0") }

// Days restricts the task to the given weekdays.
func (t *Task) Days(days ...time.Weekday) *Task {
	if len(days) == 0 {
		t.errs = append(t.errs, errors.New("days list must not be empty"))

		return t
	}
	parts := make([]string, len(days))
	for i, day := range days {
		if day < time.Sunday || day > time.Saturday {
			t.errs = append(t.errs, fmt.Errorf("weekday %d out of range [0, 6]", day))

			return t
		}
		parts[i] = strconv.Itoa(int(day))
	}

	return t.splice(4, strings.Join(parts, ","))
}

func (t *Task) splice(pos int, value string) *Task {
	fields := strings.Fields(expandAlias(t.expression))
	if len(fields) != 5 {
		return t
	}
	fields[pos] = value
	t.expression = strings.Join(fields, " ")

	return t
}
