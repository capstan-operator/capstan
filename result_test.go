package operator

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestNotReadyWinsOverReadyInAnyCallOrder(t *testing.T) {
	results := map[string]*Result{
		"ready then not ready": Apply().Ready("Done", "ok").NotReady("Waiting", "not yet"),
		"not ready then ready": Apply().NotReady("Waiting", "not yet").Ready("Done", "ok"),
	}

	for name, result := range results {
		t.Run(name, func(t *testing.T) {
			got := result.Readiness()

			if got.Status != metav1.ConditionFalse || got.Reason != "Waiting" {
				t.Fatalf("readiness = %+v", got)
			}
		})
	}
}

func TestOnlyAnApplyThatIsReadyAndNotKeptPrunes(t *testing.T) {
	tests := map[string]struct {
		result *Result
		prunes bool
	}{
		"apply":                    {Apply(&corev1.Service{}), true},
		"apply with nothing":       {Apply(), true},
		"apply with a ready":       {Apply().Ready("Done", "ok"), true},
		"apply kept":               {Apply().Keep(), false},
		"apply not ready":          {Apply().NotReady("Waiting", "not yet"), false},
		"apply unknown":            {Apply().Unknown("Down", "no answer"), false},
		"not ready":                {NotReady("Waiting", "not yet"), false},
		"patch":                    {Patch(&corev1.Service{}), false},
		"apply then patch":         {Apply().Patch(&corev1.Service{}), true},
		"apply detached":           {ApplyDetached(&corev1.Secret{}), false},
		"delete":                   {Delete(&corev1.Secret{}), false},
		"requeue":                  {RequeueAfter(time.Minute), false},
		"fail with a plain error":  {Fail(errors.New("boom")), false},
		"fail with a condition":    {Fail(NotReadyError("Missing", "no secret")), false},
		"release":                  {Release(), false},
		"delete and release":       {Delete(&corev1.Secret{}).Release(), false},
		"fail with nothing to say": {Fail(nil), false},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := tt.result.Pruning(); got != tt.prunes {
				t.Fatalf("Pruning() = %v, want %v", got, tt.prunes)
			}
		})
	}
}

func TestNotReadyTakesAnErrorOrAFormat(t *testing.T) {
	fromError := NotReady("Unavailable", errors.New("backend down")).Readiness()
	fromFormat := NotReady("Unavailable", "%d of %d pods", 1, 3).Readiness()

	if fromError.Message != "backend down" || fromFormat.Message != "1 of 3 pods" {
		t.Fatalf("messages = %q and %q", fromError.Message, fromFormat.Message)
	}
}

func TestFailWritesTheConditionOfAnErrorThatCarriesOne(t *testing.T) {
	result := Fail(NotReadyError("SecretMissing", "Secret creds does not exist"))

	got := result.Readiness()
	if got == nil || got.Status != metav1.ConditionFalse || got.Reason != "SecretMissing" || result.Err() != nil {
		t.Fatalf("readiness = %+v, err = %v", got, result.Err())
	}
}

func TestFailRequeuesWithBackoffForAnyOtherError(t *testing.T) {
	boom := errors.New("boom")

	result := Fail(boom)

	if !errors.Is(result.Err(), boom) || result.Readiness() != nil {
		t.Fatalf("err = %v, readiness = %+v", result.Err(), result.Readiness())
	}
}

func everythingButNamespaces(obj runtime.Object) (bool, error) {
	_, clusterScoped := obj.(*corev1.Namespace)

	return !clusterScoped, nil
}

func sessions() *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "sessions", Namespace: "cache"}
}

func TestCompleteFillsTheNameTheNamespaceAndTheLabelsOfTheSubject(t *testing.T) {
	subject := sessions()
	service, secret := &corev1.Service{}, &corev1.Secret{}
	result := Apply(service)
	detached := ApplyDetached(secret)

	for _, r := range []*Result{result, detached} {
		if err := r.Complete(subject, everythingButNamespaces); err != nil {
			t.Fatal(err)
		}
	}

	for _, obj := range []client.Object{service, secret} {
		if obj.GetName() != "sessions" || obj.GetNamespace() != "cache" || !maps.Equal(obj.GetLabels(), Labels(subject)) {
			t.Errorf("%T = %s/%s %v", obj, obj.GetNamespace(), obj.GetName(), obj.GetLabels())
		}
	}
}

func TestCompleteKeepsWhatTheObjectAlreadyHas(t *testing.T) {
	service := &corev1.Service{Name: "db", Namespace: "other", Labels: map[string]string{"tier": "data"}}

	if err := Apply(service).Complete(sessions(), everythingButNamespaces); err != nil {
		t.Fatal(err)
	}

	if service.Name != "db" || service.Namespace != "other" || !maps.Equal(service.Labels, map[string]string{"tier": "data"}) {
		t.Fatalf("service = %s/%s %v", service.Namespace, service.Name, service.Labels)
	}
}

func TestCompleteGivesAPatchedAndADeletedObjectNoLabels(t *testing.T) {
	claim, secret := &corev1.PersistentVolumeClaim{}, &corev1.Secret{}

	if err := Patch(claim).Complete(sessions(), everythingButNamespaces); err != nil {
		t.Fatal(err)
	}
	if err := Delete(secret).Complete(sessions(), everythingButNamespaces); err != nil {
		t.Fatal(err)
	}

	if len(claim.Labels) != 0 || len(secret.Labels) != 0 || claim.Namespace != "cache" || secret.Namespace != "cache" {
		t.Fatalf("claim = %v, secret = %v", claim.ObjectMeta, secret.ObjectMeta)
	}
}

func TestCompleteLeavesAClusterScopedObjectWithoutANamespace(t *testing.T) {
	namespace := &corev1.Namespace{}

	if err := Apply(namespace).Complete(sessions(), everythingButNamespaces); err != nil {
		t.Fatal(err)
	}

	if namespace.Namespace != "" || namespace.Name != "sessions" {
		t.Fatalf("namespace = %v", namespace.ObjectMeta)
	}
}

func TestCompleteRefusesANamespacedObjectWithoutANamespaceUnderAClusterScopedSubject(t *testing.T) {
	subject := &corev1.Namespace{Name: "tenant"}
	err := Apply(&corev1.ResourceQuota{Name: "quota"}).Complete(subject, everythingButNamespaces)

	if err == nil || !strings.Contains(err.Error(), "needs a namespace") {
		t.Fatalf("err = %v", err)
	}
}

func TestCompleteAcceptsANamespacedObjectWithItsOwnNamespaceUnderAClusterScopedSubject(t *testing.T) {
	subject := &corev1.Namespace{Name: "tenant"}
	quota := &corev1.ResourceQuota{Name: "quota", Namespace: "tenant"}

	if err := Apply(quota, &corev1.Namespace{Name: "tenant-data"}).Complete(subject, everythingButNamespaces); err != nil {
		t.Fatal(err)
	}
}

func TestNotReadyRetriesWithBackoffOnlyWhenGivenAnError(t *testing.T) {
	cases := map[string]struct {
		result *Result
		retry  bool
	}{
		"error":                  {NotReady("Down", errors.New("backend down")), true},
		"format":                 {NotReady("Down", "backend %s", "down"), false},
		"error then format":      {NotReady("Down", errors.New("x")).NotReady("Down", "y"), false},
		"wrong argument type":    {NotReady("Down", 42), true},
		"error then unknown":     {NotReady("Down", errors.New("x")).Unknown("Down", "y"), false},
		"method form with error": {Apply().NotReady("Down", errors.New("x")), true},
	}
	for name, c := range cases {
		if c.result.retry != c.retry {
			t.Errorf("%s: retry = %v, want %v", name, c.result.retry, c.retry)
		}
	}
}

func TestNotReadyWithAnErrorRetriesWithBackoffAndAFormatWaitsForAWatch(t *testing.T) {
	r := &reconciler{binding: &Binding{}}
	req := reconcile.Request{}

	fromError := r.next(req, NotReady("Down", errors.New("backend down")), nil)
	fromFormat := r.next(req, NotReady("Down", "%d pods", 1), nil)

	if fromError.RequeueAfter <= 0 || fromFormat.RequeueAfter != 0 {
		t.Fatalf("error requeues after %v, format after %v", fromError.RequeueAfter, fromFormat.RequeueAfter)
	}
}

func TestRequeueAfterOverridesTheRetryOfNotReady(t *testing.T) {
	r := &reconciler{binding: &Binding{}}
	req := reconcile.Request{}

	withError := r.next(req, NotReady("Down", errors.New("x")).RequeueAfter(time.Minute), nil)
	withFormat := r.next(req, NotReady("Down", "x").RequeueAfter(time.Minute), nil)

	if withError.RequeueAfter != time.Minute || withFormat.RequeueAfter != time.Minute {
		t.Fatalf("requeue after %v and %v, want a minute", withError.RequeueAfter, withFormat.RequeueAfter)
	}
}

func TestNotReadyWithAnArgumentThatIsNeitherAnErrorNorAFormatIsReported(t *testing.T) {
	result := NotReady("Down", 42)

	want := `NotReady("Down", int) takes an error or a format string`
	if got := result.Misuse(); got != want {
		t.Fatalf("Misuse() = %q, want %q", got, want)
	}
	if got := result.Readiness(); got.Status != metav1.ConditionFalse || got.Reason != "Down" {
		t.Fatalf("readiness = %+v", got)
	}
}

func TestNotReadyWithAnErrorAndArgsReportsTheIgnoredArgs(t *testing.T) {
	result := NotReady("Down", errors.New("x"), 1)

	if result.Misuse() == "" || result.Readiness().Message != "x" {
		t.Fatalf("misuse = %q, readiness = %+v", result.Misuse(), result.Readiness())
	}
}

func TestEveryGetterOfANilResultReturnsAZeroValue(t *testing.T) {
	var r *Result

	if r.Applied() != nil || r.Detached() != nil || r.Patched() != nil || r.Deleted() != nil || r.AppliedTo("eu-1") != nil {
		t.Fatal("an object getter returned objects")
	}
	if r.Misuse() != "" || r.Readiness() != nil || r.Pruning() || r.Err() != nil || r.Released() || r.Requeue() != 0 || r.Events() != nil {
		t.Fatal("a getter returned a non-zero value")
	}
}

func TestCompleteToUsesTheScopeFunctionOfTheMemberAndCompleteNeverCallsItForToObjects(t *testing.T) {
	subject := sessions()
	svc := &corev1.Service{}
	r := To("eu-1", svc)
	primaryCalls := 0
	primary := func(obj runtime.Object) (bool, error) {
		if _, ok := obj.(*corev1.Service); ok {
			primaryCalls++

			return false, errors.New("kind unknown to the primary cluster")
		}

		return everythingButNamespaces(obj)
	}

	if err := r.Complete(subject, primary); err != nil {
		t.Fatal(err)
	}
	if primaryCalls != 0 || svc.Name != "" {
		t.Fatalf("Complete touched the To object: scope calls = %d, name = %q", primaryCalls, svc.Name)
	}
	if err := r.CompleteTo("eu-1", subject, true, primary); err == nil {
		t.Fatal("CompleteTo ignored the scope error of the member")
	}
	if err := r.CompleteTo("eu-1", subject, true, everythingButNamespaces); err != nil {
		t.Fatal(err)
	}
	if svc.Name != subject.Name || svc.Namespace != subject.Namespace || len(svc.Labels) == 0 {
		t.Fatalf("name = %q, namespace = %q, labels = %v", svc.Name, svc.Namespace, svc.Labels)
	}
}

func TestACleanRequeueAfterResetsTheBackoffOfTheSubject(t *testing.T) {
	r := &reconciler{binding: &Binding{}}
	req := reconcile.Request{}
	r.limiter().When(req)
	r.limiter().When(req)

	r.next(req, RequeueAfter(time.Minute), nil)

	if n := r.limiter().NumRequeues(req); n != 0 {
		t.Fatalf("requeues = %d, want 0 after a clean RequeueAfter", n)
	}
}

func TestARequeueAfterWithANotReadyOverrideKeepsTheBackoffOfTheSubject(t *testing.T) {
	r := &reconciler{binding: &Binding{}}
	req := reconcile.Request{}
	r.limiter().When(req)

	r.next(req, NotReady("Down", "x").RequeueAfter(time.Minute), nil)

	if n := r.limiter().NumRequeues(req); n != 1 {
		t.Fatalf("requeues = %d, want 1 kept", n)
	}
}
