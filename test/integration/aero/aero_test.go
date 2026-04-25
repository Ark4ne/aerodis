//go:build integration

package aero_integration

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ark4ne/aerodis/internal/aero"
)

func TestClient_Ping(t *testing.T) {
	client := getClient(t)
	assertClientUsable(t, client)
}

func TestClient_PutGet_RoundTrip(t *testing.T) {
	client := getClient(t)
	key := uniqueKey(t, "k")
	deleteKey(t, client, key)

	ctx := requireCtx(t, 2*time.Second)
	require.NoError(t, client.Put(ctx, testNamespace, testSet, key, []byte("hello"), aero.WriteOptions{TTL: -1}))

	rec, err := client.Get(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.Equal(t, []byte("hello"), rec.Value)
}

func TestClient_Get_NotFound(t *testing.T) {
	client := getClient(t)
	ctx := requireCtx(t, 2*time.Second)
	_, err := client.Get(ctx, testNamespace, testSet, uniqueKey(t, "absent"))
	require.ErrorIs(t, err, aero.ErrKeyNotFound)
}

func TestClient_Put_NX_ExistingKey(t *testing.T) {
	client := getClient(t)
	key := uniqueKey(t, "nx")
	deleteKey(t, client, key)

	ctx := requireCtx(t, 2*time.Second)
	// première création
	require.NoError(t, client.Put(ctx, testNamespace, testSet, key, []byte("v1"), aero.WriteOptions{TTL: -1, OnlyCreate: true}))

	// second NX sur la même clé → ErrKeyExists
	err := client.Put(ctx, testNamespace, testSet, key, []byte("v2"), aero.WriteOptions{TTL: -1, OnlyCreate: true})
	require.ErrorIs(t, err, aero.ErrKeyExists)

	// la valeur d'origine est préservée
	rec, err := client.Get(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.Equal(t, []byte("v1"), rec.Value)
}

func TestClient_Put_XX_MissingKey(t *testing.T) {
	client := getClient(t)
	ctx := requireCtx(t, 2*time.Second)

	err := client.Put(ctx, testNamespace, testSet, uniqueKey(t, "xx-miss"),
		[]byte("v"), aero.WriteOptions{TTL: -1, OnlyUpdate: true})
	require.ErrorIs(t, err, aero.ErrKeyNotFound)
}

func TestClient_Exists(t *testing.T) {
	client := getClient(t)
	key := uniqueKey(t, "exists")
	deleteKey(t, client, key)

	ctx := requireCtx(t, 2*time.Second)
	ok, err := client.Exists(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, client.Put(ctx, testNamespace, testSet, key, []byte("x"), aero.WriteOptions{TTL: -1}))

	ok, err = client.Exists(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.True(t, ok)
}

func TestClient_Delete_Idempotent(t *testing.T) {
	client := getClient(t)
	key := uniqueKey(t, "del")

	ctx := requireCtx(t, 2*time.Second)
	// clé absente : existed=false, pas d'erreur
	existed, err := client.Delete(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.False(t, existed, "delete sur clé absente ne devrait pas être une erreur")

	require.NoError(t, client.Put(ctx, testNamespace, testSet, key, []byte("v"), aero.WriteOptions{TTL: -1}))

	existed, err = client.Delete(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.True(t, existed, "delete d'une clé existante doit remonter existed=true")

	// second delete : existed=false
	existed, err = client.Delete(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.False(t, existed)
}

func TestClient_TTL_Expiration(t *testing.T) {
	client := getClient(t)
	key := uniqueKey(t, "ttl")
	deleteKey(t, client, key)

	ctx := requireCtx(t, 5*time.Second)
	// TTL de 1s : Aerospike filtre les clés expirées à la lecture, pas besoin
	// d'attendre le passage du namespace supervisor (nsup).
	require.NoError(t, client.Put(ctx, testNamespace, testSet, key, []byte("fugace"), aero.WriteOptions{TTL: time.Second}))

	// juste après écriture, la clé existe
	rec, err := client.Get(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.Equal(t, []byte("fugace"), rec.Value)

	time.Sleep(1500 * time.Millisecond)

	_, err = client.Get(ctx, testNamespace, testSet, key)
	require.Truef(t, errors.Is(err, aero.ErrKeyNotFound),
		"après expiration on attend ErrKeyNotFound, got %v", err)
}

func TestClient_Touch_ExtendsTTL(t *testing.T) {
	client := getClient(t)
	key := uniqueKey(t, "touch")
	deleteKey(t, client, key)

	ctx := requireCtx(t, 5*time.Second)
	require.NoError(t, client.Put(ctx, testNamespace, testSet, key, []byte("v"), aero.WriteOptions{TTL: 2 * time.Second}))

	// re-bumper à 10s
	require.NoError(t, client.Touch(ctx, testNamespace, testSet, key, 10*time.Second))

	time.Sleep(2500 * time.Millisecond)

	// après 2.5s la clé aurait dû expirer avec le TTL initial, mais Touch l'a
	// prolongée : elle doit toujours être lisible.
	rec, err := client.Get(ctx, testNamespace, testSet, key)
	require.NoError(t, err)
	require.Equal(t, []byte("v"), rec.Value)
}

func TestClient_Touch_MissingKey(t *testing.T) {
	client := getClient(t)
	ctx := requireCtx(t, 2*time.Second)
	err := client.Touch(ctx, testNamespace, testSet, uniqueKey(t, "touch-miss"), 10*time.Second)
	require.ErrorIs(t, err, aero.ErrKeyNotFound)
}
