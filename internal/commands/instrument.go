package commands

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ark4ne/aerodis/internal/metrics"
)

// Stats agrège quelques compteurs globaux dont INFO a besoin et que les
// histogrammes Prometheus n'exposent pas en lecture directe.
type Stats struct {
	StartedAt        time.Time
	RunID            string
	totalConnections atomic.Int64
	totalCommands    atomic.Int64
	rejectedConns    atomic.Int64
}

// NewStats initialise un Stats au moment du démarrage du serveur.
func NewStats(runID string) *Stats {
	return &Stats{StartedAt: time.Now(), RunID: runID}
}

// ConnectionAccepted est appelé par le serveur RESP à chaque accept.
func (s *Stats) ConnectionAccepted() { s.totalConnections.Add(1) }

// ConnectionRejected est appelé quand on refuse une connexion (shutdown,
// max_connections atteint, ...).
func (s *Stats) ConnectionRejected() { s.rejectedConns.Add(1) }

// CommandDispatched est appelé après chaque dispatch (ok ou erreur).
func (s *Stats) CommandDispatched() { s.totalCommands.Add(1) }

// TotalConnections retourne le compteur cumulé depuis le démarrage.
func (s *Stats) TotalConnections() int64 { return s.totalConnections.Load() }

// TotalCommands retourne le compteur cumulé depuis le démarrage.
func (s *Stats) TotalCommands() int64 { return s.totalCommands.Load() }

// RejectedConnections retourne le compteur de connexions refusées.
func (s *Stats) RejectedConnections() int64 { return s.rejectedConns.Load() }

// Wrapper instrumente chaque handler enregistré : capture du status, durée,
// log structuré, et incrément des métriques Prometheus. Pas de log pour les
// commandes listées dans Silent (typiquement PING, qui inonde sinon les logs
// quand un health-checker tape toutes les secondes).
type Wrapper struct {
	Logger *slog.Logger
	Stats  *Stats
	Silent map[string]bool
}

// Wrap convertit un Handler en Handler instrumenté.
func (w *Wrapper) Wrap(name string, h Handler) Handler {
	upper := strings.ToUpper(name)
	silent := w.Silent[upper]
	return func(ctx context.Context, c Conn, args [][]byte) {
		start := time.Now()
		cap := &capturingConn{Conn: c}
		h(ctx, cap, args)
		dur := time.Since(start)

		status := cap.status()
		if w.Stats != nil {
			w.Stats.CommandDispatched()
		}
		metrics.RecordCommand(upper, status, dur)

		if silent || w.Logger == nil {
			return
		}

		level := slog.LevelDebug
		if status == "err" {
			level = slog.LevelWarn
		}

		attrs := make([]slog.Attr, 0, 7)
		attrs = append(attrs,
			slog.String("cmd", upper),
			slog.Float64("duration_ms", float64(dur.Microseconds())/1000),
			slog.String("status", status),
		)
		if state, ok := c.Context().(*ConnState); ok && state != nil {
			attrs = append(attrs,
				slog.Int64("conn_id", state.ID()),
				slog.String("remote_addr", state.Addr()),
			)
		}
		if k := safeKeyFromArgs(args); k != "" {
			attrs = append(attrs, slog.String("key", k))
		}
		if status == "err" && cap.errMsg != "" {
			attrs = append(attrs, slog.String("err", cap.errMsg))
		}

		w.Logger.LogAttrs(ctx, level, "command", attrs...)
	}
}

// capturingConn enveloppe une Conn pour mémoriser le type de réponse écrit
// par le handler (ok / nil / err). On considère le PREMIER write comme
// déterminant — un handler ne devrait pas écrire deux types de réponse.
type capturingConn struct {
	Conn
	stat   string
	errMsg string
}

func (c *capturingConn) status() string {
	if c.stat == "" {
		return "ok"
	}
	return c.stat
}

func (c *capturingConn) markOK() {
	if c.stat == "" {
		c.stat = "ok"
	}
}

func (c *capturingConn) WriteString(s string)     { c.markOK(); c.Conn.WriteString(s) }
func (c *capturingConn) WriteBulk(b []byte)       { c.markOK(); c.Conn.WriteBulk(b) }
func (c *capturingConn) WriteBulkString(s string) { c.markOK(); c.Conn.WriteBulkString(s) }
func (c *capturingConn) WriteInt(i int64)         { c.markOK(); c.Conn.WriteInt(i) }
func (c *capturingConn) WriteArray(n int)         { c.markOK(); c.Conn.WriteArray(n) }
func (c *capturingConn) WriteMap(n int)           { c.markOK(); c.Conn.WriteMap(n) }
func (c *capturingConn) WriteRaw(b []byte)        { c.markOK(); c.Conn.WriteRaw(b) }
func (c *capturingConn) WriteNull()               { c.stat = "nil"; c.Conn.WriteNull() }
func (c *capturingConn) WriteError(msg string) {
	c.stat = "err"
	c.errMsg = msg
	c.Conn.WriteError(msg)
}

// safeKeyFromArgs renvoie une représentation tronquée et UTF-8-friendly du
// premier argument (typiquement la clé Redis). On évite de polluer les logs
// JSON avec du binaire pur.
func safeKeyFromArgs(args [][]byte) string {
	if len(args) == 0 {
		return ""
	}
	const maxLen = 128
	raw := args[0]
	if !utf8.Valid(raw) {
		return "<binary>"
	}
	for _, r := range string(raw) {
		if !unicode.IsPrint(r) && r != '\t' {
			return "<binary>"
		}
	}
	if len(raw) > maxLen {
		return string(raw[:maxLen]) + "…"
	}
	return string(raw)
}
