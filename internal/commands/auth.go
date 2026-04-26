package commands

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
)

// Auth porte la configuration et l'état d'authentification.
//
// Password vide ⇒ mode dev : AUTH renvoie une erreur explicite et la garde
// (cf. requireAuth dans Registry) bypasse toutes les commandes.
//
// La logique de validation est centralisée dans verifyPassword pour être
// réutilisée par AUTH (US-06.1) et HELLO AUTH (US-06.3).
type Auth struct {
	Password string
	Logger   *slog.Logger
	Limiter  *AuthRateLimiter
}

// Register branche le handler AUTH.
func (a *Auth) Register(r *Registry) {
	r.Register("AUTH", a.handle)
}

// handle implémente AUTH [user] password.
func (a *Auth) handle(_ context.Context, c Conn, args [][]byte) {
	state := stateFromConn(c)

	var password string
	switch len(args) {
	case 1:
		password = string(args[0])
	case 2:
		// Forme Redis 6 : AUTH user password. En v1 on ignore l'username
		// (cf. EPIC 06 US-06.1), comme documenté dans le scope.
		password = string(args[1])
	default:
		c.WriteError("ERR wrong number of arguments for 'auth' command")
		return
	}

	if a.Password == "" {
		c.WriteError("ERR Client sent AUTH, but no password is set. Did you mean AUTH <username> <password>?")
		return
	}

	remote := remoteHost(c.RemoteAddr())
	if a.Limiter != nil && a.Limiter.Blocked(remote) {
		if a.Logger != nil {
			a.Logger.Warn("auth: rate limit", "remote_addr", c.RemoteAddr())
		}
		c.WriteError("ERR too many auth attempts, try again later")
		return
	}

	if !verifyPassword(a.Password, password) {
		if a.Limiter != nil {
			a.Limiter.Failure(remote)
		}
		if a.Logger != nil {
			a.Logger.Warn("auth: password incorrect", "remote_addr", c.RemoteAddr())
		}
		c.WriteError("WRONGPASS invalid username-password pair or user is disabled.")
		return
	}

	if a.Limiter != nil {
		a.Limiter.Success(remote)
	}
	state.SetAuthenticated(true)
	c.WriteString("OK")
}

// verifyPassword compare en temps constant pour éviter les timing attacks
// (cf. US-06.1). Renvoie false si configuré==vide.
func verifyPassword(configured, presented string) bool {
	if configured == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(configured), []byte(presented)) == 1
}

// remoteHost extrait l'IP depuis "ip:port" ; renvoie l'entrée brute si la
// chaîne ne contient pas de port (cas tests).
func remoteHost(addr string) string {
	if addr == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

// AuthRateLimiter limite les tentatives AUTH échouées par IP. Compteur en
// mémoire — pas de persistence (reset au restart, cf. US-06.5).
//
// Implémentation : sliding window naïve par expiration des timestamps de
// tentatives échouées hors fenêtre. Un blocage est ensuite enregistré
// indépendamment des tentatives. Suffisant pour ralentir un brute-force
// trivial ; pas de défense distribuée en v1.
type AuthRateLimiter struct {
	max      int
	window   time.Duration
	blockFor time.Duration
	now      func() time.Time

	mu      sync.Mutex
	entries map[string]*authBucket
}

type authBucket struct {
	failures   []time.Time
	blockedTil time.Time
}

// NewAuthRateLimiter construit un limiter ; maxAttempts <= 0 ⇒ retourne nil
// (rate-limit désactivé, le caller traite ce cas).
func NewAuthRateLimiter(maxAttempts int, window, blockFor time.Duration) *AuthRateLimiter {
	if maxAttempts <= 0 {
		return nil
	}
	if window <= 0 {
		window = time.Minute
	}
	if blockFor <= 0 {
		blockFor = window
	}
	return &AuthRateLimiter{
		max:      maxAttempts,
		window:   window,
		blockFor: blockFor,
		now:      time.Now,
		entries:  map[string]*authBucket{},
	}
}

// Blocked indique si l'IP est actuellement bloquée. Ne mute pas le bucket
// hors expiration du blocage (lazy cleanup).
func (l *AuthRateLimiter) Blocked(ip string) bool {
	if l == nil || ip == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.entries[ip]
	if !ok {
		return false
	}
	now := l.now()
	if !b.blockedTil.IsZero() && now.Before(b.blockedTil) {
		return true
	}
	if !b.blockedTil.IsZero() {
		// blocage expiré : on remet à zéro pour donner une chance
		b.blockedTil = time.Time{}
		b.failures = nil
		if len(b.failures) == 0 && b.blockedTil.IsZero() {
			delete(l.entries, ip)
		}
	}
	return false
}

// Failure enregistre une tentative AUTH échouée pour ip. Si le seuil est
// atteint dans la fenêtre, l'IP est bloquée pour blockFor.
func (l *AuthRateLimiter) Failure(ip string) {
	if l == nil || ip == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.entries[ip]
	if b == nil {
		b = &authBucket{}
		l.entries[ip] = b
	}
	cutoff := now.Add(-l.window)
	pruned := b.failures[:0]
	for _, t := range b.failures {
		if t.After(cutoff) {
			pruned = append(pruned, t)
		}
	}
	pruned = append(pruned, now)
	b.failures = pruned
	if len(b.failures) >= l.max {
		b.blockedTil = now.Add(l.blockFor)
	}
}

// Success efface l'historique de l'IP (auth réussie).
func (l *AuthRateLimiter) Success(ip string) {
	if l == nil || ip == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}

// authWhitelist liste les commandes accessibles sans AUTH (US-06.2).
var authWhitelist = map[string]struct{}{
	"PING":    {},
	"AUTH":    {},
	"HELLO":   {},
	"QUIT":    {},
	"COMMAND": {},
	"RESET":   {},
}

// IsAuthFreeCommand teste si une commande est dans la whitelist d'auth.
func IsAuthFreeCommand(name string) bool {
	_, ok := authWhitelist[strings.ToUpper(name)]
	return ok
}

// RequireAuth installe une garde sur le Registry : si un password est
// configuré, toute commande hors whitelist sur une connexion non
// authentifiée renvoie `NOAUTH Authentication required.`.
//
// Doit être posé AVANT les Register pour bénéficier du chaînage Wrapper.
func RequireAuth(r *Registry, password string) {
	if r == nil || password == "" {
		return
	}
	prev := r.wrapper()
	r.SetWrapper(func(name string, h Handler) Handler {
		if !IsAuthFreeCommand(name) {
			original := h
			h = func(ctx context.Context, c Conn, args [][]byte) {
				state := stateFromConn(c)
				if !state.Authenticated() {
					c.WriteError("NOAUTH Authentication required.")
					return
				}
				original(ctx, c, args)
			}
		}
		if prev != nil {
			h = prev(name, h)
		}
		return h
	})
}
