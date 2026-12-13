package operator

import (
	"cmp"
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"

	"github.com/capstan-operator/capstan/console"
)

type about struct{ opts Options }

func (about) Name() string        { return "about" }
func (about) Description() string { return "Show the operator name, group and versions" }

func (a about) Run(ctx context.Context, c *console.Console) error {
	need, err := webhooksOf(a.opts)
	if err != nil {
		return err
	}
	rows := [][]string{
		{"Name", a.opts.Name},
		{"Group", a.opts.Group},
		{"Go", runtime.Version()},
		{"Metrics port", strconv.Itoa(metricsPort)},
		{"Health port", strconv.Itoa(healthPort)},
		{"Probe paths", "/healthz, /readyz"},
	}
	if need.any() {
		rows = append(rows,
			[]string{"Webhook port", strconv.Itoa(webhookPort)},
			[]string{"Replicas", "2 or more"},
			[]string{"Webhook Service", cmp.Or(os.Getenv("WEBHOOK_SERVICE"), a.opts.Name) + ", set the env WEBHOOK_SERVICE when build uses --service"},
		)
	}
	if usesMembers(routerOf(a.opts)) {
		rows = append(rows, []string{"Members", listMembers(ctx, a.opts)})
	}
	if v, ok := frameworkVersion(); ok {
		rows = append(rows, []string{"Framework", v})
	}
	c.Table([]string{"Property", "Value"}, rows)

	return nil
}

func frameworkVersion() (string, bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, dep := range info.Deps {
		if dep.Path == "github.com/capstan-operator/capstan" && dep.Version != "" {
			return dep.Version, true
		}
	}

	return "", false
}
