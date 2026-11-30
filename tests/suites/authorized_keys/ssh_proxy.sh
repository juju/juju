run_ssh_proxy_cross_controller() (
	local original suffix target_model other_controller output
	local model_created=false controller_created=false
	original="$(juju switch)"
	suffix="$(rnd_str)"
	target_model="${original%%:*}:ssh-proxy-target-${suffix}"
	other_controller="ssh-proxy-other-${suffix}"

	# A name in the client store is not proof that this run created it.
	# Arm cleanup before setup, but destroy only after successful creation.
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
	juju switch "${other_controller}"
	output="$(juju ssh --proxy -m "${target_model}" 0 echo proxy-ok)"
	check_contains "${output}" "proxy-ok"
)

# test_ssh_proxy_cross_controller checks that `juju ssh --proxy` works
# for a model on a controller which is not the current controller. The
# nested proxy command must resolve the model with the controller given
# in -m, not with the current one.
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
