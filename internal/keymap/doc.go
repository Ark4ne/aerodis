// Package keymap traduit les clés Redis plates en triplet Aerospike (namespace, set, userKey).
//
// Deux stratégies : "flat" (tout dans un set unique) et "prefix_split" (premier segment → set).
// Implémentation prévue en EPIC 01 (US-01.5).
package keymap
