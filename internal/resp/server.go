// Package resp expose le listener TCP RESP d'Aerodis : il câble redcon au
// dispatcher de commandes (internal/commands) en lui ajoutant l'observabilité
// et un cycle de vie maîtrisé (graceful shutdown, drain, tracking des
// connexions actives).
package resp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidwall/redcon"

	"github.com/ark4ne/aerodis/internal/commands"
	"github.com/ark4ne/aerodis/internal/metrics"
)

// Server est le listener RESP. La construction passe par les champs publics
// (struct literal) plutôt que par un constructeur : la dépendance Registry +
// Tracker est explicite et facile à mocker en test.
type Server struct {
	Addr     string
	Logger   *slog.Logger
	Registry *commands.Registry
	Tracker  *commands.Tracker

	// Stats, optionnel : compteurs cumulés (total_connections, ...) lus par
	// la commande INFO. Si nil, l'observation est désactivée côté Stats.
	Stats *commands.Stats

	// Listener optionnel : si fourni, Run l'utilise tel quel (utile en test
	// pour saisir le port effectif). Sinon, un net.Listen sur Addr est créé.
	Listener net.Listener
}

// Run démarre le serveur, bloque jusqu'à ctx.Done(), puis exécute un drain
// borné par shutdownTimeout. Retourne nil sauf en cas d'erreur de listener.
//
// Logs (cf. EPIC 02 US-02.1) :
//   - "listening on <addr>" au démarrage
//   - "shutdown complete (active=N drained=N)" à l'arrêt
func (s *Server) Run(ctx context.Context, shutdownTimeout time.Duration) error {
	if s.Logger == nil {
		return errors.New("resp: Logger requis")
	}
	if s.Registry == nil {
		return errors.New("resp: Registry requis")
	}
	if s.Tracker == nil {
		return errors.New("resp: Tracker requis")
	}

	listener := s.Listener
	if listener == nil {
		ln, err := net.Listen("tcp", s.Addr)
		if err != nil {
			return fmt.Errorf("resp: listen %q: %w", s.Addr, err)
		}
		listener = ln
	}

	var (
		activeHandlers sync.WaitGroup
		activeConns    atomic.Int64
		drainedConns   atomic.Int64
	)

	handler := func(c redcon.Conn, cmd redcon.Command) {
		activeHandlers.Add(1)
		defer activeHandlers.Done()

		if len(cmd.Args) == 0 {
			return
		}
		cmdName := string(cmd.Args[0])
		args := cmd.Args[1:]

		if state, ok := c.Context().(*commands.ConnState); ok && state != nil {
			state.SetLastCmd(cmdName)
		}

		s.Registry.Dispatch(ctx, commands.WrapRedconConn(c), cmdName, args)
	}

	accept := func(c redcon.Conn) bool {
		// Pendant un shutdown, refuse les nouvelles connexions.
		if ctx.Err() != nil {
			if s.Stats != nil {
				s.Stats.ConnectionRejected()
			}
			return false
		}
		state := commands.NewConnState(c.RemoteAddr())
		c.SetContext(state)
		s.Tracker.Add(state)
		activeConns.Add(1)
		if s.Stats != nil {
			s.Stats.ConnectionAccepted()
		}
		metrics.ConnectionAccepted()
		return true
	}

	closeFn := func(c redcon.Conn, _ error) {
		if state, ok := c.Context().(*commands.ConnState); ok && state != nil {
			s.Tracker.Remove(state.ID())
		}
		activeConns.Add(-1)
		drainedConns.Add(1)
		metrics.ConnectionClosed()
	}

	srv := redcon.NewServer(listener.Addr().String(), handler, accept, closeFn)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(listener)
	}()

	s.Logger.Info("listening on " + listener.Addr().String())

	select {
	case err := <-serveErr:
		// Le serveur s'est arrêté tout seul (typiquement panic ou listener fermé
		// avant ctx). On considère ErrClosed/EOF comme un arrêt propre.
		if err != nil && !errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("resp: serve: %w", err)
		}
		return nil
	case <-ctx.Done():
	}

	s.Logger.Info("resp: shutdown demandé", "active", activeConns.Load())

	// Drain : on attend que les handlers en cours finissent leur réponse
	// AVANT de fermer le serveur (redcon.Server.Close ferme listener + conns,
	// donc l'appeler trop tôt couperait les responses en vol).
	drained := make(chan struct{})
	go func() {
		activeHandlers.Wait()
		close(drained)
	}()

	timer := time.NewTimer(shutdownTimeout)
	defer timer.Stop()

	select {
	case <-drained:
	case <-timer.C:
		s.Logger.Warn("resp: drain timeout, fermeture forcée",
			"active", activeConns.Load())
	}

	// Force close listener + connexions résiduelles.
	_ = srv.Close()
	<-serveErr

	s.Logger.Info(fmt.Sprintf(
		"shutdown complete (active=%d drained=%d)",
		activeConns.Load(), drainedConns.Load()),
	)
	return nil
}
