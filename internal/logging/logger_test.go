package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestNew_Formats(t *testing.T) {
	cases := []struct {
		name     string
		format   string
		wantJSON bool
	}{
		{"défaut (vide) → text", "", false},
		{"text explicite", "text", false},
		{"text insensible à la casse", "TEXT", false},
		{"json", "json", true},
		{"json avec espace", "  json  ", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger, err := New(Options{Format: tc.format, Level: "debug", Output: &buf})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			logger.Info("hello", "k", "v")

			out := buf.String()
			if out == "" {
				t.Fatal("aucune sortie écrite")
			}

			if tc.wantJSON {
				var m map[string]any
				if err := json.Unmarshal([]byte(out), &m); err != nil {
					t.Fatalf("sortie non JSON: %v (%q)", err, out)
				}
				if m["msg"] != "hello" {
					t.Errorf("msg=%v, want hello", m["msg"])
				}
				if m["k"] != "v" {
					t.Errorf("k=%v, want v", m["k"])
				}
			} else {
				if !strings.Contains(out, "msg=hello") {
					t.Errorf("sortie text inattendue: %q", out)
				}
				if !strings.Contains(out, "k=v") {
					t.Errorf("attribut manquant: %q", out)
				}
			}
		})
	}
}

func TestNew_InvalidFormat(t *testing.T) {
	_, err := New(Options{Format: "xml", Level: "info"})
	if err == nil {
		t.Fatal("format invalide accepté")
	}
	if !strings.Contains(err.Error(), "xml") {
		t.Errorf("erreur devrait citer le format: %v", err)
	}
}

func TestNew_InvalidLevel(t *testing.T) {
	_, err := New(Options{Format: "text", Level: "trace"})
	if err == nil {
		t.Fatal("niveau invalide accepté")
	}
}

func TestNew_DefaultOutputIsStderr(t *testing.T) {
	// Pas de capture de stderr : on vérifie juste que New ne panique pas et renvoie un logger.
	logger, err := New(Options{Format: "text", Level: "info"})
	if err != nil {
		t.Fatal(err)
	}
	if logger == nil {
		t.Fatal("logger nil")
	}
}

func TestNew_LevelFiltering(t *testing.T) {
	cases := []struct {
		level        string
		wantDebug    bool
		wantInfo     bool
		wantWarn     bool
		wantError    bool
	}{
		{"debug", true, true, true, true},
		{"info", false, true, true, true},
		{"warn", false, false, true, true},
		{"warning", false, false, true, true},
		{"error", false, false, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			var buf bytes.Buffer
			logger, err := New(Options{Format: "text", Level: tc.level, Output: &buf})
			if err != nil {
				t.Fatal(err)
			}

			logger.Debug("D")
			logger.Info("I")
			logger.Warn("W")
			logger.Error("E")

			out := buf.String()
			check := func(name string, want bool, marker string) {
				got := strings.Contains(out, "msg="+marker)
				if got != want {
					t.Errorf("%s: got=%v want=%v (sortie: %q)", name, got, want, out)
				}
			}
			check("debug", tc.wantDebug, "D")
			check("info", tc.wantInfo, "I")
			check("warn", tc.wantWarn, "W")
			check("error", tc.wantError, "E")
		})
	}
}

func TestParseLevel(t *testing.T) {
	cases := []struct {
		in   string
		want slog.Level
		ok   bool
	}{
		{"", slog.LevelInfo, true},
		{"info", slog.LevelInfo, true},
		{"INFO", slog.LevelInfo, true},
		{"debug", slog.LevelDebug, true},
		{"warn", slog.LevelWarn, true},
		{"warning", slog.LevelWarn, true},
		{"error", slog.LevelError, true},
		{"fatal", 0, false},
		{"trace", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := ParseLevel(tc.in)
			if tc.ok && err != nil {
				t.Fatalf("erreur inattendue: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("attendu: erreur pour %q", tc.in)
			}
			if tc.ok && got != tc.want {
				t.Errorf("ParseLevel(%q)=%v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
