#!/usr/bin/env bash
# Orchestre les deux passes E2E EPIC-07 :
#   1. /tests/phpredis_cache_test.php  (US-07.2)
#   2. cd /app && php artisan aerodis:smoke  (US-07.3)
# Sort 0 si tout passe.
set -euo pipefail

LOG_DIR="/var/log/php"
mkdir -p "$LOG_DIR"

echo "==> [1/2] phpredis cache tests"
php /tests/phpredis_cache_test.php 2>&1 | tee "$LOG_DIR/phpredis.log"

echo
echo "==> [2/2] Laravel aerodis:smoke"
cd /app

# Premier run : Laravel n'est pas encore bootstrap → composer create-project.
# Les runs suivants réutilisent le volume.
if [ ! -f composer.json ]; then
    echo "    bootstrap : composer create-project laravel/laravel ."
    composer create-project --prefer-dist laravel/laravel . --no-interaction --no-progress
fi

if [ ! -d vendor ]; then
    composer install --prefer-dist --no-interaction --no-progress
fi

# Patch overlay (commande Artisan custom). Idempotent.
echo "    patch : copie laravel-patch/ → /app"
cp -R /tests/laravel-patch/. /app/

# .env : Laravel attend ce fichier même si toutes les variables passent par
# l'environnement Docker (phpdotenv createImmutable ne ré-override pas).
if [ ! -f .env ]; then
    cp .env.example .env
fi
if ! grep -q '^APP_KEY=base64' .env; then
    php artisan key:generate --force
fi

touch /tmp/database.sqlite

# Vide le cache de config pour s'assurer que les overrides docker env
# (CACHE_STORE, SESSION_DRIVER, REDIS_HOST...) sont bien lus.
php artisan config:clear

php artisan aerodis:smoke 2>&1 | tee "$LOG_DIR/laravel-smoke.log"

echo
echo "All E2E tests passed"
