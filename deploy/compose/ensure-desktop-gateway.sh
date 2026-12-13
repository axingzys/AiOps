#!/usr/bin/env bash
# Initialize a Gateway without passing private keys through environment vars.
set -euo pipefail
set +x
umask 077

die() { printf '[desktop-gateway] ERROR: %s\n' "$*" >&2; exit 1; }
[[ $# == 1 ]] || die 'usage: ensure-desktop-gateway.sh STATE_DIRECTORY'
command -v openssl >/dev/null 2>&1 || die 'openssl is required'
command -v flock >/dev/null 2>&1 || die 'flock is required'
gateway_state_dir="$1"
[[ ! -L "${gateway_state_dir}" ]] || die 'state directory must not be a symbolic link'
mkdir -p "${gateway_state_dir}"
chmod 700 "${gateway_state_dir}"
exec 9>"${gateway_state_dir}/.initialize.lock"
flock 9
for gateway_dir in backend gateway state; do
  [[ ! -L "${gateway_state_dir}/${gateway_dir}" ]] || die 'key directory must not be a symbolic link'
  mkdir -p "${gateway_state_dir}/${gateway_dir}"
  chmod 700 "${gateway_state_dir}/${gateway_dir}"
done

ensure_rsa_pair() {
  local private_file="$1" public_file="$2" staging_file
  [[ ! -L "${private_file}" && ! -L "${public_file}" ]] || die 'key files must not be symbolic links'
  if [[ ! -e "${private_file}" ]]; then
    [[ ! -e "${public_file}" ]] || die 'public key exists without its private key; restore the matching key instead of rotating silently'
    staging_file=$(mktemp "${private_file}.XXXXXX")
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out "${staging_file}" 2>/dev/null
    mv "${staging_file}" "${private_file}"
  fi
  openssl pkey -in "${private_file}" -check -noout >/dev/null 2>&1 || die 'invalid existing private key'
  staging_file=$(mktemp "${public_file}.XXXXXX")
  openssl pkey -in "${private_file}" -pubout -out "${staging_file}" 2>/dev/null
  if [[ -e "${public_file}" ]]; then
    cmp -s "${staging_file}" "${public_file}" || { rm -f "${staging_file}"; die 'private/public key mismatch'; }
    rm -f "${staging_file}"
  else
    mv "${staging_file}" "${public_file}"
  fi
  chmod 600 "${private_file}" "${public_file}"
}

ensure_rsa_pair "${gateway_state_dir}/backend/provisioner.key" "${gateway_state_dir}/gateway/provisioner.pub"
gateway_tls_key="${gateway_state_dir}/gateway/tls.key"
gateway_tls_cert="${gateway_state_dir}/gateway/tls.crt"
[[ ! -L "${gateway_tls_key}" && ! -L "${gateway_tls_cert}" ]] || die 'TLS files must not be symbolic links'
if [[ ! -e "${gateway_tls_key}" && ! -e "${gateway_tls_cert}" ]]; then
  openssl req -x509 -newkey rsa:3072 -nodes -days 3650 \
    -keyout "${gateway_tls_key}" -out "${gateway_tls_cert}" \
    -subj '/CN=desktop-gateway' -addext 'subjectAltName=DNS:desktop-gateway,DNS:localhost,IP:127.0.0.1' \
    >/dev/null 2>&1
fi
[[ -f "${gateway_tls_key}" && -f "${gateway_tls_cert}" ]] || die 'incomplete TLS key/certificate pair; restore both files'
openssl x509 -in "${gateway_tls_cert}" -checkend 0 -noout >/dev/null 2>&1 || die 'Gateway TLS certificate expired or invalid'
gateway_key_hash=$(openssl pkey -in "${gateway_tls_key}" -pubout 2>/dev/null | openssl sha256)
gateway_cert_hash=$(openssl x509 -in "${gateway_tls_cert}" -pubkey -noout 2>/dev/null | openssl sha256)
[[ "${gateway_key_hash}" == "${gateway_cert_hash}" ]] || die 'TLS key/certificate mismatch'
chmod 600 "${gateway_tls_key}" "${gateway_tls_cert}"

# Run the binary directly; the image's default PowerShell entrypoint generates
# new signing keys on each start unless keys are provided as environment data.
gateway_config_tmp=$(mktemp "${gateway_state_dir}/gateway/.gateway.json.XXXXXX")
cat >"${gateway_config_tmp}" <<'JSON'
{
  "Hostname": "desktop-gateway",
  "Listeners": [{"InternalUrl": "http://0.0.0.0:7171", "ExternalUrl": "http://desktop-gateway:7171"}],
  "ProvisionerPublicKeyFile": "/etc/devolutions-gateway/provisioner.pub",
  "CredSspCertificateFile": "/etc/devolutions-gateway/tls.crt",
  "CredSspPrivateKeyFile": "/etc/devolutions-gateway/tls.key",
  "WebApp": {"Enabled": false, "Authentication": "None"},
  "TlsVerifyStrict": true,
  "LogFile": "/var/lib/devolutions-gateway/gateway.log"
}
JSON
mv "${gateway_config_tmp}" "${gateway_state_dir}/gateway/gateway.json"
printf '[desktop-gateway] configuration and existing keys verified\n'
