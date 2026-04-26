# Image PHP 8.4 + phpredis + composer pour les tests E2E EPIC-07.
# - phpredis depuis pecl (compatible PHP 8.4)
# - composer pour bootstrap le projet Laravel s'il n'est pas déjà installé
# - extensions Laravel minimales (mbstring, intl, sqlite, pcntl, posix)

FROM php:8.4-cli-alpine

RUN apk add --no-cache \
        bash \
        git \
        unzip \
        icu-dev \
        oniguruma-dev \
        sqlite-dev \
        $PHPIZE_DEPS \
 && pecl install redis \
 && docker-php-ext-enable redis \
 && docker-php-ext-install -j$(nproc) intl mbstring pdo_sqlite pcntl \
 && apk del $PHPIZE_DEPS \
 && rm -rf /tmp/pear

COPY --from=composer:2 /usr/bin/composer /usr/bin/composer

WORKDIR /app
