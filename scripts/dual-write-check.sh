#!/usr/bin/env bash
# Compare un échantillon de clés entre deux backends RESP (Garnet vs Aerodis)
# pour détecter la divergence pendant une phase de dual-write.
#
# Usage :
#   ./scripts/dual-write-check.sh --garnet host:port --aerodis host:port [--sample N]
#
# Sortie : compteur OK / MISSING / DIFFER / TTL_DIFFER + les 20 premières
# divergences en clair. Exit code != 0 si DIFFER > 0 (utilisable en cron).

set -euo pipefail

GARNET=""
AERODIS=""
SAMPLE=1000
TTL_TOLERANCE=2  # secondes — Aerodis et Garnet ne convergent jamais à la sec

while [[ $# -gt 0 ]]; do
    case "$1" in
        --garnet)        GARNET="$2"; shift 2;;
        --aerodis)       AERODIS="$2"; shift 2;;
        --sample)        SAMPLE="$2"; shift 2;;
        --ttl-tolerance) TTL_TOLERANCE="$2"; shift 2;;
        *) echo "argument inconnu: $1" >&2; exit 2;;
    esac
done

if [[ -z "$GARNET" || -z "$AERODIS" ]]; then
    echo "usage: $0 --garnet host:port --aerodis host:port [--sample N]" >&2
    exit 2
fi

cli_garnet()  { redis-cli -h "${GARNET%%:*}"  -p "${GARNET##*:}"  "$@"; }
cli_aerodis() { redis-cli -h "${AERODIS%%:*}" -p "${AERODIS##*:}" "$@"; }

echo "==> Échantillon de $SAMPLE clés depuis Garnet ($GARNET)"
mapfile -t keys < <(cli_garnet --scan | shuf -n "$SAMPLE" || true)

if [[ ${#keys[@]} -eq 0 ]]; then
    echo "Aucune clé renvoyée par Garnet. Abort." >&2
    exit 1
fi

ok=0; missing=0; differ=0; ttl_differ=0
diffs_log=$(mktemp)

for k in "${keys[@]}"; do
    vg=$(cli_garnet  GET "$k" 2>/dev/null || true)
    va=$(cli_aerodis GET "$k" 2>/dev/null || true)
    tg=$(cli_garnet  TTL "$k" 2>/dev/null || echo -2)
    ta=$(cli_aerodis TTL "$k" 2>/dev/null || echo -2)

    if [[ -z "$va" && -n "$vg" ]]; then
        missing=$((missing+1))
        printf 'MISSING  %s\n' "$k" >> "$diffs_log"
        continue
    fi
    if [[ "$vg" != "$va" ]]; then
        differ=$((differ+1))
        printf 'DIFFER   %s  garnet=%q  aerodis=%q\n' "$k" "$vg" "$va" >> "$diffs_log"
        continue
    fi
    if [[ "$tg" != "-1" && "$ta" != "-1" ]]; then
        delta=$((tg > ta ? tg - ta : ta - tg))
        if (( delta > TTL_TOLERANCE )); then
            ttl_differ=$((ttl_differ+1))
            printf 'TTL_DIFF %s  garnet=%s  aerodis=%s\n' "$k" "$tg" "$ta" >> "$diffs_log"
            continue
        fi
    fi
    ok=$((ok+1))
done

echo
echo "==> Résultats (${#keys[@]} clés)"
printf '  OK         : %d\n' "$ok"
printf '  MISSING    : %d\n' "$missing"
printf '  DIFFER     : %d\n' "$differ"
printf '  TTL_DIFFER : %d (tolérance ±%ds)\n' "$ttl_differ" "$TTL_TOLERANCE"

if [[ $missing -gt 0 || $differ -gt 0 || $ttl_differ -gt 0 ]]; then
    echo
    echo "==> Premières divergences :"
    head -20 "$diffs_log"
fi

rm -f "$diffs_log"

# Exit non zéro uniquement sur divergence valeur ; missing/ttl peuvent venir
# d'expirations naturelles en cours de scan.
if (( differ > 0 )); then
    exit 1
fi
