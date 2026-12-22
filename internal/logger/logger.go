package logger

import (
	"log/slog"
	"os"
)

var programLevel = new(slog.LevelVar)

var slogOpts = slog.HandlerOptions{
	Level: programLevel,
}

func Init() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slogOpts))

	// default is Info; set LOG_LEVEL=debug (or warn, error) to change it
	if v := os.Getenv("LOG_LEVEL"); v != "" {
		if err := programLevel.UnmarshalText([]byte(v)); err != nil {
			logger.Warn("unknown LOG_LEVEL, using info", slog.String("value", v))
		}
	}

	slog.SetDefault(logger)
}
