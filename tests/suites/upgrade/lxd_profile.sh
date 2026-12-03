run_upgrade_lxd_profile() {
	local version jujud_version pre_profile_version
	local name file model_name old_model_profile
	local full_uuid short_uuid new_model_profile
	local CURRENT

	version=$(jujud version)
	jujud_version=$(jujud_version)
	# 3.6.8 is the last 3.6 release before the new LXD naming scheme.
	pre_profile_version="3.6.8"

	echo "===> Using jujud version ${version}"
	echo "===> Bootstrapping controller with version ${pre_profile_version}"

	setup_upgrade_server "${version}"

	name="test-upgrade-lxd-profile"
	model_name="test-upgrade-lxd-profile"
	file="${TEST_DIR}/${name}.log"
	juju bootstrap "lxd" "${name}" \
		--show-log \
		--agent-version="${pre_profile_version}" \
		--bootstrap-series="${BOOTSTRAP_SERIES}" \
		--config juju-db-snap-channel="4.4/stable" \
		--config agent-metadata-url="http://${UPGRADE_SERVER_ADDRESS}:8666/" 2>&1 | OUTPUT "${file}"
	echo "${name}" >>"${TEST_DIR}/jujus"

	juju add-model "${model_name}"
	juju deploy jameinel-ubuntu-lite
	wait_for "ubuntu-lite" "$(idle_condition "ubuntu-lite")"

	old_model_profile="juju-${model_name}"
	full_uuid=$(juju models --format json |
		name="${model_name}" yq -r '.models[] | select(.["short-name"]==env(name)) | ."model-uuid"')
	if [ -z "${full_uuid}" ] || [ "${full_uuid}" = "null" ]; then
		echo "Failed to resolve model UUID for ${model_name}" >&2
		return 1
	fi
	short_uuid="${full_uuid:0:6}"
	new_model_profile="${old_model_profile}-${short_uuid}"

	echo "==> Customizing model LXD profile ${old_model_profile}"
	lxc profile set "${old_model_profile}" user.juju-upgrade-test "preserved"
	lxc profile device add "${old_model_profile}" custom-dev none
	lxc profile show "${old_model_profile}" |
		yq '.description = "custom upgrade test description"' |
		lxc profile edit "${old_model_profile}"

	CURRENT=$(juju machines -m controller --format=json | yq -r '.machines | .["0"] | .["juju-status"] | .version')
	echo "==> Current juju version ${CURRENT}"

	juju upgrade-controller --agent-version="${jujud_version}"
	wait_for_agent_version_change "controller" "${CURRENT}" "Upgrade controller timed out"

	echo "==> Verifying customizations preserved in ${new_model_profile}"
	retry "check_lxd_profile_value ${new_model_profile} user.juju-upgrade-test preserved" 24 5
	lxc profile device get "${new_model_profile}" custom-dev type | check "none"
	lxc profile show "${new_model_profile}" | yq -r '.description' | check "custom upgrade test description"
}

check_lxd_profile_value() {
	local profile key expected got
	profile="${1}"
	key="${2}"
	expected="${3}"

	got=$(lxc profile get "${profile}" "${key}" 2>/dev/null || true)
	if [ "${got}" != "${expected}" ]; then
		echo "profile ${profile} ${key}: got '${got}', want '${expected}'"
		return 1
	fi
}

test_upgrade_lxd_profile() {
	if [ -n "$(skip 'test_upgrade_lxd_profile')" ]; then
		echo "==> SKIP: Asked to skip LXD profile upgrade test"
		return
	fi

	(
		set_verbosity

		cd .. || exit

		run "run_upgrade_lxd_profile"
	)
}
