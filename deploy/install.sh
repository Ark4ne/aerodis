#!/usr/bin/env bash
# Installation Aerodis sur une machine bare-metal.
#
# Idempotent : peut être ré-exécuté pour mettre à jour le binaire.
# - crée l'utilisateur système `aerodis` si absent
# - copie le binaire dans /usr/local/bin
# - installe l'unité systemd et la config d'exemple si absentes
# - reload systemd et ne (re)démarre PAS le service (laisser à l'opérateur)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

PREFIX="${PREFIX:-/usr/local}"
BINARY_SRC="${BINARY_SRC:-$ROOT_DIR/bin/aerodis}"
BINARY_DST="$PREFIX/bin/aerodis"
CONFIG_DIR="/etc/aerodis"
CONFIG_DST="$CONFIG_DIR/aerodis.yaml"
CONFIG_SRC="${CONFIG_SRC:-$ROOT_DIR/configs/aerodis.example.yaml}"
SYSTEMD_SRC="$SCRIPT_DIR/systemd/aerodis.service"
SYSTEMD_DST="/etc/systemd/system/aerodis.service"
LOG_DIR="/var/log/aerodis"
STATE_DIR="/var/lib/aerodis"

if [[ $EUID -ne 0 ]]; then
    echo "install.sh: doit être exécuté en root (sudo)." >&2
    exit 1
fi

if [[ ! -x "$BINARY_SRC" ]]; then
    echo "install.sh: binaire introuvable: $BINARY_SRC" >&2
    echo "  → exécutez 'make build' ou téléchargez une release goreleaser." >&2
    exit 1
fi

echo "==> User aerodis"
if ! id -u aerodis >/dev/null 2>&1; then
    useradd --system --no-create-home --shell /usr/sbin/nologin aerodis
fi

echo "==> Répertoires"
install -d -o aerodis -g aerodis -m 0750 "$LOG_DIR" "$STATE_DIR"
install -d -o root    -g root    -m 0755 "$CONFIG_DIR"

echo "==> Binaire → $BINARY_DST"
install -o root -g root -m 0755 "$BINARY_SRC" "$BINARY_DST"

echo "==> Config → $CONFIG_DST"
if [[ ! -f "$CONFIG_DST" ]]; then
    install -o root -g aerodis -m 0640 "$CONFIG_SRC" "$CONFIG_DST"
else
    echo "    (existant, conservé — mettre à jour manuellement si besoin)"
fi

echo "==> Unit systemd → $SYSTEMD_DST"
install -o root -g root -m 0644 "$SYSTEMD_SRC" "$SYSTEMD_DST"
systemctl daemon-reload

echo
echo "Aerodis installé."
echo "  $BINARY_DST --version"
echo "  systemctl enable --now aerodis"
echo "  journalctl -u aerodis -f"
