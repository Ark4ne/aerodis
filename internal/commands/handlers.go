package commands

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Meta regroupe les handlers du protocole RESP qui ne touchent pas à
// Aerospike : PING, HELLO, CLIENT, QUIT, COMMAND. Les commandes de données
// (GET, SET, etc.) arrivent en EPIC 03 dans un autre type de handlers.
type Meta struct {
	ServerName string
	Version    string
	Mode       string // "standalone"
	Role       string // "master"
	Tracker    *Tracker
	// Auth, optionnel : permet à HELLO AUTH user pwd d'authentifier en un
	// round-trip (US-06.3). Si nil, HELLO AUTH est toléré sans validation
	// (comportement v1 pré-EPIC 06).
	Auth *Auth
}

// Register branche les handlers Meta sur un Registry.
func (m *Meta) Register(r *Registry) {
	r.Register("PING", m.ping)
	r.Register("HELLO", m.hello)
	r.Register("CLIENT", m.client)
	r.Register("QUIT", m.quit)
	r.Register("COMMAND", m.command)
}

// ping : `PING` → PONG · `PING msg` → msg.
func (m *Meta) ping(_ context.Context, c Conn, args [][]byte) {
	switch len(args) {
	case 0:
		c.WriteString("PONG")
	case 1:
		c.WriteBulk(args[0])
	default:
		c.WriteError("ERR wrong number of arguments for 'ping' command")
	}
}

// hello : négociation RESP. Forme :
//
//	HELLO [proto [AUTH user pwd] [SETNAME name]]
func (m *Meta) hello(_ context.Context, c Conn, args [][]byte) {
	state := stateFromConn(c)
	proto := state.Proto()

	i := 0
	if len(args) > 0 {
		// premier arg = version protocole demandée
		p, err := strconv.Atoi(string(args[0]))
		switch {
		case err != nil:
			c.WriteError("ERR Protocol version is not an integer or out of range")
			return
		case p != 2 && p != 3:
			c.WriteError("NOPROTO unsupported protocol version")
			return
		}
		proto = p
		i = 1
	}

	for i < len(args) {
		token := strings.ToUpper(string(args[i]))
		switch token {
		case "AUTH":
			if i+2 >= len(args) {
				c.WriteError("ERR Syntax error: HELLO AUTH requires a username and password")
				return
			}
			// US-06.3 : valide l'AUTH côté HELLO. Si aucun Auth n'est câblé
			// (mode dev), on accepte sans validation (comportement v1 d'origine).
			password := string(args[i+2])
			if m.Auth != nil && m.Auth.Password != "" {
				remote := remoteHost(c.RemoteAddr())
				if m.Auth.Limiter != nil && m.Auth.Limiter.Blocked(remote) {
					if m.Auth.Logger != nil {
						m.Auth.Logger.Warn("auth: rate limit (HELLO)", "remote_addr", c.RemoteAddr())
					}
					c.WriteError("ERR too many auth attempts, try again later")
					return
				}
				if !verifyPassword(m.Auth.Password, password) {
					if m.Auth.Limiter != nil {
						m.Auth.Limiter.Failure(remote)
					}
					if m.Auth.Logger != nil {
						m.Auth.Logger.Warn("auth: password incorrect (HELLO)", "remote_addr", c.RemoteAddr())
					}
					c.WriteError("WRONGPASS invalid username-password pair or user is disabled.")
					return
				}
				if m.Auth.Limiter != nil {
					m.Auth.Limiter.Success(remote)
				}
				state.SetAuthenticated(true)
			}
			i += 3
		case "SETNAME":
			if i+1 >= len(args) {
				c.WriteError("ERR Syntax error: HELLO SETNAME requires a name")
				return
			}
			state.SetName(string(args[i+1]))
			i += 2
		default:
			c.WriteError("ERR Syntax error in HELLO")
			return
		}
	}

	state.SetProto(proto)

	// 7 entrées : server, version, proto, id, mode, role, modules.
	if proto == 3 {
		c.WriteMap(7)
	} else {
		c.WriteArray(14)
	}
	c.WriteBulkString("server")
	c.WriteBulkString(m.serverName())
	c.WriteBulkString("version")
	c.WriteBulkString(m.version())
	c.WriteBulkString("proto")
	c.WriteInt(int64(proto))
	c.WriteBulkString("id")
	c.WriteInt(state.ID())
	c.WriteBulkString("mode")
	c.WriteBulkString(m.mode())
	c.WriteBulkString("role")
	c.WriteBulkString(m.role())
	c.WriteBulkString("modules")
	c.WriteArray(0)
}

// client : sous-commandes essentielles pour le handshake.
func (m *Meta) client(_ context.Context, c Conn, args [][]byte) {
	if len(args) < 1 {
		c.WriteError("ERR wrong number of arguments for 'client' command")
		return
	}
	sub := strings.ToUpper(string(args[0]))
	state := stateFromConn(c)

	switch sub {
	case "SETNAME":
		if len(args) != 2 {
			c.WriteError("ERR wrong number of arguments for 'client|setname'")
			return
		}
		name := string(args[1])
		if strings.ContainsAny(name, " \n\r") {
			c.WriteError("ERR Client names cannot contain spaces, newlines or special characters.")
			return
		}
		state.SetName(name)
		c.WriteString("OK")
	case "GETNAME":
		if len(args) != 1 {
			c.WriteError("ERR wrong number of arguments for 'client|getname'")
			return
		}
		if n := state.Name(); n != "" {
			c.WriteBulkString(n)
		} else {
			c.WriteNull()
		}
	case "ID":
		if len(args) != 1 {
			c.WriteError("ERR wrong number of arguments for 'client|id'")
			return
		}
		c.WriteInt(state.ID())
	case "SETINFO":
		if len(args) != 3 {
			c.WriteError("ERR wrong number of arguments for 'client|setinfo'")
			return
		}
		switch strings.ToLower(string(args[1])) {
		case "lib-name":
			state.SetLibName(string(args[2]))
		case "lib-ver":
			state.SetLibVer(string(args[2]))
		default:
			c.WriteError("ERR Unrecognized option '" + string(args[1]) + "'")
			return
		}
		c.WriteString("OK")
	case "NO-EVICT":
		if len(args) != 2 {
			c.WriteError("ERR wrong number of arguments for 'client|no-evict'")
			return
		}
		switch strings.ToUpper(string(args[1])) {
		case "ON":
			state.SetNoEvict(true)
		case "OFF":
			state.SetNoEvict(false)
		default:
			c.WriteError("ERR syntax error")
			return
		}
		c.WriteString("OK")
	case "LIST":
		m.clientList(c)
	case "GETREDIR":
		c.WriteInt(-1)
	default:
		c.WriteError(fmt.Sprintf(
			"ERR Unknown CLIENT subcommand or wrong number of arguments for '%s'",
			strings.ToLower(string(args[0])),
		))
	}
}

func (m *Meta) clientList(c Conn) {
	if m.Tracker == nil {
		c.WriteBulkString("")
		return
	}
	var b strings.Builder
	for _, s := range m.Tracker.Snapshot() {
		fmt.Fprintf(&b,
			"id=%d addr=%s name=%s age=%d idle=0 flags=N db=0 sub=0 psub=0 multi=-1 cmd=%s user=default redir=-1 resp=%d lib-name=%s lib-ver=%s\n",
			s.ID(), s.Addr(), s.Name(), int(s.Age().Seconds()), strings.ToLower(s.LastCmd()), s.Proto(), s.LibName(), s.LibVer(),
		)
	}
	c.WriteBulkString(b.String())
}

// quit : OK puis ferme la connexion.
func (m *Meta) quit(_ context.Context, c Conn, _ [][]byte) {
	c.WriteString("OK")
	_ = c.Close()
}

// command : minimal en EPIC 02. go-redis et redis-cli s'en accommodent.
func (m *Meta) command(_ context.Context, c Conn, args [][]byte) {
	if len(args) == 0 {
		c.WriteArray(0)
		return
	}
	switch strings.ToUpper(string(args[0])) {
	case "COUNT":
		c.WriteInt(0)
	case "DOCS", "INFO", "LIST", "GETKEYS":
		c.WriteArray(0)
	default:
		c.WriteError(fmt.Sprintf(
			"ERR Unknown COMMAND subcommand or wrong number of arguments for '%s'",
			strings.ToLower(string(args[0])),
		))
	}
}

func (m *Meta) serverName() string {
	if m.ServerName == "" {
		return "aerodis"
	}
	return m.ServerName
}

func (m *Meta) version() string {
	if m.Version == "" {
		return "0.1.0"
	}
	return m.Version
}

func (m *Meta) mode() string {
	if m.Mode == "" {
		return "standalone"
	}
	return m.Mode
}

func (m *Meta) role() string {
	if m.Role == "" {
		return "master"
	}
	return m.Role
}

// stateFromConn récupère ou initialise l'état attaché à une connexion.
// L'accept handler du serveur RESP a normalement déjà attaché un *ConnState ;
// le fallback ici sert uniquement aux tests qui sautent l'accept.
func stateFromConn(c Conn) *ConnState {
	if s, ok := c.Context().(*ConnState); ok && s != nil {
		return s
	}
	s := NewConnState(c.RemoteAddr())
	c.SetContext(s)
	return s
}
