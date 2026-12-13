#!/usr/bin/env bash

set -euo pipefail
# Never allow shell tracing to expose generated key material.
set +x

DEFAULT_KEYRING_FILE=/var/lib/opshub/secrets/credential-keyring.json
MODE=ensure
MODE_SELECTED=0
KEYRING_FILE=""

log() {
  printf '[opshub-keyring] %s\n' "$*"
}

die() {
  printf '[opshub-keyring] ERROR: %s\n' "$*" >&2
  exit 1
}

usage() {
  cat <<'EOF'
Usage: ensure-credential-keyring.sh [--check|--rotate|--retire-inactive] [ABSOLUTE_PATH]

Without --check, create a credential keyring once when it is missing and reuse it
on subsequent runs. --check only validates an existing keyring and never creates one.
--rotate creates a new uniquely named active key while retaining every prior key.
After OpsHub has restarted successfully and rewrapped the database, --retire-inactive
removes all keys except the active key.
The keyring contents are never written to stdout or stderr.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --check)
      [[ "${MODE_SELECTED}" -eq 0 ]] || die "keyring operation flags are mutually exclusive"
      MODE=check
      MODE_SELECTED=1
      shift
      ;;
    --rotate)
      [[ "${MODE_SELECTED}" -eq 0 ]] || die "keyring operation flags are mutually exclusive"
      MODE=rotate
      MODE_SELECTED=1
      shift
      ;;
    --retire-inactive)
      [[ "${MODE_SELECTED}" -eq 0 ]] || die "keyring operation flags are mutually exclusive"
      MODE=retire
      MODE_SELECTED=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --*)
      die "unknown option: $1"
      ;;
    *)
      [[ -z "${KEYRING_FILE}" ]] || die "only one keyring path may be provided"
      KEYRING_FILE="$1"
      shift
      ;;
  esac
done

KEYRING_FILE="${KEYRING_FILE:-${OPSHUB_CREDENTIAL_KEYRING_HOST_FILE:-${DEFAULT_KEYRING_FILE}}}"
[[ "${KEYRING_FILE}" == /* ]] || die "keyring path must be absolute: ${KEYRING_FILE}"

validate_keyring() {
  local file="$1"
  local size

  [[ -f "${file}" && ! -L "${file}" ]] || return 1
  size=$(wc -c < "${file}" | tr -d '[:space:]')
  [[ "${size}" =~ ^[0-9]+$ && "${size}" -gt 0 && "${size}" -le 1048576 ]] || return 1

  if command -v jq >/dev/null 2>&1; then
    if ! jq -e '
      def key32: type == "string" and test("^[A-Za-z0-9+/]{43}=$");
      . as $root |
      type == "object" and
      (.activeKeyId | type == "string" and length > 0) and
      (.keys | type == "object" and length > 0) and
      (.activeKeyId as $active | .keys | has($active)) and
      ([.keys | to_entries[] | (.key | type == "string" and length > 0) and (.value | key32)] | all) and
      ((.keyFingerprints == null) or
        ((.keyFingerprints | type == "object") and
         ([.keyFingerprints | to_entries[] |
           (.key as $id | ($root.keys | has($id)) and (.value | key32))] | all)))
    ' "${file}" >/dev/null 2>&1; then
      return 1
    fi

    if jq -e '(.keyFingerprints | type) == "object" and (.keyFingerprints | length) > 0' "${file}" >/dev/null 2>&1; then
      command -v openssl >/dev/null 2>&1 || return 1
      local encoded_id key_id encoded_key stored_fingerprint calculated_fingerprint
      while IFS= read -r encoded_id; do
        if ! key_id=$(printf '%s' "${encoded_id}" | openssl base64 -d -A 2>/dev/null); then
          return 1
        fi
        encoded_key=$(jq -r --arg id "${key_id}" '.keys[$id]' "${file}")
        stored_fingerprint=$(jq -r --arg id "${key_id}" '.keyFingerprints[$id]' "${file}")
        if ! calculated_fingerprint=$(printf '%s' "${encoded_key}" |
          openssl base64 -d -A 2>/dev/null |
          openssl dgst -sha256 -binary |
          openssl base64 -A); then
          unset encoded_id key_id encoded_key stored_fingerprint calculated_fingerprint
          return 1
        fi
        if [[ "${stored_fingerprint}" != "${calculated_fingerprint}" ]]; then
          unset encoded_id key_id encoded_key stored_fingerprint calculated_fingerprint
          return 1
        fi
      done < <(jq -r '.keyFingerprints | keys[] | @base64' "${file}")
      unset encoded_id key_id encoded_key stored_fingerprint calculated_fingerprint
    fi
    return 0
  fi

  if command -v python3 >/dev/null 2>&1; then
    python3 - "${file}" >/dev/null 2>&1 <<'PY'
import base64
import hashlib
import json
import sys

try:
    with open(sys.argv[1], "r", encoding="utf-8") as handle:
        keyring = json.load(handle)
    active = keyring.get("activeKeyId")
    keys = keyring.get("keys")
    if not isinstance(active, str) or not active.strip() or not isinstance(keys, dict):
        raise ValueError("invalid keyring shape")
    for key_id, encoded in keys.items():
        if not isinstance(key_id, str) or not key_id.strip() or not isinstance(encoded, str):
            raise ValueError("invalid key entry")
        if len(base64.b64decode(encoded, validate=True)) != 32:
            raise ValueError("invalid key length")
    if active not in keys:
        raise ValueError("active key is missing")
    fingerprints = keyring.get("keyFingerprints", {})
    if not isinstance(fingerprints, dict):
        raise ValueError("invalid fingerprint map")
    for key_id, encoded_fingerprint in fingerprints.items():
        if key_id not in keys or not isinstance(encoded_fingerprint, str):
            raise ValueError("invalid fingerprint entry")
        expected = hashlib.sha256(base64.b64decode(keys[key_id], validate=True)).digest()
        if base64.b64decode(encoded_fingerprint, validate=True) != expected:
            raise ValueError("fingerprint mismatch")
except Exception:
    sys.exit(1)
PY
    return $?
  fi

  # Dependency-free fallback for the compact format generated by this script.
  local compact active encoded decoded_length
  compact=$(tr -d '[:space:]' < "${file}")
  active=$(printf '%s' "${compact}" | sed -n 's/.*"activeKeyId":"\([A-Za-z0-9._:-][A-Za-z0-9._:-]*\)".*/\1/p')
  [[ -n "${active}" ]] || return 1
  encoded=$(printf '%s' "${compact}" | sed -n "s/.*\"${active}\":\"\([A-Za-z0-9+\/=][A-Za-z0-9+\/=]*\)\".*/\1/p")
  [[ -n "${encoded}" ]] || return 1
  if ! decoded_length=$(printf '%s' "${encoded}" | openssl base64 -d -A 2>/dev/null | wc -c | tr -d '[:space:]'); then
    unset compact active encoded
    return 1
  fi
  unset compact active encoded
  [[ "${decoded_length}" == "32" ]]
}

if [[ -L "${KEYRING_FILE}" ]]; then
  die "refusing symbolic-link keyring path: ${KEYRING_FILE}"
fi

if [[ -e "${KEYRING_FILE}" ]]; then
  validate_keyring "${KEYRING_FILE}" || die "existing credential keyring is invalid: ${KEYRING_FILE}"
  chmod go-rwx "${KEYRING_FILE}" || die "cannot restrict keyring permissions: ${KEYRING_FILE}"
  if [[ "${MODE}" == "ensure" || "${MODE}" == "check" ]]; then
    log "credential keyring is present and valid: ${KEYRING_FILE}"
    exit 0
  fi
else
  if [[ "${MODE}" == "check" ]]; then
    die "credential keyring is missing: ${KEYRING_FILE}; create or restore it before starting OpsHub"
  fi
  if [[ "${MODE}" == "rotate" || "${MODE}" == "retire" ]]; then
    die "credential keyring is missing: ${KEYRING_FILE}; ${MODE} requires an existing keyring"
  fi
fi

TEMP_FILE=""
KEY_MATERIAL_FILE=""
FINGERPRINT_FILE=""
cleanup() {
  if [[ -n "${TEMP_FILE:-}" && -f "${TEMP_FILE}" ]]; then
    rm -f -- "${TEMP_FILE}"
  fi
  if [[ -n "${KEY_MATERIAL_FILE:-}" && -f "${KEY_MATERIAL_FILE}" ]]; then
    rm -f -- "${KEY_MATERIAL_FILE}"
  fi
  if [[ -n "${FINGERPRINT_FILE:-}" && -f "${FINGERPRINT_FILE}" ]]; then
    rm -f -- "${FINGERPRINT_FILE}"
  fi
}
trap cleanup EXIT

if [[ "${MODE}" == "rotate" || "${MODE}" == "retire" ]]; then
  KEYRING_DIR=$(dirname "${KEYRING_FILE}")
  TEMP_FILE=$(mktemp "${KEYRING_DIR}/.credential-keyring.XXXXXX")
  chmod 600 "${TEMP_FILE}"

  if command -v jq >/dev/null 2>&1; then
    if [[ "${MODE}" == "rotate" ]]; then
      command -v openssl >/dev/null 2>&1 || die "openssl is required to rotate a credential keyring"
      KEY_MATERIAL_FILE=$(mktemp "${KEYRING_DIR}/.credential-key.XXXXXX")
      FINGERPRINT_FILE=$(mktemp "${KEYRING_DIR}/.credential-fingerprint.XXXXXX")
      chmod 600 "${KEY_MATERIAL_FILE}" "${FINGERPRINT_FILE}"
      openssl rand -base64 32 | tr -d '\r\n' > "${KEY_MATERIAL_FILE}"
      openssl base64 -d -A < "${KEY_MATERIAL_FILE}" | openssl dgst -sha256 -binary | openssl base64 -A > "${FINGERPRINT_FILE}"
      while :; do
        NEXT_KEY_ID="compose-$(date -u +%Y%m%dT%H%M%SZ)-$(openssl rand -hex 4)"
        if ! jq -e --arg id "${NEXT_KEY_ID}" '.keys | has($id)' "${KEYRING_FILE}" >/dev/null 2>&1; then
          break
        fi
      done
      jq --arg id "${NEXT_KEY_ID}" \
        --rawfile new_key "${KEY_MATERIAL_FILE}" \
        --rawfile new_fingerprint "${FINGERPRINT_FILE}" '
          .activeKeyId = $id
          | .keys[$id] = ($new_key | gsub("[\\r\\n]"; ""))
          | if (.keyFingerprints | type) == "object"
            then .keyFingerprints[$id] = ($new_fingerprint | gsub("[\\r\\n]"; ""))
            else .
            end
        ' "${KEYRING_FILE}" > "${TEMP_FILE}" || die "could not rotate credential keyring"
      unset NEXT_KEY_ID
    else
      jq '
        .activeKeyId as $active
        | .keys = {($active): .keys[$active]}
        | if (.keyFingerprints | type) == "object"
          then .keyFingerprints =
            (if .keyFingerprints[$active] == null then {} else {($active): .keyFingerprints[$active]} end)
          else .
          end
      ' "${KEYRING_FILE}" > "${TEMP_FILE}" || die "could not retire inactive credential keys"
    fi
  elif command -v python3 >/dev/null 2>&1; then
    python3 - "${KEYRING_FILE}" "${TEMP_FILE}" "${MODE}" >/dev/null 2>&1 <<'PY' || die "could not update credential keyring"
import base64
import datetime
import hashlib
import json
import os
import secrets
import sys

source, destination, operation = sys.argv[1:]
with open(source, "r", encoding="utf-8") as handle:
    keyring = json.load(handle)

active = keyring["activeKeyId"]
keys = keyring["keys"]
fingerprints = keyring.get("keyFingerprints")

if operation == "rotate":
    while True:
        timestamp = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        next_id = f"compose-{timestamp}-{secrets.token_hex(4)}"
        if next_id not in keys:
            break
    next_key = secrets.token_bytes(32)
    keys[next_id] = base64.b64encode(next_key).decode("ascii")
    if isinstance(fingerprints, dict):
        fingerprints[next_id] = base64.b64encode(hashlib.sha256(next_key).digest()).decode("ascii")
    keyring["activeKeyId"] = next_id
elif operation == "retire":
    keyring["keys"] = {active: keys[active]}
    if isinstance(fingerprints, dict):
        keyring["keyFingerprints"] = ({active: fingerprints[active]} if active in fingerprints else {})
else:
    raise ValueError("unsupported operation")

with open(destination, "w", encoding="utf-8") as handle:
    json.dump(keyring, handle, separators=(",", ":"), sort_keys=True)
    handle.write("\n")
    handle.flush()
    os.fsync(handle.fileno())
PY
  else
    die "jq (preferred) or python3 is required for safe keyring rotation"
  fi

  validate_keyring "${TEMP_FILE}" || die "updated credential keyring failed validation"
  mv -f -- "${TEMP_FILE}" "${KEYRING_FILE}"
  TEMP_FILE=""
  chmod 600 "${KEYRING_FILE}"
  if [[ "${MODE}" == "rotate" ]]; then
    log "rotated credential keyring and retained inactive keys: ${KEYRING_FILE}"
  else
    log "retired inactive credential keys: ${KEYRING_FILE}"
  fi
  exit 0
fi

command -v openssl >/dev/null 2>&1 || die "openssl is required to generate a credential keyring"

KEYRING_DIR=$(dirname "${KEYRING_FILE}")
install -d -m 700 "${KEYRING_DIR}" || die "cannot create keyring directory: ${KEYRING_DIR}"

TEMP_FILE=$(mktemp "${KEYRING_DIR}/.credential-keyring.XXXXXX")
chmod 600 "${TEMP_FILE}"
ACTIVE_KEY=$(openssl rand -base64 32 | tr -d '\r\n')
[[ ${#ACTIVE_KEY} -eq 44 ]] || die "openssl returned an unexpected key length"
printf '{"activeKeyId":"compose-v1","keys":{"compose-v1":"%s"}}\n' "${ACTIVE_KEY}" > "${TEMP_FILE}"
unset ACTIVE_KEY
validate_keyring "${TEMP_FILE}" || die "generated credential keyring failed validation"

# Hard-linking inside the destination directory publishes the complete file atomically
# and refuses to overwrite a keyring created by another concurrent process.
if ln "${TEMP_FILE}" "${KEYRING_FILE}" 2>/dev/null; then
  rm -f -- "${TEMP_FILE}"
  TEMP_FILE=""
  log "created credential keyring: ${KEYRING_FILE}"
  exit 0
fi

if [[ -f "${KEYRING_FILE}" && ! -L "${KEYRING_FILE}" ]] && validate_keyring "${KEYRING_FILE}"; then
  chmod go-rwx "${KEYRING_FILE}" || die "cannot restrict keyring permissions: ${KEYRING_FILE}"
  log "another process created a valid credential keyring; reusing it: ${KEYRING_FILE}"
  exit 0
fi

die "could not publish credential keyring without overwriting an existing path: ${KEYRING_FILE}"
