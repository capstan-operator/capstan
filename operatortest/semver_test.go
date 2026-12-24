package operatortest_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	apischema "k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/schema"
)

type Release struct {
	operator.Resource

	Spec ReleaseSpec `json:"spec"`
}

func (r *Release) DeepCopyObject() runtime.Object { return operator.Copy(r) }

type ReleaseSpec struct {
	Version    string `json:"version,omitempty"`
	Kubernetes string `json:"kubernetes,omitempty"`
	K3s        string `json:"k3s,omitempty"`
	K0s        string `json:"k0s,omitempty"`
}

func (s *ReleaseSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Version, schema.Semver()),
		schema.Field(&s.Kubernetes, schema.Semver().RequireVPrefix().NoPrerelease().NoBuild()),
		schema.Field(&s.K3s, schema.Semver().RequireVPrefix().Prerelease(`k3s[0-9]+`).NoBuild()),
		schema.Field(&s.K0s, schema.Semver().RequireVPrefix().NoPrerelease().Build(`k0s\.[0-9]+`)),
	)
}

func TestTheAPIServerAdmitsTheVersionsASemverRuleAcceptsAndRefusesTheOthers(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources: []operator.Kind{operator.KindOf(apischema.GroupVersion{Group: "releases.example.com", Version: "v1"}, &Release{})},
		Name:      "releases",
		Group:     "releases.example.com",
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(func(*operator.Request, *Release) *operator.Result { return operator.Apply() })
		},
	})
	release := func(name string, spec ReleaseSpec) *Release {
		return &Release{Name: name, Spec: spec}
	}

	cluster.Create(release("valid", ReleaseSpec{Version: "v2.0.0-rc.1+b5", Kubernetes: "v1.30.2", K3s: "v1.30.2-k3s1", K0s: "v1.30.2+k0s.0"}))
	cluster.Create(release("bare", ReleaseSpec{Version: "1.30.2"}))

	cluster.AssertCreateRejected(release("lead-zero", ReleaseSpec{Version: "01.2.3"}), "version")
	cluster.AssertCreateRejected(release("short", ReleaseSpec{Version: "1.2"}), "version")
	cluster.AssertCreateRejected(release("long", ReleaseSpec{Version: "1.2.3.4"}), "version")
	cluster.AssertCreateRejected(release("empty-pre", ReleaseSpec{Version: "1.2.3-"}), "version")
	cluster.AssertCreateRejected(release("k8s-no-v", ReleaseSpec{Kubernetes: "1.30.2"}), "kubernetes")
	cluster.AssertCreateRejected(release("k8s-pre", ReleaseSpec{Kubernetes: "v1.30.2-rc.1"}), "kubernetes")
	cluster.AssertCreateRejected(release("k8s-build", ReleaseSpec{Kubernetes: "v1.30.2+b5"}), "kubernetes")
	cluster.AssertCreateRejected(release("k3s-plain", ReleaseSpec{K3s: "v1.30.2"}), "k3s")
	cluster.AssertCreateRejected(release("k3s-other", ReleaseSpec{K3s: "v1.30.2-rc.1"}), "k3s")
	cluster.AssertCreateRejected(release("k3s-build", ReleaseSpec{K3s: "v1.30.2-k3s1+b5"}), "k3s")
	cluster.AssertCreateRejected(release("k0s-plain", ReleaseSpec{K0s: "v1.30.2"}), "k0s")
	cluster.AssertCreateRejected(release("k0s-other", ReleaseSpec{K0s: "v1.30.2+foo"}), "k0s")
	cluster.AssertCreateRejected(release("k0s-pre", ReleaseSpec{K0s: "v1.30.2-rc.1+k0s.0"}), "k0s")
}
