# Assertions for the QA operator-image registry path. When CI sets
# OPERATOR_IMAGE_ACCOUNT (the QA ECR Public repository namespace passed as
# caas-image-repo), the controller and the model operator must consume the
# final build-qualified amd64 operator image reference, never a staging
# tag or the default ghcr.io/juju fallback. Both assertions are no-ops
# when OPERATOR_IMAGE_ACCOUNT is empty, so local and production-registry
# runs are unaffected.
#
# The check is deliberately minimal: the promotion gate has already
# verified the final tag's digest, architecture and version label before
# any integration run starts, so the only thing left to prove is that Juju
# itself requests that reference. The controller workload's charm-runtime
# support container (charm-base, from the same QA repository) and the
# digest-pinned image IDs are intentionally not asserted here.

# qa_operator_image_ref echoes the final build-qualified operator image
# reference: <OPERATOR_IMAGE_ACCOUNT>/jujud-operator:<JUJU_VERSION>. The
# bootstrap passes the same build-qualified version via --agent-version, so
# the controller resolves exactly this tag for its own pod spec.
qa_operator_image_ref() {
	echo "${OPERATOR_IMAGE_ACCOUNT}/jujud-operator:$(juju_version)"
}

# assert_k8s_operator_image fails unless the named container of the given
# workload declares the final build-qualified operator image.
#
# ```
# assert_k8s_operator_image <namespace> <kind> <name> <container>
# ```
assert_k8s_operator_image() {
	local namespace kind name container expected declared
	namespace=${1:?namespace required}
	kind=${2:?resource kind required}
	name=${3:?resource name required}
	container=${4:?container name required}
	expected="$(qa_operator_image_ref)"

	declared=$(kubectl get "${kind}" "${name}" -n "${namespace}" \
		-o jsonpath="{.spec.template.spec.containers[?(@.name==\"${container}\")].image}")
	if [[ ${declared} != "${expected}" ]]; then
		echo "${kind} ${namespace}/${name} declares '${declared:-nothing}', expected ${expected}" >&2
		return 1
	fi
	echo "====> ${kind} ${namespace}/${name} declares ${expected}"
}

# assert_k8s_controller_image asserts that the bootstrapped controller's
# StatefulSet uses the final build-qualified operator image in the
# controller model namespace.
#
# ```
# assert_k8s_controller_image
# ```
assert_k8s_controller_image() {
	if [[ -z ${OPERATOR_IMAGE_ACCOUNT:-} ]]; then
		return 0
	fi
	assert_k8s_operator_image "controller-${BOOTSTRAPPED_JUJU_CTRL_NAME}" statefulset controller api-server
}

# assert_k8s_modeloperator_image asserts that the model operator deployment
# uses the final build-qualified operator image in the given model's
# namespace.
#
# ```
# assert_k8s_modeloperator_image <model-name>
# ```
assert_k8s_modeloperator_image() {
	if [[ -z ${OPERATOR_IMAGE_ACCOUNT:-} ]]; then
		return 0
	fi
	assert_k8s_operator_image "${1:?model name required}" deployment modeloperator juju-operator
}
