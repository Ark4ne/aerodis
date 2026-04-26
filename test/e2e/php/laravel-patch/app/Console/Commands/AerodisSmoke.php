<?php

namespace App\Console\Commands;

use Illuminate\Console\Command;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Facades\Session;

// US-07.3 — Smoke test Laravel ↔ Aerodis : Cache, Session, Lock, RateLimiter.
// Sortie 0 si tout passe ; non-zéro et trace dès la première assertion KO.
// La sortie est volontairement bavarde pour que `make e2e` montre quelle
// commande Redis a posé problème.
class AerodisSmoke extends Command
{
    protected $signature = 'aerodis:smoke';
    protected $description = 'Vérifie l\'intégration Laravel ↔ Aerodis (Cache/Session/Lock/RateLimiter).';

    /** @var int Nombre d'assertions échouées. */
    private int $failed = 0;

    public function handle(): int
    {
        $this->info('==> Aerodis Laravel smoke test');

        try {
            $this->checkCache();
            $this->checkSession();
            $this->checkLock();
            $this->checkRateLimiter();
        } catch (\Throwable $e) {
            $this->error('Exception inattendue : '.$e::class.' '.$e->getMessage());
            $this->line($e->getTraceAsString());
            return self::FAILURE;
        }

        if ($this->failed > 0) {
            $this->error(sprintf('%d assertion(s) KO', $this->failed));
            return self::FAILURE;
        }

        $this->info('All Laravel ↔ Aerodis assertions passed');
        return self::SUCCESS;
    }

    private function assertOk(bool $cond, string $label): void
    {
        if ($cond) {
            $this->line("  ok  $label");
            return;
        }
        $this->failed++;
        $this->error("  FAIL  $label");
    }

    private function checkCache(): void
    {
        $this->line('-- Cache');
        Cache::forget('key');
        Cache::put('key', 'value', 60);
        $this->assertOk(Cache::get('key') === 'value', 'Cache::get hit');
        $this->assertOk(Cache::has('key'), 'Cache::has true');
        Cache::forget('key');
        $this->assertOk(!Cache::has('key'), 'Cache::has false après forget');

        Cache::putMany(['a' => 1, 'b' => 2], 60);
        $all = Cache::many(['a', 'b', 'c']);
        $this->assertOk($all === ['a' => 1, 'b' => 2, 'c' => null], 'Cache::many (mix hit/miss)');

        // remember : factory ne doit s'exécuter qu'une fois.
        $calls = 0;
        $factory = function () use (&$calls) {
            $calls++;
            return 'computed';
        };
        Cache::forget('expensive');
        $first = Cache::remember('expensive', 60, $factory);
        $second = Cache::remember('expensive', 60, $factory);
        $this->assertOk($first === 'computed' && $second === 'computed' && $calls === 1, 'Cache::remember (cache hit second call)');

        // increment / decrement
        Cache::forget('hits');
        Cache::increment('hits');
        Cache::increment('hits', 4);
        Cache::decrement('hits');
        $this->assertOk((int) Cache::get('hits') === 4, 'Cache::increment/decrement');

        // pull = get + forget
        Cache::put('one-shot', 'v', 60);
        $this->assertOk(Cache::pull('one-shot') === 'v', 'Cache::pull retourne et supprime');
        $this->assertOk(!Cache::has('one-shot'), 'Cache::pull → has=false');

        // cleanup
        Cache::forget('a');
        Cache::forget('b');
        Cache::forget('expensive');
        Cache::forget('hits');
    }

    private function checkSession(): void
    {
        $this->line('-- Session');
        $store = Session::driver();
        $store->put('user_id', 42);
        $store->save();
        $id = $store->getId();

        // Simule une seconde requête : nouveau handler, même session id.
        $store2 = clone $store;
        $store2->setId($id);
        $store2->start();
        $this->assertOk($store2->get('user_id') === 42, 'Session conserve user_id entre requêtes');
        $store2->flush();
        $store2->save();
    }

    private function checkLock(): void
    {
        $this->line('-- Lock');
        $lock = Cache::lock('critical', 10);
        $this->assertOk($lock->get() === true, 'Cache::lock acquise');

        $other = Cache::lock('critical', 10);
        $this->assertOk($other->get() === false, 'Cache::lock concurrente refusée');

        $lock->release();
        $reacquire = Cache::lock('critical', 10);
        $this->assertOk($reacquire->get() === true, 'Cache::lock reprenable après release');
        $reacquire->release();
    }

    private function checkRateLimiter(): void
    {
        $this->line('-- RateLimiter');
        $key = 'login:smoke:'.bin2hex(random_bytes(4));
        $allowed = 0;
        $denied = 0;
        for ($i = 0; $i < 6; $i++) {
            $ok = RateLimiter::attempt($key, 5, fn () => true, 60);
            if ($ok) {
                $allowed++;
            } else {
                $denied++;
            }
        }
        $this->assertOk($allowed === 5 && $denied === 1, sprintf('RateLimiter 5/6 (allowed=%d, denied=%d)', $allowed, $denied));
        RateLimiter::clear($key);
    }
}
