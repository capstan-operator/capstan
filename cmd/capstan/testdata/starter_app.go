// Package bootstrap builds the options that the binary and the tests share.
package bootstrap

import (
	"github.com/capstan-operator/capstan"

	"app/commands"
	"app/controllers"
	"app/services"
)

// Options describes the operator. Tests build the same value.
func Options() operator.Options {
	return operator.Options{
		Name:  "app",
		Group: "app.example.com",

		Resources: []operator.Kind{},

		Services: operator.BuildServices(services.New),

		Controllers: controllers.Controllers,
		Commands:    commands.All,
		Schedule:    commands.Schedule,
	}
}
