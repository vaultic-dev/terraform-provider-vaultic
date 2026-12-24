#!/usr/bin/env bash
# Bootstraps a *local, throwaway* Vaultic server for the provider's acceptance tests and prints
# the environment variables `go test` needs. Never point this at a real deployment: it marks the
# new account's email as verified and puts the workspace on the Team plan directly in the
# database, bypassing email verification and billing.
#
# Usage:
#   VAULTIC_API_URL=http://localhost:4011 \
#   PSQL="docker exec -i vaultic-test-pg psql -U vaultic -d vaultic_test -v ON_ERROR_STOP=1" \
#   ./scripts/testacc-bootstrap.sh > .testacc.env
#   set -a; . ./.testacc.env; set +a
#   TF_ACC=1 go test ./internal/provider/ -v
#
# Needs: curl, jq, and a `psql` that reaches the server's database.
set -euo pipefail

: "${VAULTIC_API_URL:?set VAULTIC_API_URL to the local server, e.g. http://localhost:4011}"
: "${PSQL:?set PSQL to a psql command connected to the local server database}"

case "$VAULTIC_API_URL" in
  http://localhost:* | http://127.0.0.1:* | http://\[::1\]:*) ;;
  *) echo "refusing to bootstrap a non-local server: $VAULTIC_API_URL" >&2; exit 1 ;;
esac

suffix="$(date +%s)-$RANDOM"
email="tf-acc-${suffix}@example.com"
password="tf-acc-${suffix}-password"
workspace="tf-acc-${suffix}"

api() { # api <method> <path> [json-body] [bearer]
  local args=(-sS -f -X "$1" "${VAULTIC_API_URL}$2" -H 'content-type: application/json')
  [ -n "${3:-}" ] && args+=(--data "$3")
  [ -n "${4:-}" ] && args+=(-H "authorization: Bearer $4")
  curl "${args[@]}"
}

api POST /auth/register "$(jq -nc --arg e "$email" --arg p "$password" '{email:$e,password:$p,name:"TF acceptance"}')" >/dev/null
echo "UPDATE \"User\" SET \"emailVerified\" = true WHERE email = '${email}';" | $PSQL >/dev/null
user_token="$(api POST /auth/login "$(jq -nc --arg e "$email" --arg p "$password" '{email:$e,password:$p}')" | jq -r .token)"

workspace_id="$(api POST /workspaces "$(jq -nc --arg s "$workspace" '{slug:$s}')" "$user_token" | jq -r .id)"
echo "UPDATE \"Workspace\" SET plan = 'TEAM' WHERE id = '${workspace_id}';" | $PSQL >/dev/null

config_token="$(api POST "/workspaces/${workspace}/tokens" \
  '{"name":"tf-acc-config","access":"write","secretsAccess":false,"configAccess":true,"expiresInDays":1}' \
  "$user_token" | jq -r .token)"

cat <<EOF
VAULTIC_API_URL=${VAULTIC_API_URL}
VAULTIC_TOKEN=${user_token}
VAULTIC_TEST_WORKSPACE=${workspace}
VAULTIC_TEST_CONFIG_TOKEN=${config_token}
EOF
