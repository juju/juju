# Exercise application settings replacement across both CMR transport paths.
run_cmr_application_settings() (
	local offer_model consume_model source_relation_id sink_relation_id
	offer_model="cmr-settings-offer"
	consume_model="cmr-settings-consume"
	ensure "${offer_model}" "${TEST_DIR}/test-cmr-application-settings.log"

	juju deploy juju-qa-dummy-source dummy-source --base ubuntu@22.04 --config token=cmr-settings
	juju offer dummy-source:sink settings-offer
	wait_for "dummy-source" "$(idle_condition dummy-source)"

	juju add-model "${consume_model}"
	juju deploy juju-qa-dummy-sink dummy-sink --base ubuntu@22.04
	wait_for "dummy-sink" "$(idle_condition dummy-sink)"
	juju consume "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/${offer_model}.settings-offer"
	juju integrate dummy-sink:source settings-offer
	wait_for "cmr-settings" "$(workload_status dummy-sink 0).message"
	wait_for "dummy-sink" "$(idle_condition dummy-sink)"
	juju switch "${offer_model}"
	wait_for 1 '.offers["settings-offer"]."total-connected-count"'
	wait_for "dummy-source" "$(idle_condition dummy-source)"

	source_relation_id=$(juju_exec_output -m "${offer_model}" --unit dummy-source/leader -- 'relation-ids sink')
	sink_relation_id=$(juju_exec_output -m "${consume_model}" --unit dummy-sink/leader -- 'relation-ids source')

	local direction sender_model sender_unit sender_relation_id
	local receiver_model receiver_unit receiver_relation_id remote_app remote_unit
	local value expected
	for direction in offerer consumer; do
		if [[ ${direction} == offerer ]]; then
			sender_model=${offer_model}
			sender_unit=dummy-source/leader
			sender_relation_id=${source_relation_id}
			receiver_model=${consume_model}
			receiver_unit=dummy-sink/leader
			receiver_relation_id=${sink_relation_id}
		else
			sender_model=${consume_model}
			sender_unit=dummy-sink/leader
			sender_relation_id=${sink_relation_id}
			receiver_model=${offer_model}
			receiver_unit=dummy-source/leader
			receiver_relation_id=${source_relation_id}
		fi
		remote_app=$(juju_exec_output -m "${receiver_model}" --unit "${receiver_unit}" -- "relation-list --app -r ${receiver_relation_id}")
		remote_unit=$(juju_exec_output -m "${receiver_model}" --unit "${receiver_unit}" -- "relation-list -r ${receiver_relation_id}")
		[[ -n ${remote_app} && -n ${remote_unit} ]]

		# Check the entire application settings map so removing the test key
		# really is a transition to empty settings.
		cmr_application_settings_match "${sender_model}" "${sender_unit}" "${sender_relation_id}" "${sender_unit%/*}" '{}'
		wait_for_or_fail "cmr_application_settings_match '${receiver_model}' '${receiver_unit}' '${receiver_relation_id}' '${remote_app}' '{}'" 120
		for value in "${direction}-first" "${direction}-again"; do
			echo "Exchange and clear application settings from ${direction}: ${value}"
			expected="{\"cmr-setting\":\"${value}\"}"
			juju_exec_output -m "${sender_model}" --unit "${sender_unit}" -- "relation-set --app -r ${sender_relation_id} cmr-setting=${value}"
			wait_for_or_fail "cmr_application_settings_match '${receiver_model}' '${receiver_unit}' '${receiver_relation_id}' '${remote_app}' '${expected}'" 120

			# Wait for a unit-only update to arrive before checking that it did
			# not accidentally clear the application settings in the same event.
			juju_exec_output -m "${sender_model}" --unit "${sender_unit}" -- "relation-set -r ${sender_relation_id} cmr-unit-marker=${value}"
			wait_for_or_fail "[[ \$(juju_exec_output -m '${receiver_model}' --unit '${receiver_unit}' -- 'relation-get -r ${receiver_relation_id} cmr-unit-marker ${remote_unit}') == '${value}' ]]" 120
			cmr_application_settings_match "${receiver_model}" "${receiver_unit}" "${receiver_relation_id}" "${remote_app}" "${expected}"

			juju_exec_output -m "${sender_model}" --unit "${sender_unit}" -- "relation-set --app -r ${sender_relation_id} cmr-setting="
			cmr_application_settings_match "${sender_model}" "${sender_unit}" "${sender_relation_id}" "${sender_unit%/*}" '{}'
			wait_for_or_fail "cmr_application_settings_match '${receiver_model}' '${receiver_unit}' '${receiver_relation_id}' '${remote_app}' '{}'" 120
		done
	done

	juju remove-relation -m "${consume_model}" dummy-sink:source settings-offer
	juju switch "${offer_model}"
	wait_for null '.offers["settings-offer"]."total-connected-count"'
	juju remove-saas -m "${consume_model}" settings-offer
	juju remove-offer "admin/${offer_model}.settings-offer" -y
	wait_for null '.offers'
	destroy_model "${consume_model}"
	destroy_model "${offer_model}"
)

cmr_application_settings_match() {
	local model unit relation_id application expected actual
	model=${1}
	unit=${2}
	relation_id=${3}
	application=${4}
	expected=${5}
	actual=$(juju_exec_output -m "${model}" --unit "${unit}" -- "relation-get --app --format=json -r ${relation_id} - ${application}") || return 1
	[[ $(printf '%s\n' "${actual}" | yq -o=json -I=0 .) == "${expected}" ]]
}

test_cmr_application_settings() {
	if [ "$(skip 'test_cmr_application_settings')" ]; then
		echo "==> TEST SKIPPED: cross-model application settings"
		return
	fi
	(
		set_verbosity
		cd .. || exit
		run "run_cmr_application_settings"
	)
}
