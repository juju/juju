test_scriptlets() {
	if [ "$(skip 'test_scriptlets')" ]; then
		echo "==> TEST SKIPPED: scriptlets tests"
		return
	fi

	set_verbosity

	echo "==> Checking for dependencies"
	check_dependencies juju charmcraft

	file="${TEST_DIR}/test-scriptlets.log"

	bootstrap "test-scriptlets" "${file}"

	test_scriptlets_relations

	destroy_controller "test-scriptlets"
}