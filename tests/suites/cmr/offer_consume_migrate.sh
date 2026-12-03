# A scenario to test external controller record updates:
#  1. A consumer model consumes two offers hosted by an offering controller.
#     The consumer's record of the offering controller has both
#     offered model UUIDs associated with it.
#  2. The consumer removes the saas for the first offer. The external
#     controller record on the consumer is retained (the second offer is
#     still consumed) and still lists the migrated model's UUID.
#  3. The offering model is migrated to a third controller.
#  4. The consumer consumes the offer again, this time from the new
#     controller, and relates to it.
#
# A second scenario, run_offer_migrate_active_relation, tests migrating
# an offering model while a cross-model relation is still live: the offer
# connection must survive the migration and the relation must
# re-establish data flow from the new controller.
#
# A third scenario, run_offer_migrate_app_offers_and_consumes, migrates a
# model containing a single application that both offers one of its
# endpoints to a remote consumer and consumes a remote offer itself.
run_offer_consume_migrate() {
	# Echo out to ensure nice output to the test suite.
	echo

	# The following ensures that a bootstrap juju exists.
	file="${TEST_DIR}/test-offer-consume-migrate.log"
	ensure "model-offer-migrate" "${file}"

	echo "Bootstrap consumer and migration target controllers"
	bootstrap_alt_controller "cmr-consume"
	bootstrap_alt_controller "cmr-migrate"

	echo "Deploy two offered applications on the offering controller"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	add_model "model-offer-1"
	juju deploy juju-qa-dummy-source --series jammy
	juju offer dummy-source:sink offer-one
	wait_for "dummy-source" "$(idle_condition "dummy-source")"

	add_model "model-offer-2"
	juju deploy juju-qa-dummy-source --series jammy
	juju offer dummy-source:sink offer-two
	wait_for "dummy-source" "$(idle_condition "dummy-source")"

	echo "Deploy workload in the consumer model and consume both offers"
	juju switch "cmr-consume"
	add_model "model-consume"
	juju deploy juju-qa-dummy-sink --series jammy

	wait_for "dummy-sink" "$(idle_condition "dummy-sink")"

	juju consume "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-offer-1.offer-one"
	juju relate dummy-sink offer-one
	# Wait for relation joined before migrating.
	wait_for "offer-one" '.applications["dummy-sink"] | .relations.source[0]'

	# Keep the offering controller's external controller record on the
	# consumer alive. The external controller record also holds the
	# model-offer-1 model UUID until it is explicitly moved.
	juju consume "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-offer-2.offer-two"

	echo "Remove the offer-one saas, then migrate its offering model"
	juju remove-relation dummy-sink offer-one
	juju remove-saas offer-one
	# The offer-two saas is retained, so the offering controller record persists.
	wait_for null '.applications["dummy-sink"] | .relations'
	wait_for null '.["application-endpoints"]["offer-one"]'

	# The cross-model relation must be fully torn down on the offering side as
	# well, otherwise migration prechecks fail with a unit "hasn't joined
	# relation" error (see the workaround in model/migration.sh).
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-offer-1"
	wait_for null '.relations'
	wait_for null '.offers["offer-one"]."total-connected-count"'

	# The offering model is migrated to a new controller. The consumer has no
	# saas for offer-one any more, so nothing updates its external controller info
	# via a migration redirect.
	echo "Migrate the offering model to the new controller"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	if ! migrate_out=$(juju migrate "model-offer-1" "cmr-migrate" 2>&1); then
		echo "$(red 'migrate failed')"
		echo "${migrate_out}" | sed 's/^/    | /'
		exit 1
	fi

	# Wait for the model to appear on the target controller.
	echo "Wait for the model to appear on the target controller"
	attempt=0
	until [ "$(juju models --controller cmr-migrate --format=json 2>/dev/null | yq -r '.models[] | .["short-name"]' | grep -E '^model-offer-1$')" ]; do
		echo "[+] (attempt ${attempt}) waiting for migration of model-offer-1 to cmr-migrate"
		juju models --controller cmr-migrate 2>/dev/null | sed 's/^/    | /'
		sleep 5
		attempt=$((attempt + 1))
		if [ "${attempt}" -ge 120 ]; then
			echo "$(red 'timed out waiting for model-offer-1 to migrate to cmr-migrate')"
			exit 1
		fi
	done

	echo "Re-consume the offer from the new controller"
	juju switch "cmr-consume:model-consume"
	juju consume "cmr-migrate:admin/model-offer-1.offer-one"
	juju relate dummy-sink offer-one
	wait_for "offer-one" '.applications["dummy-sink"] | .relations.source[0]'

	echo "Verify data still flows through the re-created saas"
	# Change the dummy-source config for "token" and check that the change
	# is represented in the consuming model's dummy-sink unit.
	juju switch "cmr-migrate:model-offer-1"
	juju config dummy-source token=yeah-boi
	juju switch "cmr-consume:model-consume"
	wait_for "yeah-boi" "$(workload_status "dummy-sink" 0).message"

	echo "Clean up"
	# Offers must be removed before controller destruction will work.
	# See discussion under https://bugs.launchpad.net/juju/+bug/1830292.
	juju switch "cmr-consume:model-consume"
	juju remove-relation dummy-sink offer-one
	juju remove-saas offer-one
	juju remove-saas offer-two

	juju switch "cmr-migrate:model-offer-1"
	wait_for null '.offers["offer-one"]."total-connected-count"'
	juju remove-offer "cmr-migrate:admin/model-offer-1.offer-one" --force -y

	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-offer-2"
	wait_for null '.offers["offer-two"]."total-connected-count"'
	juju remove-offer "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-offer-2.offer-two" --force -y

	destroy_controller "cmr-consume"
	destroy_controller "cmr-migrate"

	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	destroy_model "model-offer-1"
	destroy_model "model-offer-2"
}

# migrate_with_retry retries "juju migrate <model> <target>" until it
# succeeds: migration prechecks can transiently fail with a unit "hasn't
# joined relation" error until the offering unit has fully joined the
# relation scope (see the same workaround in model/migration.sh). A
# precheck failure has no side effects, so poll the migrate command
# itself rather than sleeping for a fixed time.
migrate_with_retry() {
	local model=$1
	local target=$2
	local migrate_ok=false
	local attempt=0
	local migrate_out

	until [ "${migrate_ok}" = "true" ]; do
		attempt=$((attempt + 1))
		if migrate_out=$(juju migrate "${model}" "${target}" 2>&1); then
			migrate_ok=true
			continue
		fi
		if [ "${attempt}" -ge 30 ] || ! echo "${migrate_out}" | grep -q "hasn't joined relation"; then
			echo "$(red 'migrate failed')"
			echo "${migrate_out}" | sed 's/^/    | /'
			exit 1
		fi
		echo "[+] (attempt ${attempt}) waiting for migration prechecks to pass"
		sleep 5
	done
}

# Migrating an offering model with a live cross-model relation:
#  1. A consumer relates to an offer, and the relation is verified
#     functional (the offered token reaches the consuming unit).
#  2. The offering model is migrated to a new controller while the
#     relation is live.
#  3. The offer connection survives the migration and the relation
#     re-establishes data flow from the new controller, including new
#     settings published after the migration.
run_offer_migrate_active_relation() {
	# Echo out to ensure nice output to the test suite.
	echo

	# The following ensures that a bootstrap juju exists.
	file="${TEST_DIR}/test-offer-migrate-active-relation.log"
	ensure "model-offer-live" "${file}"

	echo "Bootstrap consumer and migration target controllers"
	bootstrap_alt_controller "cmr-live-consume"
	bootstrap_alt_controller "cmr-live-migrate"

	echo "Deploy the offered application and create the offer"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	juju deploy juju-qa-dummy-source --series jammy
	juju offer dummy-source:sink live-offer
	wait_for "dummy-source" "$(idle_condition "dummy-source")"

	echo "Deploy workload in the consumer model and relate across models"
	juju switch "cmr-live-consume"
	add_model "model-consume-live"
	juju deploy juju-qa-dummy-sink --series jammy
	wait_for "dummy-sink" "$(idle_condition "dummy-sink")"

	juju consume "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-offer-live.live-offer"
	juju relate dummy-sink live-offer
	# Wait for the relation to be joined before setting the token.
	wait_for "live-offer" '.applications["dummy-sink"] | .relations.source[0]'

	echo "Verify the relation is functional before migrating"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-offer-live"
	juju config dummy-source token=foo-token
	juju switch "cmr-live-consume:model-consume-live"
	wait_for "foo-token" "$(workload_status "dummy-sink" 0).message"

	echo "Migrate the offering model while the relation is live"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-offer-live"
	wait_for "1" '.offers["live-offer"].active-connected-count' 180
	migrate_with_retry "model-offer-live" "cmr-live-migrate"

	# Wait for the model to appear on the target controller.
	echo "Wait for the model to appear on the target controller"
	attempt=0
	until [ "$(juju models --controller cmr-live-migrate --format=json 2>/dev/null | yq -r '.models[] | .["short-name"]' | grep -E '^model-offer-live$')" ]; do
		echo "[+] (attempt ${attempt}) waiting for migration of model-offer-live to cmr-live-migrate"
		juju models --controller cmr-live-migrate 2>/dev/null | sed 's/^/    | /'
		sleep 5
		attempt=$((attempt + 1))
		if [ "${attempt}" -ge 120 ]; then
			echo "$(red 'timed out waiting for model-offer-live to migrate to cmr-live-migrate')"
			exit 1
		fi
	done

	echo "Verify the offer connection survived the migration"
	juju switch "cmr-live-migrate:model-offer-live"
	wait_for "1" '.offers["live-offer"].active-connected-count' 180

	echo "Wait for the relation to re-establish data flow from the new controller"
	# After the offering model has migrated, its source unit rejoins and
	# republishes its relation settings (including the token) from the
	# new controller.
	juju switch "cmr-live-consume:model-consume-live"
	wait_for "foo-token" "$(workload_status "dummy-sink" 0).message" 180

	echo "Verify new settings flow through the migrated relation"
	juju switch "cmr-live-migrate:model-offer-live"
	juju config dummy-source token=yeah-boi
	juju switch "cmr-live-consume:model-consume-live"
	wait_for "yeah-boi" "$(workload_status "dummy-sink" 0).message"

	echo "Clean up"
	# Offers must be removed before controller destruction will work.
	# See discussion under https://bugs.launchpad.net/juju/+bug/1830292.
	juju switch "cmr-live-consume:model-consume-live"
	juju remove-relation dummy-sink live-offer
	juju remove-saas live-offer

	juju switch "cmr-live-migrate:model-offer-live"
	wait_for null '.offers["live-offer"]."total-connected-count"'
	juju remove-offer "cmr-live-migrate:admin/model-offer-live.live-offer" --force -y

	destroy_controller "cmr-live-consume"
	destroy_controller "cmr-live-migrate"

	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	destroy_model "model-offer-live"
}

# Migrating a model containing a single application that both offers one
# of its endpoints to a remote consumer and consumes a remote offer
# itself:
#  1. The dual-role application consumes an upstream offer.
#  2. A separate consumer on another controller consumes the dual-role
#     application's own offer.
run_offer_migrate_app_offers_and_consumes() {
	# Echo out to ensure nice output to the test suite.
	echo

	# The following ensures that a bootstrap juju exists.
	file="${TEST_DIR}/test-offer-migrate-app-offers-and-consumes.log"
	ensure "model-upstream" "${file}"

	echo "Bootstrap consumer and migration target controllers"
	bootstrap_alt_controller "cmr-dual-consume"
	bootstrap_alt_controller "cmr-dual-migrate"

	echo "Deploy the upstream offer that the dual-role app will consume"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	juju deploy juju-qa-dummy-sink --series jammy
	juju offer dummy-sink:source upstream-offer
	wait_for "dummy-sink" "$(idle_condition "dummy-sink")"

	echo "Deploy the dual-role app: it offers dummy-offer and consumes upstream-offer"
	add_model "model-dual-role"
	juju deploy juju-qa-dummy-source --series jammy
	juju offer dummy-source:sink dummy-offer
	wait_for "dummy-source" "$(idle_condition "dummy-source")"

	juju consume "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-upstream.upstream-offer"
	juju relate dummy-source upstream-offer
	wait_for "upstream-offer" '.applications["dummy-source"] | .relations.sink[0]'

	echo "Deploy a consumer for dummy-offer on a separate controller"
	juju switch "cmr-dual-consume"
	add_model "model-consume-dual"
	juju deploy juju-qa-dummy-sink --series jammy
	wait_for "dummy-sink" "$(idle_condition "dummy-sink")"

	juju consume "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-dual-role.dummy-offer"
	juju relate dummy-sink dummy-offer
	wait_for "dummy-offer" '.applications["dummy-sink"] | .relations.source[0]'

	echo "Migrate the dual-role model to the new controller"
	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-dual-role"
	wait_for "1" '.offers["dummy-offer"].active-connected-count' 180
	migrate_with_retry "model-dual-role" "cmr-dual-migrate"

	echo "Wait for the model to appear on the target controller"
	attempt=0
	until [ "$(juju models --controller cmr-dual-migrate --format=json 2>/dev/null | yq -r '.models[] | .["short-name"]' | grep -E '^model-dual-role$')" ]; do
		echo "[+] (attempt ${attempt}) waiting for migration of model-dual-role to cmr-dual-migrate"
		juju models --controller cmr-dual-migrate 2>/dev/null | sed 's/^/    | /'
		sleep 5
		attempt=$((attempt + 1))
		if [ "${attempt}" -ge 120 ]; then
			echo "$(red 'timed out waiting for model-dual-role to migrate to cmr-dual-migrate')"
			exit 1
		fi
	done

	echo "Verify both cross-model relations survived the migration"
	juju switch "cmr-dual-migrate:model-dual-role"
	wait_for "1" '.offers["dummy-offer"].active-connected-count' 180
	wait_for "dummy-source" "$(idle_condition "dummy-source")"

	echo "Verify data still flows through both cross-model relations"
	juju config dummy-source token=yeah-boi
	juju switch "cmr-dual-consume:model-consume-dual"
	wait_for "yeah-boi" "$(workload_status "dummy-sink" 0).message"

	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-upstream"
	wait_for "yeah-boi" "$(workload_status "dummy-sink" 0).message"

	echo "Clean up"
	# Offers must be removed before controller destruction will work.
	# See discussion under https://bugs.launchpad.net/juju/+bug/1830292.
	juju switch "cmr-dual-consume:model-consume-dual"
	juju remove-relation dummy-sink dummy-offer
	juju remove-saas dummy-offer

	juju switch "cmr-dual-migrate:model-dual-role"
	wait_for null '.offers["dummy-offer"]."total-connected-count"'
	juju remove-relation dummy-source upstream-offer
	# Migration import does not create the external controller refcount doc
	# on the target controller, so --force is needed to remove the migrated saas.
	juju remove-saas upstream-offer --force
	juju remove-offer "cmr-dual-migrate:admin/model-dual-role.dummy-offer" --force -y

	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}:model-upstream"
	wait_for null '.offers["upstream-offer"]."total-connected-count"'
	juju remove-offer "${BOOTSTRAPPED_JUJU_CTRL_NAME}:admin/model-upstream.upstream-offer" --force -y

	destroy_controller "cmr-dual-consume"
	destroy_controller "cmr-dual-migrate"

	juju switch "${BOOTSTRAPPED_JUJU_CTRL_NAME}"
	destroy_model "model-upstream"
	destroy_model "model-dual-role"
}

test_offer_consume_migrate() {
	if [ "$(skip 'test_offer_consume_migrate')" ]; then
		echo "==> TEST SKIPPED: offer consume migrate"
		return
	fi

	(
		set_verbosity

		cd .. || exit

		run "run_offer_consume_migrate"
		run "run_offer_migrate_active_relation"
		run "run_offer_migrate_app_offers_and_consumes"
	)
}
