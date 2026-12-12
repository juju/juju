test_cloud_gce() {
	if [ "$(skip 'test_cloud_gce')" ]; then
		echo "==> TEST SKIPPED: google gce"
		return
	fi

	set_verbosity

	if [ "${BOOTSTRAP_PROVIDER}" != "gce" ]; then
		echo "==> TEST SKIPPED: gce cloud tests, not using gce"
		return
	fi

	setup_gcloudcli_credential

	echo "==> Checking for dependencies"
	check_dependencies juju gcloud

	file="${TEST_DIR}/test-cloud-gce.log"

	if [ -z "$(skip 'test_pro_images' 'test_deploy_gpu_instance' 'test_create_storage_pool' 'test_root_disk_source' 'test_instance_type_arch')" ]; then
		# An explicitly pinned BOOTSTRAP_REGION is honoured as-is;
		# otherwise ("auto" or unset) the region is probed: the suite runs
		# in the first candidate region offering the required machine types
		# and quota, and GCE infrastructure failures (out of stock, quota
		# exceeded) exclude the region and retry the suite in the next one.
		cloud_gce_region_requirements

		if [[ -n ${BOOTSTRAP_REGION:-} && ${BOOTSTRAP_REGION} != "auto" ]]; then
			bootstrap "test-cloud-gce" "${file}"
			cloud_gce_subtests
			destroy_controller "test-cloud-gce"
		else
			gce_run_with_region_fallback "test-cloud-gce" "${file}" cloud_gce_subtests
		fi
	fi

	# This test bootstraps a custom controller.
	test_serviceaccount_credential
}

cloud_gce_region_requirements() {
	# The shared bootstrap needs 2 cores. At peak, root_disk_source adds
	# two c3-standard-4 and two default 2-core machines (12 vCPUs and
	# four addresses). The GPU subtest needs one L4 for g2-standard-4.
	# G2 has no separate CPU quota; C3 does. The controller's machine
	# family depends on PUBLIC_CLOUD_BOOTSTRAP_CONSTRAINTS, so its
	# family-specific quota is left to the retry loop.
	# Try G2-capable US regions close to CI first, then EU regions.
	GCE_REGION_CANDIDATES="${GCE_REGION_CANDIDATES:-us-east1 us-east4 us-central1 us-west1 us-west4 europe-west4 europe-west1}"
	GCE_REQUIRED_MACHINE_TYPES="${GCE_REQUIRED_MACHINE_TYPES:-g2-standard-4 c3-standard-4}"
	GCE_REQUIRED_QUOTAS="${GCE_REQUIRED_QUOTAS:-CPUS>=14 IN_USE_ADDRESSES>=6 NVIDIA_L4_GPUS>=1 C3_CPUS>=8}"
	export GCE_REGION_CANDIDATES GCE_REQUIRED_MACHINE_TYPES GCE_REQUIRED_QUOTAS
}

cloud_gce_subtests() {
	test_pro_images
	test_deploy_gpu_instance
	test_create_storage_pool
	test_root_disk_source
	test_instance_type_arch
}
