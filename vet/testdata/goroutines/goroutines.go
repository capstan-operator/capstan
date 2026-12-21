package goroutines

import (
	"time"

	operator "github.com/capstan-operator/capstan"
)

func Reconcile(r *operator.Request) *operator.Result {
	go func() {}() // want `capstan/goroutines: go statement in a handler: run the work in the handler`

	return operator.RequeueAfter(time.Minute)
}

func Watch(done chan struct{}) {
	go func() { close(done) }()
}
