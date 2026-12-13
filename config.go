package operator

import (
	"fmt"
	"log/slog"
)

// Config holds the settings of the framework that an operator can change with Options.Configure.
// The framework reads LOG_LEVEL, WATCH_NAMESPACE, WEBHOOK_SERVICE and POD_NAMESPACE.
type Config struct {
	Controllers ControllersConfig
	Log         LogConfig
}

// ControllersConfig holds the defaults of every controller.
type ControllersConfig struct {
	// Concurrency is the number of objects a controller reconciles at once. Zero leaves the default of one.
	Concurrency int
}

// LogConfig holds the settings of the logs.
type LogConfig struct {
	// Level is the lowest level written. It starts as LOG_LEVEL, or info.
	Level slog.Level
}

func newConfig(opts Options, env *Env) *Config {
	cfg := &Config{}
	if value, ok := env.Lookup("LOG_LEVEL"); ok {
		if err := cfg.Log.Level.UnmarshalText([]byte(value)); err != nil {
			env.problems = append(env.problems, fmt.Errorf("LOG_LEVEL is %q, want debug, info, warn or error", value))
		}
	}
	if opts.Configure != nil {
		opts.Configure(cfg)
	}

	return cfg
}
