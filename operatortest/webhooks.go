package operatortest

import (
	"context"
	"crypto/tls"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
)

func (c *Cluster) needsWebhookServer() bool {
	crds, err := operator.CustomResourceDefinitions(crd.ConversionService{})
	if err != nil {
		c.t.Fatalf("the CRDs: %v", err)
	}
	if slices.ContainsFunc(crds, func(def *apiextensionsv1.CustomResourceDefinition) bool { return def.Spec.Conversion != nil }) {
		return true
	}
	validating, mutating, err := operator.WebhookConfigurations(c.opts, "", "")
	if err != nil {
		c.t.Fatalf("the webhooks: %v", err)
	}

	return validating != nil || mutating != nil
}

func (c *Cluster) installWebhooks(env environment) {
	validating, mutating, err := operator.WebhookConfigurations(c.opts, "operator", "operator")
	if err != nil {
		c.t.Fatalf("the webhooks: %v", err)
	}
	base := "https://" + net.JoinHostPort(env.listener.Host, strconv.Itoa(env.listener.Port))
	direct := func(cc *admissionregistrationv1.WebhookClientConfig) {
		url := base + *cc.Service.Path
		cc.URL, cc.Service, cc.CABundle = &url, nil, env.caData
	}

	var created []client.Object
	if validating != nil {
		validating.Name += "-" + c.namespace
		for i := range validating.Webhooks {
			direct(&validating.Webhooks[i].ClientConfig)
		}
		created = append(created, validating)
	}
	if mutating != nil {
		mutating.Name += "-" + c.namespace
		for i := range mutating.Webhooks {
			direct(&mutating.Webhooks[i].ClientConfig)
		}
		created = append(created, mutating)
	}
	for _, obj := range created {
		if err := c.client.Create(c.t.Context(), obj); err != nil {
			c.t.Fatalf("install the webhooks %s: %v", obj.GetName(), err)
		}
		c.t.Cleanup(func() { _ = c.client.Delete(context.WithoutCancel(c.t.Context()), obj) })
	}
	c.waitWebhookListener(base)
}

func (c *Cluster) waitWebhookListener(base string) {
	address := strings.TrimPrefix(base, "https://")
	c.eventually("the webhook server to listen", func(context.Context) (bool, string) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", address, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			return false, err.Error()
		}
		_ = conn.Close()

		return true, ""
	})
}
