#!/usr/bin/env bash
# Démonstration sur une base locale dédiée ; aucune suppression automatique.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
case "${1:-}" in
  '') buyers=50; stock=10; workers=20 ;;
  --full) buyers=1000; stock=100; workers=200 ;;
  *) echo 'Usage : bash scripts/demo.sh [--full]' >&2; exit 2 ;;
esac
if [[ $# -gt 1 ]]; then exit 2; fi
set -a
source .env
set +a
# Refuser la base de développement et les serveurs distants. La base dédiée
# doit être créée par l'utilisateur avant le lancement.
demo_url="$(python3 - <<'PY'
import os, urllib.parse as u
s = os.environ.get('DEMO_DATABASE_URL') or os.environ['DATABASE_URL']
p = u.urlsplit(s)
if p.scheme not in ('postgres', 'postgresql') or p.hostname not in ('localhost','127.0.0.1','::1') or p.fragment or any(k!='sslmode' or v!='disable' for k,v in u.parse_qsl(p.query,keep_blank_values=True)):
    raise SystemExit('URL de démonstration locale simple obligatoire (sslmode=disable)')
if os.environ.get('DEMO_DATABASE_URL') and p.path != '/dropzone_demo':
    raise SystemExit('DEMO_DATABASE_URL doit désigner dropzone_demo')
print(u.urlunsplit(p._replace(path='/dropzone_demo', query='sslmode=disable')))
PY
)"
export DATABASE_URL="$demo_url"
unset demo_url
export PORT=18083
if [[ -n $(ss -H -ltn 'sport = :18083') ]]; then
  echo 'Port 18083 occupé : arrêter manuellement votre ancienne API.' >&2; exit 1
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/dropzone-demo.XXXXXXXX")
pid=''
stop_api() {
  if [[ -n $pid ]]; then
    if kill -0 "$pid" 2>/dev/null; then kill -TERM "$pid"; fi
    local result=0
    wait "$pid" || result=$?
    pid=''
    return "$result"
  fi
}
cleanup() {
  local rc=$?
  trap - EXIT
  stop_api || rc=1
  echo "Journaux de démonstration : $work"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
start_api() {
  local ttl=$1 failure=$2 name=$3
  if [[ -n $(ss -H -ltn 'sport = :18083') ]]; then echo 'Port occupé' >&2; return 1; fi
  RESERVATION_TTL="$ttl" EXPIRATION_INTERVAL=100ms PAYMENT_WORKERS=8 PAYMENT_FAILURE_PERCENT="$failure" "$work/api" > "$work/$name.log" 2>&1 &
  pid=$!
  for ((i=0;i<80;i++)); do
    if ! kill -0 "$pid" 2>/dev/null; then cat "$work/$name.log" >&2; return 1; fi
    if curl --max-time 1 -fsS http://127.0.0.1:18083/health >/dev/null 2>&1; then return 0; fi
    sleep .25
  done
  echo 'API indisponible' >&2; return 1
}
# Éviter qu’un compte vendeur hérité de l’environnement ne soit utilisé.
unset RUSH_SELLER_TOKEN RUSH_SELLER_EMAIL RUSH_SELLER_PASSWORD
printf 'Base locale dédiée : dropzone_demo\n'
go run ./cmd/migrate
go build -o "$work/api" ./cmd/api
go build -o "$work/rush" ./cmd/rush
start_api 10m 10 rush
# Au moins 50 workers pour le second scénario de doublons.
if ((workers<50)); then
  "$work/rush" -url http://127.0.0.1:18083 -stock "$stock" -buyers "$buyers" -workers "$workers" -scenario rush
  "$work/rush" -url http://127.0.0.1:18083 -workers 50 -scenario duplicate
else
  "$work/rush" -url http://127.0.0.1:18083 -stock "$stock" -buyers "$buyers" -workers "$workers" -scenario both
fi
stop_api
start_api 5s 0 expiration
python3 scripts/test_phase8_http.py --port 18083
python3 scripts/test_phase7_http.py --port 18083 --expected paid
stop_api
start_api 5s 100 refus
python3 scripts/test_phase7_http.py --port 18083 --expected payment_failed
stop_api
echo 'DÉMONSTRATION VALIDÉE — données conservées dans dropzone_demo.'
