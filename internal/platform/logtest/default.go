package logtest

import (
	"log"
	"log/slog"
	"testing"
)

func SetDefault(t testing.TB, logger *slog.Logger) {
	t.Helper()
	PreserveDefaults(t)
	slog.SetDefault(logger)
}

func PreserveDefaults(t testing.TB) {
	t.Helper()
	previous, writer, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
}
