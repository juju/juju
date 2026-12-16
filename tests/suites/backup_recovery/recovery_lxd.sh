wait_for_lxd_instance_absent() {
	local instance_id start_time elapsed
	instance_id=${1}
	start_time=$(date -u +%s)

	while lxc info "${instance_id}" >/dev/null 2>&1; do
		sleep "${SHORT_TIMEOUT}"
		elapsed=$(($(date -u +%s) - start_time))
		if [[ ${elapsed} -ge 120 ]]; then
			echo "[-] $(red 'timed out waiting for LXD instance to be removed:') $(red "${instance_id}")" >&2
			exit 1
		fi
	done
}

cleanup_recovery_lxd_proxy() {
	if [[ -f "${TEST_DIR}/recovery-lxd-proxy" ]]; then
		local proxy_name
		proxy_name=$(cat "${TEST_DIR}/recovery-lxd-proxy")
		if [[ -n ${proxy_name} ]]; then
			lxc delete --force "${proxy_name}" >/dev/null 2>&1 || true
		fi
		rm -f "${TEST_DIR}/recovery-lxd-proxy"
	fi
}

create_recovery_lxd_proxy() {
	local proxy_name old_ip new_ip image network
	proxy_name=${1}
	old_ip=${2}
	new_ip=${3}
	image=${4}

	echo "${proxy_name}" >"${TEST_DIR}/recovery-lxd-proxy"
	add_clean_func "cleanup_recovery_lxd_proxy"

	lxc init "${image}" "${proxy_name}"
	# The old instance can disappear before its DHCP lease is released.
	network=$(lxc config show "${proxy_name}" --expanded |
		yq -e -r '.devices.eth0.network // .devices.eth0.parent')
	retry "lxd_lease_released ${network} ${old_ip}" 12 5
	lxc config device override "${proxy_name}" eth0 "ipv4.address=${old_ip}"
	lxc start "${proxy_name}"

	# Wait for the container's eth0 interface to acquire the pinned IPv4
	# address before installing NAT rules.
	local attempt=0
	until lxc exec "${proxy_name}" -- ip -4 -o addr show dev eth0 2>/dev/null | grep -Fq " ${old_ip}/"; do
		if [[ ${attempt} -ge 30 ]]; then
			echo "[-] $(red 'timed out waiting for LXD proxy container') $(red "${proxy_name}") $(red "to acquire ${old_ip}")" >&2
			exit 1
		fi
		sleep 1
		attempt=$((attempt + 1))
	done

	lxc exec "${proxy_name}" -- sh -ec "
		sysctl -w net.ipv4.ip_forward=1
		iptables -t nat -A PREROUTING -p tcp --dport 17070 -j DNAT --to-destination ${new_ip}:17070
		iptables -t nat -A POSTROUTING -p tcp -d ${new_ip} --dport 17070 -j MASQUERADE"
}

lxd_lease_released() {
	lxc network list-leases "${1}" --format=json |
		ip="${2}" yq -e 'map(select(.address == strenv(ip))) | length == 0' >/dev/null
}

run_recovery_lxd() {
	echo

	local file model_name controller_name old_ip old_instance controller_base arch
	model_name="recovery-lxd"
	file="${TEST_DIR}/test-${model_name}.log"

	# Always bootstrap a dedicated controller: this test fences and recovers
	# the controller itself, so reusing a caller's controller is unsafe.
	export BOOTSTRAP_REUSE="false"
	export BOOTSTRAP_REUSE_LOCAL=""
	bootstrap "${model_name}" "${file}"
	controller_name="${BOOTSTRAPPED_JUJU_CTRL_NAME}"

	echo "==> deploying ubuntu in model ${model_name}"
	juju deploy ubuntu
	wait_for "ubuntu" "$(active_idle_condition "ubuntu" 0)"

	old_ip=$(juju status -m "${controller_name}:controller" --format=json |
		yq -e -r '.machines["0"]["ip-addresses"][0]')
	old_instance=$(juju status -m "${controller_name}:controller" --format=json |
		yq -e -r '.machines["0"]["instance-id"]')
	controller_base=$(juju show-machine -m "${controller_name}:controller" 0 --format=json |
		yq -e -r '.machines["0"].base | .name + "@" + .channel')
	arch=$(juju show-machine -m "${controller_name}:controller" 0 --format=json |
		yq -e -r '.machines["0"].hardware' | grep -oE 'arch=[^ ]+' | cut -d= -f2)

	echo "==> creating backup of controller ${controller_name} (${old_instance}, ${old_ip})"
	local archive assertion
	archive="${TEST_DIR}/recovery-lxd-backup.tar.gz"
	assertion="${TEST_DIR}/recovery-lxd-backup.assert"
	juju create-backup -m "${controller_name}:controller" --filename "${archive}"

	echo "==> unregistering and fencing controller ${controller_name}"
	juju unregister --no-prompt "${controller_name}"
	lxc delete --force "${old_instance}"
	wait_for_lxd_instance_absent "${old_instance}"

	echo "==> recovering controller ${controller_name} from backup"
	juju recover "${archive}" "${assertion}"

	echo "==> verifying recovered controller"
	juju controllers --format=json |
		ctrl="${controller_name}" yq -e '.controllers[strenv(ctrl)]' >/dev/null
	juju switch "${controller_name}:controller"
	wait_for "controller" "$(active_idle_condition "controller" 0)" 900

	local new_ip
	new_ip=$(juju status -m "${controller_name}:controller" --format=json |
		yq -e -r '.machines["0"]["ip-addresses"][0]')
	if [[ ${new_ip} != "${old_ip}" ]]; then
		echo "==> starting LXD recovery proxy ${old_ip} -> ${new_ip}"
		local proxy_name
		proxy_name="qa-recovery-proxy-$(rnd_str)"
		create_recovery_lxd_proxy "${proxy_name}" "${old_ip}" "${new_ip}" "juju/${controller_base}/${arch}"
	fi

	echo "==> waiting for ubuntu unit in model ${model_name} to reconnect"
	juju switch "${controller_name}:${model_name}"
	wait_for "ubuntu" "$(active_idle_condition "ubuntu" 0)" 900
	juju_exec_output --unit ubuntu/0 --wait=5m -- printenv JUJU_UNIT_NAME | grep -Fx 'ubuntu/0'

	echo "==> deploying ubuntu-post-recovery in model ${model_name}"
	juju deploy ubuntu ubuntu-post-recovery
	wait_for "ubuntu-post-recovery" "$(active_idle_condition "ubuntu-post-recovery" 0)"

	cleanup_recovery_lxd_proxy
	destroy_controller "${controller_name}"
}

test_recovery_lxd() {
	if [ -n "$(skip 'test_recovery_lxd')" ]; then
		echo "==> SKIP: Asked to skip test_recovery_lxd tests"
		return
	fi

	(
		set_verbosity

		cd .. || exit

		run "run_recovery_lxd"
	)
}
