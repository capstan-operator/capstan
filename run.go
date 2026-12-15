package operator

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

type run struct{ opts Options }

func (run) Name() string { return "run" }

func (run) Description() string { return "Run the controllers" }

func (r run) Run(ctx context.Context, c *console.Console) error { return runBuiltin(ctx, c, r) }

type runFlags struct {
	local   bool
	certDir string
	metrics int
	health  int
	webhook int
	debug   int
}

func (r run) command(ctx context.Context, _ *console.Console) *cobra.Command {
	var f runFlags
	cmd := &cobra.Command{
		Use:   "run",
		Short: r.Description(),
		Long: `Run the controllers until the process is stopped.
With --local, the operator runs on this machine against the current cluster and serves no port until a port flag is given.`,
		Example: `  capstan run
  capstan run --local --metrics-port=8080`,
		Args: noArgs,
	}
	f.define(cmd.Flags())
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		ctx, err := f.context(ctx, cmd)
		if err != nil {
			return err
		}
		cfg, err := clusterConfig()
		if err != nil {
			return err
		}

		return Serve(ctx, r.opts, cfg)
	}

	return cmd
}

func (f *runFlags) define(fs *pflag.FlagSet) {
	base := defaultPorts()
	fs.BoolVar(&f.local, "local", false, "run against the current cluster from this machine, serving no port unless a port flag is given")
	fs.StringVar(&f.certDir, webhookCertDirFlag, "", "folder of the certificate the webhook server serves, needs --local")
	fs.IntVar(&f.metrics, metricsFlag, base.metrics, "port of the metrics server, 0 turns it off")
	fs.IntVar(&f.health, healthFlag, base.health, "port of the health probes, 0 turns them off")
	fs.IntVar(&f.webhook, webhookFlag, base.webhook, "port of the webhook server, 0 turns it off")
	fs.IntVar(&f.debug, debugFlag, base.debug, "port of the explain endpoints on 127.0.0.1, 0 turns them off")
}

func runContext(ctx context.Context, args []string) (context.Context, error) {
	var f runFlags
	cmd := &cobra.Command{Use: "run", Args: noArgs}
	f.define(cmd.Flags())
	var got context.Context
	cmd.RunE = func(cmd *cobra.Command, _ []string) (err error) {
		got, err = f.context(ctx, cmd)

		return err
	}
	if err := executeUnder(cmd, args); err != nil {
		return ctx, err
	}

	return got, nil
}

func (f *runFlags) context(ctx context.Context, cmd *cobra.Command) (context.Context, error) {
	if f.local {
		ctx = Local(ctx)
	}
	served, given, err := f.ports(defaultPorts(), cmd)
	if err != nil {
		return ctx, err
	}
	if given {
		ctx = withPorts(ctx, served)
	}
	if f.certDir != "" {
		if !f.local {
			return ctx, diag.Usage(fmt.Sprintf("--%s needs --local", webhookCertDirFlag), usageOf(cmd))
		}
		port := served.webhook
		if !given {
			port = webhookPort
		}
		if port > 0 {
			ctx = WithWebhookListener(ctx, WebhookListener{Port: port, CertDir: f.certDir})
		}
	}

	return ctx, nil
}

const webhookCertDirFlag = "webhook-cert-dir"

func (f *runFlags) ports(base ports, cmd *cobra.Command) (ports, bool, error) {
	var given bool
	for _, set := range []struct {
		flag  string
		value int
		into  *int
	}{
		{metricsFlag, f.metrics, &base.metrics},
		{healthFlag, f.health, &base.health},
		{webhookFlag, f.webhook, &base.webhook},
		{debugFlag, f.debug, &base.debug},
	} {
		if !cmd.Flags().Changed(set.flag) {
			continue
		}
		if set.value < 0 || set.value > 65535 {
			return base, false, fmt.Errorf("--%s %d is not a port", set.flag, set.value)
		}
		*set.into = set.value
		given = true
	}

	return base, given, nil
}
