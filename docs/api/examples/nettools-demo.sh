#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Démonstration cURL de l'API NetTools (nécessite curl et jq).
#   export NETTOOLS_URL=http://127.0.0.1:8742   # facultatif
#   export NETTOOLS_API_KEY=ntk_...             # jamais affichée
#   ./nettools-demo.sh [nom-du-groupe] [--apply]
# Sans --apply, aucune configuration n'est modifiée (dry-run puis refus 428).
set -euo pipefail
BASE="${NETTOOLS_URL:-http://127.0.0.1:8742}"
GROUP="${1:-Lab simulé}"
APPLY="${2:-}"
: "${NETTOOLS_API_KEY:?variable NETTOOLS_API_KEY absente}"
AUTH=(-H "Authorization: Bearer ${NETTOOLS_API_KEY}" -H "Content-Type: application/json")
api() { curl -sS "${AUTH[@]}" -X "$1" "${BASE}$2" ${3:+-d "$3"} "${@:4}"; }

echo "1. Authentification";       api GET /api/v1/me | jq -c '.data | {name, scopes}'
echo "2. Inventaire";             api GET '/api/v1/devices?limit=50' | jq -r '.data[] | "   \(.hostname)\t\(.ip)\t\(.vendor)"'
echo "3. Sélection du groupe"
GID=$(api GET /api/v1/groups | jq -r --arg n "$GROUP" '.data[] | select(.name==$n) | .id')
[ -n "$GID" ] || { echo "groupe introuvable : $GROUP" >&2; exit 1; }
echo "   $GROUP -> $GID"
echo "4. Lancement d'une opération"
JOB=$(api POST /api/v1/commands/run "{\"group_id\":\"$GID\",\"commands\":[\"show version\"]}" | jq -r .data.id)
echo "   job $JOB"
echo "5. Progression (SSE, coupée à la fin du job)"
curl -sSN "${AUTH[@]}" "${BASE}/api/v1/jobs/${JOB}/events" | while IFS= read -r line; do
  case "$line" in event:*) echo "   $line";; esac
  case "$line" in "event: job:succeeded"|"event: job:failed"|"event: job:cancelled") break;; esac
done
echo "6. Résultats";              api GET "/api/v1/jobs/${JOB}?wait_seconds=30" | jq -c '.data | {status, result: [.result[] | {ip, error, duration_ms}]}'
echo "7. Sauvegardes";            api POST '/api/v1/backups/run?wait=120' "{\"group_id\":\"$GID\"}" | jq -c '[.data.result[] | {id, status, file_size_bytes}]'
echo "8. Simulation (dry-run)"
PB=$(api GET /api/v1/playbooks | jq -r '.data[] | select(.name=="Demo NTP") | .id' | head -1)
if [ -z "$PB" ]; then
  PB=$(api POST /api/v1/playbooks "$(jq -n '{name:"Demo NTP", content:"name: Demo NTP\nsteps:\n  - name: conf\n    command: configure terminal\n  - name: ntp\n    command: ntp server 192.0.2.123\n  - name: end\n    command: end\n"}')" | jq -r .data.id)
fi
api POST "/api/v1/playbooks/${PB}/run?dry_run=true" "{\"group_id\":\"$GID\"}" | jq -c '.data | {dry_run, steps: [.preview.playbook.steps[].commands[]]}'
echo "9. Modification autorisée"
# Sans confirmation : 428 + jeton à usage unique lié à cette opération et ces cibles.
R=$(api POST "/api/v1/playbooks/${PB}/run?wait=120" "{\"group_id\":\"$GID\"}")
echo "$R" | jq -c '.error | {code, message}'
TOKEN=$(echo "$R" | jq -r '.error.details.confirmation_token // empty')
if [ "$APPLY" = "--apply" ] && [ -n "$TOKEN" ]; then
  api POST "/api/v1/playbooks/${PB}/run?wait=120" "{\"group_id\":\"$GID\"}" \
    -H "X-NetTools-Confirm: $TOKEN" -H "Idempotency-Key: demo-ntp-$GID" | jq -c 'if .data then .data | {id, status} else .error | {code, message} end'
fi
echo "10. Historique et audit"
api GET '/api/v1/jobs?limit=5' | jq -r '.data[] | "   job \(.operation)\t\(.status)"'
api GET '/api/v1/logs/audit?limit=5' | jq -r '(.data // [])[] | "   audit \(.action)\t\(.status)"'
