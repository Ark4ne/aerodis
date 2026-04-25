// Package server est la racine de composition : il assemble logger, client
// Aerospike, traducteur de clés (et, à partir de l'EPIC 02, le serveur RESP
// et les handlers) en un binaire lancé par cmd/aerodis.
package server
