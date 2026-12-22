```{ibnote}
See also: {ref}`unit`, {ref}`Juju | Manage units <manage-units>`, {ref}`Juju | Manage constraints for a model <manage-constraints-for-a-model>`
```

As for all Kubernetes clouds, the following constraints apply to pod resources and placement.

(kubernetes-constraints)=
The following {ref}`constraints <constraint>` apply to pod resources and placement behavior:

- {ref}`constraint-arch`. Node selector (`kubernetes.io/arch`) for pods, and the architecture of the charm revision that is deployed. If neither the model nor the application has an `arch` constraint, Juju uses `amd64`. On a cluster with only `arm64` nodes, the application's pods then stay `Pending` (`FailedScheduling`). To deploy there, set `arch=arm64` on the model or the application.
- {ref}`constraint-cpu-power`. CPU resource request/limit for pods.
- {ref}`constraint-mem`. Memory resource request/limit for pods.
- {ref}`constraint-tags`. Used for pod affinity, anti-affinity, and node affinity rules.

```{ibnote}
Constraints like `cores`, `instance-type`, `root-disk`, `zones`, and others are not supported on Kubernetes clouds. Kubernetes manages node resources and pod scheduling.
```

(kubernetes-placement-directives)=
Placement directives are not supported on Kubernetes clouds. Pod placement is controlled by Kubernetes scheduling, node selectors, and affinity rules (configured via constraints).
