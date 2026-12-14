package operator

import (
	"cmp"
	"context"
	"flag"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/crd"
)

type about struct{ opts Options }

func (about) Name() string        { return "about" }
func (about) Description() string { return "Show the operator name, group and kinds" }

func (a about) Run(ctx context.Context, c *console.Console) error {
	if err := parseFlags("about", "about", c.Args, func(*flag.FlagSet) {}); err != nil {
		return err
	}
	need, kindsErr := webhooksOf(a.opts)
	rows := [][]string{
		{"Name", a.opts.Name},
		{"Group", a.opts.Group},
		{"Go", runtime.Version()},
		{"Metrics port", strconv.Itoa(metricsPort)},
		{"Health port", strconv.Itoa(healthPort)},
		{"Debug port", strconv.Itoa(debugPort) + ", 127.0.0.1 only"},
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

	var kinds [][]string
	if kindsErr == nil {
		kinds, kindsErr = kindRows()
	}
	if kindsErr != nil {
		c.NewLine()
		c.Warnf("cannot list the kinds: %v", kindsErr)

		return nil
	}
	if len(kinds) > 0 {
		c.NewLine()
		c.Table([]string{"Kind", "API version", "Short names", "Scope"}, kinds)
	}

	return nil
}

func kindRows() ([][]string, error) {
	defs, err := CustomResourceDefinitions(crd.ConversionService{})
	if err != nil {
		return nil, err
	}
	rows := make([][]string, len(defs))
	for i, def := range defs {
		versions := make([]string, len(def.Spec.Versions))
		for j, v := range def.Spec.Versions {
			versions[j] = def.Spec.Group + "/" + v.Name
		}
		rows[i] = []string{def.Spec.Names.Kind, strings.Join(versions, ", "), strings.Join(def.Spec.Names.ShortNames, ", "), string(def.Spec.Scope)}
	}

	return rows, nil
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
