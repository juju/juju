#!/bin/bash
# Builds the jujud agent payload for the operator rock. This script is the
# jujud part's override-build body: craft-parts runs it in the part source
# directory, a copy of the repository tree without .git, so every build input
# must come from that copy or from the craft environment. Keeping the build out
# of rockcraft.yaml lets the shell static-analysis gates lint and exercise the
# CI metadata parser directly.

set -eux

export GOTOOLCHAIN=auto
export CGO_CFLAGS="-I${CRAFT_STAGE}/usr/include"
export CGO_LDFLAGS="-L${CRAFT_STAGE}/usr/lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}"

# The Makefile stamps the built binaries with their version identity by asking
# Git about the checked-out tree: the full SHA and the tree state come from
# .git, and the CI build number arrives as a host variable. A QA source payload
# has neither: the source-packaging job ships the source as a plain tarball
# without .git, and host environment variables do not cross the boundary into
# Rockcraft's managed LXD build. The packaging job therefore writes a generated
# .ci-build-info file next to rockcraft.yaml, carrying the exact full SHA,
# build number, derived Juju version, module mode and default image namespace
# of the packaged source.
#
# This script never sources the file. It parses it as data with a fixed
# allow-list and strict value validation, then passes the values to make as
# command-line variables. Without the file, the local build below runs
# without any CI identity.
ci_build_info="${CRAFT_PROJECT_DIR}/.ci-build-info"
if [ -f "${ci_build_info}" ]; then
  ci_git_commit=
  ci_short_git_commit=
  ci_build_number=
  ci_juju_version=
  ci_gomod_mode=
  ci_pull_oci_registry=
  ci_git_tree_state=
  ci_seen_keys=
  while IFS= read -r line || [ -n "${line}" ]; do
    case "${line}" in
    "" | "#"*)
      continue
      ;;
    esac
    key="${line%%=*}"
    value="${line#*=}"
    case "${key}" in
    "" | "${line}")
      echo "malformed line '${line}', expected KEY=VALUE in ${ci_build_info}" >&2
      exit 1
      ;;
    esac
    case " ${ci_seen_keys:-} " in
    *" ${key} "*)
      echo "duplicate key '${key}' in ${ci_build_info}" >&2
      exit 1
      ;;
    esac
    ci_seen_keys="${ci_seen_keys:-}${ci_seen_keys:+ }${key}"
    case "${key}" in
    GIT_COMMIT) ci_git_commit="${value}" ;;
    SHORT_GIT_COMMIT) ci_short_git_commit="${value}" ;;
    JUJU_BUILD_NUMBER) ci_build_number="${value}" ;;
    JUJU_VERSION) ci_juju_version="${value}" ;;
    JUJU_GOMOD_MODE) ci_gomod_mode="${value}" ;;
    PULL_OCI_REGISTRY) ci_pull_oci_registry="${value}" ;;
    GIT_TREE_STATE) ci_git_tree_state="${value}" ;;
    *)
      echo "unexpected key '${key}' in ${ci_build_info}" >&2
      exit 1
      ;;
    esac
  done <"${ci_build_info}"

  ci_fail() {
    echo "${ci_build_info}: $1" >&2
    exit 1
  }
  # Missing required keys: every allow-listed key must be present.
  for ci_key in GIT_COMMIT SHORT_GIT_COMMIT JUJU_BUILD_NUMBER \
    JUJU_VERSION JUJU_GOMOD_MODE PULL_OCI_REGISTRY GIT_TREE_STATE; do
    case " ${ci_seen_keys} " in
    *" ${ci_key} "*) ;;
    *) ci_fail "missing key '${ci_key}'" ;;
    esac
  done
  # GIT_COMMIT must be the full 40-character SHA and
  # SHORT_GIT_COMMIT its seven-character prefix.
  printf '%s' "${ci_git_commit}" | grep -qE '^[0-9a-f]{40}$' ||
    ci_fail "GIT_COMMIT '${ci_git_commit}' is not a full 40-character SHA"
  printf '%s' "${ci_short_git_commit}" | grep -qE '^[0-9a-f]{7}$' ||
    ci_fail "SHORT_GIT_COMMIT '${ci_short_git_commit}' is not a 7-character SHA prefix"
  [ "${ci_short_git_commit}" = "$(printf '%s' "${ci_git_commit}" | cut -c1-7)" ] ||
    ci_fail "SHORT_GIT_COMMIT '${ci_short_git_commit}' does not prefix GIT_COMMIT"
  # The build number must be a positive decimal number.
  case "${ci_build_number}" in
  '' | *[!0-9]* | 0)
    ci_fail "JUJU_BUILD_NUMBER '${ci_build_number}' is not a positive decimal number"
    ;;
  esac
  # JUJU_VERSION must equal the checked-out base version plus the build number,
  # so the image carries the same build-qualified version the QA client and
  # consumer tag use.
  ci_base_version="$(go run ./scripts/version)"
  [ "${ci_juju_version}" = "${ci_base_version}.${ci_build_number}" ] ||
    ci_fail "JUJU_VERSION '${ci_juju_version}' is not ${ci_base_version}.${ci_build_number}"
  case "${ci_gomod_mode}" in
  vendor | readonly) ;;
  *) ci_fail "JUJU_GOMOD_MODE '${ci_gomod_mode}' is not a known module mode" ;;
  esac
  case "${ci_pull_oci_registry}" in
  '' | /* | */ | *//* | *[!A-Za-z0-9._/-]*)
    ci_fail "PULL_OCI_REGISTRY '${ci_pull_oci_registry}' is not a valid image namespace"
    ;;
  */*) ;;
  *) ci_fail "PULL_OCI_REGISTRY '${ci_pull_oci_registry}' is not a namespaced image path" ;;
  esac
  # A source tarball is not a clean Git checkout: the QA packaging job
  # always builds from an archive.
  [ "${ci_git_tree_state}" = "archive" ] ||
    ci_fail "GIT_TREE_STATE '${ci_git_tree_state}' is not 'archive'"

  # The values are passed as make command-line variables: a plain '=' Makefile
  # assignment would silently override an environment value, and CGO_RPATH must
  # stay empty so the rock's binaries resolve their libraries from the standard
  # loader paths instead of the Docker image's /opt library directory.
  make go-agent-build CGO_RPATH= \
    GIT_COMMIT="${ci_git_commit}" \
    JUJU_BUILD_NUMBER="${ci_build_number}" \
    JUJU_GOMOD_MODE="${ci_gomod_mode}" \
    PULL_OCI_REGISTRY="${ci_pull_oci_registry}" \
    GIT_TREE_STATE="${ci_git_tree_state}"

  version="${ci_juju_version}"
else
  make go-agent-build CGO_RPATH=

  version="$(go run ./scripts/version)"
fi

craftctl set version="${version}"

bin_dir="_build/linux_$(go env GOARCH)/bin"
install -Dm0755 "${bin_dir}/jujud" "${CRAFT_PART_INSTALL}/usr/bin/jujud"
install -Dm0755 "${bin_dir}/jujuagentd" "${CRAFT_PART_INSTALL}/usr/bin/jujuagentd"
install -Dm0755 "${bin_dir}/jujuc" "${CRAFT_PART_INSTALL}/usr/bin/jujuc"
install -Dm0755 "${bin_dir}/containeragent" "${CRAFT_PART_INSTALL}/usr/bin/containeragent"
install -Dm0755 "${bin_dir}/pebble" "${CRAFT_PART_INSTALL}/usr/lib/juju/pebble"

# jujud dispatches on argv[0] to run the introspect command when invoked as
# "juju-introspect" (see cmd/jujud/run.go). A hard link is used instead of a
# symlink: the controller pod bind-mounts /usr/bin/juju-introspect from the
# charm volume, and a mount over a symlink resolves to its target, which would
# replace /usr/bin/jujud.
ln "${CRAFT_PART_INSTALL}/usr/bin/jujud" \
  "${CRAFT_PART_INSTALL}/usr/bin/juju-introspect"
