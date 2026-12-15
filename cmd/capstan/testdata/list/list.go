package bootstrap

import (
	"context"

	"app/controllers"
	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
)

type list struct{}

func (list) Name() string        { return "list" }
func (list) Description() string { return "My own list" }
func (list) Run(_ context.Context, c *console.Console) error {
	c.Line("USER-LIST-OUTPUT")

	return nil
}

func Options() operator.Options {
	return operator.Options{Controllers: controllers.Controllers, Commands: []operator.Command{list{}}}
}
