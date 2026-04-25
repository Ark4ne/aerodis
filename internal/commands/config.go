package commands

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// configDefaults contient les valeurs servies par CONFIG GET. Aerodis n'a pas
// de notion de maxmemory ou de save côté bridge ; on retourne des valeurs
// statiques cohérentes avec un Redis "no-eviction, no-persistence". Évite
// les warns côté drivers (phpredis dans certaines versions) qui sniffent
// la config au handshake.
var configDefaults = map[string]string{
	"maxmemory":        "0",
	"maxmemory-policy": "noeviction",
	"timeout":          "0",
	"tcp-keepalive":    "300",
	"save":             "",
	"appendonly":       "no",
	"databases":        "1",
}

func (o *Ops) config(_ context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'config' command")
		return
	}
	switch strings.ToUpper(string(args[0])) {
	case "GET":
		o.configGet(c, args[1:])
	case "SET":
		c.WriteError("ERR CONFIG SET is not supported")
	case "RESETSTAT":
		c.WriteString("OK")
	case "REWRITE":
		c.WriteError("ERR CONFIG REWRITE is not supported")
	default:
		c.WriteError(fmt.Sprintf(
			"ERR Unknown CONFIG subcommand or wrong number of arguments for '%s'",
			strings.ToLower(string(args[0])),
		))
	}
}

func (o *Ops) configGet(c Conn, params [][]byte) {
	if len(params) == 0 {
		c.WriteError("ERR wrong number of arguments for 'config|get' command")
		return
	}

	// Plusieurs patterns possibles (Redis 7 le supporte). On collecte les
	// matches uniques en respectant l'ordre stable des clés.
	matched := make(map[string]bool)
	pairs := make([]string, 0, len(configDefaults)*2)
	for _, raw := range params {
		pattern := strings.ToLower(string(raw))
		for _, k := range stableKeys(configDefaults) {
			if matched[k] {
				continue
			}
			if ok, _ := filepath.Match(pattern, k); ok {
				matched[k] = true
				pairs = append(pairs, k, configDefaults[k])
			}
		}
	}

	c.WriteArray(len(pairs))
	for _, p := range pairs {
		c.WriteBulkString(p)
	}
}

// stableKeys retourne les clés d'une map dans un ordre déterministe.
func stableKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// tri alphabétique : pas de hot path, lisibilité plus que perf.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1] > out[j]; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
