package bootstrap

import (
	"context"

	"app/controllers"
	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
)

type ping struct{}

func (ping) Name() string                                { return "ping" }
func (ping) Description() string                         { return "Answer pong" }
func (ping) Run(context.Context, *console.Console) error { return nil }

func Options() operator.Options {
	return operator.Options{Controllers: controllers.Controllers, Commands: []operator.Command{ping{}}}
}
