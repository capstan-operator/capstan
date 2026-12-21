package operator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

type install struct{ opts Options }

func (install) Name() string { return "install" }

func (install) Description() string { return "Apply the CRDs to the current cluster" }

func (i install) Run(ctx context.Context, c *console.Console) error { return runBuiltin(ctx, c, i) }

func (i install) command(ctx context.Context, c *console.Console) *cobra.Command {
	var f installFlags
	cmd := &cobra.Command{
		Use:   "install",
		Short: i.Description(),
		Long:  "Apply the CRDs of the operator to the current cluster, or write them to stdout with --print.",
		Args:  noArgs,
	}
	fs := cmd.Flags()
	fs.BoolVar(&f.printOnly, "print", false, "write the manifests to stdout instead of applying them")
	fs.StringVar(&f.webhookURL, "webhook-url", "", "reach the webhooks at this URL instead of the Service, for a process outside the cluster")
	fs.StringVar(&f.certDir, "webhook-cert-dir", "", "folder of the certificate that the process behind --webhook-url serves")
	fs.BoolVar(&f.remove, "remove-webhooks", false, "delete the webhook configurations and point the CRDs back at the Service")
	fs.BoolVar(&f.report, "has-webhooks", false, "print true or false for whether the operator has webhooks")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return i.execute(ctx, c, f, usageOf(cmd))
	}

	return cmd
}

type installFlags struct {
	printOnly, remove, report bool
	webhookURL, certDir       string
}

func (i install) execute(ctx context.Context, c *console.Console, f installFlags, usage string) error {
	if f.report {
		has, err := hasWebhooks(i.opts)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(c.Stdout(), has)

		return err
	}
	if (f.webhookURL == "") != (f.certDir == "") {
		return diag.Usage("--webhook-url and --webhook-cert-dir go together", usage)
	}
	if f.webhookURL != "" && f.remove {
		return diag.Usage("--webhook-url and --remove-webhooks exclude each other", usage)
	}
	if f.webhookURL != "" {
		return i.installLocalWebhooks(ctx, c, f.webhookURL, f.certDir, f.printOnly)
	}

	spec, err := manifestSpec(i.opts, deployment{})
	if err != nil {
		return err
	}
	data, err := spec.Install()
	if err != nil {
		return err
	}
	if f.printOnly {
		_, err = c.Stdout().Write(data)

		return err
	}

	cfg, err := clusterConfig()
	if err != nil {
		return err
	}

	if f.remove {
		if err := removeLocalWebhooks(ctx, cfg, i.opts); err != nil {
			return err
		}
	}

	return applyAll(ctx, c, cfg, i.opts.Name, data)
}

func (i install) installLocalWebhooks(ctx context.Context, c *console.Console, rawURL, certDir string, printOnly bool) error {
	u, err := parseLocalWebhookURL(rawURL)
	if err != nil {
		return err
	}
	ca, err := ensureLocalCertificates(certDir, u.Hostname(), time.Now())
	if err != nil {
		return fmt.Errorf("the webhook certificate: %w", err)
	}
	data, err := localInstallData(i.opts, localWebhooks{url: rawURL, caCerts: ca})
	if err != nil {
		return err
	}
	if printOnly {
		_, err = c.Stdout().Write(data)

		return err
	}
	cfg, err := clusterConfig()
	if err != nil {
		return err
	}

	if err := applyAll(ctx, c, cfg, i.opts.Name, data); err != nil {
		return err
	}

	return removeStaleLocalWebhooks(ctx, cfg, i.opts)
}

func parseLocalWebhookURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("--webhook-url %q must look like https://host:port", rawURL)
	}

	return u, nil
}

func applyAll(ctx context.Context, c *console.Console, cfg *rest.Config, fieldManager string, data []byte) error {
	cl, err := client.New(cfg, client.Options{})
	if err != nil {
		return err
	}

	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	for {
		obj := &unstructured.Unstructured{}
		if err := decoder.Decode(&obj.Object); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if len(obj.Object) == 0 {
			continue
		}
		if err := cl.Patch(ctx, obj, serverSideApply, client.FieldOwner(fieldManager), client.ForceOwnership); err != nil {
			return fmt.Errorf("apply %s %s: %w", obj.GetKind(), obj.GetName(), err)
		}
		c.Successf("applied %s %s", obj.GetKind(), obj.GetName())
	}
}
