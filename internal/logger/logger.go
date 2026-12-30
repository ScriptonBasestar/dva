package logger

import (
	"log/slog"
	"os"
)

// Log is the global structured logger.
var Log *slog.Logger

// Init initializes the global logger based on debug and format flags.
func Init(debug bool, jsonOutput bool) {
	InitWithVerbosity(debug, false, jsonOutput)
}

// InitWithVerbosity changes diagnostics only, never the result document.
func InitWithVerbosity(debug, quiet, jsonOutput bool) {
	opts := &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}
	if debug {
		opts.Level = slog.LevelDebug
	} else if quiet {
		opts.Level = slog.LevelWarn
	}

	var handler slog.Handler
	if jsonOutput {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	} else {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}

	Log = slog.New(handler)
	slog.SetDefault(Log)
}
