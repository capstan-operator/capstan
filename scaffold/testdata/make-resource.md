# make:resource

```bash
go run . make:resource Database --group=db.acme.io --short=db
```

The command writes these files and adds one line to `Controllers`. It never edits other files. It refuses to overwrite a file that exists.

The names come from the arguments:

| Input | Value |
|---|---|
| Kind | `Database` |
| Group | `db.acme.io` |
| Version | `v1` |
| Short name | `db` |
| Plural | `databases` |

## api/v1/groupversion.go

```go
// Package v1 declares the db.acme.io/v1 API types of the operator.
package v1

import "k8s.io/apimachinery/pkg/runtime/schema"

var GroupVersion = schema.GroupVersion{Group: "db.acme.io", Version: "v1"}
```

## api/v1/database.go

```go
package v1

import (
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/schema"
)

// Database is a database managed by the operator.
type Database struct {
	operator.Resource

	Spec   DatabaseSpec   `json:"spec"`
	Status DatabaseStatus `json:"status"`
}

func (d *Database) DeepCopyObject() runtime.Object { return operator.Copy(d) }

// DatabaseSpec is the desired state of a Database.
type DatabaseSpec struct {
	// Replicas is the number of database pods.
	Replicas int32 `json:"replicas"`
}

// DatabaseStatus is the observed state of a Database.
type DatabaseStatus struct {
	operator.Status
}

func (s *DatabaseSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Replicas, schema.Min(0), schema.Default(1)),
	)
}

func (d *Database) ShortNames() []string { return []string{"db"} }

func init() {
	operator.Register(GroupVersion, &Database{})
}
```

Conventions the framework applies, so the file does not state them:

| Convention | Result |
|---|---|
| A `Status` field | The status subresource |
| `[]metav1.Condition` | A list map keyed by `type` |
| A `Ready` condition type | `Ready` and `Age` print columns |
| Kind `Database` | Plural `databases`, namespaced |
| Doc comments | Descriptions for `kubectl explain`, read by `build` from the source |
| `Status.Conditions` | The framework writes `Ready` from the applied objects (see `AGENTS.md`) |

No generated code and no markers. The one-line `DeepCopyObject` calls `operator.Copy`. `build` and `install` write the CRD from `Rules()` and the conventions.

## controllers/database/reconcile.go

```go
// Package database reconciles database resources.
package database

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"

	v1 "app/api/v1"
)

// Reconcile applies the StatefulSet for a Database.
func Reconcile(r *operator.Request, database *v1.Database) *operator.Result {
	return operator.Apply(statefulSet(database))
}

func statefulSet(database *v1.Database) *appsv1.StatefulSet {
	labels := operator.Labels(database)

	return &appsv1.StatefulSet{
		Spec: appsv1.StatefulSetSpec{
			Replicas:    new(database.Spec.Replicas),
			ServiceName: database.Name,
			Selector:    &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				Labels: labels,
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "database",
						Image: "registry.k8s.io/pause:3.10",
					}},
				},
			},
		},
	}
}
```

## controllers/database/reconcile_test.go

```go
package database_test

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/capstan-operator/capstan/operatortest"

	v1 "app/api/v1"
	"app/controllers/database"
	"app/tests/factory"
)

func TestItAppliesAStatefulSetWithTheRequestedReplicas(t *testing.T) {
	database := factory.Database(func(d *v1.Database) { d.Spec.Replicas = 3 })

	outcome := operatortest.Reconcile(t, database.Reconcile, database)

	sts := outcome.Applied[appsv1.StatefulSet]("orders")
	if *sts.Spec.Replicas != 3 {
		t.Errorf("sts.Spec.Replicas = %d, want 3", *sts.Spec.Replicas)
	}
}
```

## tests/factory/database.go

```go
package factory

import v1 "app/api/v1"

// Database returns a valid Database after applying the modifiers.
func Database(modify ...func(*v1.Database)) *v1.Database {
	database := &v1.Database{
		Name: "orders",
		Spec: v1.DatabaseSpec{Replicas: 1},
	}

	for _, m := range modify {
		m(database)
	}

	return database
}
```

## tests/feature/database_test.go

```go
package feature_test

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"

	"app/tests"
	"app/tests/factory"
)

func TestADatabaseCreatesItsStatefulSet(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Database())

	cluster.AssertExists[appsv1.StatefulSet]("orders")
}
```

## controllers/controllers.go

The command adds the import and one line:

```go
package controllers

import (
	appsv1 "k8s.io/api/apps/v1"

	"github.com/capstan-operator/capstan"

	"app/controllers/database"
)

// Controllers lists the controllers.
func Controllers(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(database.Reconcile).Owns[appsv1.StatefulSet]()
}
```
