package operatortest_test

import (
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func notesOf(owner, name string) *corev1.ConfigMap {
	return notes(name, map[string]string{"owner": owner})
}

func byOwner(cm *corev1.ConfigMap) []string { return []string{cm.Data["owner"]} }

func namesOf(cms []*corev1.ConfigMap) string {
	names := make([]string, len(cms))
	for i, cm := range cms {
		names[i] = cm.Name
	}
	slices.Sort(names)

	return strings.Join(names, ",")
}

func TestListByReturnsTheObjectsWhoseIndexHasTheValue(t *testing.T) {
	handler := func(r *operator.Request, s *fixture.Cache) *operator.Result {
		found, err := r.ListBy[corev1.ConfigMap]("owner", s.Name)
		if err != nil {
			return operator.Fail(err)
		}
		s.Status.Seen = namesOf(found)

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Index[corev1.ConfigMap]("owner", byOwner) })
	cluster.Create(notesOf("sessions", "a"))
	cluster.Create(notesOf("sessions", "b"))
	cluster.Create(notesOf("other", "c"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the two notes of sessions", func(s *fixture.Cache) bool { return s.Status.Seen == "a,b" })
}

func TestListByOfAnIndexThatWasNotDeclaredNamesTheIndexAndTheCallToAdd(t *testing.T) {
	handler := func(r *operator.Request, s *fixture.Cache) *operator.Result {
		_, err := r.ListBy[corev1.ConfigMap]("owner", s.Name)
		if err != nil {
			s.Status.Seen = err.Error()
		}

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.ConfigMap]() })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the error", func(s *fixture.Cache) bool {
		return strings.Contains(s.Status.Seen, `"owner"`) && strings.Contains(s.Status.Seen, `Index[ConfigMap]("owner", fn)`)
	})
}

func TestADeclaredIndexGivesTheOperatorRoleReadAccessToItsKind(t *testing.T) {
	opts := operator.Options{Resources: fixture.Resources, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result { return nil }).Index[corev1.ConfigMap]("owner", byOwner)
	}}

	rules, err := operator.Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range rules {
		if slices.Contains(r.Resources, "configmaps") && slices.Equal(r.Verbs, []string{"get", "list", "watch"}) {
			return
		}
	}
	t.Fatalf("no get, list, watch rule for configmaps in %v", rules)
}

func TestListByWorksInReconcileWithTheFunctionOfTheIndex(t *testing.T) {
	var found []*corev1.ConfigMap

	operatortest.Reconcile(t, func(r *operator.Request, s *fixture.Cache) *operator.Result {
		var err error
		found, err = r.ListBy[corev1.ConfigMap]("owner", s.Name)
		if err != nil {
			return operator.Fail(err)
		}

		return operator.Apply()
	}, cache(1), operatortest.WithObjects(notesOf("sessions", "a"), notesOf("other", "b")), operatortest.WithIndex("owner", byOwner))

	if namesOf(found) != "a" {
		t.Fatalf("found %q, want a", namesOf(found))
	}
}

func TestListByInReconcileFailsForAnIndexTheTestDidNotSet(t *testing.T) {
	var got error

	operatortest.Reconcile(t, func(r *operator.Request, s *fixture.Cache) *operator.Result {
		_, got = r.ListBy[corev1.ConfigMap]("owner", s.Name)

		return operator.Apply()
	}, cache(1))

	if got == nil || !strings.Contains(got.Error(), `"owner"`) {
		t.Fatalf("err = %v, want it to name the index", got)
	}
}

func TestAnObjectThatJoinsAnIndexValueReconcilesTheSubjectThatListedItWhenTheKindIsWatched(t *testing.T) {
	handler := func(r *operator.Request, s *fixture.Cache) *operator.Result {
		found, err := r.ListBy[corev1.ConfigMap]("owner", s.Name)
		if err != nil {
			return operator.Fail(err)
		}
		s.Status.Seen = namesOf(found)

		return operator.Apply()
	}
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(handler).Index[corev1.ConfigMap]("owner", byOwner).Watches[corev1.ConfigMap]()
	})
	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "no notes yet", func(s *fixture.Cache) bool { return s.Status.ObservedGeneration == s.Generation })

	cluster.Create(notesOf("sessions", "late"))

	cluster.AssertThat[fixture.Cache]("sessions", "the late note", func(s *fixture.Cache) bool { return s.Status.Seen == "late" })
}
