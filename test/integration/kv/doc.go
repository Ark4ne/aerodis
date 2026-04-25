// Package kv_integration contient les tests d'intégration end-to-end :
// un client go-redis tape sur un serveur Aerodis branché à un vrai
// Aerospike (testcontainers). Couvre les commandes GET/SET/EXISTS/DEL.
// Tous les fichiers de test portent le tag //go:build integration.
package kv_integration
