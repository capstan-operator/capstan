package operator

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func byOwner(cm *corev1.ConfigMap) []string { return []string{cm.Data["owner"]} }

func byName(cm *corev1.ConfigMap) []string { return []string{cm.Name} }

func secretByOwner(s *corev1.Secret) []string { return []string{string(s.Data["owner"])} }

func TestABadSelectorPanicsWithTheSelectorInTheMessage(t *testing.T) {
	defer func() {
		got, _ := recover().(string)
		if !strings.Contains(got, `"env in (prod"`) {
			t.Fatalf("panic = %q, want the selector named", got)
		}
	}()

	newRouter(&Config{}).Reconcile(configMaps).Matching("env in (prod")
}

func TestTwoControllersCanShareAnIndexWithTheSameFunction(t *testing.T) {
	c := newRouter(&Config{})
	c.Reconcile(configMaps).Index[corev1.ConfigMap]("owner", byOwner)
	c.Reconcile(secrets).Index[corev1.ConfigMap]("owner", byOwner)

	got, err := indexesOf(*c.bindings)

	if err != nil || len(got) != 1 {
		t.Fatalf("indexes = %d, err = %v, want one index and no error", len(got), err)
	}
}

func TestTwoFunctionsForOneIndexNameOnOneKindFailAtStartup(t *testing.T) {
	c := newRouter(&Config{})
	c.Reconcile(configMaps).Index[corev1.ConfigMap]("owner", byOwner)
	c.Reconcile(secrets).Index[corev1.ConfigMap]("owner", byName)

	_, err := indexesOf(*c.bindings)

	if err == nil || !strings.Contains(err.Error(), `"owner"`) || !strings.Contains(err.Error(), "ConfigMap") {
		t.Fatalf("err = %v, want it to name the index and the kind", err)
	}
}

func TestOneIndexNameOnTwoKindsIsFine(t *testing.T) {
	c := newRouter(&Config{})
	c.Reconcile(configMaps).Index[corev1.ConfigMap]("owner", byOwner).Index[corev1.Secret]("owner", secretByOwner)

	got, err := indexesOf(*c.bindings)

	if err != nil || len(got) != 2 {
		t.Fatalf("indexes = %d, err = %v, want two indexes and no error", len(got), err)
	}
}
