#!/usr/bin/env bash
# Pictures the smoke build: the main window, the panels and the settings,
# plain and light, then veiled, dark and pinned. Usage: shots.sh <executable> <output directory>
set -euo pipefail
exe=$1 out=$2
for run in plain:true:light veiled:false:dark; do
  IFS=: read -r name plain theme <<<"$run"
  mkdir -p "$out/$name" "$out/data-$name"
  pinned=false
  if [ "$name" = veiled ]; then pinned=true; fi
  echo '{"Shown":true}' >"$out/data-$name/float.json"
  cat >"$out/data-$name/data.json" <<JSON
{"version":4,"stocks":["sh600519","sh000001","hk00700"],"fundGroups":[{"name":"默认","codes":["110022"]}],
"menuBar":"sh600519","plain":$plain,"pinned":$pinned,"unprotected":true,"aliases":{"sh600519":"gzmt","sh000001":"szzs","hk00700":"txkg"},
"holdings":{"sh600519":{"quantity":100,"cost":1280}}}
JSON
  # Held, so that no run asks for minute series.
  echo '{"Until":"2099-01-01T00:00:00Z","Codes":{},"Series":{}}' >"$out/data-$name/minute.json"
  LEEK_SHOTS="$out/$name" LEEK_THEME=$theme "$exe" -data "$out/data-$name"
  test -s "$out/$name/main.png" -a -s "$out/$name/panel.png" -a -s "$out/$name/settings.png"
  if [ "$pinned" = true ]; then test -s "$out/$name/float.png"; fi
  rm -r "$out/data-$name"
done
