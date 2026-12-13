// Package hooks lets the framework's packages reach behavior of other
// packages that applications don't call. The package that owns each
// behavior sets its variable in an init function.
package hooks

import "reflect"

// OnlyEvents returns a copy of listener, an event.Listener, that receives
// only the events whose type accepts reports true for, among the events its
// type receives, so a listener for any receives the events of types known
// only by reflection. The dispatcher calls accepts once for each event type
// it dispatches, and HasListeners reports false for the types accepts
// rejects. Package event sets it.
var OnlyEvents func(listener any, accepts func(event reflect.Type) bool) any
