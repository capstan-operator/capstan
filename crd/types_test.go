package crd_test

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan/crd"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

type broken struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              struct {
		Callback func() `json:"callback,omitempty"`
	} `json:"spec,omitempty"`
}

func (o *broken) DeepCopyObject() runtime.Object { return o }

type plain struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
}

func (o *plain) DeepCopyObject() runtime.Object { return o }

type shelf struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Status            struct {
		Endpoint   string             `json:"endpoint,omitempty"`
		Conditions []metav1.Condition `json:"conditions,omitempty"`
	} `json:"status,omitempty"`
}

func (o *shelf) DeepCopyObject() runtime.Object { return o }

func (shelf) Columns() []crd.Column {
	return []crd.Column{crd.ReadyColumn(), {Name: "Endpoint", JSONPath: ".status.endpoint"}, {Name: "Size", Type: "integer", JSONPath: ".status.size"}, crd.AgeColumn()}
}

type bare struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Status            struct {
		Endpoint string `json:"endpoint,omitempty"`
	} `json:"status,omitempty"`
}

func (o *bare) DeepCopyObject() runtime.Object { return o }

func (bare) Columns() []crd.Column {
	return []crd.Column{{Name: "Endpoint", JSONPath: ".status.endpoint"}}
}

type untagged struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              struct {
		Size int32 `json:"size"`
	} `json:"spec,omitempty"`
	Status struct {
		Phase string `json:"phase,omitempty"`
	} `json:"status,omitempty"`
}

func (o *untagged) DeepCopyObject() runtime.Object { return o }

type nested struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              nestedSpec `json:"spec"`
	Status            struct {
		Replicas int32 `json:"replicas,omitempty"`
	} `json:"status,omitempty"`
}

func (o *nested) DeepCopyObject() runtime.Object { return o }

type nestedSpec struct {
	Replicas int32       `json:"replicas"`
	Storage  *nestedDisk `json:"storage,omitempty"`
	Backup   nestedBack  `json:"backup"`
	Old      string      `json:"old,omitempty"`
	Host     string      `json:"host,omitempty"`
}

type nestedDisk struct {
	Size string `json:"size,omitempty"`
}

type nestedBack struct {
	Target string `json:"target"`
	Hour   int32  `json:"hour,omitempty"`
}

func (s *nestedSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s,
		ruleschema.Field(&s.Replicas, ruleschema.Default(1)),
		ruleschema.Field(&s.Old, ruleschema.Deprecated("use spec.host")),
		ruleschema.Field(&s.Host, ruleschema.Required(), ruleschema.Pattern(`^[a-z.]+$`)),
	)
}

func (s *nestedDisk) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Size, ruleschema.Default("10Gi")))
}

func (s *nestedBack) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Hour, ruleschema.Default(3)))
}

type deep struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              deepSpec `json:"spec"`
}

func (o *deep) DeepCopyObject() runtime.Object { return o }

type deepSpec struct {
	Replicas int32    `json:"replicas,omitempty"`
	Disk     deepDisk `json:"disk,omitzero"`
}

type deepDisk struct {
	Size string   `json:"size,omitempty"`
	Tier deepTier `json:"tier,omitzero"`
	Note string   `json:"note,omitempty"`
}

type deepTier struct {
	Name string `json:"name,omitempty"`
}

func (s *deepSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Replicas, ruleschema.Default(1)))
}

func (s *deepDisk) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Size, ruleschema.Default("10Gi")))
}

func (s *deepTier) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Name, ruleschema.Default("gold")))
}

type aging struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
}

func (o *aging) DeepCopyObject() runtime.Object { return o }

func (aging) Deprecated() string { return "use v2" }

type explicitParent struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              explicitParentSpec `json:"spec"`
}

func (o *explicitParent) DeepCopyObject() runtime.Object { return o }

type explicitParentSpec struct {
	Disk nestedDisk `json:"disk"`
}

func (s *explicitParentSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Disk, ruleschema.Default(map[string]any{})))
}

type defaulted struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Status            struct {
		Conditions []metav1.Condition `json:"conditions,omitempty"`
	} `json:"status,omitempty"`
}

func (o *defaulted) DeepCopyObject() runtime.Object { return o }

type stated struct {
	defaulted
}

func (o *stated) DeepCopyObject() runtime.Object { return o }

func (stated) Columns() []crd.Column {
	return []crd.Column{crd.ReadyReason("Status"), crd.ReadyMessage("Detail"), {Name: "Version", JSONPath: ".spec.version"}}
}

type required3 struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              required3Spec `json:"spec"`
}

func (o *required3) DeepCopyObject() runtime.Object { return o }

type required3Spec struct {
	Disk required3Disk `json:"disk,omitzero"`
}

type required3Disk struct {
	Tier required3Tier `json:"tier,omitzero"`
}

type required3Tier struct {
	Name string `json:"name,omitempty"`
	Code string `json:"code,omitempty"`
}

func (s *required3Spec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Disk.Tier.Code, ruleschema.Required()))
}

func (s *required3Tier) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Name, ruleschema.Default("gold")))
}

type conflict3 struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              conflict3Spec `json:"spec"`
}

func (o *conflict3) DeepCopyObject() runtime.Object { return o }

type conflict3Spec struct {
	Disk required3Disk `json:"disk,omitzero"`
}

func (s *conflict3Spec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Disk, ruleschema.Default(map[string]any{})))
}

type durationEnum struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              durationEnumSpec `json:"spec"`
}

func (o *durationEnum) DeepCopyObject() runtime.Object { return o }

type durationEnumSpec struct {
	Every metav1.Duration `json:"every,omitzero"`
}

func (s *durationEnumSpec) Rules() ruleschema.Rules {
	return ruleschema.For(s, ruleschema.Field(&s.Every, ruleschema.In("1h", "2h"), ruleschema.Default("1h")))
}
