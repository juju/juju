# run_bootstrap_controller_snap_path verifies that the published controller
# snap can be bootstrapped end-to-end through the snap store (channel mode).
#
# The client resolves the published `jujud` controller snap's version and
# revision from the store, then the controller machine downloads that exact
# revision itself during provisioning and cloud-init installs it from the file.
# This exercises the client-side resolution and the unified client/snap
# version-compatibility check, using --build-agent until task 4.4 pins packaged
# tools. The test verifies that:
#   1. The snap and assert pair is staged into snap-private storage under
#      /var/snap/jujud/current/snap/, and neither host source remains under
#      /var/lib/juju/snap/.
#   2. The snap is installed and runs as `jujud`.
run_bootstrap_controller_snap_path() {
  echo

  local name

  name="test-bootstrap-snap-channel"

  echo "==> Bootstrapping controller with the published jujud snap from the store: ${name}"
  juju bootstrap "${BOOTSTRAP_PROVIDER:-}" "${name}" \
    --controller-snap-channel=latest/edge \
    --build-agent
  echo "${name}" >>"${TEST_DIR}/jujus"

  # Switch to the controller model so we can SSH to machine 0 (the
  # bootstrap/controller machine) and verify the snap files and installation.
  juju switch "${name}:controller"

  echo "==> Verifying snap archive was staged into snap-private storage"

  # The machine downloads the resolved jujud revision and its assertion to the
  # snap dir, where cloud-init installs from them, stages the pair into
  # snap-private storage for the confined bootstrap worker, and then removes
  # both host sources.
  staged_check=$(juju exec -m controller --unit controller/0 -- ls -l /var/snap/jujud/current/snap)
  echo "${staged_check}"
  check_contains "${staged_check}" "jujud.snap"
  check_contains "${staged_check}" "jujud.assert"

  echo "==> Verifying the host snap sources were removed"

  # Once the snap-private hand-off completes, neither host source may remain.
  # The directory may already be gone, so assert each file's absence with a
  # remote test: a failed exec must fail the check rather than pass vacuously
  # through a masked listing.
  juju exec -m controller --unit controller/0 -- test ! -e /var/lib/juju/snap/jujud.snap
  juju exec -m controller --unit controller/0 -- test ! -e /var/lib/juju/snap/jujud.assert

  echo "==> Verifying snap was installed on the controller machine"

  snap_list=$(juju exec -m controller --unit controller/0 -- snap list)
  echo "${snap_list}"
  check_contains "${snap_list}" "jujud"

  # Clean up
  destroy_controller "${name}"
}

test_bootstrap_controller_snap_path() {
  if [ -n "$(skip 'test_bootstrap_controller_snap_path')" ]; then
    echo "==> SKIP: asked to skip test_bootstrap_controller_snap_path"
    return
  fi

  if [[ ${BOOTSTRAP_PROVIDER:-} == "k8s" || ${BOOTSTRAP_PROVIDER:-} == "microk8s" ]]; then
    echo "==> TEST SKIPPED: test_bootstrap_controller_snap_path, not supported on k8s controller"
    return
  fi

  (
    set_verbosity

    cd .. || exit

    run "run_bootstrap_controller_snap_path"
  )
}

# run_bootstrap_snap_resource_scaleout proves that the selected machine
# controller snap archive is delivered as a charm resource rather than from a
# snap store channel, and that a later controller unit consumes that
# association. It verifies that:
#   1. Bootstrap associates exactly one upload-origin `jujud-snap` file
#      resource (filename `jujud-snap.tar`) with the `controller` application.
#   2. The signed pair is retained in snap-private storage on the bootstrap
#      machine and both host sources were removed after staging.
#   3. `controller/0` runs the snap bootstrap installed, with no tracking
#      channel. controller/0 does not fetch the resource: the charm skips both
#      the fetch and the install when `snap list jujud` already succeeds, so it
#      has no unit resource cache.
#   4. A later controller unit, which has no snap, fetches the associated
#      jujud-snap.tar bundle into its unit cache and installs the same snap:
#      no tracking channel and the same numeric snapd revision.
#   5. The cached bundle's SHA384 equals the application resource fingerprint,
#      and its `jujud.snap` and `jujud.assert` members are byte-identical to
#      controller/0's snap-private staged copies.
# It asserts nothing about runtime configuration, controller identity, dqlite
# membership, service start, or readiness; those are later slices.
#
# Gating: the test skips unless CONTROLLER_CHARM_PATH_IAAS names a locally
# built, resource-declaring juju-controller charm. That charm archive is built
# in the juju-controller repository, which checked-in CI does not build or run
# here, so this test only runs where that charm is supplied. The bootstrap
# below uses store snap material, whose assertion the units ack before
# install, so only the signed delivery path is asserted here; the unsigned
# local-build path is exercised manually until the companion charm's install
# work completes.
run_bootstrap_snap_resource_scaleout() {
  echo

  local name

  name="test-bootstrap-snap-resource-scaleout"

  echo "==> Bootstrapping controller with the resource-declaring machine charm: ${name}"
  juju bootstrap "${BOOTSTRAP_PROVIDER:-}" "${name}" \
    --controller-snap-channel=latest/edge \
    --controller-charm-path "${CONTROLLER_CHARM_PATH_IAAS}" \
    --build-agent
  echo "${name}" >>"${TEST_DIR}/jujus"

  # Switch to the controller model so we can observe the application
  # association and exec onto both controller units.
  juju switch "${name}:controller"

  echo "==> Verifying the controller application has the selected snap resource"
  local app_resources fingerprint size revision resource_count
  app_resources=$(juju resources -m controller controller --format=yaml)
  echo "${app_resources}"
  check_contains "${app_resources}" "name: jujud-snap"
  check_contains "${app_resources}" "type: file"
  check_contains "${app_resources}" "origin: upload"

  resource_count=$(echo "${app_resources}" | yq -r '.resources | length')
  if [[ ${resource_count} -ne 1 ]]; then
    echo "ERROR: controller has ${resource_count} resources, expected exactly 1" >&2
    exit 1
  fi

  fingerprint=$(echo "${app_resources}" | yq -r '.resources[0].fingerprint')
  size=$(echo "${app_resources}" | yq -r '.resources[0].size')
  revision=$(echo "${app_resources}" | yq -r '.resources[0].revision')
  if [[ -z ${fingerprint} || ${fingerprint} == "null" ]]; then
    echo "ERROR: controller has no jujud-snap fingerprint" >&2
    exit 1
  fi
  if ! [[ ${size} =~ ^[0-9]+$ ]] || [[ ${size} -eq 0 ]]; then
    echo "ERROR: jujud-snap size '${size}' is not a positive size" >&2
    exit 1
  fi
  # An uploaded resource records no store revision: the state keeps NULL, the
  # resource view reports it as 0 and the CLI formats it as "0".
  if [[ ${revision} != "0" ]]; then
    echo "ERROR: jujud-snap revision is ${revision}, expected the unset upload revision 0" >&2
    exit 1
  fi
  echo "==> Associated resource: fingerprint=${fingerprint} size=${size} revision=${revision}"

  echo "==> Verifying the signed pair is retained snap-privately and the host sources are gone"
  local staged_check
  staged_check=$(juju exec -m controller --unit controller/0 -- ls -l /var/snap/jujud/current/snap)
  echo "${staged_check}"
  check_contains "${staged_check}" "jujud.snap"
  check_contains "${staged_check}" "jujud.assert"

  # The host directory may already be gone, so assert each file's absence with
  # a remote test: a failed exec must fail the check rather than pass vacuously
  # through a masked listing.
  juju exec -m controller --unit controller/0 -- test ! -e /var/lib/juju/snap/jujud.snap
  juju exec -m controller --unit controller/0 -- test ! -e /var/lib/juju/snap/jujud.assert

  echo "==> Verifying controller/0 runs the bootstrap-installed snap with the associated content"
  local snap0 tracking0 revision0
  snap0=$(juju exec -m controller --unit controller/0 -- snap list)
  echo "${snap0}"
  check_contains "${snap0}" "jujud"
  tracking0=$(echo "${snap0}" | awk '$1 == "jujud" {print $4}')
  if [[ ${tracking0} != "-" ]]; then
    echo "ERROR: controller/0 jujud snap tracks '${tracking0}', expected no channel" >&2
    exit 1
  fi
  revision0=$(echo "${snap0}" | awk '$1 == "jujud" {print $3}')
  if ! [[ ${revision0} =~ ^[0-9]+$ ]]; then
    echo "ERROR: controller/0 jujud snap revision '${revision0}' is not numeric" >&2
    exit 1
  fi

  echo "==> Adding a controller unit"
  juju add-unit -m controller controller -n 1
  wait_for_units_idle controller 2

  echo "==> Verifying controller/1 fetched and installed the associated resource"
  local snap1 tracking1 revision1
  snap1=$(juju exec -m controller --unit controller/1 -- snap list)
  echo "${snap1}"
  check_contains "${snap1}" "jujud"
  tracking1=$(echo "${snap1}" | awk '$1 == "jujud" {print $4}')
  if [[ ${tracking1} != "-" ]]; then
    echo "ERROR: controller/1 jujud snap tracks '${tracking1}', expected no channel" >&2
    exit 1
  fi
  revision1=$(echo "${snap1}" | awk '$1 == "jujud" {print $3}')
  if [[ ${revision1} != "${revision0}" ]]; then
    echo "ERROR: controller/1 jujud snap revision ${revision1} differs from controller/0's ${revision0}" >&2
    exit 1
  fi

  echo "==> Verifying the cached bundle fingerprint and its members"
  local cache1 bundle1 members snap0_hash assert0_hash snap1_member assert1_member
  # controller/1 had no snap, so the charm fetched the associated resource into
  # the unit cache and installed it. The uniter only keeps a download whose
  # SHA384 matches the resource fingerprint.
  cache1="/var/lib/juju/agents/unit-controller-1/resources/jujud-snap.tar"
  bundle1=$(juju exec -m controller --unit controller/1 -- sha384sum "${cache1}" | awk '{print $1}')
  if [[ ${bundle1} != "${fingerprint}" ]]; then
    echo "ERROR: controller/1 cached bundle ${bundle1} does not match the associated resource ${fingerprint}" >&2
    exit 1
  fi

  # The bundle's members must be byte-identical to the snap-private staged
  # copies controller/0 was installed from. Byte equality is observed through
  # SHA384: the staged copies on controller/0 against the members extracted
  # from the cached bundle on controller/1.
  snap0_hash=$(juju exec -m controller --unit controller/0 -- \
    sha384sum /var/snap/jujud/current/snap/jujud.snap | awk '{print $1}')
  assert0_hash=$(juju exec -m controller --unit controller/0 -- \
    sha384sum /var/snap/jujud/current/snap/jujud.assert | awk '{print $1}')
  members=$(juju exec -m controller --unit controller/1 -- \
    "tar -xOf ${cache1} jujud.snap | sha384sum; tar -xOf ${cache1} jujud.assert | sha384sum")
  echo "${members}"
  snap1_member=$(echo "${members}" | head -n1 | awk '{print $1}')
  assert1_member=$(echo "${members}" | tail -n1 | awk '{print $1}')
  if [[ ${snap1_member} != "${snap0_hash}" ]]; then
    echo "ERROR: bundle jujud.snap member ${snap1_member} differs from controller/0's staged snap ${snap0_hash}" >&2
    exit 1
  fi
  if [[ ${assert1_member} != "${assert0_hash}" ]]; then
    echo "ERROR: bundle jujud.assert member ${assert1_member} differs from controller/0's staged assertion ${assert0_hash}" >&2
    exit 1
  fi

  # Clean up
  destroy_controller "${name}"
}

test_bootstrap_snap_resource_scaleout() {
  if [ -n "$(skip 'test_bootstrap_snap_resource_scaleout')" ]; then
    echo "==> SKIP: asked to skip test_bootstrap_snap_resource_scaleout"
    return
  fi

  if [[ ${BOOTSTRAP_PROVIDER:-} == "k8s" || ${BOOTSTRAP_PROVIDER:-} == "microk8s" ]]; then
    echo "==> TEST SKIPPED: test_bootstrap_snap_resource_scaleout, not supported on k8s controller"
    return
  fi

  if [[ -z ${CONTROLLER_CHARM_PATH_IAAS:-} ]]; then
    echo "==> TEST SKIPPED: test_bootstrap_snap_resource_scaleout needs CONTROLLER_CHARM_PATH_IAAS"
    echo "    (the packed machine juju-controller charm that declares jujud-snap)"
    return
  fi

  (
    set_verbosity

    cd .. || exit

    run "run_bootstrap_snap_resource_scaleout"
  )
}
