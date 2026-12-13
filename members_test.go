package operator

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestToWithoutMembersOnTheControllerFailsAndSaysSo(t *testing.T) {
	r := &reconciler{binding: &Binding{}}
	result := To("eu-1", &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "page"}})

	err := r.checkMembers(result)

	if err == nil || err.Error() != "Result.To needs Members() on the controller" {
		t.Fatalf("err = %v", err)
	}
}

func TestToWithAKindNotDeclaredWithOwnsInMembersFailsAndNamesTheKindAndTheMember(t *testing.T) {
	r := &reconciler{binding: (&Binding{}).Members().OwnsInMembers[corev1.Service]()}
	result := To("eu-1", &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "page"}})

	err := r.checkMembers(result)

	if err == nil || !strings.Contains(err.Error(), "member eu-1: *v1.ConfigMap is not declared on the controller, add OwnsInMembers") {
		t.Fatalf("err = %v", err)
	}
}
