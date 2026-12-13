#!/usr/bin/env bash
# Prepare per-identity certificates, bearer, and local Tempo storage.
# Usage: prepare-state.sh /absolute/new/private/state 192.168.1.12
set -euo pipefail
if [[ $# != 2 || $1 != /* || -e $1 ]]; then
  echo 'Expected a NEW absolute state directory and a listener IPv4 address or Service DNS name' >&2
  exit 2
fi
san=$(python3 - "$2" <<'PYTHON'
import ipaddress, re, sys
value = sys.argv[1]
try:
    print("IP:" + str(ipaddress.IPv4Address(value)))
except ValueError:
    if len(value) > 253 or any(not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", s) for s in value.split(".")):
        raise SystemExit("Invalid Service DNS name")
    print("DNS:" + value)
PYTHON
)
state=$1
umask 077
install -d -m 0700 "$state"
install -d -m 0500 -o 10001 -g 10001 "$state/ingest"
install -d -m 0700 -o 10001 -g 10001 "$state/tempo"
openssl req -x509 -newkey rsa:3072 -nodes -days 365 -subj '/CN=OpsCenter APM receiver CA' \
  -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' \
  -keyout "$state/ca.key" -out "$state/ca.crt" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj '/CN=OpsCenter APM receiver' \
  -keyout "$state/ingest/server.key" -out "$state/server.csr" 2>/dev/null
openssl x509 -req -in "$state/server.csr" -CA "$state/ca.crt" -CAkey "$state/ca.key" \
  -CAcreateserial -days 180 -out "$state/ingest/server.crt" \
  -extfile <(printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth\nkeyUsage=critical,digitalSignature,keyEncipherment\nbasicConstraints=critical,CA:FALSE\n' "$san") 2>/dev/null
openssl rand -hex 32 > "$state/ingest/ingest.token"
chown 10001:10001 "$state/ingest/"*
chmod 0400 "$state/ingest/"*
