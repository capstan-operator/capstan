package operatortest

import (
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestTheApprovalAnnotationIsSetOnlyForProtectedGroups(t *testing.T) {
	cases := map[string]bool{
		"gateway.networking.k8s.io": true,
		"k8s.io":                    true,
		"kubernetes.io":             true,
		"foo.kubernetes.io":         true,
		"gadgets.example.org":       false,
		"notk8s.io":                 false,
		"k8s.io.example.org":        false,
	}
	for group, protected := range cases {
		t.Run(group, func(t *testing.T) {
			if got := protectedGroup(group); got != protected {
				t.Fatalf("protectedGroup(%q) = %v, want %v", group, got, protected)
			}
		})
	}
}

func TestRequiredDefinitionsAnnotateAKindOfAProtectedGroupAndNoOther(t *testing.T) {
	defs, err := requiredDefinitions(operator.Options{Requires: append(fixture.RequiredRoutes, fixture.Required...)}.RequiredTypes())
	if err != nil {
		t.Fatal(err)
	}

	for _, def := range defs {
		_, has := def.Annotations[approvedAnnotation]
		if want := def.Spec.Group == fixture.RouteGroupVersion.Group; has != want {
			t.Errorf("%s: annotation present = %v, want %v", def.Name, has, want)
		}
	}
	if len(defs) != 2 {
		t.Fatalf("%d definitions, want 2", len(defs))
	}
}
