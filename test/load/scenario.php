<?php
declare(strict_types=1);

// US-07.4 — Test de charge applicatif.
//
// Lance N workers via pcntl_fork qui boucle pendant DURATION secondes :
//   - SET post:<rand_id> <payload 2 KB> EX 3600
//   - GET post:<rand_id>
//   - 1 / 20 fois : DEL post:<old_id>
//
// Chaque worker écrit ses métriques (count + latences) dans un fichier
// temporaire ; le parent agrège et imprime un résumé (ops/sec, p50/p95/p99,
// erreurs) à la fin.
//
// Usage :
//   AERODIS_HOST=127.0.0.1 AERODIS_PORT=6379 php test/load/scenario.php
//   WORKERS=10 DURATION=60 php test/load/scenario.php
//
// Notes : les chiffres dépendent fortement du hardware. Reporter le baseline
// dans docs/laravel-migration.md (cf. EPIC-07 US-07.4 notes).

if (!extension_loaded('redis')) {
    fwrite(STDERR, "phpredis required\n");
    exit(2);
}
if (!extension_loaded('pcntl')) {
    fwrite(STDERR, "pcntl required\n");
    exit(2);
}

$host = getenv('AERODIS_HOST') ?: '127.0.0.1';
$port = (int)(getenv('AERODIS_PORT') ?: 6379);
$workers = (int)(getenv('WORKERS') ?: 10);
$duration = (int)(getenv('DURATION') ?: 60);
$idPool = (int)(getenv('ID_POOL') ?: 10_000);
$payload = str_repeat('x', 2048); // ~2 KB

printf("=== Aerodis load test ===\n");
printf("host=%s:%d workers=%d duration=%ds id_pool=%d payload=%d B\n\n",
    $host, $port, $workers, $duration, $idPool, strlen($payload));

$tmpDir = sys_get_temp_dir().'/aerodis-load-'.uniqid();
mkdir($tmpDir);

$pids = [];
for ($i = 0; $i < $workers; $i++) {
    $pid = pcntl_fork();
    if ($pid === -1) {
        fwrite(STDERR, "fork failed\n");
        exit(1);
    }
    if ($pid === 0) {
        runWorker($i, $host, $port, $duration, $idPool, $payload, $tmpDir);
        exit(0);
    }
    $pids[] = $pid;
}

foreach ($pids as $pid) {
    pcntl_waitpid($pid, $status);
}

aggregate($tmpDir, $duration);

// Cleanup
array_map('unlink', glob($tmpDir.'/*') ?: []);
rmdir($tmpDir);

function runWorker(int $id, string $host, int $port, int $duration, int $idPool, string $payload, string $tmpDir): void
{
    $r = new Redis();
    if (!$r->connect($host, $port, 2.0)) {
        file_put_contents("$tmpDir/worker-$id.err", "connect failed\n");
        return;
    }

    $stats = [
        'set' => ['count' => 0, 'errors' => 0, 'latencies' => []],
        'get' => ['count' => 0, 'errors' => 0, 'latencies' => []],
        'del' => ['count' => 0, 'errors' => 0, 'latencies' => []],
    ];

    $end = microtime(true) + $duration;
    $iter = 0;
    while (microtime(true) < $end) {
        $iter++;
        $writeId = mt_rand(0, $idPool - 1);
        $key = "post:$writeId";

        $t0 = microtime(true);
        try {
            $ok = $r->set($key, $payload, ['ex' => 3600]);
            if ($ok !== true) {
                $stats['set']['errors']++;
            } else {
                $stats['set']['count']++;
                $stats['set']['latencies'][] = (microtime(true) - $t0) * 1e6; // µs
            }
        } catch (\Throwable $e) {
            $stats['set']['errors']++;
        }

        $readId = mt_rand(0, $idPool - 1);
        $t0 = microtime(true);
        try {
            $r->get("post:$readId");
            $stats['get']['count']++;
            $stats['get']['latencies'][] = (microtime(true) - $t0) * 1e6;
        } catch (\Throwable $e) {
            $stats['get']['errors']++;
        }

        if ($iter % 20 === 0) {
            $delId = mt_rand(0, $idPool - 1);
            $t0 = microtime(true);
            try {
                $r->del("post:$delId");
                $stats['del']['count']++;
                $stats['del']['latencies'][] = (microtime(true) - $t0) * 1e6;
            } catch (\Throwable $e) {
                $stats['del']['errors']++;
            }
        }
    }

    file_put_contents("$tmpDir/worker-$id.json", json_encode($stats));
    $r->close();
}

function aggregate(string $tmpDir, int $duration): void
{
    $merged = [
        'set' => ['count' => 0, 'errors' => 0, 'latencies' => []],
        'get' => ['count' => 0, 'errors' => 0, 'latencies' => []],
        'del' => ['count' => 0, 'errors' => 0, 'latencies' => []],
    ];

    foreach (glob($tmpDir.'/*.json') ?: [] as $file) {
        $data = json_decode(file_get_contents($file), true);
        foreach (['set', 'get', 'del'] as $cmd) {
            $merged[$cmd]['count'] += $data[$cmd]['count'];
            $merged[$cmd]['errors'] += $data[$cmd]['errors'];
            array_push($merged[$cmd]['latencies'], ...$data[$cmd]['latencies']);
        }
    }

    $totalOps = 0;
    foreach (['set', 'get', 'del'] as $cmd) {
        $lat = $merged[$cmd]['latencies'];
        sort($lat);
        $count = $merged[$cmd]['count'];
        $totalOps += $count;
        $opsPerSec = $count / max(1, $duration);
        $p50 = percentile($lat, 50);
        $p95 = percentile($lat, 95);
        $p99 = percentile($lat, 99);

        printf("%-3s : ops=%-7d errors=%-4d ops/s=%-8.0f p50=%6.0fµs p95=%6.0fµs p99=%6.0fµs\n",
            strtoupper($cmd), $count, $merged[$cmd]['errors'], $opsPerSec, $p50, $p95, $p99);
    }
    printf("\nTOTAL : %d ops sur %ds → %.0f ops/s combiné\n", $totalOps, $duration, $totalOps / max(1, $duration));
}

function percentile(array $sorted, int $p): float
{
    if (empty($sorted)) {
        return 0.0;
    }
    $idx = (int) floor(($p / 100) * (count($sorted) - 1));
    return $sorted[$idx];
}
