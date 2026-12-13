package operator

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/capstan-operator/capstan/internal/scope"
)

func TestAMemberReadIsNotTheSameReadAsTheHubRead(t *testing.T) {
	tracker := newReadTracker()
	subject := types.NamespacedName{Namespace: "caches", Name: "web"}
	run := tracker.begin(subject)
	run.in("eu-1").get(&corev1.ConfigMap{}, "caches", "settings")
	run.finish()
	changed := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "settings"}}

	if got := tracker.readersIn("eu-1", changed); len(got) != 1 || got[0].NamespacedName != subject {
		t.Fatalf("readers in eu-1 = %v", got)
	}
	if got := tracker.readersIn("us-1", changed); len(got) != 0 {
		t.Fatalf("readers in us-1 = %v", got)
	}
	if got := tracker.readersOf(changed); len(got) != 0 {
		t.Fatalf("readers in the hub = %v", got)
	}
}

func TestMemberReadsOfAKindNobodyDeclaredFailBeforeTheMemberIsAsked(t *testing.T) {
	r := &reconciler{binding: (&Binding{}).Members().ReadsInMembers[corev1.ConfigMap]()}
	resolve := func() (*member, error) { t.Fatal("the member was resolved"); return nil, nil }

	_, err := r.memberGetter("eu-1", nil, resolve)(t.Context(), &corev1.Secret{}, "db-password", "caches")

	if err == nil || err.Error() != "member eu-1: *v1.Secret is not declared on the controller, add ReadsInMembers or WatchesInMembers" {
		t.Fatalf("err = %v", err)
	}
}

func TestAMemberReaderOfARequestWithoutAClusterFailsEveryReadAndNamesTheMember(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}})

	_, err := r.Member("eu-1").Get[corev1.Secret]("db-password")

	if err == nil || !strings.HasPrefix(err.Error(), "member eu-1: ") {
		t.Fatalf("err = %v", err)
	}
	if r.Member("eu-1") != r.Member("eu-1") {
		t.Fatal("two calls gave two readers")
	}
}

type deadlineLogs struct{ left time.Duration }

func (d *deadlineLogs) Logs(ctx context.Context, _, _ string, _ LogOptions) (string, error) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return "", context.DeadlineExceeded
	}
	d.left = time.Until(deadline)

	return "", nil
}

func TestMemberLogsHaveATimeout(t *testing.T) {
	inner := &deadlineLogs{}

	if _, err := (boundedLogs{inner}).Logs(t.Context(), "caches", "web-0", LogOptions{}); err != nil {
		t.Fatal(err)
	}

	if inner.left <= 0 || inner.left > memberTimeout {
		t.Fatalf("time left = %v", inner.left)
	}
}

func TestReadsInMembersWithoutMembersAreRefused(t *testing.T) {
	b := (&Binding{}).ReadsInMembers[corev1.ConfigMap]()

	err := b.checkMemberReads("Cache")

	if err == nil || err.Error() != "Cache declares reads in members, add Members" {
		t.Fatalf("err = %v", err)
	}
	if err := b.Members().checkMemberReads("Cache"); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestAMemberLogOverrideSetAfterTheApplicationWasClonedDoesNotRaceWithTheOriginal(t *testing.T) {
	original := WithMemberLogs(t.Context(), "eu-1", &deadlineLogs{})
	cloned := WithHTTP(original, nil)
	app, _ := scope.Find[*application](original)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 1000 {
			WithMemberLogs(cloned, "us-1", &deadlineLogs{})
		}
	}()
	go func() {
		defer wg.Done()
		for range 1000 {
			app.memberLogReader("us-1")
		}
	}()
	wg.Wait()

	if app.memberLogReader("us-1") != nil {
		t.Fatal("the clone changed the original")
	}
}

func TestAMemberReadInAWebhookSaysItIsNotAvailableThere(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "caches", Name: "web"}})
	r.webhook = true

	_, err := r.Member("eu-1").Get[corev1.Secret]("db-password")

	if err == nil || !strings.Contains(err.Error(), "webhook") {
		t.Fatalf("err = %v", err)
	}
}
