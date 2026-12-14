package operator

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/internal/ui"
	"github.com/capstan-operator/capstan/schedule"
)

type scheduleList struct{ opts Options }

func (scheduleList) Name() string        { return "schedule:list" }
func (scheduleList) Description() string { return "List the scheduled tasks and their next run time" }

func (s scheduleList) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, s)
}

func (s scheduleList) command(ctx context.Context, c *console.Console) *cobra.Command {
	return withoutFlags(ctx, c, s, s.execute)
}

func (s scheduleList) execute(ctx context.Context, c *console.Console) error {
	if s.opts.Schedule == nil {
		c.Info("no scheduled tasks registered")

		return nil
	}

	ctx, err := Boot(ctx, s.opts)
	if err != nil {
		return fmt.Errorf("cannot start: %w", err)
	}

	sched := schedule.New()
	s.opts.Schedule(ctx, sched)

	items, err := sched.List(date.Now(ctx))
	if err != nil {
		return fmt.Errorf("list scheduled tasks: %w", err)
	}
	if len(items) == 0 {
		c.Info("no scheduled tasks registered")

		return nil
	}

	rows := make([][]string, len(items))
	for i, item := range items {
		next := "never"
		if !item.Next.IsZero() {
			next = item.Next.UTC().Format(time.RFC3339)
		}
		overlap := "no"
		if item.WithoutOverlapping {
			overlap = "yes"
		}
		rows[i] = []string{item.Name, item.Expression, next, overlap}
	}
	ui.Table(c, []string{"Task", "Expression", "Next Run", "Without overlap"}, rows)

	return nil
}
