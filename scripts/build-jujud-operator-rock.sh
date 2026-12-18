#!/bin/bash
# Builds the jujud agent payload for the operator rock. This script is the
# jujud part's override-build body: craft-parts runs it in the part source
# directory, a copy of the repository tree without .git, so every build input
# must come from that copy or from the craft environment. Keeping the build out
# of rockcraft.yaml lets the shell static-analysis gates lint and exercise the
# build-info parser directly.

set -eux

export GOTOOLCHAIN=auto
export CGO_CFLAGS="-I${CRAFT_STAGE}/usr/include"
export CGO_LDFLAGS="-L${CRAFT_STAGE}/usr/lib/${CRAFT_ARCH_TRIPLET_BUILD_FOR}"

# The Makefile stamps the built binaries with their version identity by asking
# Git about the checked-out tree: the full SHA and the tree state come from
# .git, and the CI build number arrives as a host variable. A packaged source
# payload has neither: the source-packaging job ships the source as a plain
# tarball without .git, and host environment variables do not cross the
# boundary into Rockcraft's managed LXD or Launchpad remote build. The
# packaging job therefore materialises a generated .juju-build-info file at
# the repository root, next to rockcraft.yaml, carrying the exact full SHA,
# build number, derived Juju version, module mode, default image namespace,
# archive tree state and source-payload digest of the packaged source.
#
# This script never sources the file. It parses it as data with a fixed
# allow-list and strict value validation, then passes the values to make as
# command-line variables. Without the file, the local build below runs
# without any CI identity.
build_info="${CRAFT_PROJECT_DIR}/.juju-build-info"
if [ -f "${build_info}" ]; then
  build_info_git_commit=
  build_info_short_git_commit=
  build_info_build_number=
  build_info_juju_version=
  build_info_gomod_mode=
  build_info_pull_oci_registry=
  build_info_git_tree_state=
  build_info_format_version=
  build_info_source_payload_sha256=
  build_info_seen_keys=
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
      echo "malformed line '${line}', expected KEY=VALUE in ${build_info}" >&2
      exit 1
      ;;
    esac
    case " ${build_info_seen_keys:-} " in
    *" ${key} "*)
      echo "duplicate key '${key}' in ${build_info}" >&2
      exit 1
      ;;
    esac
    build_info_seen_keys="${build_info_seen_keys:-}${build_info_seen_keys:+ }${key}"
    case "${key}" in
    GIT_COMMIT) build_info_git_commit="${value}" ;;
    SHORT_GIT_COMMIT) build_info_short_git_commit="${value}" ;;
    JUJU_BUILD_NUMBER) build_info_build_number="${value}" ;;
    JUJU_VERSION) build_info_juju_version="${value}" ;;
    JUJU_GOMOD_MODE) build_info_gomod_mode="${value}" ;;
    PULL_OCI_REGISTRY) build_info_pull_oci_registry="${value}" ;;
    GIT_TREE_STATE) build_info_git_tree_state="${value}" ;;
    FORMAT_VERSION) build_info_format_version="${value}" ;;
    SOURCE_PAYLOAD_SHA256) build_info_source_payload_sha256="${value}" ;;
    *)
      echo "unexpected key '${key}' in ${build_info}" >&2
      exit 1
      ;;
    esac
  done <"${build_info}"

  bi_fail() {
    echo "${build_info}: $1" >&2
    exit 1
  }
  # Missing required keys: every allow-listed key must be present.
  for bi_key in FORMAT_VERSION GIT_COMMIT SHORT_GIT_COMMIT JUJU_BUILD_NUMBER \
    JUJU_VERSION JUJU_GOMOD_MODE PULL_OCI_REGISTRY GIT_TREE_STATE \
    SOURCE_PAYLOAD_SHA256; do
    case " ${build_info_seen_keys} " in
    *" ${bi_key} "*) ;;
    *) bi_fail "missing key '${bi_key}'" ;;
    esac
  done
  # FORMAT_VERSION pins the schema the parser validates: an unknown record
  # must fail rather than be read with assumed meanings.
  [ "${build_info_format_version}" = "1" ] ||
    bi_fail "FORMAT_VERSION '${build_info_format_version}' is not supported (expected 1)"
  # GIT_COMMIT must be the full 40-character SHA and
  # SHORT_GIT_COMMIT its seven-character prefix.
  printf '%s' "${build_info_git_commit}" | grep -qE '^[0-9a-f]{40}$' ||
    bi_fail "GIT_COMMIT '${build_info_git_commit}' is not a full 40-character SHA"
  printf '%s' "${build_info_short_git_commit}" | grep -qE '^[0-9a-f]{7}$' ||
    bi_fail "SHORT_GIT_COMMIT '${build_info_short_git_commit}' is not a 7-character SHA prefix"
  [ "${build_info_short_git_commit}" = "$(printf '%s' "${build_info_git_commit}" | cut -c1-7)" ] ||
    bi_fail "SHORT_GIT_COMMIT '${build_info_short_git_commit}' does not prefix GIT_COMMIT"
  # SOURCE_PAYLOAD_SHA256 is the digest of the verified source payload the
  # record was materialised from; a 64-character lowercase hex digest.
  printf '%s' "${build_info_source_payload_sha256}" | grep -qE '^[0-9a-f]{64}$' ||
    bi_fail "SOURCE_PAYLOAD_SHA256 '${build_info_source_payload_sha256}' is not a 64-character SHA-256 digest"
  # The build number must be a decimal number: 0 is the unqualified release
  # version, a positive number the build-qualified QA version.
  case "${build_info_build_number}" in
  '' | *[!0-9]*)
    bi_fail "JUJU_BUILD_NUMBER '${build_info_build_number}' is not a decimal number"
    ;;
  esac
  # JUJU_VERSION must match the checked-out base version under the build
  # number's policy: 0 keeps the unqualified release version, and a positive
  # build number appends itself, so the image carries the same
  # build-qualified version the QA client and consumer tag use.
  bi_base_version="$(go run ./scripts/version)"
  if [ "${build_info_build_number}" = "0" ]; then
    [ "${build_info_juju_version}" = "${bi_base_version}" ] ||
      bi_fail "JUJU_VERSION '${build_info_juju_version}' is not ${bi_base_version}"
  else
    [ "${build_info_juju_version}" = "${bi_base_version}.${build_info_build_number}" ] ||
      bi_fail "JUJU_VERSION '${build_info_juju_version}' is not ${bi_base_version}.${build_info_build_number}"
  fi
  case "${build_info_gomod_mode}" in
  vendor | readonly) ;;
  *) bi_fail "JUJU_GOMOD_MODE '${build_info_gomod_mode}' is not a known module mode" ;;
  esac
  case "${build_info_pull_oci_registry}" in
  '' | /* | */ | *//* | *[!A-Za-z0-9._/-]*)
    bi_fail "PULL_OCI_REGISTRY '${build_info_pull_oci_registry}' is not a valid image namespace"
    ;;
  */*) ;;
  *) bi_fail "PULL_OCI_REGISTRY '${build_info_pull_oci_registry}' is not a namespaced image path" ;;
  esac
  # A source tarball is not a clean Git checkout: the packaged-source jobs
  # always build from an archive.
  [ "${build_info_git_tree_state}" = "archive" ] ||
    bi_fail "GIT_TREE_STATE '${build_info_git_tree_state}' is not 'archive'"

  # The validated record is installed unchanged as the rock's portable
  # provenance attestation: archive and registry inspectors can extract and
  # compare it on amd64, arm64, s390x and ppc64le without executing a
  # foreign jujud binary.
  install -Dm0644 "${build_info}" \
    "${CRAFT_PART_INSTALL}/usr/share/juju/operator-rock-build-info"

  # The values are passed as make command-line variables: a plain '=' Makefile
  # assignment would silently override an environment value, and CGO_RPATH must
  # stay empty so the rock's binaries resolve their libraries from the standard
  # loader paths instead of the Docker image's /opt library directory.
  make go-agent-build CGO_RPATH= \
    GIT_COMMIT="${build_info_git_commit}" \
    JUJU_BUILD_NUMBER="${build_info_build_number}" \
    JUJU_GOMOD_MODE="${build_info_gomod_mode}" \
    PULL_OCI_REGISTRY="${build_info_pull_oci_registry}" \
    GIT_TREE_STATE="${build_info_git_tree_state}"

  version="${build_info_juju_version}"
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
