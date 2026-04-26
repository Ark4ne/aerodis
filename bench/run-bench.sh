#!/bin/sh
# Exécuté à l'intérieur du container `bench` (image redis:7-alpine).
# Lance redis-benchmark contre Aerodis et Redis natif et écrit les résultats
# (CSV + rapport markdown) dans /results/<date>/.
set -eu

CLIENTS="${CLIENTS:-50}"
REQUESTS="${REQUESTS:-200000}"
PIPELINE="${PIPELINE:-1}"

DATE="$(date +%Y%m%d-%H%M%S)"
OUT="/results/$DATE"
mkdir -p "$OUT"

{
    echo "Bench Aerodis vs Redis"
    echo "  date     : $(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "  clients  : $CLIENTS"
    echo "  requests : $REQUESTS"
    echo "  pipeline : $PIPELINE"
    echo "  redis    : $(redis-cli -h redis -p 6379 INFO server | grep redis_version | tr -d '\r')"
} | tee "$OUT/info.txt"

warmup() {
    echo "warmup $1..." >&2
    redis-benchmark -h "$1" -p 6379 -q -n 5000 -c 10 -t set,get >/dev/null 2>&1 || true
}

# bench_one host test [extra args...] → ajoute une ligne au CSV courant.
parse_line() {
    line="$1"
    rps=$(echo "$line" | awk -F',' '{gsub(/"/,"",$2); print $2}')
    p50=$(echo "$line" | awk -F',' '{gsub(/"/,"",$3); print $3}')
    p95=$(echo "$line" | awk -F',' '{gsub(/"/,"",$4); print $4}')
    p99=$(echo "$line" | awk -F',' '{gsub(/"/,"",$5); print $5}')
    echo "$rps,$p50,$p95,$p99"
}

run() {
    target="$1"
    host="$2"
    csv="$OUT/$target.csv"
    echo "host,test,rps,p50_ms,p95_ms,p99_ms" > "$csv"
    for size in 64 512 4096; do
        for t in set get; do
            label="$t-$size"
            echo "  $target $label" >&2
            line=$(redis-benchmark -h "$host" -p 6379 -q --csv \
                -n "$REQUESTS" -c "$CLIENTS" -P "$PIPELINE" -d "$size" \
                -t "$t" 2>/dev/null | tail -1)
            echo "$host,$label,$(parse_line "$line")" >> "$csv"
        done
    done
    for t in incr exists; do
        echo "  $target $t" >&2
        line=$(redis-benchmark -h "$host" -p 6379 -q --csv \
            -n "$REQUESTS" -c "$CLIENTS" -P "$PIPELINE" -t "$t" 2>/dev/null | tail -1)
        echo "$host,$t,$(parse_line "$line")" >> "$csv"
    done
    # MSET / MGET multi-key : redis-benchmark expose -t mset, taille via clients.
    # On garde le défaut (10 keys) — le rapport affiche une seule ligne.
    line=$(redis-benchmark -h "$host" -p 6379 -q --csv \
        -n "$REQUESTS" -c "$CLIENTS" -P "$PIPELINE" -t mset 2>/dev/null | tail -1)
    if [ -n "$line" ]; then
        echo "$host,mset-10,$(parse_line "$line")" >> "$csv"
    fi
}

warmup aerodis
warmup redis

run "aerodis" "aerodis"
run "redis"   "redis"

# Rapport markdown (awk-only — on évite python pour rester sur l'image alpine).
report="$OUT/report.md"
{
    echo "# Bench Aerodis vs Redis"
    echo
    echo "Généré : $(date -u +%Y-%m-%dT%H:%M:%SZ) — clients=$CLIENTS reqs=$REQUESTS pipeline=$PIPELINE"
    echo
    echo "| Test | Redis rps | Aerodis rps | Ratio | Redis p99 ms | Aerodis p99 ms |"
    echo "|---|---:|---:|---:|---:|---:|"
} > "$report"

# Joint les deux CSV par "test" et calcule le ratio.
awk -F',' '
    NR==FNR && FNR>1 { redis_rps[$2]=$3; redis_p99[$2]=$6; next }
    FNR>1           { aero_rps[$2]=$3;  aero_p99[$2]=$6 }
    END {
        # Ordre stable
        n=split("set-64 get-64 set-512 get-512 set-4096 get-4096 incr exists mset-10", order, " ")
        for (i=1; i<=n; i++) {
            t=order[i]
            if (!(t in redis_rps) && !(t in aero_rps)) continue
            rr = redis_rps[t]+0
            aa = aero_rps[t]+0
            ratio = rr>0 ? (aa/rr*100) : 0
            printf "| `%s` | %d | %d | %d%% | %s | %s |\n", t, rr, aa, ratio, redis_p99[t], aero_p99[t]
        }
    }
' "$OUT/redis.csv" "$OUT/aerodis.csv" >> "$report"

{
    echo
    echo "Seuil d'alerte EPIC-08 : Aerodis < 50% de Redis sur GET/SET simples ⇒ investiguer."
} >> "$report"

echo "==> Terminé. Résultats dans $OUT"
ls -la "$OUT"
