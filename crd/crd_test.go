package crd_test

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/crd/internal/fixture"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var group = schema.GroupVersion{Group: "cache.acme.io", Version: "v1"}

func TestTheCRDOfTheFixtureMatchesTheGoldenFile(t *testing.T) {
	matchesGolden(t, render(t, &fixture.Widget{}), "testdata/widget.golden.yaml")
}

func TestTheDocCommentsOfTheSourceBecomeDescriptions(t *testing.T) {
	docs := crd.ReadDocs(".", &fixture.Widget{})

	matchesGolden(t, render(t, &fixture.Widget{}, crd.WithDocs(docs)), "testdata/widget-docs.golden.yaml")
}

func TestWithoutSourceTheCRDHasNoDescriptions(t *testing.T) {
	docs := crd.ReadDocs(t.TempDir(), &fixture.Widget{})

	got := render(t, &fixture.Widget{}, crd.WithDocs(docs))

	if want := render(t, &fixture.Widget{}); string(got) != string(want) {
		t.Fatalf("CRD has descriptions without source:\n%s", got)
	}
}

func matchesGolden(t *testing.T, got []byte, golden string) {
	t.Helper()
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("CRD differs from %s, run with -update to see the diff:\n%s", golden, got)
	}
}

func TestATypeWithoutASchemaIsAnErrorNamingTheField(t *testing.T) {
	_, err := crd.For(group, &broken{})

	if err == nil || !strings.Contains(err.Error(), "Callback") {
		t.Fatalf("err = %v, want it to name the field Callback", err)
	}
}

func TestATypeWithoutAStatusFieldGetsNoStatusSubresource(t *testing.T) {
	out, err := crd.For(group, &plain{})
	if err != nil {
		t.Fatal(err)
	}

	if out.Spec.Versions[0].Subresources != nil {
		t.Fatalf("subresources = %+v, want none", out.Spec.Versions[0].Subresources)
	}
	if out.Name != "plains.cache.acme.io" {
		t.Fatalf("name = %q", out.Name)
	}
}

func render(t *testing.T, obj *fixture.Widget, with ...crd.Option) []byte {
	t.Helper()
	def, err := crd.For(group, obj, with...)
	if err != nil {
		t.Fatal(err)
	}
	data, err := crd.YAML(def)
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func columnNames(t *testing.T, obj runtime.Object) []string {
	t.Helper()
	def, err := crd.For(group, obj)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range def.Spec.Versions[0].AdditionalPrinterColumns {
		names = append(names, c.Name+":"+c.Type+":"+c.JSONPath)
	}

	return names
}

func TestAKindWithoutColumnsGetsReadyAndAge(t *testing.T) {
	got := columnNames(t, &defaulted{})

	want := []string{
		`Ready:string:.status.conditions[?(@.type=="Ready")].status`,
		"Age:date:.metadata.creationTimestamp",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("columns (-want +got):\n%s", diff)
	}
}

func TestAKindWithColumnsGetsExactlyItsList(t *testing.T) {
	got := columnNames(t, &stated{})

	want := []string{
		`Status:string:.status.conditions[?(@.type=="Ready")].reason`,
		`Detail:string:.status.conditions[?(@.type=="Ready")].message`,
		"Version:string:.spec.version",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("columns (-want +got):\n%s", diff)
	}
}

func TestReadyColumnAndAgeColumnFrameTheColumnsOfAKind(t *testing.T) {
	got := columnNames(t, &shelf{})

	want := []string{
		`Ready:string:.status.conditions[?(@.type=="Ready")].status`,
		"Endpoint:string:.status.endpoint",
		"Size:integer:.status.size",
		"Age:date:.metadata.creationTimestamp",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("columns (-want +got):\n%s", diff)
	}
}

func TestAKindWithoutConditionsGetsOnlyItsOwnColumns(t *testing.T) {
	got := columnNames(t, &bare{})

	if diff := cmp.Diff([]string{"Endpoint:string:.status.endpoint"}, got); diff != "" {
		t.Fatalf("columns (-want +got):\n%s", diff)
	}
}

type cell struct {
	Provider string   `json:"provider,omitempty"`
	CIDR     string   `json:"cidr,omitempty"`
	Regions  []string `json:"regions,omitempty"`
}

type gridSpec struct {
	Cells []cell `json:"cells"`
}

func (s *gridSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Cells, ruleschema.Required(), ruleschema.Min(1), ruleschema.Max(50)),
		ruleschema.Each(&s.Cells, func(c *cell) ruleschema.Rules {
			return ruleschema.For(c,
				ruleschema.Field(&c.Provider, ruleschema.In("aws", "google")),
				ruleschema.Field(&c.CIDR, ruleschema.Pattern(`^[0-9./]+$`)),
				ruleschema.CEL("has(self.provider) != has(self.cidr)", "Set either provider or cidr."),
			)
		}),
	)
}

type grid struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              gridSpec `json:"spec"`
}

func (grid) Scope() crd.Scope { return crd.Cluster }

func (g *grid) DeepCopyObject() runtime.Object { return g }

func TestEachWritesTheItemRulesIntoTheItemSchemaAndMinMaxBecomeItemCounts(t *testing.T) {
	def, err := crd.For(group, &grid{})
	if err != nil {
		t.Fatal(err)
	}

	cells := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["cells"]
	if cells.MinItems == nil || *cells.MinItems != 1 || cells.MaxItems == nil || *cells.MaxItems != 50 || cells.Minimum != nil {
		t.Fatalf("cells min/max = %v %v %v", cells.MinItems, cells.MaxItems, cells.Minimum)
	}
	item := cells.Items.Schema
	if len(item.Properties["provider"].Enum) != 2 || item.Properties["cidr"].Pattern != `^[0-9./]+$` {
		t.Fatalf("item properties = %+v", item.Properties)
	}
	if len(item.XValidations) != 1 || item.XValidations[0].Message != "Set either provider or cidr." {
		t.Fatalf("item validations = %+v", item.XValidations)
	}
}

func TestAKindWithAScopeMethodIsClusterScopedAndOthersAreNamespaced(t *testing.T) {
	cluster, err := crd.For(group, &grid{})
	if err != nil {
		t.Fatal(err)
	}
	namespaced, err := crd.For(group, &plain{})
	if err != nil {
		t.Fatal(err)
	}

	if cluster.Spec.Scope != crd.Cluster || namespaced.Spec.Scope != crd.Namespaced {
		t.Fatalf("scopes = %s, %s", cluster.Spec.Scope, namespaced.Spec.Scope)
	}
}

func TestAStructFieldWithoutOmitemptyIsOptionalAndAScalarOneIsRequired(t *testing.T) {
	out, err := crd.For(group, &untagged{})
	if err != nil {
		t.Fatal(err)
	}

	root := out.Spec.Versions[0].Schema.OpenAPIV3Schema
	if len(root.Required) != 0 {
		t.Fatalf("root required = %v, want none", root.Required)
	}
	if got := root.Properties["spec"].Required; len(got) != 1 || got[0] != "size" {
		t.Fatalf("spec required = %v, want [size]", got)
	}
}

type bucketQuota struct {
	MaxBytes int64   `json:"maxBytes,omitempty"`
	Unit     *string `json:"unit,omitempty"`
}

func (q *bucketQuota) Rules() ruleschema.Rules {
	return ruleschema.For(q,
		ruleschema.Field(&q.MaxBytes, ruleschema.Min(1)),
		ruleschema.Field(&q.Unit, ruleschema.Min(1), ruleschema.Max(8)),
		ruleschema.CEL("self.maxBytes > 0", "maxBytes must be positive"),
	)
}

func (*bucketQuota) Schema(s *apiextensionsv1.JSONSchemaProps) {
	s.Description = "custom quota schema"
}

type bucketSpec struct {
	Name  string       `json:"name"`
	Quota *bucketQuota `json:"quota,omitempty"`
}

func (s *bucketSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Name, ruleschema.Min(3), ruleschema.Max(63)),
	)
}

type bucket struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              bucketSpec `json:"spec"`
}

func (bucket) CRDAnnotations() map[string]string {
	return map[string]string{"helm.sh/resource-policy": "keep"}
}

func (b *bucket) DeepCopyObject() runtime.Object { return b }

func TestStringMinMaxNestedRulesSchemaHookAndAnnotations(t *testing.T) {
	def, err := crd.For(group, &bucket{})
	if err != nil {
		t.Fatal(err)
	}

	if got := def.Annotations["helm.sh/resource-policy"]; got != "keep" {
		t.Fatalf("annotations = %v", def.Annotations)
	}

	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]
	name := spec.Properties["name"]
	if name.MinLength == nil || *name.MinLength != 3 || name.MaxLength == nil || *name.MaxLength != 63 ||
		name.Minimum != nil || name.Maximum != nil {
		t.Fatalf("name constraints = %+v", name)
	}

	quota := spec.Properties["quota"]
	if quota.Description != "custom quota schema" {
		t.Fatalf("quota description = %q", quota.Description)
	}
	if quota.Properties["maxBytes"].Minimum == nil || *quota.Properties["maxBytes"].Minimum != 1 {
		t.Fatalf("quota.maxBytes = %+v", quota.Properties["maxBytes"])
	}
	unit := quota.Properties["unit"]
	if unit.MinLength == nil || *unit.MinLength != 1 || unit.MaxLength == nil || *unit.MaxLength != 8 {
		t.Fatalf("quota.unit = %+v", unit)
	}
	if len(quota.XValidations) != 1 || quota.XValidations[0].Message != "maxBytes must be positive" {
		t.Fatalf("quota validations = %+v", quota.XValidations)
	}
}

func nestedSchema(t *testing.T) apiextensionsv1.JSONSchemaProps {
	t.Helper()
	def, err := crd.For(group, &nested{})
	if err != nil {
		t.Fatal(err)
	}

	return *def.Spec.Versions[0].Schema.OpenAPIV3Schema
}

func TestAnObjectWhoseFieldHasADefaultDefaultsToTheObjectOfItsDefaults(t *testing.T) {
	spec := nestedSchema(t).Properties["spec"]

	storage := spec.Properties["storage"]
	if storage.Default == nil || string(storage.Default.Raw) != `{"size":"10Gi"}` {
		t.Fatalf("storage default = %v", storage.Default)
	}
	if spec.Default != nil {
		t.Fatalf("spec default = %s, want none because host is required", spec.Default.Raw)
	}
}

func TestTheDefaultOfAParentObjectHoldsTheDefaultsOfItsChildrenAtEveryDepth(t *testing.T) {
	def, err := crd.For(group, &deep{})
	if err != nil {
		t.Fatal(err)
	}

	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"]

	if got := string(spec.Default.Raw); got != `{"disk":{"size":"10Gi","tier":{"name":"gold"}},"replicas":1}` {
		t.Fatalf("spec default = %s", got)
	}
	if got := string(spec.Properties["disk"].Default.Raw); got != `{"size":"10Gi","tier":{"name":"gold"}}` {
		t.Fatalf("disk default = %s", got)
	}
}

func TestAnObjectWithARequiredFieldThatHasNoDefaultIsNotDefaulted(t *testing.T) {
	backup := nestedSchema(t).Properties["spec"].Properties["backup"]

	if backup.Default != nil || !slices.Contains(backup.Required, "target") {
		t.Fatalf("backup = %+v", backup)
	}
}

func TestAFieldWithADefaultIsNotRequired(t *testing.T) {
	spec := nestedSchema(t).Properties["spec"]

	if slices.Contains(spec.Required, "replicas") {
		t.Fatalf("required = %v", spec.Required)
	}
}

func TestADeprecatedFieldSaysSoFirstInItsDescription(t *testing.T) {
	old := nestedSchema(t).Properties["spec"].Properties["old"]

	if old.Description != "Deprecated: use spec.host" {
		t.Fatalf("description = %q", old.Description)
	}
}

func TestRequiredAndPatternLandOnTheField(t *testing.T) {
	spec := nestedSchema(t).Properties["spec"]

	if !slices.Contains(spec.Required, "host") || spec.Properties["host"].Pattern != `^[a-z.]+$` {
		t.Fatalf("required = %v, pattern = %q", spec.Required, spec.Properties["host"].Pattern)
	}
}

func TestSpecReplicasAndStatusReplicasTurnOnTheScaleSubresource(t *testing.T) {
	def, err := crd.For(group, &nested{})
	if err != nil {
		t.Fatal(err)
	}

	scale := def.Spec.Versions[0].Subresources.Scale
	if scale == nil || scale.SpecReplicasPath != ".spec.replicas" || scale.StatusReplicasPath != ".status.replicas" || *scale.LabelSelectorPath != ".status.selector" {
		t.Fatalf("scale = %+v", scale)
	}
}

func TestATypeWithoutStatusReplicasHasNoScaleSubresource(t *testing.T) {
	def, err := crd.For(group, &untagged{})
	if err != nil {
		t.Fatal(err)
	}

	if def.Spec.Versions[0].Subresources.Scale != nil {
		t.Fatalf("scale = %+v", def.Spec.Versions[0].Subresources.Scale)
	}
}

func TestAKindNamedSettingsIsItsOwnPlural(t *testing.T) {
	if got := crd.Resource("PostgresSettings"); got != "postgressettings" {
		t.Fatalf("resource = %q", got)
	}
}

func TestAVersionWithADeprecatedMethodIsMarkedDeprecatedWithItsWarning(t *testing.T) {
	def, err := crd.For(group, &aging{})
	if err != nil {
		t.Fatal(err)
	}

	v := def.Spec.Versions[0]
	if !v.Deprecated || v.DeprecationWarning == nil || *v.DeprecationWarning != "use v2" {
		t.Fatalf("version = %+v", v)
	}
}

func TestMergeStoresTheNewestVersionAndPutsItFirst(t *testing.T) {
	older, _ := crd.For(schema.GroupVersion{Group: group.Group, Version: "v1beta1"}, &nested{})
	newer, _ := crd.For(schema.GroupVersion{Group: group.Group, Version: "v2"}, &nested{})
	ga, _ := crd.For(schema.GroupVersion{Group: group.Group, Version: "v1"}, &nested{})

	merged, err := crd.Merge([]*apiextensionsv1.CustomResourceDefinition{older, newer, ga}, crd.ConversionService{Name: "svc", Namespace: "ns"})
	if err != nil {
		t.Fatal(err)
	}

	var order, stored []string
	for _, v := range merged[0].Spec.Versions {
		order = append(order, v.Name)
		if v.Storage {
			stored = append(stored, v.Name)
		}
	}
	conversion := merged[0].Spec.Conversion
	if len(merged) != 1 || !slices.Equal(order, []string{"v2", "v1", "v1beta1"}) || !slices.Equal(stored, []string{"v2"}) ||
		conversion.Strategy != apiextensionsv1.WebhookConverter || conversion.Webhook.ClientConfig.Service.Name != "svc" {
		t.Fatalf("order = %v, stored = %v, conversion = %+v", order, stored, conversion)
	}
}

func TestADefaultOnAnObjectWhoseChildrenHaveDefaultsTellsToDefaultTheChildren(t *testing.T) {
	_, err := crd.For(group, &explicitParent{})

	if err == nil || !strings.Contains(err.Error(), "disk") || !strings.Contains(err.Error(), "put the defaults on its fields") {
		t.Fatalf("err = %v, want it to name disk and say where the defaults go", err)
	}
}

type timerSpec struct {
	Every metav1.Duration `json:"every"`
	Name  string          `json:"name"`
}

type timer struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              timerSpec `json:"spec"`
}

func (t *timer) DeepCopyObject() runtime.Object { return t }

func TestDurationFieldsGetTheDurationFormatAndOtherStringsDoNot(t *testing.T) {
	def, err := crd.For(group, &timer{})
	if err != nil {
		t.Fatal(err)
	}

	spec := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties

	if spec["every"].Format != "duration" || spec["name"].Format != "" {
		t.Errorf("formats = %q, %q", spec["every"].Format, spec["name"].Format)
	}
}

type stdTimerSpec struct {
	Grace time.Duration `json:"grace"`
}

type stdTimer struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              stdTimerSpec `json:"spec"`
}

func (t *stdTimer) DeepCopyObject() runtime.Object { return t }

func TestAStdlibDurationFieldIsRejectedAndPointsToMetav1Duration(t *testing.T) {
	_, err := crd.For(group, &stdTimer{})

	if err == nil || !strings.Contains(err.Error(), "Grace") || !strings.Contains(err.Error(), "metav1.Duration") {
		t.Fatalf("err = %v", err)
	}
}

type disk struct {
	Size int    `json:"size"`
	Tier string `json:"tier"`
}

func (d *disk) Rules() ruleschema.Rules {
	return ruleschema.For(d,
		ruleschema.Field(&d.Size, ruleschema.Min(1), ruleschema.Max(100)),
		ruleschema.Field(&d.Tier, ruleschema.In("fast", "slow")),
	)
}

type volumeSpec struct {
	Disk disk `json:"disk"`
}

func (s *volumeSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Disk.Size, ruleschema.Immutable()),
		ruleschema.Field(&s.Disk.Tier, ruleschema.In("fast", "slow")),
	)
}

type volume struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              volumeSpec `json:"spec"`
}

func (g *volume) DeepCopyObject() runtime.Object { return g }

func TestAnOuterRuleOnANestedFieldKeepsTheMinMaxAndEnumOfTheInnerRules(t *testing.T) {
	def, err := crd.For(group, &volume{})
	if err != nil {
		t.Fatal(err)
	}

	d := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["disk"]
	size, tier := d.Properties["size"], d.Properties["tier"]
	if size.Minimum == nil || *size.Minimum != 1 || size.Maximum == nil || *size.Maximum != 100 {
		t.Fatalf("size min/max = %v %v", size.Minimum, size.Maximum)
	}
	if len(tier.Enum) != 2 {
		t.Fatalf("tier enum = %v", tier.Enum)
	}
}

type outerTierSpec struct {
	Disk disk `json:"disk"`
}

func (s *outerTierSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Disk.Tier, ruleschema.In("fast")))
}

type outerTier struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              outerTierSpec `json:"spec"`
}

func (g *outerTier) DeepCopyObject() runtime.Object { return g }

func TestAnOuterInReplacesTheEnumOfTheInnerRules(t *testing.T) {
	def, err := crd.For(group, &outerTier{})
	if err != nil {
		t.Fatal(err)
	}

	tier := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["disk"].Properties["tier"]

	if len(tier.Enum) != 1 || string(tier.Enum[0].Raw) != `"fast"` {
		t.Fatalf("tier enum = %v", tier.Enum)
	}
}

func TestAnOuterRequiredTwoLevelsDownLeavesNoDefaultThatMissesARequiredField(t *testing.T) {
	def, err := crd.For(group, &required3{})
	if err != nil {
		t.Fatal(err)
	}

	disk := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["disk"]
	tier := disk.Properties["tier"]

	if !slices.Contains(tier.Required, "code") || tier.Default != nil || disk.Default != nil {
		t.Fatalf("tier required = %v, tier default = %v, disk default = %v", tier.Required, tier.Default, disk.Default)
	}
}

func TestADefaultOnAnObjectWhoseGrandchildHasADefaultIsRefused(t *testing.T) {
	_, err := crd.For(group, &conflict3{})

	if err == nil || !strings.Contains(err.Error(), "has a default and its fields have defaults") {
		t.Fatalf("err = %v", err)
	}
}

func TestADurationEnumAndItsDefaultAreInTheSameForm(t *testing.T) {
	def, err := crd.For(group, &durationEnum{})
	if err != nil {
		t.Fatal(err)
	}

	every := def.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["every"]

	if len(every.Enum) != 2 || string(every.Enum[0].Raw) != `"1h0m0s"` || string(every.Enum[1].Raw) != `"2h0m0s"` || string(every.Default.Raw) != `"1h0m0s"` {
		t.Fatalf("enum = %s, default = %s", every.Enum, every.Default.Raw)
	}
}
