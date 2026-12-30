(command-juju-bootstrap)=
# `juju bootstrap`
> See also: [add-credential](#command-juju-add-credential), [autoload-credentials](#command-juju-autoload-credentials), [add-model](#command-juju-add-model), [controller-config](#command-juju-controller-config), [model-config](#command-juju-model-config), [set-constraints](#command-juju-set-constraints), [show-cloud](#command-juju-show-cloud)

## Summary
Creates a Juju controller on a cloud.

## Usage
```text
juju bootstrap [options] [<cloud name>[/region] [<controller name>]]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--agent-version` |  | Version of agent binaries to use for Juju agents |
| `--auto-upgrade` | false | Allow discovery of a newer agent patch at machine bootstrap |
| `--bootstrap-base` |  | Specify the base of the bootstrap machine (machine clouds only) |
| `--bootstrap-constraints` | [] | Specify constraints for the controller at bootstrap, including initial settings for later replicas |
| `--bootstrap-image` |  | Specify the bootstrap machine image (machine clouds only; requires `--bootstrap-base` and an architecture in `--constraints` or `--bootstrap-constraints`) |
| `--build-agent` | false | Build a local agent binary before bootstrapping (machine clouds only) |
| `--build-snap` | false | Build local controller snap before bootstrapping |
| `--clouds` | false | Print the available clouds which can be used to bootstrap a Juju environment |
| `--config` |  | Specify a controller configuration file, or one or more configuration options. Model config keys only affect the controller model.     (`--config config.yaml [--config key=value ...])` |
| `--constraints` | [] | Set model constraints at bootstrap; saved as model defaults only on machine clouds |
| `--controller-charm-channel` | 4.2/stable | The Charmhub channel to download the controller charm from (if not using a local charm) |
| `--controller-charm-path` |  | Path to a locally built controller charm |
| `--controller-snap-assert-path` |  | Path to a snap assertion file for the controller snap |
| `--controller-snap-channel` |  | The channel to install the controller snap from (store installs; not used in local-snap mode; defaults to &lt;major&gt;.&lt;minor&gt;/edge) |
| `--controller-snap-path` |  | Path to a locally built controller snap |
| `--controller-snap-revision` |  | Controller snap revision (store installs; not used in local-snap mode) |
| `--controller-snap-store-url` |  | URL of the snap store the client uses to resolve the controller snap channel/revision (overrides the default) |
| `--credential` |  | Credentials to use when bootstrapping |
| `--force` | false | Allow the bypassing of checks such as supported base |
| `--keep-broken` | false | Skip the client's attempt to destroy a provisioned controller after bootstrap fails |
| `--metadata-source` |  | Local path to use as agent and/or image metadata source |
| `--model-default` |  | Specify a configuration file, or one or more configuration     options to be set for all models, unless otherwise specified     (`--model-default config.yaml [--model-default key=value ...])` |
| `--no-switch` | false | Do not switch to the newly created controller |
| `--regions` |  | Print the available regions for the specified cloud |
| `--storage-pool` |  | Specify options for an initial storage pool     'name' and 'type' are required, plus any additional attributes     (`--storage-pool pool-config.yaml [--storage-pool key=value ...]`) |
| `--to` |  | Placement directive indicating an instance to bootstrap |

## Examples

    juju bootstrap
    juju bootstrap --clouds
    juju bootstrap --regions aws
    juju bootstrap aws
    juju bootstrap aws/us-east-1
    juju bootstrap google joe-us-east1
    juju bootstrap --config=~/config-rs.yaml google joe-syd
    juju bootstrap --agent-version=4.1.0 aws joe-us-east-1
    juju bootstrap --config bootstrap-timeout=1200 azure joe-eastus
    juju bootstrap aws --storage-pool name=secret --storage-pool type=ebs --storage-pool encrypted=true
	juju bootstrap lxd --bootstrap-base=ubuntu@22.04

For a bootstrap on Kubernetes, setting the service type of the Juju controller service to LoadBalancer:

    juju bootstrap --config controller-service-type=loadbalancer

For a bootstrap on Kubernetes, setting the service type of the Juju controller service to External:

    juju bootstrap --config controller-service-type=external --config controller-external-name=controller.juju.is


## Details

Without arguments, the command prompts for a cloud and controller name.
Controller names may only contain lowercase letters, digits and hyphens, and
may not start with a hyphen.
We recommend you call your controller ‘username-region’ e.g. ‘fred-us-east-1’.
See `--clouds` for a list of clouds and credentials.
See `--regions <cloud>` for a list of available regions for a given cloud.
Supply credentials if the cloud requires them and the client cannot detect
them (see `juju add-credential`).

Use `--config` for bootstrap keys, controller configuration and
configuration for the controller model. Use `--model-default` for defaults
for new models. A pool supplied with `--storage-pool` is created in the controller model.
Set that model's default filesystem source to a Kubernetes pool with a
storage class to request that class for the controller's persistent storage.

Juju combines `--constraints` and `--bootstrap-constraints`
to provision the controller and seed the controller application's constraints.
On machine clouds, new replicas use the application constraints, and Juju
saves `--constraints` as model defaults, as with `juju set-model-constraints`.
On Kubernetes, new replicas use the controller StatefulSet's pod template.
`--constraints` does not set model defaults on Kubernetes.

Use `--to` to specify where to provision the controller, for example
`--to <host>.maas` on MAAS.

Use `--force` only if you intend to bypass the supported-base check.
On a machine cloud, choose a supported base with `--bootstrap-base`:

    juju bootstrap --bootstrap-base=ubuntu@22.04

On machine clouds, use `--metadata-source` for a local directory with
custom image or agent metadata. To supply SSH authorized keys at bootstrap,
pass `--config authorized-keys=...` or `--config authorized-keys-path=...`.

The default machine tools request uses the client version, with a possible
fallback to a local build. Use `--auto-upgrade` to allow discovery of a
newer patch on a machine cloud. On Kubernetes, the default is the client
version. An explicit `--agent-version` must match the client's major
and minor version and cannot be combined with `--build-agent`.

On Kubernetes, choose a Service reachable by the client. The
`controller-service-type`, `controller-external-name` and
`controller-external-ips` bootstrap keys control Service exposure.
Advertised addresses must also be reachable by other controllers if you
use cross-controller relations.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/controller/


Available keys for use with `--config` are:

Bootstrap configuration keys:

    admin-secret:
      type: string
      description: Sets the Juju administrator password
    authorized-keys:
      type: string
      description: Additional authorized SSH public keys for the initial controller model,
        as found in a ~/.ssh/authorized_keys file. Multiple keys are delimited by ';'
    authorized-keys-path:
      type: string
      description: Additional authorized SSH public keys to be read from a ~/.ssh/authorized_keys
        file. Keys defined in this file are appended to those already defined in authorized-keys
    bootstrap-addresses-delay:
      type: int
      description: Controls the amount of time in seconds in between refreshing the bootstrap
        machine addresses
    bootstrap-retry-delay:
      type: int
      description: Controls the amount of time in seconds between attempts to connect
        to a bootstrap machine address
    bootstrap-timeout:
      type: int
      description: Controls how long Juju will wait for a bootstrap to complete before
        considering it failed in seconds
    ca-cert:
      type: string
      description: Sets the bootstrapped controllers CA cert to use and issue certificates
        from, used in conjunction with ca-private-key
    ca-private-key:
      type: string
      description: Sets the bootstrapped controllers CA cert private key to sign certificates
        with, used in conjunction with ca-cert
    controller-external-ips:
      type: list
      description: Specifies a comma separated list of external IPs for a k8s controller
        of type external
    controller-external-name:
      type: string
      description: Sets the external name for a k8s controller of type external
    controller-service-type:
      type: string
      description: |-
        Controls the kubernetes service type for Juju controllers, see
        https://kubernetes.io/docs/reference/kubernetes-api/service-resources/service-v1/#ServiceSpec
        valid values are one of cluster, loadbalancer, external
    keep-bootstrap-ssh-keys:
      type: bool
      description: Keeps the bootstrap SSH keys installed on the controller machine after
        bootstrap has completed, instead of removing them. This allows direct SSH access
        to the controller machine, bypassing the Juju API and any jump host restrictions.
        This is a dangerous option intended for debugging and recovering broken bootstrap
        machines only; avoid on production controllers
    ssh-server-host-key:
      type: string
      description: Sets the bootstrapped controller's SSH server host key
    workload-storage:
      type: string
      description: A 3.x Kubernetes cloud attribute, removed in Juju 4.0 and accepted
        only so existing cloud definitions remain valid; the value is ignored.
    

Controller configuration keys:

    agent-logfile-max-backups:
      type: int
      description: The number of old agent log files to keep (compressed)
    agent-logfile-max-size:
      type: string
      description: The maximum size of the agent log file
    agent-ratelimit-max:
      type: int
      description: The maximum size of the token bucket used to ratelimit agent connections
    agent-ratelimit-rate:
      type: string
      description: The time taken to add a new token to the ratelimit bucket
    allow-model-access:
      type: bool
      description: |-
        Determines if the controller allows users to
        connect to models they have been authorized for even when
        they don't have any access rights to the controller itself
    api-port:
      type: int
      description: The port used for api connections
    application-resource-download-limit:
      type: int
      description: The maximum number of concurrent resources downloads per application
    audit-log-capture-args:
      type: bool
      description: Determines if the audit log contains the arguments passed to API methods
    audit-log-exclude-methods:
      type: string
      description: A comma-delimited list of Facade.Method names that aren't interesting
        for audit logging purposes.
    audit-log-max-backups:
      type: int
      description: The number of old audit log files to keep (compressed)
    audit-log-max-size:
      type: string
      description: The maximum size for the current controller audit log file
    auditing-enabled:
      type: bool
      description: Determines if the controller records auditing information
    autocert-dns-name:
      type: string
      description: The DNS name of the controller
    autocert-url:
      type: string
      description: The URL used to obtain official TLS certificates when a client connects
        to the API
    caas-image-repo:
      type: string
      description: The docker repo to use for the Juju operator (jujud-operator) and charm-base
        images
    caas-operator-image-path:
      type: string
      description: |-
        (deprecated) The url of the docker image used for the application operator.
        Use "caas-image-repo" instead.
    controller-name:
      type: string
      description: The canonical name of the controller
    controller-resource-download-limit:
      type: int
      description: The maximum number of concurrent resources downloads across all the
        applications on the controller
    dqlite-busy-timeout:
      type: string
      description: |-
        The timeout for how long a database operation will wait for a lock
        to be released before returning an error, that is the amount of
        time a writer will wait for others to finish writing on the
        same database.
    features:
      type: string
      description: A comma-delimited list of runtime changeable features to be updated
    http-server-read-timeout:
      type: string
      description: |-
        The maximum duration for reading the entire HTTP request, including the body.
        A zero value means no timeout. The default is 0 (no timeout). Set to a non-zero value
        (e.g., 60s) if you need to prevent indefinite reads.
    http-server-write-timeout:
      type: string
      description: |-
        The maximum duration before timing out writes of the HTTP response.
        A zero value means no timeout. The default is 0 (no timeout). Set to a non-zero value
        (e.g., 60s) if you need to prevent indefinite writes.
    identity-public-key:
      type: string
      description: The public key of the identity manager
    identity-url:
      type: string
      description: The url of the identity manager
    idle-connection-timeout:
      type: string
      description: |
        The time the controller will wait between
        resets of all idle connections. By default, every 10 minutes
        the controller will close all idle connections.
    juju-mgmt-space:
      type: string
      description: The network space that agents should use to communicate with controllers
    login-token-refresh-url:
      type: string
      description: The url of the jwt well known endpoint
    max-agent-state-size:
      type: int
      description: The maximum size (in bytes) of internal state data that agents can
        store to the controller
    max-charm-state-size:
      type: int
      description: The maximum size (in bytes) of charm-specific state that units can
        store to the controller
    max-debug-log-duration:
      type: string
      description: The maximum duration that a debug-log session is allowed to run
    max-prune-txn-batch-size:
      type: int
      description: (deprecated) The maximum number of transactions evaluated in one go
        when pruning
    max-prune-txn-passes:
      type: int
      description: (deprecated) The maximum number of batches processed when pruning
    max-txn-log-size:
      type: string
      description: The maximum size the of capped txn log collection
    migration-agent-wait-time:
      type: string
      description: The maximum during model migrations that the migration worker will
        wait for agents to report on phases of the migration
    model-logfile-max-backups:
      type: int
      description: The number of old model log files to keep (compressed)
    model-logfile-max-size:
      type: string
      description: The maximum size of the log file written out by the controller on behalf
        of workers running for a model
    prune-txn-query-count:
      type: int
      description: The number of transactions to read in a single query
    prune-txn-sleep-time:
      type: string
      description: The amount of time to sleep between processing each batch query
    public-dns-address:
      type: string
      description: Public DNS address (with port) of the controller.
    query-tracing-enabled:
      type: bool
      description: Enable query tracing for the dqlite driver
    query-tracing-threshold:
      type: string
      description: |-
        The minimum duration of a query for it to be traced. The lower the
        threshold, the more queries will be output. A value of 0 means all
        queries will be output if tracing is enabled.
    set-numa-control-policy:
      type: bool
      description: Determines if the NUMA control policy is set
    ssh-max-concurrent-connections:
      type: int
      description: The maximum number of concurrent ssh connections to the controller
    ssh-server-port:
      type: int
      description: The port used for ssh connections to the controller
    system-ssh-keys:
      type: string
      description: Defines the system ssh keys
    
Model configuration keys (affecting the controller model):

    agent-metadata-url:
      type: string
      description: URL of private stream
    agent-stream:
      type: string
      description: Version of Juju to use for deploy/upgrades.
    apt-ftp-proxy:
      type: string
      description: The APT FTP proxy for the model
    apt-http-proxy:
      type: string
      description: The APT HTTP proxy for the model
    apt-https-proxy:
      type: string
      description: The APT HTTPS proxy for the model
    apt-mirror:
      type: string
      description: The APT mirror for the model
    apt-no-proxy:
      type: string
      description: List of domain addresses not to be proxied for APT (comma-separated)
    automatically-retry-hooks:
      type: bool
      description: Determines whether the uniter should automatically retry failed hooks
    backup-dir:
      type: string
      description: Directory used to store the backup working directory
    charmhub-url:
      type: string
      description: The url for CharmHub API calls
    cloudinit-userdata:
      type: string
      description: Cloud-init user-data (in yaml format) to be added to userdata for new
        machines created in this model
    container-image-metadata-defaults-disabled:
      type: bool
      description: Whether default simplestreams sources are used for image metadata with
        containers.
    container-image-metadata-url:
      type: string
      description: The URL at which the metadata used to locate container OS image ids
        is located
    container-image-stream:
      type: string
      description: The simplestreams stream used to identify which image ids to search
        when starting a container.
    container-inherit-properties:
      type: string
      description: List of properties to be copied from the host machine to new containers
        created in this model (comma-separated)
    container-networking-method:
      type: string
      description: Method of container networking setup - one of "provider", "local",
        or "" (auto-configure).
    default-base:
      type: string
      description: The default base image to use for deploying charms, will act like --base
        when deploying charms
    default-space:
      type: string
      description: The default network space used for application endpoints in this model
    development:
      type: bool
      description: Whether the model is in development mode
    disable-network-management:
      type: bool
      description: Whether the provider should control networks (on MAAS models, set to
        true for MAAS to control networks
    disable-telemetry:
      type: bool
      description: Disable telemetry reporting of model information
    egress-subnets:
      type: string
      description: Source address(es) for traffic originating from this model
    enable-os-refresh-update:
      type: bool
      description: Whether newly provisioned instances should run their respective OS's
        update capability.
    enable-os-upgrade:
      type: bool
      description: Whether newly provisioned instances should run their respective OS's
        upgrade capability.
    extra-info:
      type: string
      description: Arbitrary user specified string data that is stored against the model.
    firewall-mode:
      type: string
      description: The mode to use for network firewalling.
    ftp-proxy:
      type: string
      description: The FTP proxy value to configure on instances, in the `FTP_PROXY` environment
        variable
    http-proxy:
      type: string
      description: The HTTP proxy value to configure on instances, in the `HTTP_PROXY`
        environment variable
    https-proxy:
      type: string
      description: The HTTPS proxy value to configure on instances, in the `HTTPS_PROXY`
        environment variable
    image-metadata-defaults-disabled:
      type: bool
      description: Whether default simplestreams sources are used for image metadata.
    image-metadata-url:
      type: string
      description: The URL at which the metadata used to locate OS image ids is located
    image-stream:
      type: string
      description: The simplestreams stream used to identify which image ids to search
        when starting an instance.
    juju-ftp-proxy:
      type: string
      description: The FTP proxy value to pass to charms in the `JUJU_CHARM_FTP_PROXY`
        environment variable
    juju-http-proxy:
      type: string
      description: The HTTP proxy value to pass to charms in the `JUJU_CHARM_HTTP_PROXY`
        environment variable
    juju-https-proxy:
      type: string
      description: The HTTPS proxy value to pass to charms in the `JUJU_CHARM_HTTPS_PROXY`
        environment variable
    juju-no-proxy:
      type: string
      description: List of domain addresses not to be proxied (comma-separated), may contain
        CIDRs. Passed to charms in the `JUJU_CHARM_NO_PROXY` environment variable
    logging-config:
      type: string
      description: The configuration string to use when configuring Juju agent logging
        (see [this link](https://pkg.go.dev/github.com/juju/loggo#ParseConfigString) for
        details)
    lxd-snap-channel:
      type: string
      description: The channel to use when installing LXD from a snap (cosmic and later)
    max-action-results-age:
      type: string
      description: The maximum age for action entries before they are pruned, in human-readable
        time format
    max-action-results-size:
      type: string
      description: The maximum size for the action collection, in human-readable memory
        format
    mode:
      type: string
      description: |-
        Mode is a comma-separated list which sets the
        mode the model should run in. So far only one is implemented
        - If 'requires-prompts' is present, clients will ask for confirmation before removing
        potentially valuable resources.
        (default "")
    net-bond-reconfigure-delay:
      type: int
      description: The amount of time in seconds to sleep between ifdown and ifup when
        bridging
    no-proxy:
      type: string
      description: List of domain addresses not to be proxied (comma-separated)
    num-container-provision-workers:
      type: int
      description: The number of container provisioning workers to use per machine
    num-provision-workers:
      type: int
      description: The number of provisioning workers to use per model
    proxy-ssh:
      type: bool
      description: Whether SSH commands should be proxied through the API server
    resource-tags:
      type: attrs
      description: resource tags
    saas-ingress-allow:
      type: string
      description: |-
        Application-offer ingress allowlist is a comma-separated list of
        CIDRs specifying what ingress can be applied to offers in this model.
    snap-http-proxy:
      type: string
      description: The HTTP proxy value for installing snaps
    snap-https-proxy:
      type: string
      description: The HTTPS proxy value for installing snaps
    snap-store-assertions:
      type: string
      description: The assertions for the defined snap store proxy
    snap-store-proxy:
      type: string
      description: The snap store proxy for installing snaps
    snap-store-proxy-url:
      type: string
      description: The URL for the defined snap store proxy
    ssh-allow:
      type: string
      description: |-
        SSH allowlist is a comma-separated list of CIDRs from
        which machines in this model will accept connections to the SSH service.
        Currently only the aws, gce, and openstack providers support ssh-allow
    ssl-hostname-verification:
      type: bool
      description: Whether SSL hostname verification is enabled (default true)
    storage-default-block-source:
      type: string
      description: The default block storage source for the model
    storage-default-filesystem-source:
      type: string
      description: The default filesystem storage source for the model
    test-mode:
      type: bool
      description: |-
        Whether the model is intended for testing.
        If true, accessing the charm store does not affect statistical
        data of the store. (default false)
    transmit-vendor-metrics:
      type: bool
      description: Determines whether metrics declared by charms deployed into this model
        are sent for anonymized aggregate analytics
    update-status-hook-interval:
      type: string
      description: How often to run the charm update-status hook, in human-readable time
        format (default 5m, range 1-60m)