package commands

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/ark4ne/aerodis/internal/aero"
)

// Ops regroupe les commandes d'observabilité (INFO, DBSIZE, CONFIG) qui
// servent de surface de monitoring. Elles sont relues par redis-cli, Netdata,
// les drivers PHP, et par les sondes systemd / k8s.
type Ops struct {
	Aero       aero.Client
	Tracker    *Tracker
	Stats      *Stats
	Version    string
	Mode       string // "standalone"
	Role       string // "master"
	Port       int
	MaxClients int
	Namespace  string
}

// Register branche INFO/DBSIZE/CONFIG sur un Registry.
func (o *Ops) Register(r *Registry) {
	r.Register("INFO", o.info)
	r.Register("DBSIZE", o.dbsize)
	r.Register("CONFIG", o.config)
}

// info implémente INFO [section]. Format : un bulk string, sections séparées
// par "\r\n" ; chaque section démarre par "# Name\r\n" puis "key:value\r\n".
//
// Le format ressemble à Redis pour que Netdata, redis-cli et les exporters
// existants parsent sans surprise. Certaines valeurs sont des stubs (ex:
// connected_slaves) — le commentaire le précise dans la section concernée.
func (o *Ops) info(ctx context.Context, c Conn, args [][]byte) {
	want := ""
	if len(args) > 0 {
		want = strings.ToLower(string(args[0]))
	}

	now := time.Now()
	uptime := now.Sub(o.Stats.StartedAt)

	var b strings.Builder
	include := func(name string, fn func(*strings.Builder)) {
		if want != "" && want != name && want != "all" && want != "everything" && want != "default" {
			return
		}
		if b.Len() > 0 {
			b.WriteString("\r\n")
		}
		fmt.Fprintf(&b, "# %s\r\n", strings.Title(name)) //nolint:staticcheck
		fn(&b)
	}

	include("server", func(s *strings.Builder) {
		fmt.Fprintf(s, "redis_version:7.4.0-aerodis-%s\r\n", o.Version)
		fmt.Fprintf(s, "redis_mode:%s\r\n", o.Mode)
		fmt.Fprintf(s, "os:%s\r\n", runtime.GOOS)
		fmt.Fprintf(s, "arch_bits:64\r\n")
		fmt.Fprintf(s, "process_id:%d\r\n", os.Getpid())
		fmt.Fprintf(s, "run_id:%s\r\n", o.Stats.RunID)
		fmt.Fprintf(s, "tcp_port:%d\r\n", o.Port)
		fmt.Fprintf(s, "uptime_in_seconds:%d\r\n", int64(uptime.Seconds()))
		fmt.Fprintf(s, "uptime_in_days:%d\r\n", int64(uptime.Hours()/24))
	})

	include("clients", func(s *strings.Builder) {
		fmt.Fprintf(s, "connected_clients:%d\r\n", o.Tracker.Count())
		fmt.Fprintf(s, "maxclients:%d\r\n", o.MaxClients)
	})

	include("memory", func(s *strings.Builder) {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		fmt.Fprintf(s, "used_memory:%d\r\n", ms.Alloc)
		fmt.Fprintf(s, "used_memory_human:%s\r\n", humanBytes(ms.Alloc))
		fmt.Fprintf(s, "used_memory_rss:%d\r\n", ms.Sys)
		fmt.Fprintf(s, "used_memory_rss_human:%s\r\n", humanBytes(ms.Sys))
	})

	include("stats", func(s *strings.Builder) {
		fmt.Fprintf(s, "total_connections_received:%d\r\n", o.Stats.TotalConnections())
		fmt.Fprintf(s, "total_commands_processed:%d\r\n", o.Stats.TotalCommands())
		// instantaneous_ops_per_sec : non calculé en v1, EPIC ultérieur.
		fmt.Fprintf(s, "instantaneous_ops_per_sec:0\r\n")
		fmt.Fprintf(s, "rejected_connections:%d\r\n", o.Stats.RejectedConnections())
	})

	include("replication", func(s *strings.Builder) {
		// Stubs : Aerodis ne fait pas de replication RESP. La replication
		// existe au niveau Aerospike mais n'est pas exposée ici.
		fmt.Fprintf(s, "role:%s\r\n", o.Role)
		fmt.Fprintf(s, "connected_slaves:0\r\n")
	})

	include("cpu", func(s *strings.Builder) {
		sys, user := cpuTimes()
		fmt.Fprintf(s, "used_cpu_sys:%.6f\r\n", sys)
		fmt.Fprintf(s, "used_cpu_user:%.6f\r\n", user)
	})

	include("keyspace", func(s *strings.Builder) {
		// Best-effort : on consulte Aerospike via DBSIZE-like, sans bloquer
		// trop longtemps. En cas d'échec on omet la section plutôt que d'écrire 0.
		dbsize, err := o.queryNamespaceObjects(ctx)
		if err == nil && dbsize >= 0 {
			fmt.Fprintf(s, "db0:keys=%d,expires=0,avg_ttl=0\r\n", dbsize)
		}
	})

	c.WriteBulkString(b.String())
}

// dbsize implémente DBSIZE : nombre d'objets dans le namespace Aerospike.
func (o *Ops) dbsize(ctx context.Context, c Conn, args [][]byte) {
	if len(args) != 0 {
		c.WriteError("ERR wrong number of arguments for 'dbsize' command")
		return
	}
	n, err := o.queryNamespaceObjects(ctx)
	if err != nil {
		c.WriteError("ERR " + err.Error())
		return
	}
	c.WriteInt(n)
}

func (o *Ops) queryNamespaceObjects(ctx context.Context) (int64, error) {
	if o.Aero == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	return o.Aero.NamespaceObjects(ctx, o.Namespace)
}

func humanBytes(n uint64) string {
	const (
		k = 1024
		m = 1024 * k
		g = 1024 * m
	)
	switch {
	case n >= g:
		return fmt.Sprintf("%.2fG", float64(n)/float64(g))
	case n >= m:
		return fmt.Sprintf("%.2fM", float64(n)/float64(m))
	case n >= k:
		return fmt.Sprintf("%.2fK", float64(n)/float64(k))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func cpuTimes() (sys, user float64) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, 0
	}
	user = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6
	sys = float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
	return
}
