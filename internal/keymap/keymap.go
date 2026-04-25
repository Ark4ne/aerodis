// Package keymap traduit une clé Redis plate en triplet Aerospike
// (namespace, set, userKey).
//
// Deux stratégies :
//   - "flat"         : toute clé va dans (ns, fallback_set, clé).
//   - "prefix_split" : le premier segment avant le séparateur devient le set ;
//     le reste est userKey. Un fallback couvre les clés sans préfixe ou
//     dont le préfixe ne figure pas dans l'allowlist.
package keymap

import (
	"fmt"
	"strings"
)

// Translator traduit une clé Redis en coordonnées Aerospike.
type Translator interface {
	Translate(redisKey string) (namespace, set, userKey string)
}

// FlatTranslator envoie toute clé dans (Namespace, Set, redisKey).
type FlatTranslator struct {
	Namespace string
	Set       string
}

// Translate implémente Translator.
func (f *FlatTranslator) Translate(redisKey string) (string, string, string) {
	return f.Namespace, f.Set, redisKey
}

// PrefixSplitTranslator extrait le premier segment d'une clé comme set Aerospike.
//
// "post:12345" → (Namespace, "post", "12345") si "post" est autorisé (ou si
// AllowedSets est nil).
// Les clés sans séparateur, vides, commençant par le séparateur, ou portant
// un préfixe non listé retombent sur FallbackSet avec la clé intégrale.
type PrefixSplitTranslator struct {
	Namespace   string
	Separator   string
	FallbackSet string
	// AllowedSets : nil ou vide ⇒ tous les préfixes sont autorisés.
	// Sinon seuls les préfixes présents sont promus en set Aerospike.
	AllowedSets map[string]bool
}

// Translate implémente Translator.
func (p *PrefixSplitTranslator) Translate(redisKey string) (string, string, string) {
	if redisKey == "" || p.Separator == "" {
		return p.Namespace, p.FallbackSet, redisKey
	}

	idx := strings.Index(redisKey, p.Separator)
	if idx <= 0 {
		// pas de séparateur, ou clé commençant par le séparateur
		return p.Namespace, p.FallbackSet, redisKey
	}

	prefix := redisKey[:idx]
	rest := redisKey[idx+len(p.Separator):]

	if len(p.AllowedSets) > 0 && !p.AllowedSets[prefix] {
		return p.Namespace, p.FallbackSet, redisKey
	}

	return p.Namespace, prefix, rest
}

// New construit un Translator à partir de la config.
func New(strategy, namespace, fallbackSet, separator string, allowedSets []string) (Translator, error) {
	switch strategy {
	case "", "flat":
		return &FlatTranslator{Namespace: namespace, Set: fallbackSet}, nil
	case "prefix_split":
		if separator == "" {
			separator = ":"
		}
		var allowed map[string]bool
		if len(allowedSets) > 0 {
			allowed = make(map[string]bool, len(allowedSets))
			for _, s := range allowedSets {
				allowed[s] = true
			}
		}
		return &PrefixSplitTranslator{
			Namespace:   namespace,
			Separator:   separator,
			FallbackSet: fallbackSet,
			AllowedSets: allowed,
		}, nil
	default:
		return nil, fmt.Errorf("keymap: stratégie %q inconnue (attendu: flat|prefix_split)", strategy)
	}
}
