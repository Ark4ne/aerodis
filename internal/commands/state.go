package commands

import (
	"sync"
	"sync/atomic"
	"time"
)

var nextConnID atomic.Int64

// ConnState est le contexte attaché à chaque connexion RESP. Toutes les
// méthodes sont safe pour un usage concurrent — le serveur sérialise les
// commandes sur une connexion donnée, mais Tracker.Snapshot lit ces champs
// depuis d'autres goroutines (ex: CLIENT LIST).
type ConnState struct {
	id          int64
	addr        string
	connectedAt time.Time

	mu            sync.RWMutex
	name          string
	libName       string
	libVer        string
	proto         int
	noEvict       bool
	lastCmd       string
	authenticated bool
}

// NewConnState crée un nouvel état avec un ID monotone.
func NewConnState(addr string) *ConnState {
	return &ConnState{
		id:          nextConnID.Add(1),
		addr:        addr,
		connectedAt: time.Now(),
		proto:       2, // RESP2 jusqu'à HELLO 3
	}
}

// ID est immuable et accessible sans verrou.
func (s *ConnState) ID() int64 { return s.id }

// Addr est immuable et accessible sans verrou.
func (s *ConnState) Addr() string { return s.addr }

// Age renvoie la durée écoulée depuis la connexion.
func (s *ConnState) Age() time.Duration { return time.Since(s.connectedAt) }

// Name retourne le nom client (CLIENT SETNAME / HELLO SETNAME).
func (s *ConnState) Name() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.name
}

// SetName définit le nom client.
func (s *ConnState) SetName(n string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.name = n
}

// LibName retourne le nom de la bibliothèque cliente (CLIENT SETINFO lib-name).
func (s *ConnState) LibName() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.libName
}

// SetLibName définit la lib cliente.
func (s *ConnState) SetLibName(n string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libName = n
}

// LibVer retourne la version de la lib cliente.
func (s *ConnState) LibVer() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.libVer
}

// SetLibVer définit la version de la lib cliente.
func (s *ConnState) SetLibVer(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libVer = v
}

// Proto retourne la version du protocole RESP négociée (2 par défaut, 3 après HELLO 3).
func (s *ConnState) Proto() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.proto
}

// SetProto met à jour la version du protocole négociée.
func (s *ConnState) SetProto(p int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proto = p
}

// NoEvict retourne le flag CLIENT NO-EVICT (no-op au niveau bridge en v1).
func (s *ConnState) NoEvict() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.noEvict
}

// SetNoEvict définit le flag CLIENT NO-EVICT.
func (s *ConnState) SetNoEvict(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noEvict = v
}

// LastCmd retourne la dernière commande dispatchée sur cette connexion (utile
// pour CLIENT LIST).
func (s *ConnState) LastCmd() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastCmd
}

// SetLastCmd met à jour la dernière commande dispatchée.
func (s *ConnState) SetLastCmd(c string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastCmd = c
}

// Authenticated indique si la connexion a passé AUTH (EPIC 06). Toujours true
// quand aucun password n'est configuré côté serveur.
func (s *ConnState) Authenticated() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.authenticated
}

// SetAuthenticated marque la connexion comme authentifiée (ou non).
func (s *ConnState) SetAuthenticated(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authenticated = v
}

// Tracker enregistre les connexions actives pour permettre des opérations
// inter-connexions (CLIENT LIST notamment).
type Tracker struct {
	mu    sync.RWMutex
	conns map[int64]*ConnState
}

// NewTracker crée un Tracker prêt à l'emploi.
func NewTracker() *Tracker {
	return &Tracker{conns: map[int64]*ConnState{}}
}

// Add enregistre une connexion.
func (t *Tracker) Add(s *ConnState) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.conns[s.id] = s
}

// Remove désenregistre une connexion.
func (t *Tracker) Remove(id int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.conns, id)
}

// Count retourne le nombre de connexions actives.
func (t *Tracker) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.conns)
}

// Snapshot copie la liste des pointeurs *ConnState présents au moment de
// l'appel. Les pointeurs eux-mêmes restent partagés ; les méthodes Name(),
// Proto() etc. prennent leurs propres verrous pour la lecture.
func (t *Tracker) Snapshot() []*ConnState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*ConnState, 0, len(t.conns))
	for _, s := range t.conns {
		out = append(out, s)
	}
	return out
}
