<?php
declare(strict_types=1);

// US-07.2 — valide via phpredis l'API Redis bas niveau utilisée par
// Laravel Cache (put/get/has/forget/many/putMany/increment/lock).

$host = getenv('AERODIS_HOST') ?: 'aerodis';
$port = (int)(getenv('AERODIS_PORT') ?: 6379);

function check(bool $ok, string $msg): void
{
    if (!$ok) {
        fprintf(STDERR, "FAIL: %s\n", $msg);
        exit(1);
    }
    fprintf(STDOUT, "  ok  %s\n", $msg);
}

$r = new Redis();
$attempts = 0;
while (true) {
    try {
        if ($r->connect($host, $port, 1.0)) {
            break;
        }
    } catch (\Throwable $e) {
        // continue
    }
    if (++$attempts >= 30) {
        fprintf(STDERR, "FAIL: connexion à %s:%d impossible après %d tentatives\n", $host, $port, $attempts);
        exit(1);
    }
    usleep(500_000);
}

// Cache::put / Cache::get — Laravel sérialise les valeurs avant SET.
$r->set('cache:foo', serialize(['bar']));
check(unserialize((string)$r->get('cache:foo')) === ['bar'], 'Cache::put/get (serialize round-trip)');

// Cache::put avec TTL
check($r->setex('cache:temp', 60, 'val') === true, 'Cache::put TTL (SETEX)');
$ttl = $r->ttl('cache:temp');
check(is_int($ttl) && $ttl > 50 && $ttl <= 60, 'TTL fraîche ∈ ]50..60]');

// Cache::has
check($r->exists('cache:foo') === 1, 'Cache::has hit');
check($r->exists('cache:missing') === 0, 'Cache::has miss');

// Cache::forget
check($r->del('cache:foo') === 1, 'Cache::forget');
check($r->exists('cache:foo') === 0, 'EXISTS après forget = 0');

// Cache::increment / decrement
$r->del('counter');
check($r->set('counter', 0) === true, 'reset counter');
check($r->incr('counter') === 1, 'INCR cnt = 1');
check($r->incrBy('counter', 5) === 6, 'INCRBY 5 = 6');
check($r->decr('counter') === 5, 'DECR = 5');

// Cache::putMany / Cache::many
check($r->mset(['k1' => 'v1', 'k2' => 'v2', 'k3' => 'v3']) === true, 'putMany (MSET)');
$vals = $r->mget(['k1', 'k2', 'k3']);
check($vals === ['v1', 'v2', 'v3'], 'many (MGET)');

// Cache::lock pattern (SET NX EX)
$r->del('lock:mylock');
$ok = $r->set('lock:mylock', 'owner-1', ['nx', 'ex' => 10]);
check($ok === true, 'lock acquise (SET NX EX)');
$fail = $r->set('lock:mylock', 'owner-2', ['nx', 'ex' => 10]);
check($fail === false, 'lock refusée tant que tenue');
check($r->del('lock:mylock') === 1, 'lock relâchée');
$again = $r->set('lock:mylock', 'owner-3', ['nx', 'ex' => 10]);
check($again === true, 'lock reprenable après release');

// Cleanup
$r->del('cache:temp', 'counter', 'k1', 'k2', 'k3', 'lock:mylock');

echo "\nAll phpredis cache tests passed\n";
exit(0);
