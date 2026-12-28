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
  if [ "$pod_ready" != "true" ]; then
    echo "Snappass pod not ready yet (pod_ready=${pod_ready:-empty}, attempt ${attempts}/${retries})"
  elif [ -z "$ip" ]; then
    echo "Snappass unit IP not available yet (attempt ${attempts}/${retries})"
  elif ! body=$(curl --silent --show-error --fail --max-time 3 "http://${ip}:5000"); then
    echo "Snappass HTTP request to http://${ip}:5000 failed (attempt ${attempts}/${retries})"
  elif ! grep -q "Snappass" <<<"$body"; then
    echo "Snappass HTTP response from http://${ip}:5000 did not contain 'Snappass' (attempt ${attempts}/${retries})"
  else
    break
  fi

  sleep 10
done

verify_exec_probes() {
  local sts_json ctr probe expected_level probe_json
  local -a containers

  sts_json=$(sg snap_microk8s "microk8s kubectl -n m get -o json statefulset/snappass-test")
  mapfile -t containers < <(jq -r '.spec.template.spec.containers[].name' <<<"$sts_json")
  if [ "${#containers[@]}" -eq 0 ]; then
    echo "No containers found in statefulset/snappass-test" >&2
    return 1
  fi

  for ctr in "${containers[@]}"; do
    if jq -e --arg ctr "$ctr" '
      .spec.template.spec.containers[]
      | select(.name == $ctr)
      | (.args // [])
      | any(.[]; . == "--http" or startswith("--http="))
    ' <<<"$sts_json" >/dev/null; then
      echo "Container ${ctr} in statefulset/snappass-test still passes --http" >&2
      return 1
    fi

    for probe in livenessProbe readinessProbe startupProbe; do
      if [ "$probe" = "readinessProbe" ]; then
        expected_level="ready"
      else
        expected_level="alive"
      fi

      probe_json=$(jq -c --arg ctr "$ctr" --arg probe "$probe" '
        .spec.template.spec.containers[]
        | select(.name == $ctr)
        | .[$probe]
      ' <<<"$sts_json")
      if [ -z "$probe_json" ] || [ "$probe_json" = "null" ]; then
        echo "Missing ${probe} on container ${ctr} in statefulset/snappass-test" >&2
        return 1
      fi

      if ! jq -e --arg level "$expected_level" '
        .exec.command == ["/charm/bin/pebble", "health", "--level", $level] and
        .httpGet == null and
        .tcpSocket == null and
        .grpc == null and
        (.timeoutSeconds | type == "number") and .timeoutSeconds > 0 and
        (.periodSeconds | type == "number") and .periodSeconds >= .timeoutSeconds and
        (.successThreshold | type == "number") and .successThreshold >= 1 and
        (.failureThreshold | type == "number") and .failureThreshold >= 1
      ' <<<"$probe_json" >/dev/null; then
        echo "Unexpected ${probe} shape on container ${ctr} in statefulset/snappass-test: ${probe_json}" >&2
        return 1
      fi
    done
  done
}

if [ "${EXPECT_EXEC_PROBES:-}" = "1" ]; then
  verify_exec_probes
fi
