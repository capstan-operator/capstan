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

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
)

func (c *Cluster) needsWebhookServer() bool {
	crds, err := operator.CustomResourceDefinitions(c.opts, crd.ConversionService{})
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
	var probes []string
	if validating != nil {
		validating.Name += "-" + c.namespace
		for i := range validating.Webhooks {
			direct(&validating.Webhooks[i].ClientConfig)
		}
		validating.Webhooks = append(validating.Webhooks, validatingProbe(base, env.caData, "validating"))
		created = append(created, validating)
		probes = append(probes, "validating")
	}
	if mutating != nil {
		mutating.Name += "-" + c.namespace
		for i := range mutating.Webhooks {
			direct(&mutating.Webhooks[i].ClientConfig)
		}
		mutating.Webhooks = append(mutating.Webhooks, mutatingProbe(base, env.caData, "mutating"))
		created = append(created, mutating)
		probes = append(probes, "mutating")
	}
	for _, obj := range created {
		if err := c.client.Create(c.t.Context(), obj); err != nil {
			c.t.Fatalf("install the webhooks %s: %v", obj.GetName(), err)
		}
		c.t.Cleanup(func() { _ = c.client.Delete(context.WithoutCancel(c.t.Context()), obj) })
	}
	c.waitWebhookListener(base)
	for _, kind := range probes {
		c.waitWebhookRouted(kind)
	}
}

const probeWebhook = "probe.capstan.test"

const probeLabel = "capstan-webhook-probe"

func validatingProbe(base string, caData []byte, kind string) admissionregistrationv1.ValidatingWebhook {
	return admissionregistrationv1.ValidatingWebhook{
		Name:                    probeWebhook,
		ClientConfig:            probeClientConfig(base+"/probe/"+kind, caData),
		Rules:                   probeRules(),
		FailurePolicy:           new(admissionregistrationv1.Fail),
		ObjectSelector:          probeSelector(kind),
		SideEffects:             new(admissionregistrationv1.SideEffectClassNone),
		AdmissionReviewVersions: []string{"v1"},
	}
}

func mutatingProbe(base string, caData []byte, kind string) admissionregistrationv1.MutatingWebhook {
	return admissionregistrationv1.MutatingWebhook{
		Name:                    probeWebhook,
		ClientConfig:            probeClientConfig(base+"/probe/"+kind, caData),
		Rules:                   probeRules(),
		FailurePolicy:           new(admissionregistrationv1.Fail),
		ObjectSelector:          probeSelector(kind),
		SideEffects:             new(admissionregistrationv1.SideEffectClassNone),
		AdmissionReviewVersions: []string{"v1"},
	}
}

func probeClientConfig(url string, caData []byte) admissionregistrationv1.WebhookClientConfig {
	return admissionregistrationv1.WebhookClientConfig{URL: &url, CABundle: caData}
}

func probeRules() []admissionregistrationv1.RuleWithOperations {
	return []admissionregistrationv1.RuleWithOperations{{
		Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Create},
		APIGroups:  []string{""}, APIVersions: []string{"v1"}, Resources: []string{"configmaps"},
	}}
}

func probeSelector(kind string) *metav1.LabelSelector {
	return &metav1.LabelSelector{MatchLabels: map[string]string{probeLabel: kind}}
}

func (c *Cluster) waitWebhookRouted(kind string) {
	probe := &corev1.ConfigMap{
		GenerateName: "webhook-probe-",
		Namespace:    c.namespace,
		Labels:       map[string]string{probeLabel: kind}}
	c.eventually("the API server to call the "+kind+" webhooks", func(ctx context.Context) (bool, string) {
		err := c.client.Create(ctx, probe.DeepCopy(), client.DryRunAll)
		if err == nil {
			return false, "the API server admitted the probe without calling the webhook"
		}
		if strings.Contains(err.Error(), probeWebhook) && strings.Contains(err.Error(), "could not find the requested resource") {
			return true, ""
		}

		return false, err.Error()
	})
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
