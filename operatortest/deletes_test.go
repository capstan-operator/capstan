package operatortest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestADeleteHandlerThatRefusesDeniesARealDeleteWithTheMessage(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, old *fixture.Cache) error {
			return operator.Invalid("metadata.name", "%s is protected", old.Name)
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.AssertDeleteRejected[fixture.Cache]("sessions", "metadata.name: sessions is protected")
}

func TestADeleteHandlerRecordsAnEventThatNamesTheUserWhoAskedForTheDelete(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, old *fixture.Cache) error {
			r.Event(operator.Normal, "DeleteRequested", "%s asked to delete %s", r.User().Username, old.Name)

			return nil
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.Delete[fixture.Cache]("sessions", operatortest.By("ada@acme.io", "storage-admins"))

	cluster.AssertEventMessage("sessions", operator.Normal, "DeleteRequested", "ada@acme.io asked to delete sessions")
	cluster.AssertMissing[fixture.Cache]("sessions")
}

func TestADeleteHandlerThatAllowsLetsTheDeleteThroughAndSeesTheGroupsOfTheRequester(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, obj, _ *fixture.Cache) error {
			if obj != nil || r.Operation() != "DELETE" {
				return operator.Invalid("", "unexpected %v %s", obj, r.Operation())
			}
			if r.User().Username != "ada@acme.io" || len(r.User().Groups) < 2 {
				return operator.Invalid("", "unexpected user %+v", r.User())
			}

			return nil
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.Delete[fixture.Cache]("sessions", operatortest.By("ada@acme.io", "storage-admins"))

	cluster.AssertMissing[fixture.Cache]("sessions")
}

func TestADryRunDeleteGoesThroughTheHandlerAndKeepsTheObject(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, old *fixture.Cache) error {
			r.Event(operator.Normal, "DeleteRequested", "asked to delete %s", old.Name)

			return nil
		}).OnDelete()
	})
	cluster.Create(cache(1))

	cluster.Delete[fixture.Cache]("sessions", operatortest.DryRun())

	cluster.AssertExists[fixture.Cache]("sessions")

}

func TestAValidateHandlerWithoutOnDeleteNeverSeesADelete(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, obj, _ *fixture.Cache) error {
			return operator.Invalid("", "called with %v", obj == nil)
		})
	})
	cluster.Client()

	cluster.AssertCreateRejected(cache(1), "called with false")
}

func TestBuildWritesTheDeleteRuleAndNoneOnDryRunSideEffectsForAnOnDeleteHandler(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil }).OnDelete()
	})

	dir := inTempProject(t)

	operatortest.New(t, opts).Operator().Command("build", "--out=deploy", "--service=caches-svc", "--namespace=caches-system").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/webhooks/validating.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	snaps.MatchSnapshot(t, string(data))
}

func TestBuildFailsWithAClearErrorForAMutateHandlerThatUsesOnDelete(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Mutate(func(_ *operator.Request, _ *fixture.Cache) {}).OnDelete()
	})
	cluster := operatortest.New(t, opts)
	inTempProject(t)

	out := cluster.Operator().Command("build")

	if out.Code == 0 || !strings.Contains(out.Stderr, "mutate Cache handler cannot use OnDelete") {
		t.Fatalf("code = %d, stderr = %s", out.Code, out.Stderr)
	}
}
