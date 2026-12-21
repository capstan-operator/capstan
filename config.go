package operator

import (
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
	cfg.Log.Level = parseEnv(env, "LOG_LEVEL", slog.LevelInfo, "debug, info, warn or error", func(value string) (slog.Level, error) {
		var level slog.Level
		err := level.UnmarshalText([]byte(value))

		return level, err
	})
	if opts.Configure != nil {
		opts.Configure(cfg)
	}

	return cfg
}
