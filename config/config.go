package config

import "context"

type Environment string

const Production Environment = "production"

type App struct {
	Env Environment
}

type Config struct {
	App App
}

func From(context.Context) *Config {
	return &Config{App: App{Env: "local"}}
}
