#!/usr/bin/env bash

set -euxo pipefail

retries=$1

attempts=0
while true; do
  if [ "$attempts" -eq "$retries" ]; then
    echo "Snappass health check timed out"
    exit 1
  fi
  attempts=$((attempts+1))

  pod_ready=$(sg snap_microk8s "microk8s kubectl -n m get -o json pod/snappass-test-0 | jq -r '(.status.containerStatuses | length > 0) and all(.status.containerStatuses[]; .ready == true)'" || echo "")
  ip=$(juju status --format json | jq -r '.applications["snappass-test"].units["snappass-test/0"].address // empty' || echo "")
  if [ "$pod_ready" = "true" ] && [ -n "$ip" ] && curl --silent --fail --max-time 3 "http://${ip}:5000" | grep -q "Snappass"; then
    break
  fi

  sleep 10
done
