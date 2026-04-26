// Package httpapi expose les endpoints d'observabilité d'Aerodis :
//   - /metrics                Prometheus scrape
//   - /healthz                liveness + readiness combinée (Aerospike up)
//   - /healthz/live           liveness pure (process vivant)
//   - /healthz/ready          readiness (Aerospike joignable)
//
// Le serveur écoute sur cfg.Metrics.Bind:cfg.Metrics.Port. Si Metrics.Enabled
// est false, Run ne démarre rien et retourne immédiatement.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Pinger décrit le service de health-check. Une implémentation typique est
// aero.Client. On garde l'interface étroite pour faciliter les tests.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Server orchestre les endpoints d'observabilité.
type Server struct {
	Addr     string
	Logger   *slog.Logger
	Registry prometheus.Gatherer
	Health   Pinger

	// HealthCacheTTL : durée pendant laquelle un résultat de Ping est réutilisé
	// pour servir /healthz, afin d'éviter de matraquer Aerospike depuis un LB
	// qui check toutes les 100ms. 1s par défaut.
	HealthCacheTTL time.Duration

	// HealthTimeout : timeout pour le Ping interne (500ms par défaut).
	HealthTimeout time.Duration

	// ReadyCh, optionnel : si non nil, l'adresse écoutée y est envoyée juste
	// avant ListenAndServe. Utilisé en test pour synchroniser sur le port effectif.
	ReadyCh chan<- string

	// EnablePprof monte /debug/pprof/* sur le même mux que /metrics (EPIC 08
	// US-08.6). Désactivé par défaut : éviter d'exposer accidentellement les
	// profils. À n'activer qu'en bind localhost (cf. cfg.Metrics.Bind).
	EnablePprof bool

	cache healthCache
}

// Run démarre le serveur, bloque jusqu'à ctx.Done() puis fait un Shutdown
// propre. Retourne nil si le serveur s'est arrêté volontairement.
func (s *Server) Run(ctx context.Context, shutdownTimeout time.Duration) error {
	if s.Logger == nil {
		return errors.New("httpapi: Logger requis")
	}
	if s.Registry == nil {
		return errors.New("httpapi: Registry requis")
	}

	if s.HealthCacheTTL == 0 {
		s.HealthCacheTTL = time.Second
	}
	if s.HealthTimeout == 0 {
		s.HealthTimeout = 500 * time.Millisecond
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(s.Registry, promhttp.HandlerOpts{
		ErrorLog: slogErrorLog{s.Logger},
	}))
	mux.HandleFunc("/healthz", s.healthz)
	mux.HandleFunc("/healthz/live", s.live)
	mux.HandleFunc("/healthz/ready", s.ready)

	if s.EnablePprof {
		// net/http/pprof installe sur DefaultServeMux à l'init ; on enregistre
		// explicitement sur notre mux pour ne pas dépendre d'un état global.
		mux.HandleFunc("/debug/pprof/", pprof.Index)
		mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
		s.Logger.Warn("httpapi: pprof activé", "addr", s.Addr,
			"warn", "n'exposer qu'en bind localhost")
	}

	httpSrv := &http.Server{
		Addr:              s.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	listenErr := make(chan error, 1)
	go func() {
		s.Logger.Info("httpapi: listening", "addr", s.Addr)
		if s.ReadyCh != nil {
			s.ReadyCh <- s.Addr
		}
		err := httpSrv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			listenErr <- err
		}
		close(listenErr)
	}()

	select {
	case err := <-listenErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		s.Logger.Warn("httpapi: shutdown timeout", "err", err)
	}
	<-listenErr
	return nil
}

// --- Healthz -----------------------------------------------------------------

type healthCache struct {
	mu      sync.Mutex
	last    time.Time
	healthy bool
	err     error
}

func (s *Server) checkHealth(ctx context.Context) (bool, error) {
	if s.Health == nil {
		return true, nil
	}

	s.cache.mu.Lock()
	if time.Since(s.cache.last) < s.HealthCacheTTL && !s.cache.last.IsZero() {
		h, e := s.cache.healthy, s.cache.err
		s.cache.mu.Unlock()
		return h, e
	}
	s.cache.mu.Unlock()

	pingCtx, cancel := context.WithTimeout(ctx, s.HealthTimeout)
	defer cancel()
	err := s.Health.Ping(pingCtx)

	s.cache.mu.Lock()
	s.cache.last = time.Now()
	s.cache.healthy = err == nil
	s.cache.err = err
	s.cache.mu.Unlock()

	return err == nil, err
}

// healthz couvre liveness + readiness. 200 si Aerospike up, 503 sinon.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	healthy, err := s.checkHealth(r.Context())
	if healthy {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	if err != nil {
		_, _ = fmt.Fprintf(w, "aerospike unreachable: %v", err)
		return
	}
	_, _ = w.Write([]byte("aerospike unreachable"))
}

// live : 200 tant que le process tourne. Pas de check Aerospike.
func (s *Server) live(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// ready : 200 si Aerospike joignable, 503 sinon.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	s.healthz(w, r)
}

// --- promhttp adapter -------------------------------------------------------

type slogErrorLog struct{ logger *slog.Logger }

func (l slogErrorLog) Println(v ...any) {
	l.logger.Warn("httpapi: promhttp error", "msg", fmt.Sprint(v...))
}
