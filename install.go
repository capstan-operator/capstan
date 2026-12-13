package operator

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/console"
)

const installUsage = "install [--print] [--webhook-url=<https://host:port> --webhook-cert-dir=<dir>] [--remove-webhooks] [--has-webhooks]"

type install struct{ opts Options }

func (install) Name() string { return "install" }

func (install) Description() string { return "Apply the CRDs to the current cluster" }

func (i install) Run(ctx context.Context, c *console.Console) error {
	var printOnly, remove, report bool
	var webhookURL, certDir string
	err := parseFlags("install", installUsage, c.Args, func(fs *flag.FlagSet) {
		fs.BoolVar(&printOnly, "print", false, "write the manifests to stdout instead of applying them")
		fs.StringVar(&webhookURL, "webhook-url", "", "reach the webhooks at this URL instead of the Service, for a process outside the cluster")
		fs.StringVar(&certDir, "webhook-cert-dir", "", "folder of the certificate that the process behind --webhook-url serves")
		fs.BoolVar(&remove, "remove-webhooks", false, "delete the webhook configurations and point the CRDs back at the Service")
		fs.BoolVar(&report, "has-webhooks", false, "print true or false for whether the operator has webhooks")
	})
	if err != nil {
		return err
	}
	if report {
		has, err := hasWebhooks(i.opts)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(c.Stdout(), has)

		return err
	}
	if (webhookURL == "") != (certDir == "") {
		return fmt.Errorf("--webhook-url and --webhook-cert-dir go together\nusage: %s", installUsage)
	}
	if webhookURL != "" && remove {
		return fmt.Errorf("--webhook-url and --remove-webhooks exclude each other\nusage: %s", installUsage)
	}
	if webhookURL != "" {
		return i.installLocalWebhooks(ctx, c, webhookURL, certDir, printOnly)
	}

	spec, err := manifestSpec(i.opts, deployment{})
	if err != nil {
		return err
	}
	data, err := spec.Install()
	if err != nil {
		return err
	}
	if printOnly {
		_, err = c.Stdout().Write(data)

		return err
	}

	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}

	if remove {
		if err := removeLocalWebhooks(ctx, cfg, i.opts); err != nil {
			return err
		}
	}

	return applyAll(ctx, c, cfg, i.opts.Name, data)
}

func (i install) installLocalWebhooks(ctx context.Context, c *console.Console, rawURL, certDir string, printOnly bool) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" {
		return fmt.Errorf("--webhook-url %q must look like https://host:port", rawURL)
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
	cfg, err := ctrl.GetConfig()
	if err != nil {
		return err
	}

	return applyAll(ctx, c, cfg, i.opts.Name, data)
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
		if err := cl.Patch(ctx, obj, client.Apply, client.FieldOwner(fieldManager), client.ForceOwnership); err != nil {
			return fmt.Errorf("apply %s %s: %w", obj.GetKind(), obj.GetName(), err)
		}
		c.Successf("applied %s %s", obj.GetKind(), obj.GetName())
	}
}
