#!/usr/bin/env bash
# Certbot deploy hook for the Sonoryx host. The gateway reloads the pair on TLS handshakes.
set -euo pipefail

[[ "${RENEWED_LINEAGE:-}" == /etc/letsencrypt/live/sono.uniclog.duckdns.org ]] || exit 0
target=/etc/sonoryx-webgateway
group="$(id -gn admin)"
stage="$(mktemp -d "$target/.renew.XXXXXXXX")"
trap 'rm -f -- "$stage/fullchain.pem" "$stage/privkey.pem"; rmdir -- "$stage"' EXIT

for file in fullchain.pem privkey.pem; do
    install -m 0640 -o root -g "$group" "$RENEWED_LINEAGE/$file" "$stage/$file"
done
mv -f -- "$stage/privkey.pem" "$target/privkey.pem"
mv -f -- "$stage/fullchain.pem" "$target/fullchain.pem"
