#!/usr/bin/env bash
# Start a new, empty control plane with a simulated host for the acceptance tests,
# and print the settings they need. Run it as: eval "$(test/control-plane/up.sh)"
#
# STRATO_VERSION picks the images' tag (default: main), STRATO_PORT the port
# (default: 18080). `docker compose down --volumes` here removes everything.
set -euo pipefail
cd "$(dirname "$0")"

port="${STRATO_PORT:-18080}"
endpoint="http://localhost:$port"

base64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }

# A certificate authority of our own, and a certificate for everyone who needs to
# prove who they are: the agent and the control plane to each other, and the file
# server to the control plane.
certificates() {
  rm -rf .certs && mkdir .certs
  local name names
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 \
    -subj /O=strato-acceptance -keyout .certs/ca.key -out .certs/ca.pem \
    -addext "keyUsage=critical,keyCertSign" -addext "subjectAltName=URI:spiffe://strato.local"
  while read -r name names; do
    openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
      -subj /O=strato-acceptance -keyout ".certs/$name.key" -out ".certs/$name.csr"
    openssl x509 -req -in ".certs/$name.csr" -CA .certs/ca.pem -CAkey .certs/ca.key -CAcreateserial -days 2 \
      -out ".certs/$name.pem" -extfile <(printf '%s\n' "basicConstraints=critical,CA:FALSE" \
        "keyUsage=critical,digitalSignature" "extendedKeyUsage=serverAuth,clientAuth" "subjectAltName=$names")
  done <<'NAMES'
control-plane URI:spiffe://strato.local/control-plane,DNS:control-plane
agent URI:spiffe://strato.local/agent/sim-1
files DNS:files.strato.test
NAMES
  # The containers run as users of their own. Nothing outside this lab trusts these.
  chmod 755 .certs && chmod 644 .certs/*
}

# What the file server serves: a disk image, and an OIDC issuer's public key. The
# tests sign tokens with the private one.
files() {
  rm -rf .files && mkdir -p .files/.well-known
  head -c 1048576 /dev/zero >.files/disk.img
  openssl genrsa -out .certs/issuer.key 2048
  local modulus
  modulus="$(openssl rsa -in .certs/issuer.key -noout -modulus | sed 's/.*=//' | perl -ne 'chomp; print pack("H*", $_)' | base64url)"
  cat >.files/jwks.json <<JSON
{"keys":[{"kty":"RSA","use":"sig","alg":"RS256","kid":"acceptance","n":"$modulus","e":"AQAB"}]}
JSON
  cat >.files/.well-known/openid-configuration <<'JSON'
{"issuer":"https://files.strato.test","jwks_uri":"https://files.strato.test/jwks.json",
 "id_token_signing_alg_values_supported":["RS256"],"response_types_supported":["id_token"],"subject_types_supported":["public"],
 "authorization_endpoint":"https://files.strato.test/none","token_endpoint":"https://files.strato.test/none"}
JSON
  chmod -R a+rX .files && chmod 644 .certs/*
}

# The agent of the same build as the control plane.
agent_binary() {
  local version="$1" arch
  [[ "$(cat .agent/version 2>/dev/null)" == "$version" ]] && return
  arch="$(uname -m)"
  [[ "$arch" == aarch64 ]] && arch=arm64
  rm -rf .agent && mkdir .agent
  curl -fsSL "https://github.com/samcat116/strato/releases/download/$version/strato-agent-linux-$arch.tar.gz" |
    tar -xzf - -C .agent
  echo "$version" >.agent/version
}

sql() { docker compose exec --no-TTY db psql --quiet --no-psqlrc --set ON_ERROR_STOP=1 -U strato -d strato; }

{
  certificates
  files
  docker compose --profile agent --profile bootstrap down --volumes --remove-orphans
  docker compose up --detach --wait --wait-timeout 180 control-plane agent-proxy files
  docker compose run --rm --no-TTY bootstrap >/dev/null
  version="$(curl -fsS --noproxy localhost "$endpoint/health/live" | jq -er .identity.version)"
  agent_binary "$version"

  # A new administrator has to register a passkey in a browser before signing in.
  # There is no browser here, and the database is thrown away, so write the
  # administrator's login into it. The host's enrollment goes the same way,
  # because the API for it needs a SPIRE server.
  token="st_$(openssl rand -hex 32)"
  sql <<SQL
INSERT INTO cli_sessions (id, user_id, client_name, restriction_actions, access_token_hash,
    access_token_prefix, access_token_expires_at, refresh_token_hash, refresh_token_expires_at)
SELECT gen_random_uuid(), id, 'acceptance tests', '{*}',
    '$(printf %s "$token" | openssl dgst -sha256 -r | cut -d' ' -f1)', 'st_accepta', now() + interval '1 day',
    '$(openssl rand -hex 32)', now() + interval '1 day'
FROM users WHERE username = 'admin';

INSERT INTO agent_enrollments (id, agent_name, trust_domain, spiffe_id, is_used, site_id, organization_id, expires_at)
SELECT gen_random_uuid(), 'sim-1', 'strato.local', 'spiffe://strato.local/agent/sim-1', false, id, organization_id,
    now() + interval '1 day'
FROM sites LIMIT 1;
SQL
  docker compose up --detach agent

  # A host is online some 20 seconds before it reports what it has free. Until
  # then nothing can be placed on it.
  ready() {
    jq -e 'any(.items[]; .status == "online" and .resources.availableDisk > 0)' <<<"$agents" >/dev/null
  }

  for _ in $(seq 60); do
    agents="$(curl -fsS --noproxy localhost -H "Authorization: Bearer $token" "$endpoint/api/agents")"
    ready && break
    sleep 1
  done
  ready || {
    docker compose logs --tail 40 agent
    echo "The simulated host did not become ready." >&2
    exit 1
  }
} >&2

echo "export STRATO_ENDPOINT=$endpoint"
echo "export STRATO_TOKEN=$token"
echo "export STRATO_ACC_FILES=https://files.strato.test"
echo "export STRATO_ACC_ISSUER_KEY=$PWD/.certs/issuer.key"
# The simulated host finishes attaching a volume only after a restart: its mock
# hypervisor forgets a disk that a VM did not start with.
echo "export STRATO_ACC_RESTART_AGENT='docker restart --time 1 strato-acceptance-agent-1'"
echo "export TF_ACC=1"
