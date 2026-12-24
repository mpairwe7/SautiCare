#!/usr/bin/env bash
# Local Asterisk/ARI lab path using committed telephony files. Does not
# invent a carrier DID and does not claim a live Ugandan trunk.
set -euo pipefail
cd "$(dirname "$0")/../.."
if [[ ${SAUTI_ENV:-} == production ]]; then
  echo "asterisk-lab: refusing production" >&2
  exit 1
fi
test -f telephony/asterisk/extensions.conf
test -f telephony/prompts/catalogue.yaml
if grep -q 'status: placeholder' telephony/prompts/catalogue.yaml; then
  echo "asterisk-lab: prompt catalogue remains placeholder until recordings exist"
fi
if grep -q 'sauti-coordinators-placeholder' telephony/asterisk/extensions.conf; then
  echo "asterisk-lab: coordinator dial remains a placeholder; production requires a non-placeholder backup dial"
fi
echo "asterisk-lab: committed dialplan is ready for a local Asterisk; no live Ugandan trunk was claimed"
if command -v asterisk >/dev/null; then
  echo "asterisk-lab: asterisk is on PATH; start it yourself against telephony/asterisk if you need ARI"
else
  echo "asterisk-lab: asterisk is not installed on this host; the software path is the committed dialplan"
fi
