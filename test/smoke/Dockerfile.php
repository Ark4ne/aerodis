FROM php:8.3-cli-alpine

# phpredis depuis pecl pour avoir une version récente compatible PHP 8.3.
RUN apk add --no-cache --virtual .build-deps $PHPIZE_DEPS \
 && pecl install redis \
 && docker-php-ext-enable redis \
 && apk del .build-deps

WORKDIR /test
