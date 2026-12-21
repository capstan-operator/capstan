package clock

import (
	"time"

	operator "github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/date"
)

func Reconcile(r *operator.Request) *operator.Result {
	_ = time.Now()                 // want `capstan/clock: time.Now in a handler: use date.Now\(r\)`
	_ = time.Since(date.Now(r))    // want `capstan/clock: time.Since in a handler: use date.Now\(r\).Sub\(t\)`
	_ = time.Until(date.Now(r))    // want `capstan/clock: time.Until in a handler: use t.Sub\(date.Now\(r\)\)`
	time.Sleep(time.Second)        // want `capstan/clock: time.Sleep in a handler: return operator.RequeueAfter\(d\) instead`
	<-time.After(time.Second)      // want `capstan/clock: time.After in a handler`
	_ = time.Tick(time.Second)     // want `capstan/clock: time.Tick in a handler`
	func() { _ = time.Now() }()    // want `capstan/clock: time.Now in a handler`
	_ = date.Now(r).Add(time.Hour) // the clock from the request is fine

	return operator.RequeueAfter(time.Minute)
}

func Stamp() time.Time {
	return time.Now()
}
