#!/bin/bash
set -euo pipefail

project_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
metadata_py="${project_dir}/scripts/snap/build_metadata.py"

# An earlier build step (such as jujud or the Go plugin) may have computed
# the metadata first so the linker flags and the adopted snap version come
# from the same observation of the source tree. When CRAFT_STAGE is set,
# cache the computed metadata there so subsequent parts read the same file.
metadata_file="${JUJU_BUILD_METADATA_FILE:-}"
if [[ -z ${metadata_file} && -n ${CRAFT_STAGE:-} ]]; then
	metadata_file="${CRAFT_STAGE}/build-metadata.json"
fi
if [[ -z ${metadata_file} && -n ${SNAPCRAFT_PART_BUILD:-} ]]; then
	metadata_file="${SNAPCRAFT_PART_BUILD}/build-metadata.json"
fi
if [[ -n ${metadata_file} && -f ${metadata_file} ]]; then
	metadata="$(python3 "${metadata_py}" --input "${metadata_file}" --format shell)"
elif [[ -n ${metadata_file} ]]; then
	metadata="$(python3 "${metadata_py}" --project-dir "${project_dir}" --output "${metadata_file}" --format shell)"
else
	metadata="$(python3 "${metadata_py}" --project-dir "${project_dir}" --format shell)"
fi
eval "${metadata}"

# shellcheck disable=SC2154  # assigned by eval above
go_ldflags='-s -w -extldflags "-static"'
if [[ ${CGO_ENABLED:-0} == "1" ]]; then
	go_ldflags="${go_ldflags} -linkmode \"external\""
fi
# shellcheck disable=SC2154  # assigned by eval above
export GO_LDFLAGS="${go_ldflags} -X github.com/juju/juju/version.GitCommit=${git_commit} -X github.com/juju/juju/version.GitTreeState=${git_tree_state} -X github.com/juju/juju/version.Grade=${grade} -X github.com/juju/juju/version.build=${build} -X github.com/juju/juju/cloudconfig/podcfg.JujudOCINamespace=${oci_namespace}"

part_name="${CRAFT_PART_NAME:-${SNAPCRAFT_PART_NAME:-}}"
if [[ -z ${part_name} || ${part_name} == "juju" ]]; then
	# shellcheck disable=SC2154  # assigned by eval above
	echo "Adopting snap version ${version} (grade ${grade})"
	if command -v craftctl >/dev/null 2>&1; then
		craftctl set version="${version}"
		craftctl set grade="${grade}"
	else
		snapcraftctl set-version "${version}"
		snapcraftctl set-grade "${grade}"
	fi
fi
