package commands

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ark4ne/aerodis/internal/metrics"
)

// Handler exécute une commande Redis. Args ne contient pas le nom de la
// commande lui-même.
type Handler func(ctx context.Context, conn Conn, args [][]byte)

// Hooks permet d'observer le dispatcher sans le coupler aux métriques
// (les wires Prometheus arrivent en EPIC 04). OnDispatch est appelé après
// chaque commande, OnUnknown uniquement quand la commande n'est pas connue.
type Hooks struct {
	OnDispatch func(cmd string, dur time.Duration, panicked bool)
	OnUnknown  func(cmd string)
}

// Registry est le table de routage des commandes. Les noms sont normalisés
// en majuscules à l'enregistrement et au dispatch.
//
// Si un wrapper est posé via SetWrapper, tout Register ultérieur passe le
// handler dans le wrapper avant insertion ; cela permet d'ajouter
// transparentement de l'instrumentation (logs + métriques) sans modifier
// chaque handler individuellement.
type Registry struct {
	mu       sync.RWMutex
	handlers map[string]Handler
	hooks    Hooks
	wrap     func(name string, h Handler) Handler
}

// NewRegistry construit un Registry vide.
func NewRegistry() *Registry {
	return &Registry{handlers: map[string]Handler{}}
}

// SetHooks installe les callbacks d'observation. Concurrent-safe.
func (r *Registry) SetHooks(h Hooks) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hooks = h
}

// Register associe une commande à un handler. Écrase l'éventuel handler
// précédent enregistré sous ce nom. Si un wrapper est installé via
// SetWrapper, le handler passe par lui avant insertion.
func (r *Registry) Register(name string, h Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wrap != nil {
		h = r.wrap(name, h)
	}
	r.handlers[strings.ToUpper(name)] = h
}

// SetWrapper installe un wrapper appliqué à chaque Register ultérieur.
// Doit être posé AVANT les Register pour qu'il prenne effet uniformément.
func (r *Registry) SetWrapper(w func(name string, h Handler) Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wrap = w
}

// wrapper expose le wrapper courant pour permettre le chaînage (ex: AUTH guard
// posé après instrumentation).
func (r *Registry) wrapper() func(name string, h Handler) Handler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.wrap
}

// Has retourne true si la commande est enregistrée (utile en tests).
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.handlers[strings.ToUpper(name)]
	return ok
}

// Dispatch route la commande vers son handler avec recover et observation.
// L'éventuel panic est converti en `ERR internal: <reason>` côté client pour
// éviter qu'un bug local tue le serveur.
func (r *Registry) Dispatch(ctx context.Context, conn Conn, cmd string, args [][]byte) {
	name := strings.ToUpper(cmd)

	r.mu.RLock()
	h, ok := r.handlers[name]
	hooks := r.hooks
	r.mu.RUnlock()

	start := time.Now()
	panicked := false

	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			conn.WriteError(fmt.Sprintf("ERR internal: %v", rec))
		}
		if hooks.OnDispatch != nil {
			hooks.OnDispatch(name, time.Since(start), panicked)
		}
	}()

	if !ok {
		WriteUnknownCommandError(conn, cmd, args)
		metrics.RecordUnknownCommand(name)
		if hooks.OnUnknown != nil {
			hooks.OnUnknown(name)
		}
		return
	}
	h(ctx, conn, args)
}

// WriteUnknownCommandError écrit l'erreur de commande inconnue dans le
// format attendu par les clients Redis :
//
//	ERR unknown command 'NAME', with args beginning with: 'arg1' 'arg2'
//
// Les arguments sont tronqués à 128 octets pour éviter qu'un client malicieux
// fasse exploser la taille du log/réponse.
func WriteUnknownCommandError(conn Conn, cmd string, args [][]byte) {
	const maxArgRepr = 128
	var b strings.Builder
	b.WriteString("ERR unknown command '")
	b.WriteString(cmd)
	b.WriteString("', with args beginning with:")
	for _, a := range args {
		b.WriteString(" '")
		s := string(a)
		if len(s) > maxArgRepr {
			s = s[:maxArgRepr]
		}
		b.WriteString(s)
		b.WriteString("'")
	}
	conn.WriteError(b.String())
}
