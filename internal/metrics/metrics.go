// Package metrics centralise toutes les métriques Prometheus exposées par
// Aerodis sur un registre dédié (jamais le DefaultRegisterer pour éviter la
// pollution par d'autres packages tiers).
//
// Init doit être appelé une fois au démarrage avant de lire Registry. Tous
// les helpers Record* sont des no-op si Init n'a pas été appelé : utile en
// tests unitaires ou quand le service tourne avec metrics.enabled=false.
package metrics

import (
	"runtime"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

const namespace = "aerodis"

// LatencyBuckets est calibré sur des opérations Redis-like : sub-ms à
// quelques ms typiques, jusqu'à 1s pour capter les outliers réseau.
var LatencyBuckets = []float64{
	0.0001, 0.0005, 0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1,
}

var (
	once sync.Once
	reg  *prometheus.Registry

	commandsTotal       *prometheus.CounterVec
	commandDuration     *prometheus.HistogramVec
	aerospikeOps        *prometheus.CounterVec
	aerospikeOpDuration *prometheus.HistogramVec
	connectionsActive   prometheus.Gauge
	connectionsTotal    prometheus.Counter
	buildInfo           *prometheus.GaugeVec
	unknownCommands     *prometheus.CounterVec
)

// La gauge aerospike_up vit dans internal/aero (cf. aero.RegisterMetrics) :
// on évite ainsi la dépendance circulaire metrics → aero → metrics.
// internal/aero appelle directement sa propre gauge ; le serveur HTTP
// enregistre la gauge sur le même registre via aero.RegisterMetrics.

// Init crée le registre et tous les collecteurs. Idempotent.
func Init(version string) {
	once.Do(func() {
		reg = prometheus.NewRegistry()
		reg.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
		reg.MustRegister(collectors.NewGoCollector())

		commandsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "commands_total",
			Help:      "Nombre de commandes RESP dispatchées par status (ok/nil/err).",
		}, []string{"command", "status"})

		commandDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "command_duration_seconds",
			Help:      "Latence du handler RESP, hors temps réseau client.",
			Buckets:   LatencyBuckets,
		}, []string{"command"})

		aerospikeOps = prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "aerospike_operations_total",
			Help:      "Nombre d'opérations envoyées au cluster Aerospike par status.",
		}, []string{"op", "status"})

		aerospikeOpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "aerospike_operation_duration_seconds",
			Help:      "Latence des opérations Aerospike (RTT cluster + serveur).",
			Buckets:   LatencyBuckets,
		}, []string{"op"})

		connectionsActive = prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "connections_active",
			Help:      "Connexions RESP ouvertes au moment du scrape.",
		})

		connectionsTotal = prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "connections_total",
			Help:      "Connexions RESP acceptées depuis le démarrage.",
		})

		buildInfo = prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "build_info",
			Help:      "Métadonnées de build : labels version + go_version, valeur 1.",
		}, []string{"version", "go_version"})

		unknownCommands = prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "unknown_commands_total",
			Help:      "Commandes non supportées reçues (utile pour prioriser l'extension).",
		}, []string{"command"})

		reg.MustRegister(
			commandsTotal,
			commandDuration,
			aerospikeOps,
			aerospikeOpDuration,
			connectionsActive,
			connectionsTotal,
			buildInfo,
			unknownCommands,
		)

		buildInfo.WithLabelValues(version, runtime.Version()).Set(1)
	})
}

// Reset détruit le registre et les collecteurs (test only).
func Reset() {
	once = sync.Once{}
	reg = nil
	commandsTotal = nil
	commandDuration = nil
	aerospikeOps = nil
	aerospikeOpDuration = nil
	connectionsActive = nil
	connectionsTotal = nil
	buildInfo = nil
	unknownCommands = nil
}

// Registry retourne le registre Prometheus pour l'expose HTTP. nil si Init
// n'a pas été appelé.
func Registry() *prometheus.Registry { return reg }

// RecordCommand enregistre la durée et le status d'une commande dispatchée.
func RecordCommand(command, status string, dur time.Duration) {
	if commandsTotal == nil {
		return
	}
	commandsTotal.WithLabelValues(command, status).Inc()
	commandDuration.WithLabelValues(command).Observe(dur.Seconds())
}

// RecordUnknownCommand incrémente le compteur des commandes inconnues.
func RecordUnknownCommand(command string) {
	if unknownCommands == nil {
		return
	}
	unknownCommands.WithLabelValues(command).Inc()
}

// RecordAeroOp enregistre la durée et le status d'une opération Aerospike.
func RecordAeroOp(op, status string, dur time.Duration) {
	if aerospikeOps == nil {
		return
	}
	aerospikeOps.WithLabelValues(op, status).Inc()
	aerospikeOpDuration.WithLabelValues(op).Observe(dur.Seconds())
}

// ConnectionAccepted incrémente connections_total et connections_active.
func ConnectionAccepted() {
	if connectionsTotal == nil {
		return
	}
	connectionsTotal.Inc()
	connectionsActive.Inc()
}

// ConnectionClosed décrémente connections_active.
func ConnectionClosed() {
	if connectionsActive == nil {
		return
	}
	connectionsActive.Dec()
}
