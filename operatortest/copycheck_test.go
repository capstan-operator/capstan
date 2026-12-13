package operatortest

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/capstan-operator/capstan"
)

type fields struct {
	Tags     []string
	Labels   map[string]string
	Size     resource.Quantity
	Since    metav1.Time
	Port     intstr.IntOrString
	Nested   *nested
	Children []nested
}

type nested struct {
	Name   string
	Values map[string][]int
}

type copied struct {
	operator.Resource
	Spec fields
}

func (c *copied) DeepCopyObject() runtime.Object { return operator.Copy(c) }

type shallow struct {
	operator.Resource
	Spec fields
}

func (s *shallow) DeepCopyObject() runtime.Object {
	c := *s

	return &c
}

type forgetful struct {
	operator.Resource
	Spec fields
}

func (f *forgetful) DeepCopyObject() runtime.Object {
	c := operator.Copy(f)
	c.Spec.Tags = nil

	return c
}

func TestACopyMadeWithOperatorCopyIsEqualAndIndependent(t *testing.T) {
	if err := copyProblem(&copied{}); err != nil {
		t.Fatal(err)
	}
}

func TestACopyThatSharesMemoryWithTheOriginalFails(t *testing.T) {
	err := copyProblem(&shallow{})

	if err == nil || !strings.Contains(err.Error(), "shares memory") {
		t.Fatalf("err = %v", err)
	}
}

func TestACopyThatLosesAFieldFails(t *testing.T) {
	err := copyProblem(&forgetful{})

	if err == nil || !strings.Contains(err.Error(), "not equal") {
		t.Fatalf("err = %v", err)
	}
}
