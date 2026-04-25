package aero

import (
	"io"
	"log/slog"
	"testing"
)

// newTestLogger : logger qui écrit dans testing.T pour garder la sortie
// liée au test courant, ou io.Discard si t est nil.
func newTestLogger(t *testing.T) *slog.Logger {
	if t == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return slog.New(slog.NewTextHandler(testWriter{t}, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(p))
	return len(p), nil
}
