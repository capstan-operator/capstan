// Package tests boots the operator against a test cluster.
package tests

import (
	"testing"

	"github.com/capstan-operator/capstan/operatortest"

	"app/bootstrap"
)

// New boots the operator from bootstrap.Options() against a test cluster.
func New(t testing.TB, with ...operatortest.Option) *operatortest.Cluster {
	return operatortest.New(t, bootstrap.Options(), with...)
}
