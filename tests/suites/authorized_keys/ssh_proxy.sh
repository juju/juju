run_ssh_proxy_cross_controller() (
	local original suffix target_model other_controller output
	local model_created=false controller_created=false
	original="$(juju switch)"
	suffix="$(rnd_str)"
	target_model="${original%%:*}:ssh-proxy-target-${suffix}"
	other_controller="ssh-proxy-other-${suffix}"

	# shellcheck disable=SC2329 # Invoked by the EXIT trap.
	cleanup_ssh_proxy() {
		local status=$? cleanup_failed=0
		juju switch "${original}" || cleanup_failed=1
		if [[ ${model_created} == true ]]; then
			juju destroy-model --no-prompt --destroy-storage "${target_model}" || cleanup_failed=1
		fi
		if [[ ${controller_created} == true ]]; then
			( destroy_controller "${other_controller}" ) || cleanup_failed=1
		fi
		if (( cleanup_failed )); then
			echo "Failed to clean up cross-controller SSH test" >&2
		fi
		if (( status != 0 )); then exit "${status}"; fi
		exit "${cleanup_failed}"
	}
	trap cleanup_ssh_proxy EXIT

	juju add-model -c "${original%%:*}" "${target_model#*:}"
	model_created=true
	juju add-machine -n 1
	wait_for_machine_agent_status "0" "started"

	# The current controller has no target model. The nested SSH command
	# must resolve the model on the controller named in -m.
	bootstrap_alt_controller "${other_controller}"
	controller_created=true

	# `juju ssh --proxy` logs in twice: first to the controller hosting
	# ${target_model}, then to its machine 0. Since 4.0 no longer adds
	# the client key to new models automatically, authorise it on both
	# hops, otherwise the test fails on authentication and says nothing
	# about the proxy command.
	authorize_ssh_key "${target_model%%:*}:controller"
	authorize_ssh_key "${target_model}"

	juju switch "${other_controller}"

	# The machine agent applies the key asynchronously: retry the proxied
	# login until machine 0 accepts it.
	if ! wait_for_or_fail "juju ssh --proxy -m ${target_model} 0 true" 60; then
		echo "Client key not accepted on ${target_model} machine 0" >&2
		return 1
	fi
	output="$(juju ssh --proxy -m "${target_model}" 0 echo proxy-ok)"
	check_contains "${output}" "proxy-ok"
)

# test_ssh_proxy_cross_controller checks that `juju ssh --proxy` works
# for a model on a controller which is not the current controller.
test_ssh_proxy_cross_controller() {
	if [ "$(skip 'test_ssh_proxy_cross_controller')" ]; then
		echo "==> TEST SKIPPED: ssh proxy cross controller"
		return
	fi

	(
		set_verbosity

		run "run_ssh_proxy_cross_controller"
	)
}

# authorize_ssh_key adds the Juju client SSH key to the given model and
# fails the test if the key is not actually listed there. add-model does
# not run the harness hook which normally does this, and a missing key
# would otherwise surface as an SSH error rather than a setup problem.
#
# usage: authorize_ssh_key <controller>:<model>
authorize_ssh_key() {
	local model="$1" key_file fingerprint

	key_file="${JUJU_DATA:-${HOME}/.local/share/juju}/ssh/juju_id_ed25519.pub"
	fingerprint=$(ssh-keygen -lf "${key_file}" | cut -f 2 -d ' ')

	add_client_ssh_key_to_juju_model "${model}"
	check_contains "$(juju ssh-keys -m "${model}")" "${fingerprint}"
}

test_ssh_proxy_36() {
	if [ "$(skip 'test_ssh_proxy_36')" ]; then
		echo "==> TEST SKIPPED: SSH proxy through a 3.6 controller"
		return
	fi
	case "${BOOTSTRAP_PROVIDER}" in
	lxd | ec2) ;;
	*)
		echo "==> TEST SKIPPED: 3.6 controller setup requires LXD or EC2"
		return
		;;
	esac
	if [[ $(command -v juju) -ef ${JUJU_36} ]]; then
		echo "==> TEST SKIPPED: set JUJU_MIGRATION_36_BIN to a separate 3.6 client"
		return
	fi
	ensure_juju36_client
	local reason
	if ! reason=$(mig36_gate); then
		echo "==> TEST SKIPPED: ${reason}"
		return
	fi

	local controller model current output
	controller="ssh-proxy-$(rnd_str)"
	model="${controller}:ssh-target"
	current=$(juju switch)
	add_clean_func "cleanup_mig_controllers_36"
	bootstrap_controller_36 "${controller}"
	add_model_36 "${controller}" "ssh-target"
	"${JUJU_36}" add-machine -m "${model}"
	wait_for_36 "${model}" "started" '.machines["0"]["juju-status"].current'

	# The current controller has no ssh-target model. Both SSH hops must
	# use the controller explicitly selected by the 4.0 client.
	juju switch "${current}"
	output=$(juju ssh --proxy -m "${model}" 0 echo proxy-ok)
	check_contains "${output}" "proxy-ok"

	destroy_controller_36 "${controller}"
}
