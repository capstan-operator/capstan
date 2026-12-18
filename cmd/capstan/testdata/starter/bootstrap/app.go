package bootstrap

import (
	"app/controllers"
	"github.com/capstan-operator/capstan"
)

func Options() operator.Options {
	return operator.Options{
		Name:        "app",
		Group:       "app.example.com",
		Resources:   []operator.Kind{},
		Controllers: controllers.Controllers,
	}
}
