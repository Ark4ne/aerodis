// Package aerohelper centralise le démarrage d'un container Aerospike via
// testcontainers-go pour les tests d'intégration. Le code est taggé
// //go:build integration ; ce doc.go reste compilé sans tag pour que
// `go build ./...` n'ait pas à composer avec un package vide.
package aerohelper
