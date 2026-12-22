# make:resource

```bash
go run . make:resource Database --group=db.acme.io --short=db
```

The command writes these files and adds one line to `All` and one line to `Resources` in bootstrap. It never edits other files. It refuses to overwrite a file that exists.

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

	Spec   DatabaseSpec   `json:"spec,omitzero"`
	Status DatabaseStatus `json:"status,omitzero"`
}

func (d *Database) DeepCopyObject() runtime.Object { return operator.Copy(d) }

// DatabaseSpec is the desired state of a Database.
type DatabaseSpec struct {
	// Message is copied into the status message.
	Message string `json:"message"`
}

// DatabaseStatus is the observed state of a Database.
type DatabaseStatus struct {
	operator.Status

	// Message is the message the operator last copied from the spec.
	Message string `json:"message,omitempty"`
}

func (s *DatabaseSpec) Rules() schema.Rules {
	return schema.For(s,
		schema.Field(&s.Message, schema.Required(), schema.Min(1)),
	)
}

func (d *Database) Columns() []operator.Column {
	return []operator.Column{operator.ReadyColumn(), {Name: "Message", JSONPath: ".status.message"}, operator.AgeColumn()}
}

func (d *Database) ShortNames() []string { return []string{"db"} }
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
	"github.com/capstan-operator/capstan"

	v1 "app/api/v1"
)

// Reconcile copies the message of a Database into its status.
func Reconcile(r *operator.Request, database *v1.Database) *operator.Result {
	database.Status.Message = database.Spec.Message

	return operator.Apply().Ready("Reconciled", "the message is in the status")
}
```

## controllers/database/reconcile_test.go

```go
package database_test

import (
	"testing"

	"github.com/capstan-operator/capstan/operatortest"

	v1 "app/api/v1"
	"app/controllers/database"
	"app/tests/factory"
)

func TestItSetsTheStatusMessageAndIsReady(t *testing.T) {
	subject := factory.Database(func(o *v1.Database) { o.Spec.Message = "world" })

	outcome := operatortest.Reconcile(t, database.Reconcile, subject)

	ready := outcome.Result.Readiness()
	if subject.Status.Message != "world" || ready == nil || ready.Status != "True" {
		t.Errorf("Status.Message = %q, Readiness() = %+v, want world and ready", subject.Status.Message, ready)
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
		Spec: v1.DatabaseSpec{Message: "world"},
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

	v1 "app/api/v1"
	"app/tests"
	"app/tests/factory"
)

func TestADatabaseSetsItsStatusMessage(t *testing.T) {
	cluster := tests.New(t)

	cluster.Create(factory.Database())

	cluster.AssertThat[v1.Database]("orders", "its message", func(o *v1.Database) bool {
		return o.Status.Message == "world"
	})
}
```

## controllers/controllers.go

The command adds the import and one line:

```go
package controllers

import (
	"github.com/capstan-operator/capstan"

	"app/controllers/database"
)

// All lists the controllers.
func All(c *operator.Router, cfg *operator.Config) {
	c.Reconcile(database.Reconcile)
}
```

## bootstrap/app.go

The command adds the import and one line to Resources:

```go
// Package bootstrap builds the options that the binary and the tests share.
package bootstrap

import (
	"github.com/capstan-operator/capstan"

	"app/api/v1"
	"app/controllers"
)

// Options describes the operator. Tests build the same value.
func Options() operator.Options {
	return operator.Options{
		Name:  "app",
		Group: "app.example.com",

		Resources: []operator.Kind{
			operator.KindOf(v1.GroupVersion, &v1.Database{}),
		},

		Controllers: controllers.All,
	}
}
```
