package versiontest_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	v1 "github.com/capstan-operator/capstan/operatortest/versiontest/widgets/v1"
	v2 "github.com/capstan-operator/capstan/operatortest/versiontest/widgets/v2"
)

func widgets(t testing.TB) *operatortest.Cluster {
	t.Helper()

	return operatortest.New(t, operator.Options{Name: "widgets", Group: "widget.example.com", Controllers: func(*operator.Router, *operator.Config) {}})
}

func widget(name string, modify ...func(*v1.Widget)) *v1.Widget {
	w := &v1.Widget{Spec: v1.WidgetSpec{Size: "10", Color: "blue"}}
	w.Name = name
	for _, m := range modify {
		m(w)
	}

	return w
}

func TestAV1WidgetIsReadBackAsV2WithItsSizeMovedIntoTheDimensions(t *testing.T) {
	cluster := widgets(t)

	cluster.Create(widget("w"))

	cluster.AssertThat[v2.Widget]("w", "the size in the dimensions", func(w *v2.Widget) bool {
		return w.Spec.Dimensions.Size == "10" && w.Spec.Color == "blue"
	})
}

func TestAWidgetWrittenAsV2IsReadBackAsV1(t *testing.T) {
	cluster := widgets(t)
	w := &v2.Widget{Spec: v2.WidgetSpec{Dimensions: v2.Dimensions{Size: "7"}}}
	w.Name = "w"

	cluster.Create(w)

	cluster.AssertThat[v1.Widget]("w", "the size", func(w *v1.Widget) bool { return w.Spec.Size == "7" })
}

func TestAFieldV1CannotHoldSurvivesAnUpdateMadeThroughV1(t *testing.T) {
	cluster := widgets(t)
	heavy := &v2.Widget{Spec: v2.WidgetSpec{Dimensions: v2.Dimensions{Size: "7"}, Weight: 40}}
	heavy.Name = "w"
	cluster.Create(heavy)

	cluster.Update[v1.Widget]("w", func(w *v1.Widget) { w.Spec.Color = "red" })

	cluster.AssertThat[v2.Widget]("w", "the weight, the size and the new color", func(w *v2.Widget) bool {
		return w.Spec.Weight == 40 && w.Spec.Dimensions.Size == "7" && w.Spec.Color == "red"
	})
}

func TestAFieldV1CannotHoldIsKeptInAnAnnotationOfTheV1Object(t *testing.T) {
	cluster := widgets(t)
	heavy := &v2.Widget{Spec: v2.WidgetSpec{Weight: 40}}
	heavy.Name = "w"
	cluster.Create(heavy)

	cluster.AssertThat[v1.Widget]("w", "the weight in the annotation", func(w *v1.Widget) bool {
		return strings.Contains(w.Annotations[operator.LostFieldsAnnotation(w)], `"spec.weight":40`)
	})
}

func TestTheNewestVersionIsTheStoredOne(t *testing.T) {
	cluster := widgets(t)
	cluster.Create(widget("w"))

	live := &unstructured.Unstructured{}
	live.SetAPIVersion("apiextensions.k8s.io/v1")
	live.SetKind("CustomResourceDefinition")
	if err := cluster.Client().Get(t.Context(), client.ObjectKey{Name: "widgets.widget.example.com"}, live); err != nil {
		t.Fatal(err)
	}

	stored, _, _ := unstructured.NestedStringSlice(live.Object, "status", "storedVersions")
	if !slices.Equal(stored, []string{"v2"}) {
		t.Fatalf("stored versions = %v", stored)
	}
}

func TestAWidgetSurvivesARoundTripThroughV2(t *testing.T) {
	operatortest.AssertRoundTrip[v2.Widget](t, widget("w"))
}

type recorder struct {
	testing.TB
	failures []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) { r.failures = append(r.failures, format) }

func TestARoundTripTestFailsForAFieldThatIsMovedInV2ButNotMovedBack(t *testing.T) {
	r := &recorder{TB: t}
	gadget := &v1.Gadget{Spec: v1.GadgetSpec{Count: 3, Label: "x"}}
	gadget.Name = "g"

	operatortest.AssertRoundTrip[v2.Gadget](r, gadget)

	if len(r.failures) != 1 || !strings.Contains(r.failures[0], "changed in a round trip") {
		t.Fatalf("failures = %v", r.failures)
	}
}

func TestMigrateStorageDropsTheOldVersionsFromTheStoredVersionsOfTheCRD(t *testing.T) {
	cluster := widgets(t)
	cluster.Create(widget("w"))
	live := &unstructured.Unstructured{}
	live.SetAPIVersion("apiextensions.k8s.io/v1")
	live.SetKind("CustomResourceDefinition")
	api := cluster.Client()
	if err := api.Get(t.Context(), client.ObjectKey{Name: "widgets.widget.example.com"}, live); err != nil {
		t.Fatal(err)
	}
	if err := unstructured.SetNestedStringSlice(live.Object, []string{"v1", "v2"}, "status", "storedVersions"); err != nil {
		t.Fatal(err)
	}
	if err := api.Status().Update(t.Context(), live); err != nil {
		t.Fatal(err)
	}

	cluster.Operator().Command("migrate").AssertSuccess()

	if err := api.Get(t.Context(), client.ObjectKey{Name: "widgets.widget.example.com"}, live); err != nil {
		t.Fatal(err)
	}
	stored, _, _ := unstructured.NestedStringSlice(live.Object, "status", "storedVersions")
	if !slices.Equal(stored, []string{"v2"}) {
		t.Fatalf("stored versions = %v", stored)
	}
}

func TestBuildWritesOneCRDWithBothVersionsAConversionWebhookAndTheRightsToInjectItsCA(t *testing.T) {
	t.Chdir(t.TempDir())

	widgets(t).Operator().Command("build", "--out=deploy", "--service=widgets-svc", "--namespace=widgets-system").AssertSuccess()

	crdFile, err := os.ReadFile("deploy/crds/widgets.widget.example.com.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"strategy: Webhook", "path: /convert", "name: widgets-svc", "namespace: widgets-system", "name: v1", "name: v2"} {
		if !strings.Contains(string(crdFile), want) {
			t.Errorf("the CRD lacks %q:\n%s", want, crdFile)
		}
	}
	if strings.Count(string(crdFile), "storage: true") != 1 {
		t.Errorf("exactly one version must be stored:\n%s", crdFile)
	}
	role, err := os.ReadFile("deploy/rbac/role.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"customresourcedefinitions", "widgets.widget.example.com", "name: widgets-webhooks"} {
		if !strings.Contains(string(role), want) {
			t.Errorf("the role lacks %q:\n%s", want, role)
		}
	}
}
