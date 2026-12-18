# Static analysis for the operator rock's generated build-info record.
# The .juju-build-info parser lives in scripts/build-jujud-operator-rock.sh,
# the jujud part's build script, which the root rockcraft.yaml's
# override-build invokes. QA only ever supplies valid metadata, so without
# this gate a regression in one of the parser's fail-closed guards would
# pass every PR check and only surface as a Jenkins packaging failure. This
# check executes the script against fixture metadata files with go, make and
# craftctl stubbed, so no Rockcraft or LXD dependency is needed. The same
# run exercises the make-side record lifecycle with git, go and Rockcraft
# stubbed: publisher records are preserved, locally generated records are
# refreshed and cleaned up, and a source without Git cannot generate one.

# run_operator_rock_build_info_fixtures executes the build script against
# one valid fixture, one fixture per validation guard, and the no-file
# local case, asserting the outcome and the specific message of each
# guard so the routing between them stays pinned.
run_operator_rock_build_info_fixtures() {
  local work key
  work=$(mktemp -d)
  fixture_dir=${work}
  fixture_stubs=${work}/stubs
  fixture_project_dir=${work}/project
  fixture_part_src=${work}/part-src
  fixture_install_dir=${work}/install
  fixture_stub_log=${work}/stub.log
  fixture_craftctl_log=${work}/craftctl.log
  fixture_files=${work}/fixtures
  mat_git_log=${work}/git.log
  fixture_repo_root=${PWD}
  mkdir -p "${fixture_stubs}" "${fixture_files}"

  build_script=${PWD}/scripts/build-jujud-operator-rock.sh
  [ -f "${build_script}" ] || {
    echo "scripts/build-jujud-operator-rock.sh is missing" >&2
    exit 1
  }
  # The canonical rock project lives at the repository root: a moved-back
  # nested project or an out-of-root source reference would break the
  # self-contained layout the local, QA and remote builders share.
  [ -f "${PWD}/rockcraft.yaml" ] || {
    echo "rockcraft.yaml is missing at the repository root" >&2
    exit 1
  }
  grep -qF 'source: .' rockcraft.yaml || {
    echo "rockcraft.yaml does not take its source from the repository root" >&2
    exit 1
  }
  # The rock must invoke this script: a renamed script or a broken
  # override-build shim would otherwise only fail inside a real
  # Rockcraft build.
  grep -qF 'bash "${CRAFT_PART_SRC}/scripts/build-jujud-operator-rock.sh"' \
    rockcraft.yaml || {
    echo "rockcraft.yaml does not invoke scripts/build-jujud-operator-rock.sh" >&2
    exit 1
  }

  # go and make record their arguments together; craftctl records its
  # unprefixed arguments separately so successful version checks are exact.
  # go answers the two queries the build script makes.
  {
    echo '#!/bin/sh'
    echo 'printf "%s\n" "$*" >> "$CI_STUB_LOG"'
  } >"${fixture_stubs}/make"
  {
    echo '#!/bin/sh'
    echo 'printf "%s\n" "go $*" >> "$CI_STUB_LOG"'
    echo 'case "$1 $2" in'
    echo '  "run ./scripts/version") echo "4.2-beta1" ;;'
    echo '  "run scripts/version/main.go") echo "4.2-beta1" ;;'
    echo '  "env GOARCH") echo "amd64" ;;'
    echo '  *) echo "unexpected go invocation: $*" >&2; exit 1 ;;'
    echo 'esac'
  } >"${fixture_stubs}/go"
  {
    echo '#!/bin/sh'
    echo 'printf "%s\n" "$*" >> "$CI_CRAFTCTL_LOG"'
  } >"${fixture_stubs}/craftctl"
  # MAT_GIT_FAIL and MAT_GIT_NO_HEAD simulate missing Git history;
  # MAT_GIT_ROOT simulates finding a repository in a parent directory.
  {
    echo '#!/bin/sh'
    echo 'printf "%s\n" "git $*" >> "$MAT_GIT_LOG"'
    echo '[ "$MAT_GIT_FAIL" = "1" ] && exit 1'
    echo 'project_dir=$2'
    echo 'shift 2'
    echo 'case "$1 $2" in'
    echo '  "rev-parse --show-toplevel") echo "${MAT_GIT_ROOT:-$project_dir}" ;;'
    echo '  "rev-parse --verify")'
    echo '    [ "${MAT_GIT_NO_HEAD:-0}" = 1 ] && exit 1'
    echo '    echo "0123456789abcdef0123456789abcdef01234567" ;;'
    echo '  "archive HEAD") printf "archive-bytes" ;;'
    echo '  *) echo "unexpected git invocation: $*" >&2; exit 1 ;;'
    echo 'esac'
  } >"${fixture_stubs}/git"
  {
    echo '#!/bin/sh'
    echo 'exit 0'
  } >"${fixture_stubs}/lxc"
  {
    echo '#!/bin/sh'
    echo '[ "$1" = pack ] || exit 1'
    echo 'cp .juju-build-info "$ROCK_INFO_CAPTURE" || exit 1'
    echo '[ "${ROCK_FAIL:-0}" = 1 ] && exit 1'
    echo 'version=$(sed -n "s/^JUJU_VERSION=//p" .juju-build-info)'
    echo '[ -n "$version" ] || exit 1'
    echo ': > "jujud-operator_${version}_amd64.rock"'
  } >"${fixture_stubs}/rockcraft"
  chmod +x "${fixture_stubs}/make" "${fixture_stubs}/go" "${fixture_stubs}/craftctl" \
    "${fixture_stubs}/git" "${fixture_stubs}/lxc" "${fixture_stubs}/rockcraft"

  _valid_build_fixture >"${fixture_files}/valid"
  {
    echo '# generated-file'
    _valid_build_fixture
  } >"${fixture_files}/marked-valid"
  {
    _valid_build_fixture
    echo 'GIT_COMMIT=fedcba9876543210fedcba9876543210fedcba98'
  } >"${fixture_files}/duplicate-key"
  {
    _valid_build_fixture
    echo 'EXTRA=surprise'
  } >"${fixture_files}/unexpected-key"
  {
    _valid_build_fixture
    echo '=oops'
  } >"${fixture_files}/empty-key"
  {
    _valid_build_fixture
    echo 'GIT_COMMIT'
  } >"${fixture_files}/missing-equals"
  _valid_build_fixture |
    sed -e 's/^GIT_COMMIT=0123456789abcdef0123456789abcdef01234567$/GIT_COMMIT=0123456789abcdef0123456789abcdef0123456/' \
      >"${fixture_files}/short-commit"
  _valid_build_fixture |
    sed -e 's/^SHORT_GIT_COMMIT=0123456$/SHORT_GIT_COMMIT=01234567/' \
      >"${fixture_files}/long-short-commit"
  _valid_build_fixture |
    sed -e 's/^SHORT_GIT_COMMIT=0123456$/SHORT_GIT_COMMIT=7654321/' \
      >"${fixture_files}/unrelated-short-commit"
  _valid_build_fixture |
    sed -e 's/^JUJU_BUILD_NUMBER=42$/JUJU_BUILD_NUMBER=x/' \
      >"${fixture_files}/alpha-build-number"
  # Build number 0 is the release identity: JUJU_VERSION must be the
  # unqualified base version, not a build-qualified one.
  _valid_build_fixture |
    sed -e 's/^JUJU_BUILD_NUMBER=42$/JUJU_BUILD_NUMBER=0/' \
      -e 's/^JUJU_VERSION=4.2-beta1.42$/JUJU_VERSION=4.2-beta1/' \
      >"${fixture_files}/release-build-number"
  _valid_build_fixture |
    sed -e 's/^JUJU_BUILD_NUMBER=42$/JUJU_BUILD_NUMBER=0/' \
      >"${fixture_files}/zero-build-number-version-mismatch"
  _valid_build_fixture |
    sed -e 's/^JUJU_VERSION=4.2-beta1.42$/JUJU_VERSION=4.2-beta1.43/' \
      >"${fixture_files}/version-mismatch"
  _valid_build_fixture |
    sed -e 's/^FORMAT_VERSION=1$/FORMAT_VERSION=2/' \
      >"${fixture_files}/unknown-format-version"
  _valid_build_fixture |
    sed -e 's/^SOURCE_PAYLOAD_SHA256=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef$/SOURCE_PAYLOAD_SHA256=0123456789abcdef/' \
      >"${fixture_files}/short-source-payload-sha256"
  _valid_build_fixture |
    sed -e 's/^JUJU_GOMOD_MODE=vendor$/JUJU_GOMOD_MODE=mod/' \
      >"${fixture_files}/unknown-gomod-mode"
  _valid_build_fixture |
    sed -e 's|^PULL_OCI_REGISTRY=.*|PULL_OCI_REGISTRY=registry.example|' \
      >"${fixture_files}/unnamespaced-registry"
  _valid_build_fixture |
    sed -e 's|^PULL_OCI_REGISTRY=.*|PULL_OCI_REGISTRY=/absolute/path|' \
      >"${fixture_files}/absolute-registry"
  _valid_build_fixture |
    sed -e 's/^GIT_TREE_STATE=archive$/GIT_TREE_STATE=clean/' \
      >"${fixture_files}/dirty-tree-state"

  # The happy path: the CI identity must reach make as command-line
  # variables, the version must be stamped build-qualified, and the
  # install step must have run end to end.
  _run_build_fixture valid ok \
    "GIT_COMMIT=0123456789abcdef0123456789abcdef01234567" \
    "JUJU_BUILD_NUMBER=42" \
    "JUJU_GOMOD_MODE=vendor" \
    "PULL_OCI_REGISTRY=public.ecr.aws/jujuqabot/build-0123456" \
    "GIT_TREE_STATE=archive" \
    "CGO_RPATH="
  _assert_craftctl_version "4.2-beta1.42"
  for bin in jujud jujuagentd jujuc containeragent juju-introspect; do
    if [ ! -e "${fixture_install_dir}/usr/bin/${bin}" ]; then
      echo "fixture 'valid': ${bin} was not installed" >&2
      exit 1
    fi
  done
  # The exact validated record must be installed unchanged as the rock's
  # portable provenance attestation.
  _assert_portable_record

  # A locally generated marker must also survive in the portable record.
  _run_build_fixture marked-valid ok
  _assert_craftctl_version "4.2-beta1.42"
  _assert_portable_record

  # The release identity is the unqualified version with build number 0:
  # the record must validate and install the same way.
  _run_build_fixture release-build-number ok \
    "JUJU_BUILD_NUMBER=0" \
    "JUJU_GOMOD_MODE=vendor" \
    "PULL_OCI_REGISTRY=public.ecr.aws/jujuqabot/build-0123456" \
    "GIT_TREE_STATE=archive" \
    "CGO_RPATH="
  _assert_craftctl_version "4.2-beta1"
  _assert_portable_record

  # Each guard must fail the build with its own message.
  _run_build_fixture duplicate-key fail "duplicate key 'GIT_COMMIT'"
  _run_build_fixture unexpected-key fail "unexpected key 'EXTRA'"

  # Malformed lines must be blamed on the line shape, not misrouted to
  # the duplicate-key or value guards: an empty key and a line without
  # an equals sign both fail before any key interpretation.
  _run_build_fixture empty-key fail "malformed line '=oops'"
  _run_build_fixture missing-equals fail "malformed line 'GIT_COMMIT'"

  # Every allow-listed key must be required: one fixture per key with
  # that line removed.
  for key in FORMAT_VERSION GIT_COMMIT SHORT_GIT_COMMIT JUJU_BUILD_NUMBER \
    JUJU_VERSION JUJU_GOMOD_MODE PULL_OCI_REGISTRY GIT_TREE_STATE \
    SOURCE_PAYLOAD_SHA256; do
    _valid_build_fixture | grep -v "^${key}=" >"${fixture_files}/missing-${key}"
    _run_build_fixture "missing-${key}" fail "missing key '${key}'"
  done

  _run_build_fixture short-commit fail "is not a full 40-character SHA"
  _run_build_fixture long-short-commit fail "is not a 7-character SHA prefix"
  _run_build_fixture unrelated-short-commit fail "does not prefix GIT_COMMIT"
  _run_build_fixture short-source-payload-sha256 fail \
    "SOURCE_PAYLOAD_SHA256 '0123456789abcdef' is not a 64-character SHA-256 digest"
  _run_build_fixture alpha-build-number fail "is not a decimal number"
  _run_build_fixture zero-build-number-version-mismatch fail "is not 4.2-beta1"
  _run_build_fixture version-mismatch fail "is not 4.2-beta1.42"
  _run_build_fixture unknown-format-version fail \
    "FORMAT_VERSION '2' is not supported (expected 1)"
  _run_build_fixture unknown-gomod-mode fail "is not a known module mode"
  _run_build_fixture unnamespaced-registry fail "is not a namespaced image path"
  _run_build_fixture absolute-registry fail "is not a valid image namespace"
  _run_build_fixture dirty-tree-state fail "GIT_TREE_STATE 'clean' is not 'archive'"

  # Without the metadata file the rock keeps the local behaviour: no
  # CI variables reach make, the version stays unqualified, and no
  # provenance record is installed.
  _run_build_fixture none ok
  _assert_craftctl_version "4.2-beta1"
  if grep -q "GIT_COMMIT=" "${fixture_stub_log}"; then
    echo "fixture 'none': the local build must not receive CI variables" >&2
    exit 1
  fi
  if [ -e "${fixture_install_dir}/usr/share/juju/operator-rock-build-info" ]; then
    echo "fixture 'none': the local build must not install a provenance record" >&2
    exit 1
  fi

  # Publisher records are authoritative; marked local records are refreshed.

  # Non-regular records, including dangling symlinks, are never overwritten.
  mkdir "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture fail -- "is not a regular file"
  if [ ! -d "${fixture_project_dir}/.juju-build-info" ] || [ -s "${mat_git_log}" ]; then
    echo "materialisation modified a non-regular record" >&2
    exit 1
  fi
  rmdir "${fixture_project_dir}/.juju-build-info"
  ln -s "${fixture_dir}/missing-record" "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture fail -- "is not a regular file"
  if [ ! -L "${fixture_project_dir}/.juju-build-info" ] || [ -s "${mat_git_log}" ]; then
    echo "materialisation modified a dangling symlink" >&2
    exit 1
  fi
  rm -f "${fixture_project_dir}/.juju-build-info"

  # An existing record is used untouched: same bytes, and git is not
  # consulted.
  printf 'FORMAT_VERSION=1\n' >"${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture ok --
  if [ "$(cat "${fixture_project_dir}/.juju-build-info")" != "FORMAT_VERSION=1" ]; then
    echo "materialisation must not overwrite an existing record" >&2
    exit 1
  fi
  if [ -s "${mat_git_log}" ]; then
    echo "materialisation consulted git despite an existing record" >&2
    exit 1
  fi

  # A marker anywhere other than the first line does not claim ownership.
  printf 'FORMAT_VERSION=1\n# generated-file\n' >"${fixture_project_dir}/.juju-build-info"
  cp "${fixture_project_dir}/.juju-build-info" "${fixture_files}/marker-not-first"
  _run_materialise_fixture ok --
  if ! cmp -s "${fixture_files}/marker-not-first" "${fixture_project_dir}/.juju-build-info" ||
    [ -s "${mat_git_log}" ]; then
    echo "materialisation modified an unmarked record" >&2
    exit 1
  fi

  # A numbered local build derives the exact validated schema.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture ok "JUJU_BUILD_NUMBER=42" --
  _assert_materialised_record 42 ".42" readonly ghcr.io/juju

  # Refresh a marked record with the current build settings.
  printf '# generated-file\nJUJU_BUILD_NUMBER=99\n' >"${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture ok "JUJU_BUILD_NUMBER=42" --
  _assert_materialised_record 42 ".42" readonly ghcr.io/juju

  # Unnumbered and zero builds derive the unqualified release identity.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture ok --
  _assert_materialised_record 0 "" readonly ghcr.io/juju
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture ok "JUJU_BUILD_NUMBER=0" --
  _assert_materialised_record 0 "" readonly ghcr.io/juju

  # The make defaults can be overridden the same way the Makefile allows.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture ok "JUJU_BUILD_NUMBER=42" \
    "JUJU_GOMOD_MODE=vendor" "PULL_OCI_REGISTRY=example.com/juju" --
  _assert_materialised_record 42 ".42" vendor example.com/juju

  # A malformed build number fails before anything is written.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture fail "JUJU_BUILD_NUMBER=x" -- "is not a decimal number"
  if [ -e "${fixture_project_dir}/.juju-build-info" ]; then
    echo "materialisation wrote a record despite the invalid build number" >&2
    exit 1
  fi

  # A source without Git cannot generate a record.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_materialise_fixture fail "MAT_GIT_FAIL=1" -- "has no Git history"
  if [ -e "${fixture_project_dir}/.juju-build-info" ]; then
    echo "materialisation fabricated a record without Git history" >&2
    exit 1
  fi

  # Git discovery must not use an unrelated repository in a parent directory.
  _run_materialise_fixture fail "MAT_GIT_ROOT=${fixture_dir}" -- "has no Git history"
  if [ -e "${fixture_project_dir}/.juju-build-info" ]; then
    echo "materialisation used a parent repository" >&2
    exit 1
  fi

  _run_materialise_fixture fail "MAT_GIT_NO_HEAD=1" -- "has no Git history"
  if [ -e "${fixture_project_dir}/.juju-build-info" ]; then
    echo "materialisation fabricated a record without a Git commit" >&2
    exit 1
  fi

  # A failed refresh leaves the existing marked record untouched.
  printf '# generated-file\nold record\n' >"${fixture_project_dir}/.juju-build-info"
  cp "${fixture_project_dir}/.juju-build-info" "${fixture_files}/marked-old"
  _run_materialise_fixture fail "MAT_GIT_FAIL=1" -- "has no Git history"
  if ! cmp -s "${fixture_files}/marked-old" "${fixture_project_dir}/.juju-build-info"; then
    echo "failed materialisation modified the existing record" >&2
    exit 1
  fi

  # A successful pack removes only its marked source record, after Rockcraft
  # has consumed it and the archive has been moved to the build directory.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_pack_fixture ok "JUJU_BUILD_NUMBER=42" --
  _assert_materialised_record 42 ".42" readonly ghcr.io/juju "${fixture_dir}/pack-build-info"
  if [ -e "${fixture_project_dir}/.juju-build-info" ] ||
    [ ! -f "${fixture_dir}/_build/rocks/jujud-operator_4.2-beta1.42_amd64.rock" ]; then
    echo "local pack did not clean up its record and move the archive" >&2
    exit 1
  fi

  # An unmarked publisher record survives the pack byte-for-byte and is
  # passed to Rockcraft unchanged, without consulting Git.
  cp "${fixture_files}/valid" "${fixture_project_dir}/.juju-build-info"
  _run_pack_fixture ok "JUJU_BUILD_NUMBER=42" "MAT_GIT_FAIL=1" --
  if ! cmp -s "${fixture_files}/valid" "${fixture_project_dir}/.juju-build-info" ||
    ! cmp -s "${fixture_files}/valid" "${fixture_dir}/pack-build-info" ||
    [ -s "${mat_git_log}" ]; then
    echo "pack modified a publisher-provided record" >&2
    exit 1
  fi

  _run_pack_fixture fail "JUJU_BUILD_NUMBER=42" "MAT_GIT_FAIL=1" "ROCK_FAIL=1" --
  if ! cmp -s "${fixture_files}/valid" "${fixture_project_dir}/.juju-build-info"; then
    echo "failed pack modified a publisher-provided record" >&2
    exit 1
  fi

  # The marker is recognised only on the first line during cleanup too.
  {
    _valid_build_fixture
    echo '# generated-file'
  } >"${fixture_project_dir}/.juju-build-info"
  cp "${fixture_project_dir}/.juju-build-info" "${fixture_files}/marker-not-first"
  _run_pack_fixture ok "JUJU_BUILD_NUMBER=42" "MAT_GIT_FAIL=1" --
  if ! cmp -s "${fixture_files}/marker-not-first" "${fixture_project_dir}/.juju-build-info"; then
    echo "pack removed a record without a first-line marker" >&2
    exit 1
  fi

  # A failed pack retains the marked record, which can be refreshed on retry.
  rm -f "${fixture_project_dir}/.juju-build-info"
  _run_pack_fixture fail "JUJU_BUILD_NUMBER=42" "ROCK_FAIL=1" --
  _assert_materialised_record 42 ".42" readonly ghcr.io/juju

  _run_pack_fixture ok "JUJU_BUILD_NUMBER=43" --
  _assert_materialised_record 43 ".43" readonly ghcr.io/juju "${fixture_dir}/pack-build-info"
  if [ -e "${fixture_project_dir}/.juju-build-info" ]; then
    echo "retry did not clean up the refreshed local record" >&2
    exit 1
  fi

  _run_pack_fixture fail "MAT_GIT_FAIL=1" -- "has no Git history"
  if [ -e "${fixture_project_dir}/.juju-build-info" ]; then
    echo "pack fabricated a record without Git history" >&2
    exit 1
  fi

  rm -rf "${work}"
}

# _run_build_fixture executes the build script in a sandbox against the
# named fixture under the fixture directory ("none" removes the metadata
# file). The second argument is the expected outcome, ok or fail; the
# remaining arguments are fixed strings that must appear in stderr or the
# non-craftctl stub log of the run.
_run_build_fixture() {
  local name outcome pattern result
  name=${1:?fixture name required}
  outcome=${2:?expected outcome required}
  shift 2

  # Reset the sandbox for the fixture: a fresh part source with the dummy agent
  # binaries the install step copies, a fresh project directory, and empty stub
  # logs.
  rm -rf "${fixture_part_src}" "${fixture_install_dir}" "${fixture_project_dir}"
  mkdir -p "${fixture_part_src}/_build/linux_amd64/bin" \
    "${fixture_install_dir}" "${fixture_project_dir}"
  local bin
  for bin in jujud jujuagentd jujuc containeragent pebble; do
    : >"${fixture_part_src}/_build/linux_amd64/bin/${bin}"
  done
  : >"${fixture_stub_log}"
  : >"${fixture_craftctl_log}"
  if [ "${name}" != "none" ]; then
    cp "${fixture_files}/${name}" "${fixture_project_dir}/.juju-build-info"
  fi

  if (
    cd "${fixture_part_src}" &&
      CI_STUB_LOG="${fixture_stub_log}" \
        CI_CRAFTCTL_LOG="${fixture_craftctl_log}" \
        PATH="${fixture_stubs}:${PATH}" \
        CRAFT_STAGE="${fixture_dir}/stage" \
        CRAFT_ARCH_TRIPLET_BUILD_FOR="x86_64-linux-gnu" \
        CRAFT_PROJECT_DIR="${fixture_project_dir}" \
        CRAFT_PART_INSTALL="${fixture_install_dir}" \
        bash "${build_script}"
  ) >"${fixture_dir}/stdout" 2>"${fixture_dir}/stderr"; then
    result=ok
  else
    result=fail
  fi
  if [ "${result}" != "${outcome}" ]; then
    echo "fixture '${name}': expected ${outcome}, got ${result}" >&2
    tail -n 15 "${fixture_dir}/stderr" | sed -e 's/^/    | /' >&2
    exit 1
  fi
  for pattern in "$@"; do
    if ! grep -qF -e "${pattern}" "${fixture_dir}/stderr" "${fixture_stub_log}"; then
      echo "fixture '${name}': expected output matching '${pattern}'" >&2
      tail -n 15 "${fixture_dir}/stderr" | sed -e 's/^/    | /' >&2
      exit 1
    fi
  done
}

# _run_materialise_fixture sources make_functions.sh in a sandbox and runs
# materialise_operator_rock_build_info against the current sandbox state.
# The arguments before the '--' separator are KEY=VALUE environment
# assignments for the run; the arguments after it are fixed strings that
# must appear in the run's output.
_run_materialise_fixture() {
  local outcome=$1
  shift
  local envs=()
  while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
    envs+=("$1")
    shift
  done
  if [ "$#" -gt 0 ]; then
    shift
  fi
  : >"${mat_git_log}"
  local result
  if (
    cd "${fixture_project_dir}" &&
      env MAT_GIT_LOG="${mat_git_log}" \
        CI_STUB_LOG="${fixture_stub_log}" \
        PROJECT_DIR="${fixture_project_dir}" \
        BUILD_DIR="${fixture_dir}/_build" \
        PATH="${fixture_stubs}:${PATH}" \
        "${envs[@]}" \
        bash -c ". '${fixture_repo_root}/make_functions.sh'; materialise_operator_rock_build_info"
  ) >"${fixture_dir}/materialise-stdout" 2>"${fixture_dir}/materialise-stderr"; then
    result=ok
  else
    result=fail
  fi
  if [ "${result}" != "${outcome}" ]; then
    echo "materialisation: expected ${outcome}, got ${result}" >&2
    tail -n 15 "${fixture_dir}/materialise-stderr" | sed -e 's/^/    | /' >&2
    exit 1
  fi
  local pattern
  for pattern in "$@"; do
    if ! grep -qF -e "${pattern}" "${fixture_dir}/materialise-stdout" \
      "${fixture_dir}/materialise-stderr"; then
      echo "materialisation: expected output matching '${pattern}'" >&2
      tail -n 15 "${fixture_dir}/materialise-stderr" | sed -e 's/^/    | /' >&2
      exit 1
    fi
  done
}

# _run_pack_fixture exercises the pack path with stubbed Rockcraft and LXD.
# Environment assignments precede '--'; expected output follows it.
_run_pack_fixture() {
  local outcome=$1
  shift
  local envs=()
  while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
    envs+=("$1")
    shift
  done
  if [ "$#" -gt 0 ]; then
    shift
  fi
  : >"${mat_git_log}"
  local result
  if (
    cd "${fixture_project_dir}" &&
      env MAT_GIT_LOG="${mat_git_log}" \
        CI_STUB_LOG="${fixture_stub_log}" \
        PROJECT_DIR="${fixture_project_dir}" \
        BUILD_DIR="${fixture_dir}/_build" \
        OPERATOR_ROCK_ARCH=amd64 \
        ROCK_INFO_CAPTURE="${fixture_dir}/pack-build-info" \
        PATH="${fixture_stubs}:${PATH}" \
        "${envs[@]}" \
        bash -c ". '${fixture_repo_root}/make_functions.sh'; pack_operator_rock linux/amd64"
  ) >"${fixture_dir}/pack-stdout" 2>"${fixture_dir}/pack-stderr"; then
    result=ok
  else
    result=fail
  fi
  if [ "${result}" != "${outcome}" ]; then
    echo "pack: expected ${outcome}, got ${result}" >&2
    tail -n 15 "${fixture_dir}/pack-stderr" | sed -e 's/^/    | /' >&2
    exit 1
  fi
  local pattern
  for pattern in "$@"; do
    if ! grep -qF -e "${pattern}" "${fixture_dir}/pack-stdout" \
      "${fixture_dir}/pack-stderr"; then
      echo "pack: expected output matching '${pattern}'" >&2
      exit 1
    fi
  done
}

# _assert_materialised_record requires the last materialisation to have
# written the exact schema with the expected build number, version suffix,
# module mode and pull namespace.
_assert_materialised_record() {
  local expected="${fixture_dir}/expected-build-info"
  {
    echo '# generated-file'
    echo 'FORMAT_VERSION=1'
    echo 'GIT_COMMIT=0123456789abcdef0123456789abcdef01234567'
    echo 'SHORT_GIT_COMMIT=0123456'
    echo "JUJU_BUILD_NUMBER=${1}"
    echo "JUJU_VERSION=4.2-beta1${2}"
    echo "JUJU_GOMOD_MODE=${3}"
    echo "PULL_OCI_REGISTRY=${4}"
    echo 'GIT_TREE_STATE=archive'
    echo "SOURCE_PAYLOAD_SHA256=$(printf 'archive-bytes' | sha256sum | cut -d' ' -f1)"
  } >"${expected}"
  if ! diff -u "${expected}" "${5:-${fixture_project_dir}/.juju-build-info}"; then
    echo "materialised record does not match the expected schema" >&2
    exit 1
  fi
}

# _assert_portable_record requires the last successful build to have
# installed the exact validated record bytes at the portable attestation
# path inside the rock filesystem.
_assert_portable_record() {
  if ! cmp -s "${fixture_project_dir}/.juju-build-info" \
    "${fixture_install_dir}/usr/share/juju/operator-rock-build-info"; then
    echo "the validated build-info record was not installed unchanged at /usr/share/juju/operator-rock-build-info" >&2
    exit 1
  fi
}

# _assert_craftctl_version requires the successful build to make exactly one
# craftctl call with the complete expected version argument.
_assert_craftctl_version() {
  local expected actual
  expected="set version=$1"
  actual=$(cat "${fixture_craftctl_log}")
  if [ "${actual}" != "${expected}" ]; then
    echo "expected craftctl argument '${expected}', got '${actual:-<none>}'" >&2
    exit 1
  fi
}

# _valid_build_fixture echoes a metadata file that passes every guard.
_valid_build_fixture() {
  cat <<'EOF'
FORMAT_VERSION=1
GIT_COMMIT=0123456789abcdef0123456789abcdef01234567
SHORT_GIT_COMMIT=0123456
JUJU_BUILD_NUMBER=42
JUJU_VERSION=4.2-beta1.42
JUJU_GOMOD_MODE=vendor
PULL_OCI_REGISTRY=public.ecr.aws/jujuqabot/build-0123456
GIT_TREE_STATE=archive
SOURCE_PAYLOAD_SHA256=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
EOF
}

test_static_analysis_operator_rock_build_info() {
  if [ "$(skip 'test_static_analysis_operator_rock_build_info')" ]; then
    echo "==> TEST SKIPPED: static analysis of the operator rock build info"
    return
  fi

  set_verbosity

  (
    cd .. || exit

    run_linter "run_operator_rock_build_info_fixtures"
  )
}
