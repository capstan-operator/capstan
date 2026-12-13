package operator

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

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
	subject := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "sessions", Namespace: "ns"}}
	one := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "one", Namespace: "ns", Labels: map[string]string{"l": "x"}}, Data: map[string][]byte{"k": []byte("value-from-get")}}
	two := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "two", Namespace: "ns", Labels: map[string]string{"l": "x"}}, Data: map[string][]byte{"k": []byte("value-from-list")}}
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
