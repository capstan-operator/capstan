package operator

import (
	"context"
	"flag"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

const runUsage = "run [--local] [--webhook-cert-dir=<dir>] [--metrics-port=8080] [--health-port=8081] [--webhook-port=9443] [--debug-port=8082]"

type run struct{ opts Options }

func (run) Name() string { return "run" }

func (run) Description() string {
	return "Run the controllers until the process is stopped, with --local no port is served until a port flag is given"
}

func (r run) Run(ctx context.Context, c *console.Console) error {
	ctx, err := runContext(ctx, c.Args)
	if err != nil {
		return err
	}
	cfg, err := clusterConfig()
	if err != nil {
		return err
	}

	return Serve(ctx, r.opts, cfg)
}

func runContext(ctx context.Context, args []string) (context.Context, error) {
	args, local := withoutLocal(args)
	args, certDir := withoutFlagValue(args, webhookCertDirFlag)
	if local {
		ctx = Local(ctx)
	}
	served, given, err := parseRunPorts(defaultPorts(), args)
	if err != nil {
		return ctx, err
	}
	if given {
		ctx = withPorts(ctx, served)
	}
	if certDir != "" {
		if !local {
			return ctx, diag.Usage(fmt.Sprintf("--%s needs --local", webhookCertDirFlag), runUsage)
		}
		port := served.webhook
		if !given {
			port = webhookPort
		}
		if port > 0 {
			ctx = WithWebhookListener(ctx, WebhookListener{Port: port, CertDir: certDir})
		}
	}

	return ctx, nil
}

const webhookCertDirFlag = "webhook-cert-dir"

func withoutFlagValue(args []string, name string) ([]string, string) {
	var value string
	rest := slices.DeleteFunc(slices.Clone(args), func(a string) bool {
		v, ok := strings.CutPrefix(a, "--"+name+"=")
		if ok {
			value = v
		}

		return ok
	})

	return rest, value
}

func withoutLocal(args []string) ([]string, bool) {
	rest := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--local" })

	return rest, len(rest) != len(args)
}

const unset = math.MinInt

func parseRunPorts(base ports, args []string) (ports, bool, error) {
	metrics, health, webhook, debug := unset, unset, unset, unset
	err := parseFlags("run", runUsage, args, func(fs *flag.FlagSet) {
		fs.IntVar(&metrics, metricsFlag, unset, "port of the metrics server, default 8080, 0 turns it off")
		fs.IntVar(&health, healthFlag, unset, "port of the health probes, default 8081, 0 turns them off")
		fs.IntVar(&webhook, webhookFlag, unset, "port of the webhook server, default 9443, 0 turns it off")
		fs.IntVar(&debug, debugFlag, unset, "port of the explain endpoints on 127.0.0.1, default 8082, 0 turns them off")
	})
	if err != nil {
		return base, false, err
	}
	if metrics == unset && health == unset && webhook == unset && debug == unset {
		return base, false, nil
	}
	for flag, port := range map[string]int{metricsFlag: metrics, healthFlag: health, webhookFlag: webhook, debugFlag: debug} {
		if port != unset && (port < 0 || port > 65535) {
			return base, false, fmt.Errorf("--%s %d is not a port", flag, port)
		}
	}
	for _, set := range []struct {
		value int
		into  *int
	}{{metrics, &base.metrics}, {health, &base.health}, {webhook, &base.webhook}, {debug, &base.debug}} {
		if set.value != unset {
			*set.into = set.value
		}
	}

	return base, true, nil
}
