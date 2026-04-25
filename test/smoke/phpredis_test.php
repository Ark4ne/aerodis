<?php
declare(strict_types=1);

// Smoke test phpredis : valide que les 4 commandes de l'EPIC 03
// (GET/SET/EXISTS/DEL) ainsi que les options EX/NX fonctionnent depuis le
// vrai client cible (phpredis), via Aerodis bridgé sur Aerospike.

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

// Connexion avec retry : aerodis peut prendre quelques secondes à publier
// son port pendant que le compose démarre.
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
        fprintf(STDERR, "FAIL: impossible de se connecter à %s:%d après %d tentatives\n", $host, $port, $attempts);
        exit(1);
    }
    usleep(500_000);
}

// PING — phpredis 6+ retourne true sur PONG ; les versions plus anciennes "+PONG".
$pong = $r->ping();
check($pong === true || $pong === '+PONG' || $pong === 'PONG', 'PING');

// GET/SET basique
check($r->set('smoke:1', 'hello') === true, 'SET smoke:1');
check($r->get('smoke:1') === 'hello', 'GET smoke:1');

// EXISTS
check($r->exists('smoke:1') === 1, 'EXISTS smoke:1');
check($r->exists('smoke:absent') === 0, 'EXISTS absent');

// DEL
check($r->del('smoke:1') === 1, 'DEL smoke:1');
check($r->get('smoke:1') === false, 'GET après DEL = false');

// SET EX (TTL)
check($r->set('smoke:2', 'fugace', ['ex' => 10]) === true, 'SET smoke:2 EX 10');
check($r->get('smoke:2') === 'fugace', 'GET smoke:2 (avant expiration)');

// SET NX
check($r->set('smoke:3', 'a', ['nx']) === true, 'SET smoke:3 NX (création)');
check($r->set('smoke:3', 'b', ['nx']) === false, 'SET smoke:3 NX (refus si existe)');
check($r->get('smoke:3') === 'a', 'GET smoke:3 inchangée');

// SET XX
check($r->set('smoke:4', 'x', ['xx']) === false, 'SET smoke:4 XX (refus si absente)');
check($r->set('smoke:4', 'init', ['nx']) === true, 'SET smoke:4 NX (création)');
check($r->set('smoke:4', 'updated', ['xx']) === true, 'SET smoke:4 XX (update)');
check($r->get('smoke:4') === 'updated', 'GET smoke:4 = updated');

// EXISTS multi + DEL multi
$r->set('multi:a', '1');
$r->set('multi:b', '2');
check($r->exists('multi:a', 'multi:b', 'multi:absent') === 2, 'EXISTS multi (2 sur 3)');
check($r->del('multi:a', 'multi:b', 'multi:absent') === 2, 'DEL multi (2 supprimées)');

// Cleanup
$r->del('smoke:2', 'smoke:3', 'smoke:4');

echo "\nAll phpredis smoke tests passed\n";
exit(0);
