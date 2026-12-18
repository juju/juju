# app_status gets the application-status object for the application;
# use .current or .message to select the field. A unitless application
# has no units, so its scriptlet status is reported at this level.
app_status() {
	echo ".applications[\"$1\"][\"application-status\"]"
}

# check_log asserts the count of the unitless scriptlet log lines. The
# later events settle the status, so earlier ones are counted here.
check_log() {
	count=$(juju debug-log --replay | grep "unitless" | grep -c "$1" || true)
	if [[ "${count}" != "$2" ]]; then
		echo "expected $2 \"$1\" log lines, got ${count}" >&2
		return 1
	fi
}

run_scriptlets_relations() {
	echo

	model_name="test-scriptlet-relations"
	file="${TEST_DIR}/${model_name}.log"

	ensure "${model_name}" "${file}"

	# The scriptlet log lines are only visible at INFO.
	juju model-config logging-config="<root>=INFO"

	juju deploy "$(pack_charm ./testcharms/charms/unitless)" unitless
	juju deploy -n 2 "$(pack_charm ./testcharms/charms/unitful)" unitful

	wait_for "config changed" "$(app_status unitless).message"
	wait_for "unitful" "$(idle_condition "unitful")"

	# Relating reports the creation, then a join and change for each of
	# the two remote units. The later events settle the status.
	juju relate unitless unitful

	check_log "relation created" 1
	check_log "relation joined" 2
	check_log "relation changed" 2
	wait_for "relation changed" "$(app_status unitless).message"

	# A new unit joins only itself.
	juju add-unit unitful
	wait_for "endpoint-relation-changed" "$(workload_status unitful 2).message"

	check_log "relation joined" 3
	check_log "relation changed" 3

	# Removing every unit departs each one; the relation remains.
	juju remove-unit unitful/0 unitful/1 unitful/2

	check_log "relation departed" 3
	wait_for "relation departed" "$(app_status unitless).message"

	# Removing the application breaks the relation.
	juju remove-application unitful

	check_log "relation broken" 1
	wait_for "relation broken" "$(app_status unitless).message"

	destroy_model "${model_name}"
}

test_scriptlets_relations() {
	if [ "$(skip 'test_scriptlets_relations')" ]; then
		echo "==> TEST SKIPPED: scriptlets relation tests"
		return
	fi

	(
		set_verbosity

		check_dependencies charmcraft

		cd .. || exit

		run "run_scriptlets_relations"
	)
}