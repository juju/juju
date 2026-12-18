run_recovery_k8s() {
	echo

	local file model_name controller_name namespace old_ip
	model_name="recovery-k8s"
	file="${TEST_DIR}/test-${model_name}.log"

	# Always bootstrap a dedicated controller: this test fences and recovers
	# the controller itself, so reusing a caller's controller is unsafe.
	export BOOTSTRAP_REUSE="false"
	export BOOTSTRAP_REUSE_LOCAL=""
	bootstrap "${model_name}" "${file}"
	controller_name="${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	namespace="controller-${controller_name}"

	echo "==> deploying snappass-test in model ${model_name}"
	juju deploy snappass-test
	wait_for "snappass-test" "$(active_idle_condition "snappass-test" 0)"

	old_ip=$(kubectl -n "${namespace}" get service controller-service -o jsonpath='{.spec.clusterIP}')
	if [[ -z ${old_ip} ]]; then
		echo "[-] $(red 'failed to read controller-service ClusterIP in') $(red "${namespace}")" >&2
		exit 1
	fi

	echo "==> creating backup of controller ${controller_name} (${namespace}, ${old_ip})"
	local archive assertion
	archive="${TEST_DIR}/recovery-k8s-backup.tar.gz"
	assertion="${TEST_DIR}/recovery-k8s-backup.assert"
	juju create-backup -m "${controller_name}:controller" --filename "${archive}"

	echo "==> unregistering and fencing controller namespace ${namespace}"
	juju unregister --no-prompt "${controller_name}"
	kubectl delete ns "${namespace}" --wait=true
	wait_for_namespace_gone "${namespace}"

	echo "==> recovering controller ${controller_name} from backup"
	juju recover "${archive}" "${assertion}"

	echo "==> verifying recovered controller"
	juju controllers --format=json |
		ctrl="${controller_name}" yq -e '.controllers[strenv(ctrl)]' >/dev/null
	juju switch "${controller_name}:controller"
	wait_for "controller" "$(active_idle_condition "controller" 0)" 900

	local new_ip
	new_ip=$(kubectl -n "${namespace}" get service controller-service -o jsonpath='{.spec.clusterIP}')
	if [[ ${new_ip} != "${old_ip}" ]]; then
		echo "==> creating recovery-proxy service ${old_ip} -> ${new_ip}"
		kubectl -n "${namespace}" get service controller-service -o json |
			ip="${old_ip}" yq -o=json '{
				"apiVersion": "v1",
				"kind": "Service",
				"metadata": {
					"name": "recovery-proxy",
					"namespace": .metadata.namespace
				},
				"spec": {
					"type": "ClusterIP",
					"clusterIP": strenv(ip),
					"selector": .spec.selector,
					"ports": (.spec.ports | map(del(.nodePort)))
				}
			}' | kubectl create -f -
	fi

	echo "==> waiting for snappass-test unit in model ${model_name} to reconnect"
	juju switch "${controller_name}:${model_name}"
	wait_for "snappass-test" "$(active_idle_condition "snappass-test" 0)" 900
	juju_exec_output --unit snappass-test/0 --wait=5m -- printenv JUJU_UNIT_NAME | grep -Fx 'snappass-test/0'

	echo "==> deploying snappass-post-recovery in model ${model_name}"
	juju deploy snappass-test snappass-post-recovery
	wait_for "snappass-post-recovery" "$(active_idle_condition "snappass-post-recovery" 0)"

	destroy_controller "${controller_name}"
}

test_recovery_k8s() {
	if [ -n "$(skip 'test_recovery_k8s')" ]; then
		echo "==> SKIP: Asked to skip test_recovery_k8s tests"
		return
	fi

	(
		set_verbosity

		cd .. || exit

		run "run_recovery_k8s"
	)
}
