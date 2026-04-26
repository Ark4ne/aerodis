package commands

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
)

// TYPE et SCAN (EPIC-05 US-05.8 / US-05.9).
//
// SCAN v1 : on ne maintient pas de curseur côté serveur. Chaque appel
// (cursor != "0" ou non) déclenche un scan complet du set sous-jacent et
// renvoie l'ensemble des clés filtrées par MATCH, avec un curseur "0"
// signalant la fin. Le client itère donc une seule fois et sort.
//
// La limite scanMaxKeys borne le coût mémoire ; au-delà, on retourne une
// erreur pour rester safe en attendant l'implémentation streaming v1.1.
const scanMaxKeys = 10_000

func (kv *KV) registerScan(r *Registry) {
	r.Register("TYPE", kv.typeCmd)
	r.Register("SCAN", kv.scan)
}

// typeCmd : "string" si présente, "none" si absente.
func (kv *KV) typeCmd(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 1 {
		c.WriteError("ERR wrong number of arguments for 'type' command")
		return
	}
	ns, set, userKey := kv.Translator.Translate(string(args[0]))
	ok, err := kv.Aero.Exists(ctx, ns, set, userKey)
	if err != nil {
		c.WriteError("ERR " + err.Error())
		return
	}
	if ok {
		c.WriteString("string")
		return
	}
	c.WriteString("none")
}

// scan : SCAN cursor [MATCH pattern] [COUNT n] [TYPE t].
func (kv *KV) scan(ctx context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'scan' command")
		return
	}
	// Le curseur d'entrée est ignoré côté serveur (v1 single-shot scan).
	if _, err := strconv.ParseUint(string(args[0]), 10, 64); err != nil {
		c.WriteError("ERR invalid cursor")
		return
	}

	match := ""
	for i := 1; i < len(args); i++ {
		opt := strings.ToUpper(string(args[i]))
		switch opt {
		case "MATCH":
			if i+1 >= len(args) {
				c.WriteError("ERR syntax error")
				return
			}
			match = string(args[i+1])
			i++
		case "COUNT":
			if i+1 >= len(args) {
				c.WriteError("ERR syntax error")
				return
			}
			if _, err := strconv.Atoi(string(args[i+1])); err != nil {
				c.WriteError("ERR value is not an integer or out of range")
				return
			}
			i++ // hint, ignoré
		case "TYPE":
			if i+1 >= len(args) {
				c.WriteError("ERR syntax error")
				return
			}
			i++ // ignoré : v1 ne gère que les strings
		default:
			c.WriteError("ERR syntax error")
			return
		}
	}

	// On scanne le set par défaut. La translation pour une clé vide
	// renvoie le fallback set, ce qui est exactement ce qu'on veut comme
	// "set par défaut" du namespace.
	ns, set, _ := kv.Translator.Translate("")
	keys, err := kv.Aero.ScanKeys(ctx, ns, set, scanMaxKeys)
	if err != nil {
		c.WriteError("ERR " + err.Error())
		return
	}

	if match != "" {
		filtered := keys[:0]
		for _, k := range keys {
			ok, _ := filepath.Match(match, k)
			if ok {
				filtered = append(filtered, k)
			}
		}
		keys = filtered
	}

	// Réponse RESP : Array de 2 éléments [cursor, [keys...]].
	c.WriteArray(2)
	c.WriteBulkString("0")
	c.WriteArray(len(keys))
	for _, k := range keys {
		c.WriteBulkString(k)
	}
}
