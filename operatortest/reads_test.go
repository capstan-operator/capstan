package operatortest_test

import (
	"fmt"
	appsv1 "k8s.io/api/apps/v1"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

type runLog struct {
	mu   sync.Mutex
	runs map[string]int
}

func (l *runLog) count(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.runs[name]
}

func (l *runLog) add(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.runs == nil {
		l.runs = map[string]int{}
	}
	l.runs[name]++
}

func namedCache(name string) *fixture.Cache {
	return cache(1, func(s *fixture.Cache) { s.Name = name })
}

func secret(name, token string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name}, Data: map[string][]byte{"token": []byte(token)}}
}

func TestChangingASecretReconcilesOnlyTheSubjectThatReadIt(t *testing.T) {
	var log runLog
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		log.add(cache.Name)
		creds, err := r.Require[corev1.Secret]("creds-" + cache.Name)
		if err != nil {
			return operator.Fail(err)
		}
		cache.Status.Seen = string(creds.Data["token"])

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Watches[corev1.Secret]() })
	cluster.Create(secret("creds-alpha", "one"))
	cluster.Create(secret("creds-beta", "two"))
	cluster.Create(namedCache("alpha"))
	cluster.Create(namedCache("beta"))
	cluster.AssertThat[fixture.Cache]("alpha", "its token", func(s *fixture.Cache) bool { return s.Status.Seen == "one" })
	cluster.AssertThat[fixture.Cache]("beta", "its token", func(s *fixture.Cache) bool { return s.Status.Seen == "two" })
	time.Sleep(300 * time.Millisecond)
	betaRuns := log.count("beta")

	cluster.Update[corev1.Secret]("creds-alpha", func(s *corev1.Secret) { s.Data["token"] = []byte("changed") })

	cluster.AssertThat[fixture.Cache]("alpha", "the new token", func(s *fixture.Cache) bool { return s.Status.Seen == "changed" })
	time.Sleep(300 * time.Millisecond)
	if got := log.count("beta"); got != betaRuns {
		t.Fatalf("beta ran %d times, want %d: it did not read the changed secret", got, betaRuns)
	}
}

func TestChangingTheSecretThatAProviderConfigNamesReconcilesTheSubject(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		provider, err := r.Require[corev1.ConfigMap]("provider")
		if err != nil {
			return operator.Fail(err)
		}
		creds, err := r.Require[corev1.Secret](provider.Data["secret"])
		if err != nil {
			return operator.Fail(err)
		}
		cache.Status.Seen = string(creds.Data["token"])

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(handler).Watches[corev1.ConfigMap]().Watches[corev1.Secret]()
	})
	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "provider"}, Data: map[string]string{"secret": "first"}})
	cluster.Create(secret("first", "one"))
	cluster.Create(secret("second", "two"))
	cluster.Create(namedCache("sessions"))
	cluster.AssertThat[fixture.Cache]("sessions", "the first token", func(s *fixture.Cache) bool { return s.Status.Seen == "one" })

	cluster.Update[corev1.Secret]("first", func(s *corev1.Secret) { s.Data["token"] = []byte("rotated") })
	cluster.AssertThat[fixture.Cache]("sessions", "the rotated token", func(s *fixture.Cache) bool { return s.Status.Seen == "rotated" })

	cluster.Update[corev1.ConfigMap]("provider", func(cm *corev1.ConfigMap) { cm.Data["secret"] = "second" })
	cluster.AssertThat[fixture.Cache]("sessions", "the second token", func(s *fixture.Cache) bool { return s.Status.Seen == "two" })

	cluster.Update[corev1.Secret]("second", func(s *corev1.Secret) { s.Data["token"] = []byte("again") })
	cluster.AssertThat[fixture.Cache]("sessions", "the token of the new secret", func(s *fixture.Cache) bool { return s.Status.Seen == "again" })
}

func TestARunTriggeredByAnOwnedObjectSeesTheStatusTheLastRunWrote(t *testing.T) {
	const cacheCount = 20
	var mu sync.Mutex
	stale := map[string]int{}
	runs := map[string]int{}
	var cluster *operatortest.Cluster
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		mu.Lock()
		runs[cache.Name]++
		first := runs[cache.Name] == 1
		if !first && cache.Status.Seen == "" {
			stale[cache.Name]++
		}
		mu.Unlock()
		cache.Status.Seen = "written"
		if first {
			name := cache.Name
			go func() {
				for range 500 {
					got := cluster.Get[fixture.Cache](name)
					if got.Status.Seen == "written" {
						break
					}
					time.Sleep(time.Millisecond)
				}
				cluster.Update[appsv1.StatefulSet](name, func(s *appsv1.StatefulSet) { s.Annotations = map[string]string{"poke": "1"} })
			}()
		}

		return operator.Apply(&appsv1.StatefulSet{
			Spec: appsv1.StatefulSetSpec{
				ServiceName: cache.Name,
				Selector:    &metav1.LabelSelector{MatchLabels: operator.Labels(cache)},
				Template: corev1.PodTemplateSpec{
					Labels: operator.Labels(cache),
					Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "cache", Image: "registry.k8s.io/pause:3.10"}}},
				},
			},
		})
	}
	cluster = cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[appsv1.StatefulSet]() })

	for i := range cacheCount {
		cluster.Create(namedCache(fmt.Sprintf("cache-%d", i)))
	}
	for i := range cacheCount {
		cluster.AssertThat[fixture.Cache](fmt.Sprintf("cache-%d", i), "its status written", func(s *fixture.Cache) bool { return s.Status.Seen == "written" })
	}
	time.Sleep(500 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(stale) != 0 {
		t.Fatalf("runs that saw the status of before the last write: %v", stale)
	}
}
