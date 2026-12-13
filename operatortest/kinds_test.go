package operatortest_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

var (
	configMapKind = schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	unknownKind   = schema.GroupVersionKind{Group: "nothing.example.com", Version: "v1", Kind: "Ghost"}
)

func settingsMap(name, value string) *corev1.ConfigMap {
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"tier": "web"}}, Data: map[string]string{"color": value}}
}

func readColor(r *operator.Request, s *fixture.Cache) *operator.Result {
	cm, err := r.GetKind(configMapKind, "theme")
	if err != nil {
		return operator.NotReady("ReadFailed", "%v", err)
	}
	if cm == nil {
		return operator.NotReady("ThemeMissing", "no theme")
	}
	color, _, _ := unstructured.NestedString(cm.Object, "data", "color")
	s.Status.Seen = color

	return operator.Apply().Ready("Read", "ok")
}

func countTagged(r *operator.Request, s *fixture.Cache) *operator.Result {
	items, err := r.ListKind(configMapKind, map[string]string{"tier": "web"})
	if err != nil {
		return operator.NotReady("ReadFailed", "%v", err)
	}
	s.Status.Seen = fmt.Sprint(len(items))

	return operator.Apply().Ready("Read", "ok")
}

func failureOf(s *fixture.Cache) string {
	ready := readyOf(s)
	if ready == nil || ready.Reason != "ReadFailed" {
		return ""
	}

	return ready.Message
}

func TestAKindDeclaredWithReadsKindIsReadFromTheCacheWithoutAGoType(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readColor).ReadsKind(configMapKind) })
	cluster.Create(settingsMap("theme", "teal"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the color of the config map", func(s *fixture.Cache) bool { return s.Status.Seen == "teal" })
}

func TestAKindListHonoursTheLabelSelector(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countTagged).ReadsKind(configMapKind) })
	cluster.Create(settingsMap("one", "a"))
	cluster.Create(settingsMap("two", "b"))
	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "plain"}})

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "two tagged config maps", func(s *fixture.Cache) bool { return s.Status.Seen == "2" })
}

func TestAKindDeclaredWithReadsAllKindsIsReadFromTheAPIServer(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readColor).ReadsAllKinds() })
	cluster.Create(settingsMap("theme", "navy"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the color of the config map", func(s *fixture.Cache) bool { return s.Status.Seen == "navy" })
}

func TestAKindListWithReadsAllKindsHonoursTheLabelSelector(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(countTagged).ReadsAllKinds() })
	cluster.Create(settingsMap("one", "a"))
	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "plain"}})

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "one tagged config map", func(s *fixture.Cache) bool { return s.Status.Seen == "1" })
}

func TestAMissingObjectOfADeclaredKindReadsAsNil(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readColor).ReadsKind(configMapKind) })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the missing theme", func(s *fixture.Cache) bool {
		ready := readyOf(s)

		return ready != nil && ready.Reason == "ThemeMissing"
	})
}

func TestAKindThatTheControllerDoesNotDeclareCannotBeRead(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readColor) })
	cluster.Create(settingsMap("theme", "teal"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the refusal", func(s *fixture.Cache) bool {
		return strings.Contains(failureOf(s), "is not declared on the controller")
	})
}

func TestAKindThatNoResourceServesFailsNamingTheKind(t *testing.T) {
	handler := func(r *operator.Request, s *fixture.Cache) *operator.Result {
		_, err := r.GetKind(unknownKind, "x")
		if err != nil {
			return operator.NotReady("ReadFailed", "%v", err)
		}

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).ReadsAllKinds() })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the unknown kind", func(s *fixture.Cache) bool {
		return strings.Contains(failureOf(s), "nothing.example.com/v1, Kind=Ghost is unknown to the cluster")
	})
}

func TestAChangeToAKindDeclaredWithWatchesKindReconcilesTheSubjectThatReadIt(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(readColor).WatchesKind(configMapKind) })
	cluster.Create(settingsMap("theme", "teal"))
	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "the first color", func(s *fixture.Cache) bool { return s.Status.Seen == "teal" })

	cluster.Update[corev1.ConfigMap]("theme", func(cm *corev1.ConfigMap) { cm.Data["color"] = "red" })

	cluster.AssertThat[fixture.Cache]("sessions", "the new color", func(s *fixture.Cache) bool { return s.Status.Seen == "red" })
}

func TestAChangeToAKindDeclaredWithReadsKindDoesNotReconcileTheSubject(t *testing.T) {
	var log runLog
	handler := func(r *operator.Request, s *fixture.Cache) *operator.Result {
		log.add(s.Name)

		return readColor(r, s)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).ReadsKind(configMapKind) })
	cluster.Create(settingsMap("theme", "teal"))
	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "the first color", func(s *fixture.Cache) bool { return s.Status.Seen == "teal" })
	time.Sleep(300 * time.Millisecond)
	runs := log.count("sessions")

	cluster.Update[corev1.ConfigMap]("theme", func(cm *corev1.ConfigMap) { cm.Data["color"] = "red" })

	time.Sleep(500 * time.Millisecond)
	if got := log.count("sessions"); got != runs {
		t.Fatalf("the subject ran %d times, want %d", got, runs)
	}
}

func TestAnUnstructuredObjectGivenToReadingIsSeenByGetKindAndListKind(t *testing.T) {
	cm := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "theme", "namespace": "cache-ns", "labels": map[string]any{"tier": "web"}},
		"data":     map[string]any{"color": "teal"},
	}}
	subject := cache(1)
	subject.Namespace = "cache-ns"
	request := operator.NewRequest(subject).Reading(cm)

	got, err := request.GetKind(configMapKind, "theme")
	items, listErr := request.ListKind(configMapKind, map[string]string{"tier": "web"})
	other, otherErr := request.ListKind(configMapKind, map[string]string{"tier": "db"})

	if err != nil || got == nil || got.GetName() != "theme" {
		t.Fatalf("GetKind = %v, %v", got, err)
	}
	if listErr != nil || len(items) != 1 || otherErr != nil || len(other) != 0 {
		t.Fatalf("ListKind = %d items (%v), other %d items (%v)", len(items), listErr, len(other), otherErr)
	}
}

func TestARequestWithNoReaderRefusesToReadAKind(t *testing.T) {
	request := operator.NewRequest(cache(1))

	_, err := request.GetKind(configMapKind, "theme")

	if err == nil || !strings.Contains(err.Error(), "no reader") {
		t.Fatalf("err = %v", err)
	}
}
