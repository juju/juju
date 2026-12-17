#!/usr/bin/env bash

set -euxo pipefail

model_type="$1"
target_version="$2"
attempt=0
while true; do
  STATUS_JSON=$(juju status -m controller --format json || echo "{}")
  if [[ "$model_type" == "iaas" ]]; then
    UPDATED=$(echo "$STATUS_JSON" | jq -r '.machines["0"]["juju-status"].version')
  elif [[ "$model_type" == "caas" ]]; then
    UPDATED=$(echo "$STATUS_JSON" | jq -r '.applications.controller.units["controller/0"]["juju-status"].version')
  fi

  if [[ $UPDATED == $target_version* ]]; then
      break
  fi
  sleep 10
  attempt=$((attempt+1))
  if [ "$attempt" -eq 48 ]; then
      echo "Upgrade version check timed out"
      juju debug-log --replay --no-tail -m controller
      exit 1
  fi
done
