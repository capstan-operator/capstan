package operator

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/capstan-operator/capstan/httpclient"
)

func vaultResponse(status int, body string) *httpclient.Response {
	u, _ := url.Parse("https://vault.example/v1/secret/db")

	return &httpclient.Response{Status: status, Body: []byte(body), URL: u}
}

func TestAStatusErrorReadsAsTheURLAndTheStatusWithoutTheBody(t *testing.T) {
	err := &httpclient.StatusError{Response: vaultResponse(403, `{"errors":["token s3cret-token is not allowed"]}`)}

	got := NotReady("SyncFailed", err).Readiness().Message

	want := "the request to https://vault.example/v1/secret/db returned 403 Forbidden"
	if got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestAStatusErrorInsideAWrappingErrorKeepsTheWrappingAndDropsTheBody(t *testing.T) {
	err := fmt.Errorf("sync the secret: %w", &httpclient.StatusError{Response: vaultResponse(500, "internal secret detail")})

	for name, got := range map[string]string{
		"NotReady":      NotReady("R", err).Readiness().Message,
		"format":        NotReady("R", "failed: %v", err).Readiness().Message,
		"ConditionErr":  NotReadyError("R", "%v", err).Error(),
		"WrappedNoText": (&ConditionError{err: err}).Error(),
	} {
		if strings.Contains(got, "internal secret detail") || !strings.Contains(got, "returned 500 Internal Server Error") {
			t.Fatalf("%s: message = %q", name, got)
		}
	}
}

func TestADecodeErrorReadsAsTheURLAndTheStatusWithoutTheBody(t *testing.T) {
	_, err := vaultResponse(200, "<html>token s3cret-token</html>").JSON[map[string]string]()

	got := NotReady("Bad", err).Readiness().Message

	if strings.Contains(got, "s3cret-token") || !strings.Contains(got, "https://vault.example/v1/secret/db") || !strings.Contains(got, "(200)") {
		t.Fatalf("message = %q", got)
	}
}

func TestAnErrorThatIsNotFromTheHTTPClientIsLeftAlone(t *testing.T) {
	if got := NotReady("R", errors.New("disk full")).Readiness().Message; got != "disk full" {
		t.Fatalf("message = %q", got)
	}
}

func TestTheRedactorReplacesLongValuesAndLeavesShortOnesAlone(t *testing.T) {
	red := &redactor{}
	red.add("abc", "hunter22", "hunter2233")

	got := red.apply("abc hunter22 hunter2233")

	if got != "abc [redacted] [redacted]" {
		t.Fatalf("got %q", got)
	}
}

func TestTheRedactorTakesTheDataAndTheStringDataOfASecretAndIgnoresOtherKinds(t *testing.T) {
	red := &redactor{}
	red.noteObjects(
		&corev1.Secret{Data: map[string][]byte{"a": []byte("from-data")}, StringData: map[string]string{"b": "from-string-data"}},
		&corev1.ConfigMap{Data: map[string]string{"c": "from-config-map"}},
	)

	got := red.apply("from-data from-string-data from-config-map")

	if got != "[redacted] [redacted] from-config-map" {
		t.Fatalf("got %q", got)
	}
}

func TestARedactedErrorHidesTheValueButStillMatchesTheOriginal(t *testing.T) {
	red := &redactor{}
	red.add("s3cret-token")
	cause := errors.New("login with s3cret-token failed")

	err := red.error(fmt.Errorf("sync: %w", cause))

	if strings.Contains(err.Error(), "s3cret-token") || !errors.Is(err, cause) {
		t.Fatalf("err = %q, is cause = %v", err, errors.Is(err, cause))
	}
}

func TestARequestRedactsWhatItReadsFromSecretsWithGetAndList(t *testing.T) {
	subject := &corev1.ConfigMap{Name: "sessions", Namespace: "ns"}
	one := &corev1.Secret{Name: "one", Namespace: "ns", Labels: map[string]string{"l": "x"}, Data: map[string][]byte{"k": []byte("value-from-get")}}
	two := &corev1.Secret{Name: "two", Namespace: "ns", Labels: map[string]string{"l": "x"}, Data: map[string][]byte{"k": []byte("value-from-list")}}
	r := NewRequest(subject).Reading(one, two)

	if _, err := r.Get[corev1.Secret]("one"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.List[corev1.Secret](map[string]string{"l": "x"}); err != nil {
		t.Fatal(err)
	}

	if got := r.redactor.apply("value-from-get value-from-list"); got != "[redacted] [redacted]" {
		t.Fatalf("got %q", got)
	}
}

func TestRedactNeedsTheRequestOfAReconcile(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic")
		}
	}()

	Redact(t.Context(), "value-without-request")
}

func TestJoinedHTTPClientErrorsAllDropTheirBodies(t *testing.T) {
	err := errors.Join(
		fmt.Errorf("first: %w", &httpclient.StatusError{Response: vaultResponse(403, "body-one")}),
		&httpclient.StatusError{Response: vaultResponse(500, "body-two")},
	)

	got := plain(err)

	if strings.Contains(got, "body-one") || strings.Contains(got, "body-two") {
		t.Fatalf("plain = %q", got)
	}
}

func TestARequestRedactsTheSecretsOfTheSubjectAndOfTheObjectsItOwns(t *testing.T) {
	subject := &corev1.Secret{Name: "creds", Namespace: "ns", UID: "u1", Data: map[string][]byte{"k": []byte("subject-value")}}
	owned := &corev1.Secret{Name: "child", Namespace: "ns", Data: map[string][]byte{"k": []byte("owned-value")}}
	owned.OwnerReferences = []metav1.OwnerReference{{UID: "u1", Controller: new(true)}}

	r := NewRequest(subject, owned)

	if got := r.redactor.apply("subject-value owned-value"); got != "[redacted] [redacted]" {
		t.Fatalf("got %q", got)
	}
}

func TestARefusedAdmissionDropsTheBodyOfAnHTTPClientErrorAndRedactsSecrets(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{Name: "sessions", Namespace: "ns"})
	Redact(r, "s3cret-token")
	h := &admissionHandler{group: &webhookGroup{}}
	err := errors.Join(
		&httpclient.StatusError{Response: vaultResponse(403, "vault body s3cret-token")},
		&httpclient.StatusError{Response: vaultResponse(500, "second body")},
	)

	resp := h.refuse(r, admission.Request{}, err)

	got := resp.Result.Message
	for _, c := range resp.Result.Details.Causes {
		got += " " + c.Message
	}
	if strings.Contains(got, "body") || strings.Contains(got, "s3cret-token") || !strings.Contains(got, "returned 403 Forbidden") {
		t.Fatalf("response = %q", got)
	}
}

func TestAnUpdateRefusalThatQuotesTheOldSecretValueIsRedacted(t *testing.T) {
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Validate(func(_ *Request, _, old *corev1.Secret) error {
		return Invalid("data.k", "%s cannot change", old.Data["k"])
	})
	h := &admissionHandler{
		group:  &webhookGroup{phase: validatingPhase, handlers: []*Webhook{w}},
		reader: &reconciler{binding: &Binding{}},
		budget: time.Second,
	}
	newRaw, _ := json.Marshal(&corev1.Secret{Name: "creds", Namespace: "ns", Data: map[string][]byte{"k": []byte("new-value")}})
	oldRaw, _ := json.Marshal(&corev1.Secret{Name: "creds", Namespace: "ns", Data: map[string][]byte{"k": []byte("old-value")}})
	req := admission.Request{
		Operation: admissionv1.Update}
	req.Object.Raw, req.OldObject.Raw = newRaw, oldRaw

	resp := h.Handle(t.Context(), req)

	got := resp.Result.Message
	for _, c := range resp.Result.Details.Causes {
		got += " " + c.Message
	}
	if resp.Allowed || strings.Contains(got, "old-value") || !strings.Contains(got, "[redacted]") {
		t.Fatalf("response = %q", got)
	}
}
