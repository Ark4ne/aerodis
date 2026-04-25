package aero

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

// aerospikeUp reflète l'état de la connexion : 1 = up, 0 = down.
// Déclaré au package pour être accessible par Connect/Close sans dépendre de
// l'ordre d'enregistrement côté serveur. Le scrape Prometheus (EPIC 04) verra
// la dernière valeur posée par setUp.
var aerospikeUp = prometheus.NewGauge(prometheus.GaugeOpts{
	Namespace: "aerodis",
	Name:      "aerospike_up",
	Help:      "État de la connexion Aerospike (1 = up, 0 = down).",
})

var registerOnce sync.Once

// RegisterMetrics enregistre les métriques du package sur le registerer fourni.
// Idempotent : un second appel est un no-op pour supporter les re-starts en test.
func RegisterMetrics(reg prometheus.Registerer) {
	if reg == nil {
		return
	}
	registerOnce.Do(func() {
		reg.MustRegister(aerospikeUp)
	})
}

func setUp(up bool) {
	if up {
		aerospikeUp.Set(1)
		return
	}
	aerospikeUp.Set(0)
}
