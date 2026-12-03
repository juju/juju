# install_prior_stable_snap installs or refreshes the juju snap to the
# major.minor/stable channel corresponding to the given version.
install_prior_stable_snap() {
	local version major minor action opts
	version="${1}"
	major=$(echo "${version}" | cut -d '.' -f 1)
	minor=$(echo "${version}" | cut -d '.' -f 2)

	if snap info juju | grep -q "installed"; then
		action="refresh"
	else
		action="install"
	fi
	for i in {1..3}; do
		opts=""
		if [ "${i}" -gt 1 ] && [ "${action}" == "refresh" ]; then
			opts="--amend"
		fi
		# shellcheck disable=SC2015
		sudo snap "${action}" juju --classic --channel "${major}.${minor}/stable" ${opts:+"${opts}"} 2>&1 && break || sleep 10
	done
}

# setup_upgrade_server packages the local jujud binary, generates simplestream
# metadata, starts the local tools HTTP server, and sets UPGRADE_SERVER_ADDRESS.
setup_upgrade_server() {
	local version addresses address
	version="${1}"

	add_clean_func "remove_upgrade_tools"
	add_clean_func "remove_upgrade_metadata"

	add_upgrade_tools "${version}"
	juju metadata generate-agent-binaries \
		--clean \
		--prevent-fallback \
		-d "./tests/suites/upgrade/streams/"

	start_server "./tests/suites/upgrade/streams/tools"

	# Find a routable address to the server that isn't the loopback address.
	# Unfortunately, you can't cleanly look at the addresses and select the
	# right one.
	addresses=$(hostname -I)
	export UPGRADE_SERVER_ADDRESS=""
	for address in $(echo "${addresses}" | tr ' ' '\n'); do
		# shellcheck disable=SC2015
		curl "http://${address}:8666" >/dev/null 2>&1 && export UPGRADE_SERVER_ADDRESS="${address}" && break || true
	done
	if [ -z "${UPGRADE_SERVER_ADDRESS}" ]; then
		echo "no routable address for tools server" >&2
		return 1
	fi
}

# wait_for_agent_version_change polls machine 0 in the given model until its
# reported agent version differs from current_version.
wait_for_agent_version_change() {
	local model_name current_version timeout_msg attempt updated
	model_name="${1}"
	current_version="${2}"
	timeout_msg="${3}"

	attempt=0
	while true; do
		updated=$(timeout 30 juju machines -m "${model_name}" --format=json 2>/dev/null | yq -r '.machines | .["0"] | .["juju-status"] | .version' || true)
		if [ -n "${updated}" ] && [ "${updated}" != "null" ] && [ "${current_version}" != "${updated}" ]; then
			break
		fi
		echo "[+] (attempt ${attempt}) polling machines"
		timeout 30 juju status -m "${model_name}" || true
		sleep 10
		attempt=$((attempt + 1))
		if [ "${attempt}" -eq 48 ]; then
			echo "${timeout_msg}"
			exit 1
		fi
	done
}
