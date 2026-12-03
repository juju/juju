#!/usr/bin/env -S bash -e

# Minimum controller resources for public-cloud integration tests. These match
# small 2-vCPU/8-GiB instances and Azure's minimum 30-GiB OS disk. Set to a
# different value (or empty, to disable) to change the default for a whole run.
PUBLIC_CLOUD_BOOTSTRAP_CONSTRAINTS="${PUBLIC_CLOUD_BOOTSTRAP_CONSTRAINTS:-cores=2 mem=8G root-disk=30G}"

# juju_version will return only the version and not the architecture/substrate
# of the juju version. If JUJU_VERSION is defined in CI this value will be used
# otherwise we interrogate the juju binary on path.
juju_version() {
	# Match only major, minor, and patch or tag + build number
	if [ -n "${JUJU_VERSION:-}" ]; then
		version=${JUJU_VERSION}
	else
		version=$(juju version | grep -oE '^[[:digit:]]+\.[[:digit:]]+(\.[[:digit:]]+|-\w+){1}(\.[[:digit:]]+)?')
	fi
	echo "${version}"
}

jujuagentd_version() {
	version=$(jujuagentd version)

	# shellcheck disable=SC2116
	version=$(echo "${version%-*}")
	# shellcheck disable=SC2116
	version=$(echo "${version%-*}")

	echo "${version}"
}

# ensure will bootstrap a controller if there are none available. It will then
# add the named model to the controller. If the model already exists it will
# fail.
#
# TODO (aflynn50 2024-02-15): Implement the expected behaviour:
# ensure should check if there is a bootstrapped controller that it can take
# advantage of, failing that it should bootstrap a new controller for you.
# It should then check if the expected model present on the controller and add it
# if not.
#
# ```
# ensure <model name> <file to output logs>
# ```
ensure() {
	local model output

	model=${1}
	shift

	output=${1}
	shift

	export BOOTSTRAP_REUSE="true"
	bootstrap "${model}" "${output}"
}

# bootstrap creates a new controller with a random name and then adds the
# specified model to it.
#
# If BOOTSTRAP_REUSE is set it should reuse the
# controller named in BOOTSTRAP_REUSE_LOCAL, if this is blank it will use any
# existing test controller.
#
# If BOOTSTRAP_PROVIDER is set to "manual" or "unmanaged" (>= Juju 4) then <cloud-name> should be provided
# as the first arg.
#
# The name of the controller is randomised, but the model name is used to
# override the default model name for that controller. That way we have a
# unique namespaced models instead of the "default" model name.
# This helps with providing encapsulated tests without having to bootstrap a
# controller for every test in a suite.
#
# The stdout is piped to the specified log file.
# ```
# bootstrap <model name> <file to output logs>
# ```
bootstrap() {
	local cloud name output model bootstrapped_name
	# Handle provider aliases.
	case "${BOOTSTRAP_PROVIDER:-}" in
	"aws")
		BOOTSTRAP_PROVIDER="ec2"
		;;
	"google")
		BOOTSTRAP_PROVIDER="gce"
		;;
	esac

	case "${BOOTSTRAP_PROVIDER:-}" in
	"ec2")
		cloud="aws"
		;;
	"gce")
		cloud="google"
		;;
	"azure")
		cloud="azure"
		;;
	"microk8s")
		cloud="microk8s"
		;;
	"lxd")
		cloud="${BOOTSTRAP_CLOUD:-localhost}"
		;;
	"vsphere" | "openstack" | "maas")
		cloud="${BOOTSTRAP_CLOUD}"
		if [[ -z ${cloud} ]]; then
			echo "must specify cloud to bootstrap for provider ${BOOTSTRAP_PROVIDER}"
			exit 1
		fi
		;;
	"k8s")
		cloud="${BOOTSTRAP_CLOUD:-$(default_k8s)}"
		if [[ -z ${cloud} ]]; then
			echo "must specify k8s cloud to bootstrap"
			exit 1
		fi
		;;
  "unmanaged")
    unmanaged_name=${1}
    shift

    cloud="${unmanaged_name}"
    ;;
	*)
		echo "Unexpected bootstrap provider (${BOOTSTRAP_PROVIDER})."
		exit 1
		;;
	esac

	model=${1}
	shift

	output=${1}
	shift

	rnd=$(rnd_str)
	name="ctrl-${rnd}"

	if [[ ! -f "${TEST_DIR}/jujus" ]]; then
		touch "${TEST_DIR}/jujus"
	fi
	bootstrapped_name=$({ grep "." "${TEST_DIR}/jujus" || echo ""; } | tail -n 1)
	if [[ -z ${bootstrapped_name} ]]; then
		# shellcheck disable=SC2236
		if [[ -n ${BOOTSTRAP_REUSE_LOCAL} ]]; then
			bootstrapped_name="${BOOTSTRAP_REUSE_LOCAL}"
			export BOOTSTRAP_REUSE="true"
		else
			# No bootstrapped juju found, unset the the variable.
			echo "====> Unable to reuse bootstrapped juju"
			export BOOTSTRAP_REUSE="false"
		fi
	fi
	if [[ ${BOOTSTRAP_REUSE} == "true" && ${BOOTSTRAP_PROVIDER} != "k8s" ]]; then
		# juju show-machine not supported with k8s controllers
		OUT=$(juju show-machine -m "${bootstrapped_name}":controller --format=json | yq -r '.machines | .[] | .base | (.name + "@" + .channel)')
		if [[ -n ${OUT} ]]; then
			OUT=$(echo "${OUT}" | grep -oh "${BOOTSTRAP_BASE}" || true)
			if [[ ${OUT} != "${BOOTSTRAP_BASE}" ]]; then
				echo "====> Unable to reuse bootstrapped juju"
				export BOOTSTRAP_REUSE="false"
			fi
		fi
	fi

	version=$(juju_version)

	START_TIME=$(date +%s)
	if [[ ${BOOTSTRAP_REUSE} == "true" ]]; then
		echo "====> Reusing bootstrapped juju ($(green "${version}:${cloud}"))"

		OUT=$(juju models -c "${bootstrapped_name}" --format=json 2>/dev/null | yq -r ".models[] | .[\"short-name\"] | select(. == \"${model}\")" || true)
		if [[ -n ${OUT} ]]; then
			echo "${model} already exists. Use the following to clean up the environment:"
			echo "    juju switch ${bootstrapped_name}"
			echo "    juju destroy-model --no-prompt ${model}"
			exit 1
		fi

		juju_add_model "${model}" "${cloud}" "${bootstrapped_name}" "${output}"
		name="${bootstrapped_name}"
		BOOTSTRAPPED_CLOUD=$(juju show-model controller --format json | yq -r '.[] | .cloud')
		export BOOTSTRAPPED_CLOUD
		BOOTSTRAPPED_CLOUD_REGION=$(juju show-model controller --format json | yq -r '.[] | "\(.cloud)/\(.region)"')
		export BOOTSTRAPPED_CLOUD_REGION
	else
		local cloud_region
		# "auto" is a sentinel that only a region-probing suite (cloud_gce)
		# may resolve into a concrete region; everywhere else it must fail
		# loudly instead of reaching juju bootstrap as an invalid region.
		if [[ ${BOOTSTRAP_REGION:-} == "auto" ]]; then
			echo "BOOTSTRAP_REGION=auto must be resolved by a region-probing suite (cloud_gce); unset it or set a concrete region" >&2
			exit 1
		fi
		if [[ -n ${BOOTSTRAP_REGION:-} ]]; then
			cloud_region="${cloud}/${BOOTSTRAP_REGION}"
		else
			cloud_region="${cloud}"
		fi
		echo "====> Bootstrapping juju ($(green "${version}:${cloud_region}"))"
		juju_bootstrap "${cloud_region}" "${name}" "${model}" "${output}"
		export BOOTSTRAPPED_CLOUD="${cloud}"
		export BOOTSTRAPPED_CLOUD_REGION="${cloud_region}"
	fi

	END_TIME=$(date +%s)

	echo "====> Bootstrapped juju ($((END_TIME - START_TIME))s)"

	export BOOTSTRAPPED_JUJU_CTRL_NAME="${name}"
}

# juju_add_model is used to add a model for tracking. This is for internal use
# only and shouldn't be used by any of the tests directly.
juju_add_model() {
	local model cloud controller

	model=${1}
	cloud=${2}
	controller=${3}
	output=${4}

	OUT=$(juju controllers --format=json | yq '.controllers | .["${bootstrapped_name}"] | .cloud' | grep "${cloud}" || true)
	echo "${controller}:${model}" >>"${TEST_DIR}/models"
	if [[ -n ${OUT} ]]; then
		juju add-model --show-log -c "${controller}" "${model}" 2>&1 | OUTPUT "${output}"
		if [[ ${PIPESTATUS[0]} -ne 0 ]]; then
			return 1
		fi
	else
		juju add-model --show-log -c "${controller}" "${model}" "${cloud}" 2>&1 | OUTPUT "${output}"
		if [[ ${PIPESTATUS[0]} -ne 0 ]]; then
			return 1
		fi
	fi

	post_add_model "${controller}" "${model}"
}

# Clean up models added to a reused controller without destroying the
# controller itself. The controller:model names avoid depending on the current
# model, which may have changed during a test.
cleanup_models() {
	if [[ -n ${SKIP_DESTROY} ]]; then
		return
	fi
	local name output failed=0
	if [[ -f "${TEST_DIR}/models" ]]; then
		while read -r name; do
			[[ -z ${name} ]] && continue
			if ! model_exists "${name}"; then
				# The model is already gone, either destroyed during the
				# test or never created by a failed add-model. Remove the
				# stale entry without reporting a possible leak.
				echo "====> Model ${name} no longer exists"
				remove_tracked_model "${name}"
				continue
			fi
			output="${TEST_DIR}/${name//:/-}-destroy-model.log"
			if ! timeout "${DESTROY_TIMEOUT}" juju destroy-model --no-prompt --destroy-storage "${name}" >"${output}" 2>&1; then
				echo "====> Destroy failed for model ${name}; trying --force"
				cat "${output}"
				if ! timeout "${DESTROY_TIMEOUT}" juju destroy-model --no-prompt --destroy-storage --force "${name}" >>"${output}" 2>&1; then
					cat "${output}"
					if model_exists "${name}"; then
						echo "====> Possible leak: model ${name} still exists" >&2
						failed=1
						continue
					fi
				fi
			fi
			remove_tracked_model "${name}"
		done < <(sort -u "${TEST_DIR}/models")
		if [[ ${failed} -eq 0 ]]; then
			rm -f "${TEST_DIR}/models"
		fi
	fi
	return "${failed}"
}

add_model() {
	local model

	model=${1}

	juju add-model --show-log "${model}" 2>&1
	post_add_model "" "${model}"
}

# add_images_for_vsphere is used to add-image with known vSphere template paths for LTS series
# and shouldn't be used by any of the tests directly.
add_images_for_vsphere() {
	juju metadata add-image juju-ci-root/templates/jammy-test-template --base ubuntu@22.04
	juju metadata add-image juju-ci-root/templates/focal-test-template --base ubuntu@20.04
}

# setup_vsphere_simplestreams generates image metadata for use during vSphere bootstrap.  There is
# an assumption made with regards to the template name in the Boston vSphere.  This is for internal
# use only and shouldn't be used by any of the tests directly.
setup_vsphere_simplestreams() {
	local dir base

	dir=${1}
	base=${2:-"ubuntu@22.04"}

	if [[ ! -f ${dir} ]]; then
		mkdir "${dir}" || true
	fi

	cloud_endpoint=$(juju clouds --client --format=json | yq -r ".[\"$BOOTSTRAP_CLOUD\"] | .endpoint")
	# pipe output to test dir, otherwise becomes part of the return value.
	juju metadata generate-image -i juju-ci-root/templates/"${base}"-test-template -r "${BOOTSTRAP_REGION}" -d "${dir}" -u "${cloud_endpoint}" --base "${base}" >>"${TEST_DIR}"/simplestreams 2>&1
}

# juju_bootstrap is used to bootstrap a model for tracking. This is for internal
# use only and shouldn't be used by any of the tests directly.
juju_bootstrap() {
	local cloud_region name model output

	cloud_region=${1}
	shift

	name=${1}
	shift

	model=${1}
	shift

	output=${1}
	shift

	base=
	if [[ ${BOOTSTRAP_PROVIDER} != "k8s" ]]; then
		case "${BOOTSTRAP_BASE}" in
		"${CURRENT_LTS}")
			base="--bootstrap-base=${BOOTSTRAP_BASE} --config image-stream=daily --force"
			;;
		"") ;;

		*)
			base="--bootstrap-base=${BOOTSTRAP_BASE}"
			;;
		esac
	fi

	pre_bootstrap

	command="juju bootstrap ${base} ${cloud_region} ${name} --model-default mode= ${BOOTSTRAP_ADDITIONAL_ARGS}"
	# Bootstrap can create cloud resources before returning an error. Track the
	# name first so the EXIT cleanup can destroy a partially created controller.
	echo "${name}" >>"${TEST_DIR}/jujus"
	# We run the command through the bash interpreter here to avoid some
	# weird shell expansion behaviour when using --config and other arguments
	# with white space.
	bash -c "exec ${command} $*" 2>&1 | OUTPUT "${output}"
	if [[ ${PIPESTATUS[0]} -ne 0 ]]; then
		return 1
	fi

	if [[ ${BOOTSTRAP_PROVIDER} != "k8s" ]]; then
		juju switch "${name}:controller"
		wait_for_machine_agent_status "0" "started"
	fi

	# Adding the initial model.
	juju add-model --show-log "${model}" 2>&1

	post_bootstrap "${name}" "${model}"
}

# pre_bootstrap contains setup required before bootstrap specific to providers
# and shouldn't be used by any of the tests directly.
pre_bootstrap() {
	# ensure BOOTSTRAP_ADDITIONAL_ARGS is defined, even if not necessary.
	export BOOTSTRAP_ADDITIONAL_ARGS=${BOOTSTRAP_ADDITIONAL_ARGS:-}
	case "${BOOTSTRAP_PROVIDER:-}" in
	"ec2" | "gce" | "azure")
		# --bootstrap-constraints accumulates and repeated constraint keys
		# fail to parse, so the default sizing is skipped when the caller
		# already passes their own --bootstrap-constraints; that value wins.
		# Setting PUBLIC_CLOUD_BOOTSTRAP_CONSTRAINTS to an empty value
		# disables the default sizing entirely.
		if [[ -n ${PUBLIC_CLOUD_BOOTSTRAP_CONSTRAINTS} &&
			${BOOTSTRAP_ADDITIONAL_ARGS} != *--bootstrap-constraints* ]]; then
			export BOOTSTRAP_ADDITIONAL_ARGS="--bootstrap-constraints='${PUBLIC_CLOUD_BOOTSTRAP_CONSTRAINTS}' ${BOOTSTRAP_ADDITIONAL_ARGS}"
		fi
		;;
	"vsphere")
		echo "====> Creating image simplestream metadata for juju ($(green "${version}:${cloud}"))"

		image_streams_dir=${TEST_DIR}/image-streams
		setup_vsphere_simplestreams "${image_streams_dir}" "${BOOTSTRAP_BASE}"
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS} --metadata-source ${image_streams_dir}"
		;;
	esac

	if [[ ${BUILD_AGENT:-} == true ]]; then
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --build-agent"
	else
		# Snap based controllers (all providers except k8s) take the
		# authoritative agent version from the controller snap and reject
		# --agent-version, even when CI pins JUJU_VERSION to the built
		# client version. Only k8s bootstraps pass the flag; there a
		# build-tagged CI client otherwise confuses operator image tag
		# selection.
		if [[ -n ${JUJU_VERSION:-} ]]; then
			version=${JUJU_VERSION}
		else
			version=$(juju_version)
		fi

		local extra_opts
		if [[ ${version} == "3.6.14" ]]; then
			extra_opts="--config juju-db-snap-channel=4.4/stable"
		fi

		local agent_version_opts
		if [[ ${BOOTSTRAP_PROVIDER:-} == "k8s" ]]; then
			agent_version_opts="--agent-version=${version}"
		fi

		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} ${agent_version_opts:-} ${extra_opts:-}"
	fi

	# Snap based controllers (all providers except k8s) bootstrap from a
	# controller snap. CI exports CONTROLLER_SNAP_PATH pointing at the snap
	# shipped in the build payload; test runners have no toolchain to build
	# one. Leave it unset locally so bootstrap builds the snap from source
	# itself when the client is newer than the published store snap.
	if [[ ${BOOTSTRAP_PROVIDER:-} != "k8s" && -n ${CONTROLLER_SNAP_PATH:-} ]]; then
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --controller-snap-path=${CONTROLLER_SNAP_PATH}"
	fi

	if [[ -n ${SHORT_GIT_COMMIT:-} ]]; then
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --model-default agent-metadata-url=https://ci-run-streams.s3.amazonaws.com/builds/build-${SHORT_GIT_COMMIT}/"
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --model-default agent-stream=testing"
	fi

	if [[ -n ${BOOTSTRAP_ARCH} ]]; then
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --bootstrap-constraints arch=${BOOTSTRAP_ARCH}"
	fi

	if [[ -n ${OPERATOR_IMAGE_ACCOUNT:-} ]]; then
		export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --config caas-image-repo=${OPERATOR_IMAGE_ACCOUNT}"
	fi

	if [[ ${BOOTSTRAP_PROVIDER:-} == "k8s" ]]; then
		if [[ -n ${CONTROLLER_CHARM_PATH_CAAS:-} ]]; then
			export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --controller-charm-path=${CONTROLLER_CHARM_PATH_CAAS}"
		fi
		if [[ -n ${CONTROLLER_CHARM_CHANNEL:-} ]]; then
			export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --controller-charm-channel=${CONTROLLER_CHARM_CHANNEL}"
		fi
	else
		if [[ -n ${CONTROLLER_CHARM_PATH_IAAS:-} ]]; then
			export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --controller-charm-path=${CONTROLLER_CHARM_PATH_IAAS}"
		fi
		case "${BOOTSTRAP_PROVIDER:-}" in
		"ec2" | "gce" | "openstack")
			# Don't use fan unless we really need to.
			if [[ -z ${CONTAINER_NETWORKING_METHOD:-} ]]; then
				CONTAINER_NETWORKING_METHOD="local"
			fi
			;;
		esac
		if [[ -n ${CONTAINER_NETWORKING_METHOD:-} ]]; then
			export BOOTSTRAP_ADDITIONAL_ARGS="${BOOTSTRAP_ADDITIONAL_ARGS:-} --model-default container-networking-method=${CONTAINER_NETWORKING_METHOD}"
		fi
	fi

	echo "====> BOOTSTRAP_ADDITIONAL_ARGS: ${BOOTSTRAP_ADDITIONAL_ARGS}"
}

# post_bootstrap contains actions required after bootstrap specific to providers
# and shouldn't be used by any of the tests directly.  Calls post_add_model
# models are added during bootstrap.
post_bootstrap() {
	local controller model

	controller=${1}
	model=${2}

	# Unset the bootstrap args to reset them for subsequent tests.
	unset BOOTSTRAP_ADDITIONAL_ARGS

	# Setup up log tailing on the controller.
	# shellcheck disable=SC2069
	juju debug-log -m "${controller}:controller" --replay --tail 2>&1 >"${TEST_DIR}/${controller}-controller-debug.log" &
	CMD_PID=$!
	track_daemon_pid "${CMD_PID}"

	case "${BOOTSTRAP_PROVIDER:-}" in
	"vsphere")
		rm -r "${TEST_DIR}"/image-streams
		;;
	esac

	add_client_ssh_key_to_juju_model "controller"

	post_add_model "${controller}" "${model}"
}

# post_add_model does provider specific config required after a new model is added
# and shouldn't be used by any of the tests directly.
post_add_model() {
	local controller model

	controller=${1}
	model=${2}

	ctrl_arg="${controller}:${model}"
	log_file="${controller}-${model}-debug.log"
	if [[ -z ${controller} ]]; then
		ctrl_arg="${model}"
		log_file="${model}.log"
	fi

	# Setup up log tailing on the controller.
	# shellcheck disable=SC2069
	juju debug-log -m "${ctrl_arg}" --replay --tail 2>&1 >"${TEST_DIR}/${log_file}" &
	CMD_PID=$!
	track_daemon_pid "${CMD_PID}"

	case "${BOOTSTRAP_PROVIDER:-}" in
	"vsphere")
		add_images_for_vsphere
		;;
	esac

	if [[ -n ${MODEL_ARCH} ]]; then
		juju set-model-constraints "arch=${MODEL_ARCH}"
	fi

	# Ensure that `juju ssh` works in tests for newly created models.
	add_client_ssh_key_to_juju_model "${model}"
}

# add_client_ssh_key_to_juju_model adds juju client public SSH key to the specified Juju model
# usage: add_client_ssh_key_to_juju_model <model_name>
add_client_ssh_key_to_juju_model() {
	local model_name="$1"
	local ssh_dir="${JUJU_DATA:-${HOME}/.local/share/juju}/ssh"
	local ssh_key_file="${ssh_dir}/juju_id_ed25519.pub"
	local candidate output exit_code

	# The client only generates its own key when the directory holds none.
	# An older client, such as the 3.6 one the migration suite runs first,
	# leaves a key of another type (juju_id_rsa) that this client then uses.
	for candidate in \
		"${ssh_dir}/juju_id_ed25519.pub" \
		"${ssh_dir}/juju_id_rsa.pub"; do
		if [[ -f ${candidate} ]]; then
			ssh_key_file="${candidate}"
			break
		fi
	done

	# Check if model name is provided
	if [[ -z $model_name ]]; then
		echo "Error: Invalid usage. The function signature should be: add_client_ssh_key_to_juju_model <model_name>" >&2
		return 1
	fi

	# Check if the SSH key file exists
	if [[ ! -f $ssh_key_file ]]; then
		echo "Error: SSH key file '$ssh_key_file' not found." >&2
		return 1
	fi

	# Validate SSH key
	if ssh-keygen -l -f "${ssh_key_file}" >/dev/null 2>&1; then
		# Avoid errexit here; ! would replace the original exit status.
		if output=$(juju add-ssh-key --show-log -m "${model_name}" "$(cat "${ssh_key_file}")" 2>&1); then
			:
		else
			exit_code=$?
			echo "Error adding SSH key to model '${model_name}': $output" >&2
			return "${exit_code}"
		fi
	else
		echo "Error: The file '${ssh_key_file}' does not contain a valid SSH public key." >&2
		return 1
	fi

	echo "SSH key added successfully to model '${model_name}'."
}

# destroy_model takes a model name and destroys a model. It first checks if the
# model is found before attempting to do so.
#
# ```
# destroy_model <model name>
# ```
destroy_model() {
	if [[ -n ${SKIP_DESTROY} ]]; then
		echo "====> Skipping destroy model"
		return
	fi

	local name result

	name=${1}
	shift

	# shellcheck disable=SC2034
	OUT=$(juju models --format=json | yq '.models | .[] | .["short-name"]' | grep "${name}" || true)
	# shellcheck disable=SC2181
	if [[ -z ${OUT} ]]; then
		remove_tracked_model "${name}"
		return
	fi

	output="${TEST_DIR}/${name}-destroy.log"

	echo "====> Destroying juju model ${name}"
	if timeout "${DESTROY_TIMEOUT}" juju destroy-model --no-prompt --destroy-storage "${name}" >"${output}" 2>&1; then
		result=0
	else
		result=$?
	fi
	CHK=$(cat "${output}" | grep -e "^ERROR " || true)
	if [[ ${result} -ne 0 || -n ${CHK} ]]; then
		if [[ ${result} -eq 124 ]]; then
			printf '\nTimed out after %s destroying model %s\n' "${DESTROY_TIMEOUT}" "${name}"
		else
			printf '\nFound some issues destroying model %s (exit %s)\n' "${name}" "${result}"
		fi
		cat "${output}"
		# WARNING. This is a workaround for broken teardown process,
		# where the model is not destroyed properly. This is a known issue
		# and return will be reverted once the Clean-up infrastructure will
		# be fixed. That will help to be move focus on issues in CI tests,
		# rather than on the teardown.
		# if [[ ${result} -eq 0 ]]; then
		#	result=1
		# fi
		result=0
		return "${result}"
	fi
	remove_tracked_model "${name}"
	echo "====> Destroyed juju model ${name}"
}

# model_exists reports whether the tracked "controller:model" entry still
# refers to a model on its controller. A controller that can no longer be
# reached counts as the model being gone.
model_exists() {
	local controller model

	controller=${1%%:*}
	model=${1#*:}

	juju models -c "${controller}" --format=json 2>/dev/null |
		yq -r '.models // [] | .[] | .["short-name"]' 2>/dev/null |
		grep -Fxq "${model}"
}

# remove_tracked_model removes the entry for the given model from the tracked
# models file. Entries are recorded as "controller:model" before the model is
# created, so match both the full entry and its model part.
remove_tracked_model() {
	local name line model

	name=${1}

	if [[ ! -f "${TEST_DIR}/models" ]]; then
		return 0
	fi
	while read -r line; do
		[[ -z ${line} ]] && continue
		model=${line#*:}
		if [[ ${line} == "${name}" || ${model} == "${name}" ]]; then
			continue
		fi
		echo "${line}"
	done <"${TEST_DIR}/models" >"${TEST_DIR}/models.remaining"
	mv "${TEST_DIR}/models.remaining" "${TEST_DIR}/models"
}

# destroy_controller takes a controller name and destroys the controller. It
# also destroys all the models at the same time.
#
# ```
# destroy_controller <controller name>
# ```
destroy_controller() {
	if [[ -n ${SKIP_DESTROY} ]]; then
		echo "====> Skipping destroy controller"
		return
	fi

	local name output

	name=${1}
	shift

	# shellcheck disable=SC2034
	OUT=$(juju controllers --format=json | yq 'select(.controllers) | .controllers | keys | .[]' | grep -Fx "${name}" || true)
	# shellcheck disable=SC2181
	if [[ -z ${OUT} ]]; then
		# A failed bootstrap may have left no registered controller. There is
		# nothing for the client to destroy in that case.
		if [[ -f "${TEST_DIR}/jujus" ]] && grep -Fxq "${name}" "${TEST_DIR}/jujus"; then
			return 0
		fi
		OUT=$(juju models --format=json | yq -r '.models | .[] | .["short-name"]' | grep "^${name}$" || true)
		if [[ -z ${OUT} ]]; then
			echo "====> ERROR Destroy controller/model. Unable to locate $(red "${name}")"
			exit 1
		fi
		echo "====> Destroying model ($(green "${name}"))"

		output="${TEST_DIR}/${name}-destroy-model.log"
		echo "${name}" | xargs -I % timeout "${DESTROY_TIMEOUT}" juju destroy-model --no-prompt % >"${output}" 2>&1 || true

		echo "====> Destroyed model ($(green "${name}"))"
		return
	fi

	echo "====> Introspection gathering"
	introspect_controller "${name}" || true
	echo "====> Introspection gathered"

	# Unfortunately having any offers on a model, leads to failure to clean
	# up a controller.
	# See discussion under https://bugs.launchpad.net/juju/+bug/1830292.
	echo "====> Removing offers"
	remove_controller_offers "${name}"
	echo "====> Removed offers"

	output="${TEST_DIR}/${name}-destroy-controller.log"

	echo "====> Destroying juju ($(green "${name}"))"
	if [[ ${KILL_CONTROLLER:-} != "true" ]]; then
		if [[ ${CLEANUP:-} == "true" ]]; then
			(
				# Run `juju resolve --no-retry --all` in the background for every
				# model on this controller, retrying continuously to unblock any
				# hook errors that may prevent teardown. This must be done as the
				# tests have already finished, if teardown of the charms was a part
				# of the test, then destroy_controller should have been called
				# earlier.
				# A sentinel file is used to signal the background loops to stop
				# when this subshell exits.
				local resolve_sentinel
				resolve_sentinel=$(mktemp -p "${TEST_DIR}")
				trap 'rm -f "${resolve_sentinel}"' EXIT
				while IFS= read -r model_uuid; do
					(
						while [[ -f ${resolve_sentinel} ]]; do
							timeout 30s juju resolve --no-retry --all -m "${name}:${model_uuid}" >/dev/null 2>&1 || true
							sleep 5
						done
					) &
				done < <(juju models -c "${name}" --format=json 2>/dev/null | yq -r '.models // [] | .[] | select(.["is-controller"] != "true") | .["model-uuid"]' || true)

				if ! timeout "${DESTROY_TIMEOUT}" juju destroy-controller --destroy-all-models --destroy-storage --no-prompt "${name}" >"${output}" 2>&1; then
					echo "====> Destroy failed for ${name}; trying --force"
					cat "${output}"
					if ! timeout "${DESTROY_TIMEOUT}" juju destroy-controller --destroy-all-models --destroy-storage --force --no-prompt "${name}" >>"${output}" 2>&1; then
						echo "====> Forced destroy failed for ${name}; trying kill-controller"
						if ! timeout "${DESTROY_TIMEOUT}" juju kill-controller -t 0 --no-prompt "${name}" >>"${output}" 2>&1; then
							cat "${output}"
							exit 1
						fi
					fi
				fi
			) || return 1
		else
			if ! timeout "${DESTROY_TIMEOUT}" juju destroy-controller --destroy-all-models --destroy-storage --no-prompt "${name}" >"${output}" 2>&1; then
				echo "====> Destroy failed for ${name}; trying --force"
				cat "${output}"
				if ! timeout "${DESTROY_TIMEOUT}" juju destroy-controller --destroy-all-models --destroy-storage --force --no-prompt "${name}" >>"${output}" 2>&1; then
					echo "====> Forced destroy failed for ${name}; trying kill-controller"
					if ! timeout "${DESTROY_TIMEOUT}" juju kill-controller -t 0 --no-prompt "${name}" >>"${output}" 2>&1; then
						cat "${output}"
						return 1
					fi
				fi
			fi
		fi
	else
		if ! timeout "${DESTROY_TIMEOUT}" juju kill-controller -t 0 --no-prompt "${name}" >"${output}" 2>&1; then
			cat "${output}"
			return 1
		fi
	fi

	if [[ -f "${TEST_DIR}/jujus" ]]; then
		grep -Fvx "${name}" "${TEST_DIR}/jujus" >"${TEST_DIR}/jujus.remaining" || true
		mv "${TEST_DIR}/jujus.remaining" "${TEST_DIR}/jujus"
	fi
	echo "====> Destroyed juju ($(green "${name}"))"
}

# cleanup_jujus is used to destroy all the known controllers the test suite
# knows about. This is for internal use only and shouldn't be used by any of the
# tests directly.
cleanup_jujus() {
	if [[ -n ${SKIP_DESTROY} ]]; then
		echo "====> Keeping jujus (SKIP_DESTROY set)"
		return
	fi
	local failed=0 juju_name
	if [[ -f "${TEST_DIR}/jujus" ]]; then
		echo "====> Cleaning up jujus"

		while read -r juju_name; do
			[[ -z ${juju_name} ]] && continue
			if ! CLEANUP=true destroy_controller "${juju_name}"; then
				echo "====> Failed to clean up juju ${juju_name}" >&2
				failed=1
			fi
		done < <(sort -u "${TEST_DIR}/jujus")
		if [[ ${failed} -eq 0 ]]; then
			rm -f "${TEST_DIR}/jujus"
		fi
	fi
	echo "====> Completed cleaning up jujus"
	return "${failed}"
}

introspect_controller() {
	local name

	name=${1}

	if [[ ${BOOTSTRAP_PROVIDER} == "k8s" || ${BOOTSTRAP_PROVIDER} == "microk8s" ]]; then
		echo "====> TODO: Implement introspection for k8s"
		return
	fi

	idents=$(juju machines -m "${name}:controller" --format=json | yq "select(.machines) | .machines | keys | .[]")
	if [[ -z ${idents} ]]; then
		return
	fi

	echo "${idents}" | xargs -I % juju ssh -m "${name}:controller" % bash -lc "juju_engine_report" >"${TEST_DIR}/${name}-juju_engine_reports.log" 2>/dev/null
	echo "${idents}" | xargs -I % juju ssh -m "${name}:controller" % bash -lc "juju_goroutines" >"${TEST_DIR}/${name}-juju_goroutines.log" 2>/dev/null
}

remove_controller_offers() {
	local name

	name=${1}

	OUT=$(juju models -c "${name}" --format=json | yq -r '.["models"] | .[] | select(.["is-controller"] == false) | .name' || true)
	if [[ -n ${OUT} ]]; then
		echo "${OUT}" | while read -r model; do
			OUT=$(juju offers -m "${name}:${model}" --format=json | yq -r '.[] | .["offer-url"]' || true)
			echo "${OUT}" | while read -r offer; do
				if [[ -n ${offer} ]]; then
					juju remove-offer --force -y -c "${name}" "${offer}"
					echo "${offer}" >>"${TEST_DIR}/${name}-juju_removed_offers.log"
				fi
			done
		done
	fi
}

# get_unit_index(app_name)
#
# Lookup and return the unit index for app_name.
get_unit_index() {
	local app_name

	app_name=${1}

	index=$(juju status | grep "${app_name}/" | cut -d' ' -f1 | cut -d'/' -f2 | cut -d'*' -f1)
	echo "$index"
}
