// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package kubernetes

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/juju/collections/set"
	"github.com/juju/errors"
	"github.com/juju/loggo/v3"
	"github.com/juju/names/v6"
	"github.com/juju/proxy"
	"github.com/juju/retry"
	"gopkg.in/yaml.v3"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/pointer"

	"github.com/juju/juju/agent"
	agentconstants "github.com/juju/juju/agent/constants"
	"github.com/juju/juju/caas"
	k8s "github.com/juju/juju/caas/kubernetes"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/controller"
	k8sannotations "github.com/juju/juju/core/annotations"
	corearch "github.com/juju/juju/core/arch"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/paths"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/version"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/environs"
	environsbootstrap "github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/cloudconfig/podcfg"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/docker"
	"github.com/juju/juju/internal/docker/registry"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/featureflag"
	"github.com/juju/juju/internal/password"
	"github.com/juju/juju/internal/provider/kubernetes/application"
	"github.com/juju/juju/internal/provider/kubernetes/constants"
	k8sexec "github.com/juju/juju/internal/provider/kubernetes/exec"
	"github.com/juju/juju/internal/provider/kubernetes/pebble"
	k8sproxy "github.com/juju/juju/internal/provider/kubernetes/proxy"
	"github.com/juju/juju/internal/provider/kubernetes/resources"
	providerutils "github.com/juju/juju/internal/provider/kubernetes/utils"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/service/pebble/plan"
	"github.com/juju/juju/juju/osenv"
)

const (
	proxyResourceName           = "proxy"
	storageName                 = "storage"
	apiServerScratchStorageName = "apiserver-scratch"
	controllerConfigSeedDir     = "/var/lib/juju-controller-bootstrap"
)

const (
	apiServerContainerName                  = "api-server"
	localControllerCharmUploadRetryAttempts = 12
	localControllerCharmUploadRetryDelay    = time.Second

	// startupGraceTime is the number of seconds afforded to startup probes to
	// become successful before considering them a failure.
	startupGraceTime = 600

	apiServerStartupProbeInitialDelay = 3
	apiServerStartupProbeTimeout      = 3
	apiServerStartupProbePeriod       = 3
	apiServerStartupProbeSuccess      = 1
	apiServerStartupProbeFailure      = startupGraceTime / apiServerStartupProbePeriod

	apiServerLivenessProbeInitialDelay = 1
	apiServerLivenessProbeTimeout      = 3
	apiServerLivenessProbePeriod       = 5
	apiServerLivenessProbeSuccess      = 1
	apiServerLivenessProbeFailure      = 2
)

type controllerServiceSpec struct {
	// ServiceType is required.
	ServiceType core.ServiceType

	// ExternalName is optional.
	ExternalName string

	// ExternalIP is optional.
	ExternalIP string

	// ExternalIPs is optional.
	ExternalIPs []string

	// Annotations is optional.
	Annotations k8sannotations.Annotation
}

func getDefaultControllerServiceSpecs(cloudType string) *controllerServiceSpec {
	specs := map[string]*controllerServiceSpec{
		k8s.K8sCloudAzure: {
			ServiceType: core.ServiceTypeLoadBalancer,
		},
		k8s.K8sCloudEC2: {
			ServiceType: core.ServiceTypeLoadBalancer,
			Annotations: k8sannotations.New(nil).
				Add("service.beta.kubernetes.io/aws-load-balancer-backend-protocol", "tcp"),
		},
		k8s.K8sCloudGCE: {
			ServiceType: core.ServiceTypeLoadBalancer,
		},
		k8s.K8sCloudMicrok8s: {
			ServiceType: core.ServiceTypeClusterIP,
		},
		k8s.K8sCloudOpenStack: {
			ServiceType: core.ServiceTypeLoadBalancer,
		},
		k8s.K8sCloudMAAS: {
			ServiceType: core.ServiceTypeLoadBalancer, // TODO(caas): test and verify this.
		},
		k8s.K8sCloudLXD: {
			ServiceType: core.ServiceTypeClusterIP, // TODO(caas): test and verify this.
		},
		k8s.K8sCloudOther: {
			ServiceType: core.ServiceTypeClusterIP, // Default svc spec for any other cloud is not listed above.
		},
	}
	if out, ok := specs[cloudType]; ok {
		return out
	}
	return specs[k8s.K8sCloudOther]
}

type controllerStack struct {
	logger environs.BootstrapLogger

	stackName        string
	selectorLabels   map[string]string
	stackLabels      map[string]string
	stackAnnotations map[string]string
	broker           *kubernetesClient
	timeout          time.Duration

	pcfg *podcfg.ControllerPodConfig
	// agentConfig is the controller api server config.
	agentConfig agent.ConfigSetterWriter
	// unitAgentConfig is the controller charm agent config.
	unitAgentConfig agent.ConfigSetterWriter
	// applicationPassword authenticates controller pods while they introduce
	// their unit and controller-agent identities.
	applicationPassword string
	// controllerNodePassword is the random controller-node credential used
	// by the pod's machine agent and hashed by the K8s bootstrap finalizer.
	// It is persisted in runtime.conf's controller-node-password field.
	// This field is sensitive and must not be logged.
	controllerNodePassword string
	// nonce is the introduction nonce shared by controller pods to prove they
	// are legitimate replicas of the statefulset.
	nonce string

	storageClass  string
	storageSize   resource.Quantity
	portAPIServer int
	portSSHServer int

	resourceNameService,
	resourceNameHeadlessService,
	resourceNameConfigMap,
	resourceNameSecret, resourceNamedockerSecret,
	resourceNameVolBootstrapParams, resourceNameVolAgentConf string

	dockerAuthSecretData        []byte
	controllerExecClientFactory func() (k8sexec.Executor, error)

	cleanUps []func()
}

type controllerStacker interface {
	// Deploy creates all resources for controller stack.
	Deploy(ctx context.Context) error
}

// findControllerNamespace is used for finding a controller's namespace based on
// its model name and controller uuid. This function really shouldn't exist
// and should be removed in 3.0. We have it here as we are still trying to use
// Kubernetes annotations as database selectors in some parts of Juju.
func findControllerNamespace(
	ctx context.Context,
	client kubernetes.Interface,
	controllerUUID string,
) (*core.Namespace, error) {
	// First we are going to start off by listing namespaces that are not using
	// legacy labels as that is the direction we are moving towards and hence
	// should be the quickest operation
	namespaces, err := client.CoreV1().Namespaces().List(
		ctx,
		metav1.ListOptions{
			LabelSelector: labels.Set{
				constants.LabelJujuModelName: environsbootstrap.ControllerModelName,
			}.String(),
		},
	)
	if err != nil {
		return nil, errors.Annotate(err, "finding controller namespace with non legacy labels")
	}

	for _, ns := range namespaces.Items {
		if ns.Annotations[providerutils.AnnotationControllerUUIDKey(constants.LabelVersion1)] == controllerUUID {
			return &ns, nil
		}
	}

	// We didn't find anything using new labels so lets try the old ones.
	namespaces, err = client.CoreV1().Namespaces().List(
		ctx,
		metav1.ListOptions{
			LabelSelector: labels.Set{
				constants.LegacyLabelModelName: environsbootstrap.ControllerModelName,
			}.String(),
		},
	)
	if err != nil {
		return nil, errors.Annotate(err, "finding controller namespace with legacy labels")
	}

	for _, ns := range namespaces.Items {
		if ns.Annotations[providerutils.AnnotationControllerUUIDKey(constants.LegacyLabelVersion)] == controllerUUID {
			return &ns, nil
		}
	}

	return nil, errors.NotFoundf(
		"controller namespace not found for model %q and controller uuid %q",
		environsbootstrap.ControllerModelName,
		controllerUUID,
	)
}

// DecideControllerNamespace decides the namespace name to use for a new controller.
func DecideControllerNamespace(controllerName string) string {
	return "controller-" + controllerName
}

func newControllerStack(
	logger environs.BootstrapLogger,
	stackName string,
	storageClass string,
	broker *kubernetesClient,
	pcfg *podcfg.ControllerPodConfig,
) (controllerStacker, error) {
	storageSizeControllerRaw := "20Gi"
	if rootDiskSize := pcfg.Bootstrap.BootstrapMachineConstraints.RootDisk; rootDiskSize != nil {
		storageSizeControllerRaw = fmt.Sprintf("%dMi", *rootDiskSize)
	}
	storageSize, err := resource.ParseQuantity(storageSizeControllerRaw)
	if err != nil {
		return nil, errors.Trace(err)
	}

	// Generate the controller pod machine agent's random controller-node
	// credential before rendering. The same value is persisted in
	// runtime.conf's controller-node-password field (so bootstrap and
	// finalizer retries reuse it) and delivered through the bootstrap
	// manifold to K8sAgentFinalizer, which stores its hash as the
	// controller-node password. This value is sensitive and must not be
	// logged.
	controllerNodePassword, err := password.RandomPassword()
	if err != nil {
		return nil, errors.Trace(err)
	}

	// The machine agent config carries only connectivity state: the
	// controller-<id> tag, API addresses, the controller-node credential,
	// and the trust anchor. Serving info is delivered separately through
	// runtime.conf, rendered from pcfg.Bootstrap.ControllerAgentInfo.
	var agentConfig agent.ConfigSetterWriter
	agentConfig, err = pcfg.AgentConfig(names.NewControllerAgentTag(pcfg.ControllerId), controllerNodePassword)
	if err != nil {
		return nil, errors.Trace(err)
	}

	unitAgentConfig, err := pcfg.UnitAgentConfig()
	if err != nil {
		return nil, errors.Trace(err)
	}
	applicationPassword, err := password.RandomPassword()
	if err != nil {
		return nil, errors.Trace(err)
	}
	nonce, err := password.RandomPassword()
	if err != nil {
		return nil, errors.Trace(err)
	}

	selectorLabels := providerutils.SelectorLabelsForApp(stackName, constants.LastLabelVersion)
	labels := providerutils.LabelsForApp(stackName, constants.LastLabelVersion)

	controllerUUIDKey := providerutils.AnnotationControllerUUIDKey(constants.LastLabelVersion)
	cs := &controllerStack{
		logger:           logger,
		stackName:        stackName,
		selectorLabels:   selectorLabels,
		stackLabels:      labels,
		stackAnnotations: map[string]string{controllerUUIDKey: pcfg.ControllerTag.Id()},
		broker:           broker,
		timeout:          pcfg.Bootstrap.Timeout,

		pcfg:                   pcfg,
		agentConfig:            agentConfig,
		unitAgentConfig:        unitAgentConfig,
		applicationPassword:    applicationPassword,
		controllerNodePassword: controllerNodePassword,
		nonce:                  nonce,

		storageSize:   storageSize,
		storageClass:  storageClass,
		portAPIServer: pcfg.Bootstrap.ControllerConfig.APIPort(),
		portSSHServer: pcfg.Bootstrap.ControllerConfig.SSHServerPort(),
	}
	cs.controllerExecClientFactory = broker.controllerExecClient
	cs.resourceNameService = cs.getResourceName("service")
	cs.resourceNameHeadlessService = cs.getResourceName("service-endpoints")
	cs.resourceNameConfigMap = cs.getResourceName("configmap")
	cs.resourceNameSecret = cs.getResourceName("secret")
	cs.resourceNamedockerSecret = constants.CAASImageRepoSecretName

	cs.resourceNameVolBootstrapParams = cs.getResourceName(cloudconfig.FileNameBootstrapParams)
	cs.resourceNameVolAgentConf = cs.getResourceName(agentconstants.AgentConfigFilename)

	// Initialize registry.
	repoDetails, err := docker.NewImageRepoDetails(pcfg.Controller.CAASImageRepo())
	if err != nil {
		return nil, errors.Annotatef(err, "parsing %s", controller.CAASImageRepo)
	}
	if !repoDetails.Empty() {
		reg, err := registry.New(repoDetails)
		if err != nil {
			return nil, errors.Trace(err)
		}
		defer func() { _ = reg.Close() }()
		err = reg.RefreshAuth()
		if err != nil {
			return nil, errors.Trace(err)
		}
		err = reg.Ping()
		if err != nil {
			return nil, errors.Trace(err)
		}
		if cs.dockerAuthSecretData, err = reg.ImageRepoDetails().SecretData(); err != nil {
			return nil, errors.Trace(err)
		}
	}

	return cs, nil
}

func isLocalControllerCharmPath(charmPath string) bool {
	return corecharm.IsLocalCharmPath(charmPath)
}

func (c *controllerStack) localControllerCharmArchivePath() string {
	// The local controller charm is consumed by the bootstrap worker which
	// runs with DataDir set to the controller subdirectory, so the archive
	// must live under that directory.
	return path.Join(c.pcfg.DataDir, "controller", "charms", environsbootstrap.ControllerCharmArchive)
}

func (c *controllerStack) uploadLocalControllerCharm(ctx context.Context, podName string) error {
	charmPath := c.pcfg.Bootstrap.ControllerCharmPath
	if !isLocalControllerCharmPath(charmPath) {
		return nil
	}

	execClient, err := c.controllerExecClientFactory()
	if err != nil {
		return errors.Trace(err)
	}

	archivePath := c.localControllerCharmArchivePath()
	uploadPath := archivePath + ".uploading"
	archiveDir := path.Dir(archivePath)
	execCommand := func(commands []string) error {
		var stdout, stderr bytes.Buffer
		err := execClient.Exec(ctx, k8sexec.ExecParams{
			PodName:       podName,
			ContainerName: apiServerContainerName,
			Commands:      commands,
			Stdout:        &stdout,
			Stderr:        &stderr,
		}, nil)
		if err != nil && stderr.Len() > 0 {
			return errors.Annotate(err, strings.TrimSpace(stderr.String()))
		}
		return err
	}
	if err := execCommand([]string{"mkdir", "-p", archiveDir}); err != nil {
		return errors.Annotate(err, "creating local controller charm directory")
	}

	if err := execClient.Copy(ctx, k8sexec.CopyParams{
		Src: k8sexec.FileResource{
			Path: charmPath,
		},
		Dest: k8sexec.FileResource{
			Path:          uploadPath,
			PodName:       podName,
			ContainerName: apiServerContainerName,
		},
	}, nil); err != nil {
		return errors.Annotate(err, "copying local controller charm")
	}

	if err := execCommand([]string{"chmod", "0644", uploadPath}); err != nil {
		return errors.Annotate(err, "setting local controller charm permissions")
	}

	if err := execCommand([]string{"mv", "-f", uploadPath, archivePath}); err != nil {
		return errors.Annotate(err, "installing local controller charm")
	}
	return nil
}

func (c *controllerStack) uploadLocalControllerCharmWithRetry(ctx context.Context, podName string) error {
	if !isLocalControllerCharmPath(c.pcfg.Bootstrap.ControllerCharmPath) {
		return nil
	}
	return retry.Call(retry.CallArgs{
		Attempts: localControllerCharmUploadRetryAttempts,
		Delay:    localControllerCharmUploadRetryDelay,
		Stop:     ctx.Done(),
		Clock:    c.broker.clock,
		Func: func() error {
			return c.uploadLocalControllerCharm(ctx, podName)
		},
		IsFatalError: func(err error) bool {
			return errors.Is(err, errors.NotValid)
		},
		NotifyFunc: func(err error, attempt int) {
			logger.Debugf(ctx, "uploading local controller charm, attempt %d/%d failed: %v", attempt, localControllerCharmUploadRetryAttempts, err)
		},
	})
}

// uploadRecoveryArchive copies the verified recovery archive into the
// replacement controller pod. The digest is checked inside the pod before
// the archive is moved into the place recover-state reads.
func (c *controllerStack) uploadRecoveryArchive(ctx context.Context, podName string) error {
	sourcePath := c.pcfg.Bootstrap.RecoveryArchivePath
	if sourcePath == "" {
		return nil
	}

	execClient, err := c.controllerExecClientFactory()
	if err != nil {
		return errors.Trace(err)
	}

	archive, err := os.Open(sourcePath)
	if err != nil {
		return errors.NewNotValid(err, "opening local recovery archive")
	}
	defer archive.Close()

	// Only the receiving script can confirm that a failure preceded the rename.
	const archiveRejectedExitStatus = 42
	const receiveArchive = `set -eu
umask 077
mkdir -p -- "${archive%/*}" || exit "$rejected"
partial=$(mktemp -- "$archive.partial.XXXXXX") || exit "$rejected"
failure_status=$rejected
cleanup() {
    status=$?
    rm -f -- "$partial" || status=1
    if [ "$status" -ne 0 ]; then exit "$failure_status"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
cat > "$partial"
digest=$(sha256sum < "$partial")
if [ "${digest%% *}" != "$expected" ]; then
    echo "recovery archive checksum does not match the archive assertion" >&2
    exit 1
fi
# Once mv starts, an error can reach the client after the archive is in place.
failure_status=1
mv -fT -- "$partial" "$archive"`
	var stderr bytes.Buffer
	err = execClient.Exec(ctx, k8sexec.ExecParams{
		PodName:       podName,
		ContainerName: apiServerContainerName,
		Commands:      []string{receiveArchive},
		Env: []string{
			"rejected=" + strconv.Itoa(archiveRejectedExitStatus),
			"archive=" + path.Join(c.pcfg.DataDir, internalrecovery.ArchiveFile),
			"expected=" + strings.ToLower(strings.TrimPrefix(c.pcfg.Bootstrap.RecoveryArchiveSHA256, "sha256-")),
		},
		Stdin:  archive,
		Stderr: &stderr,
	}, nil)
	if err == nil {
		return nil
	}
	if stderr.Len() > 0 {
		err = errors.Annotate(err, strings.TrimSpace(stderr.String()))
	}
	if exitErr, ok := errors.AsType[k8sexec.ExitError](err); ok && exitErr.ExitStatus() == archiveRejectedExitStatus {
		return errors.Trace(err)
	}
	// Requests rejected before the container ran the script leave the pod
	// waiting for the archive. Other failures can hide a successful rename.
	if errors.HasType[*k8sexec.ContainerNotRunningError](err) ||
		errors.Is(err, errors.NotFound) || errors.Is(err, errors.NotValid) ||
		k8serrors.IsForbidden(err) || k8serrors.IsUnauthorized(err) {
		return errors.Trace(err)
	}
	return internalerrors.Errorf("%w", err).Add(environs.ErrRecoveryAgentMayBeRunning)
}

func (c *controllerStack) uploadRecoveryArchiveWithRetry(ctx context.Context, podName string) error {
	if c.pcfg.Bootstrap.RecoveryArchivePath == "" {
		return nil
	}
	var uncertainUpload error
	err := retry.Call(retry.CallArgs{
		Attempts: localControllerCharmUploadRetryAttempts,
		Delay:    localControllerCharmUploadRetryDelay,
		Stop:     ctx.Done(),
		Clock:    c.broker.clock,
		Func: func() error {
			err := c.uploadRecoveryArchive(ctx, podName)
			if errors.Is(err, environs.ErrRecoveryAgentMayBeRunning) {
				uncertainUpload = err
			}
			return err
		},
		IsFatalError: func(err error) bool {
			return errors.Is(err, errors.NotValid)
		},
		NotifyFunc: func(err error, attempt int) {
			logger.Debugf(ctx, "uploading recovery archive, attempt %d/%d failed: %v", attempt, localControllerCharmUploadRetryAttempts, err)
		},
	})
	// A later failed retry cannot establish whether an earlier attempt
	// installed the archive. Keep that attempt's error for the caller.
	if err != nil && uncertainUpload != nil {
		return internalerrors.Errorf("%w", err).Add(uncertainUpload)
	}
	return err
}

func (k *kubernetesClient) controllerExecClient() (k8sexec.Executor, error) {
	restConfig := k.restConfig()
	if restConfig == nil {
		return nil, errors.NotValidf("empty kubernetes rest config")
	}
	return k8sexec.New(k.Namespace(), k.client(), restConfig), nil
}

func (c *controllerStack) isPrivateRepo() bool {
	return len(c.dockerAuthSecretData) > 0
}

func getBootstrapResourceName(stackName string, name string) string {
	return stackName + "-" + strings.Replace(name, ".", "-", -1)
}

func (c *controllerStack) getResourceName(name string) string {
	return getBootstrapResourceName(c.stackName, name)
}

func (c *controllerStack) getControllerConfigMap(ctx context.Context) (cm *core.ConfigMap, err error) {
	defer func() {
		if cm != nil && cm.Data == nil {
			cm.Data = map[string]string{}
		}
	}()

	cm, err = c.broker.getConfigMap(ctx, c.resourceNameConfigMap)
	if err == nil {
		return cm, nil
	}
	if errors.Is(err, errors.NotFound) {
		_, err = c.broker.createConfigMap(ctx, &core.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:        c.resourceNameConfigMap,
				Labels:      c.stackLabels,
				Namespace:   c.broker.Namespace(),
				Annotations: c.stackAnnotations,
			},
		})
	}
	if err != nil {
		return nil, errors.Trace(err)
	}
	return c.broker.getConfigMap(ctx, c.resourceNameConfigMap)
}

func (c *controllerStack) doCleanUp() {
	logger.Debugf(context.TODO(), "bootstrap failed, removing %d resources.", len(c.cleanUps))
	for _, f := range c.cleanUps {
		f()
	}
}

// Deploy creates all resources for the controller stack.
func (c *controllerStack) Deploy(ctx context.Context) (err error) {
	// creating namespace for controller stack, this namespace will be removed by broker.DestroyController if bootstrap failed.
	nsName := c.broker.Namespace()
	c.logger.Infof("Creating k8s resources for controller %q", nsName)
	if err = c.broker.createNamespace(ctx, nsName); err != nil {
		return errors.Annotate(err, "creating namespace for controller stack")
	}

	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	defer func() {
		if err != nil {
			c.doCleanUp()
		}
	}()

	// create service for controller pod.
	if err = c.createControllerService(ctx); err != nil {
		return errors.Annotate(err, "creating service for controller")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	// Create the headless service governing the controller statefulset so
	// each pod gets a stable per-ordinal DNS name for Dqlite peering.
	if err = c.createControllerHeadlessService(ctx); err != nil {
		return errors.Annotate(err, "creating headless service for controller")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	// create the proxy resources for services of type cluster ip
	if err = c.createControllerProxy(ctx); err != nil {
		return errors.Annotate(err, "creating controller service proxy for controller")
	}

	// create bootstrap-params configmap for controller pod.
	if err = c.ensureControllerConfigmapBootstrapParams(ctx); err != nil {
		return errors.Annotate(err, "creating bootstrap-params configmap for controller")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	// Note: create agent config configmap for controller pod lastly because agentConfig has been updated in previous steps.
	if err = c.ensureControllerConfigmapAgentConf(ctx); err != nil {
		return errors.Annotate(err, "creating agent config configmap for controller")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	if err = c.ensureControllerApplicationSecret(ctx); err != nil {
		return errors.Annotate(err, "creating secret for controller application")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	// create service account for local cluster/provider connections.
	saName, saCleanUps, err := ensureControllerServiceAccount(
		ctx,
		c.broker.client(),
		c.broker.Namespace(),
		c.broker.ControllerUUID(),
		c.stackLabels,
		c.stackAnnotations,
	)
	c.addCleanUp(func() {
		logger.Debugf(context.TODO(), "delete controller service accounts")
		for _, v := range saCleanUps {
			v()
		}
	})
	if err != nil {
		return errors.Annotate(err, "creating service account for controller")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	if err = c.patchServiceAccountForImagePullSecret(ctx, saName); err != nil {
		return errors.Annotate(err, "patching image pull secret for controller service account")
	}
	if environsbootstrap.IsContextDone(ctx) {
		return environsbootstrap.Cancelled()
	}

	// create statefulset to ensure controller stack.
	if err = c.createControllerStatefulset(ctx); err != nil {
		return errors.Annotate(err, "creating statefulset for controller")
	}
	if environsbootstrap.IsContextDone(ctx) {
		if c.pcfg.Bootstrap.RecoveryMode {
			return internalerrors.Errorf("%w", environsbootstrap.Cancelled()).Add(environs.ErrRecoveryAgentMayBeRunning)
		}
		return environsbootstrap.Cancelled()
	}

	return nil
}

func (c *controllerStack) getControllerSvcSpec(cloudType string, cfg *podcfg.BootstrapConfig) (spec *controllerServiceSpec, err error) {
	defer func() {
		if spec != nil && len(spec.ServiceType) == 0 {
			// ServiceType is required.
			err = errors.NotValidf("service type is empty for %q", cloudType)
		}
	}()

	spec = getDefaultControllerServiceSpecs(cloudType)
	if cfg == nil {
		return spec, nil
	}

	if len(cfg.ControllerServiceType) > 0 {
		if spec.ServiceType, err = CaasServiceToK8s(caas.ServiceType(cfg.ControllerServiceType)); err != nil {
			return nil, errors.Trace(err)
		}
	}

	spec.ExternalIPs = append([]string(nil), cfg.ControllerExternalIPs...)

	switch spec.ServiceType {
	case core.ServiceTypeExternalName:
		spec.ExternalName = cfg.ControllerExternalName
	case core.ServiceTypeLoadBalancer:
		if len(cfg.ControllerExternalName) > 0 {
			return nil, errors.NewNotValid(nil, fmt.Sprintf(
				"external name %q provided but service type was set to %q",
				cfg.ControllerExternalName, spec.ServiceType,
			))
		}
		if len(cfg.ControllerExternalIPs) > 0 {
			spec.ExternalIP = cfg.ControllerExternalIPs[0]
		}
	}
	return spec, nil
}

func (c *controllerStack) createControllerProxy(ctx context.Context) error {
	if c.pcfg.Bootstrap.IgnoreProxy {
		return nil
	}

	// Lets first take a look at what will be deployed for a service.
	// If the service type is clusterip then we will setup the proxy

	cloudType, _, _ := cloud.SplitHostCloudRegion(c.pcfg.Bootstrap.ControllerCloud.HostCloudRegion)
	controllerSvcSpec, err := c.getControllerSvcSpec(cloudType, c.pcfg.Bootstrap)
	if err != nil {
		return errors.Trace(err)
	}

	if controllerSvcSpec.ServiceType != core.ServiceTypeClusterIP {
		// Not a cluster ip service so we don't need to setup a k8s proxy
		return nil
	}

	k8sClient := c.broker.client()

	remotePort := intstr.FromInt(c.portAPIServer)
	config := k8sproxy.ControllerProxyConfig{
		Name:          c.getResourceName(proxyResourceName),
		Namespace:     c.broker.Namespace(),
		RemotePort:    remotePort.String(),
		TargetService: c.resourceNameService,
	}

	err = k8sproxy.CreateControllerProxy(
		ctx,
		config,
		c.stackLabels,
		c.broker.clock,
		k8sClient.CoreV1().ConfigMaps(c.broker.Namespace()),
		k8sClient.RbacV1().Roles(c.broker.Namespace()),
		k8sClient.RbacV1().RoleBindings(c.broker.Namespace()),
		k8sClient.CoreV1().ServiceAccounts(c.broker.Namespace()),
		k8sClient.CoreV1().Secrets(c.broker.Namespace()),
	)

	return errors.Trace(err)
}

func (c *controllerStack) createControllerService(ctx context.Context) error {
	svcName := c.resourceNameService

	cloudType, _, _ := cloud.SplitHostCloudRegion(c.pcfg.Bootstrap.ControllerCloud.HostCloudRegion)
	controllerSvcSpec, err := c.getControllerSvcSpec(cloudType, c.pcfg.Bootstrap)
	if err != nil {
		return errors.Trace(err)
	}

	spec := &core.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:        svcName,
			Labels:      c.stackLabels,
			Namespace:   c.broker.Namespace(),
			Annotations: c.stackAnnotations,
		},
		Spec: core.ServiceSpec{
			Selector: c.selectorLabels,
			Type:     controllerSvcSpec.ServiceType,
			Ports: []core.ServicePort{
				{
					Name:       "api-server",
					TargetPort: intstr.FromInt(c.portAPIServer),
					Port:       int32(c.portAPIServer),
				},
				{
					Name:       controllerServiceSSHPortName,
					TargetPort: intstr.FromInt(c.portSSHServer),
					Port:       int32(c.portSSHServer),
				},
			},
			ExternalName:   controllerSvcSpec.ExternalName,
			ExternalIPs:    controllerSvcSpec.ExternalIPs,
			LoadBalancerIP: controllerSvcSpec.ExternalIP,
		},
	}

	if controllerSvcSpec.Annotations != nil {
		spec.SetAnnotations(controllerSvcSpec.Annotations.ToMap())
	}

	logger.Debugf(ctx, "creating controller service %q", svcName)
	if _, err := c.broker.ensureK8sService(ctx, spec); err != nil {
		return errors.Trace(err)
	}

	c.addCleanUp(func() {
		logger.Debugf(ctx, "deleting %q", svcName)
		if err := c.broker.deleteService(ctx, svcName); err != nil {
			logger.Warningf(ctx,
				"could not clean up service %q, it may be left dangling: %v",
				svcName, err)
		}
	})

	publicAddressPoller := func() error {
		// get the service by app name;
		svc, err := c.broker.GetService(ctx, c.stackName, false)
		if err != nil {
			return errors.Annotate(err, "getting controller service")
		}
		if len(svc.Addresses) == 0 {
			return errors.NotProvisionedf("controller service address")
		}
		// we need to ensure svc DNS has been provisioned already here because
		// we do Not want bootstrap-state cmd wait instead.
		return nil
	}
	retryCallArgs := retry.CallArgs{
		Attempts: -1,
		Delay:    3 * time.Second,
		Stop:     ctx.Done(),
		Clock:    c.broker.clock,
		Func:     publicAddressPoller,
		IsFatalError: func(err error) bool {
			return !errors.Is(err, errors.NotProvisioned)
		},
		NotifyFunc: func(err error, attempt int) {
			logger.Debugf(context.TODO(), "polling k8s controller svc DNS, in %d attempt, %v", attempt, err)
		},
	}
	err = retry.Call(retryCallArgs)
	if retry.IsDurationExceeded(err) || (retry.IsRetryStopped(err) && ctx.Err() == context.DeadlineExceeded) {
		return errors.Timeoutf("waiting for controller service address fully provisioned")
	}
	return errors.Trace(err)
}

// createControllerHeadlessService creates the headless service that governs
// the controller StatefulSet. Unlike the routable controller API service, this
// service has no cluster IP; its sole purpose is to give each controller pod a
// stable per-ordinal DNS name (controller-<ordinal>.<service>.<namespace>.svc)
// that Dqlite peers can bind to and dial. PublishNotReadyAddresses is set so a
// joining pod is resolvable before it becomes Ready, avoiding a join/readiness
// deadlock. It is labelled as an endpoints service so address lookups exclude
// it when resolving the controller's routable service.
func (c *controllerStack) createControllerHeadlessService(ctx context.Context) error {
	svcName := c.resourceNameHeadlessService

	spec := &core.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name: svcName,
			Labels: providerutils.LabelsMerge(c.stackLabels, labels.Set{
				constants.LabelJujuServiceType: constants.ServiceTypeEndpoints,
			}),
			Namespace:   c.broker.Namespace(),
			Annotations: c.stackAnnotations,
		},
		Spec: core.ServiceSpec{
			Selector:  c.selectorLabels,
			Type:      core.ServiceTypeClusterIP,
			ClusterIP: "None",
			// Publish addresses for not-yet-Ready pods so a joining node is
			// DNS-resolvable before it becomes Ready; otherwise peers cannot
			// dial it to admit it into the cluster and it can never become
			// Ready (a join/readiness deadlock).
			PublishNotReadyAddresses: true,
		},
	}

	logger.Debugf(ctx, "creating controller headless service %q", svcName)
	if _, err := c.broker.ensureK8sService(ctx, spec); err != nil {
		return errors.Trace(err)
	}

	c.addCleanUp(func() {
		logger.Debugf(ctx, "deleting %q", svcName)
		if err := c.broker.deleteService(ctx, svcName); err != nil {
			logger.Warningf(ctx,
				"could not clean up controller headless service %q, it may be left dangling: %v",
				svcName, err)
		}
	})
	return nil
}

func (c *controllerStack) addCleanUp(cleanUp func()) {
	c.cleanUps = append(c.cleanUps, cleanUp)
}

func (c *controllerStack) createDockerSecret(ctx context.Context) (string, error) {
	if len(c.dockerAuthSecretData) == 0 {
		return "", errors.NotValidf("empty docker secret data")
	}
	name := c.resourceNamedockerSecret
	logger.Debugf(context.TODO(), "ensuring docker secret %q", name)
	cleanUp, err := c.broker.ensureOCIImageSecret(
		ctx, name, c.stackLabels, c.dockerAuthSecretData, c.stackAnnotations,
	)
	c.addCleanUp(func() {
		logger.Debugf(context.TODO(), "deleting %q", name)
		cleanUp()
	})
	if err != nil {
		return "", errors.Trace(err)
	}
	return name, nil
}

func (c *controllerStack) patchServiceAccountForImagePullSecret(ctx context.Context, saName string) error {
	if !c.isPrivateRepo() {
		return nil
	}
	dockerSecretName, err := c.createDockerSecret(ctx)
	if err != nil {
		return errors.Annotate(err, "creating docker secret for controller")
	}
	sa, err := c.broker.getServiceAccount(ctx, saName)
	if err != nil {
		return errors.Trace(err)
	}
	sa.ImagePullSecrets = append(
		sa.ImagePullSecrets,
		core.LocalObjectReference{Name: dockerSecretName},
	)
	_, err = c.broker.updateServiceAccount(ctx, sa)
	return errors.Trace(err)
}

func (c *controllerStack) ensureControllerConfigmapBootstrapParams(ctx context.Context) error {
	bootstrapParamsFileContent, err := c.pcfg.Bootstrap.StateInitializationParams.Marshal()
	if err != nil {
		return errors.Trace(err)
	}
	logger.Tracef(context.TODO(), "marshalled bootstrap params: %d bytes", len(bootstrapParamsFileContent))

	cm, err := c.getControllerConfigMap(ctx)
	if err != nil {
		return errors.Trace(err)
	}
	cm.Data[cloudconfig.FileNameBootstrapParams] = string(bootstrapParamsFileContent)

	logger.Tracef(context.TODO(), "creating bootstrap-params configmap %q", cm.Name)

	cleanUp, err := c.broker.ensureConfigMap(ctx, cm)
	c.addCleanUp(func() {
		logger.Debugf(context.TODO(), "deleting %q bootstrap-params", cm.Name)
		cleanUp()
	})
	return errors.Trace(err)
}

func (c *controllerStack) ensureControllerConfigmapAgentConf(ctx context.Context) error {
	agentConfigFileContent, err := c.agentConfig.Render()
	if err != nil {
		return errors.Trace(err)
	}
	logger.Tracef(context.TODO(), "rendered controller agent config: %d bytes", len(agentConfigFileContent))

	unitAgentConfigFileContent, err := c.unitAgentConfig.Render()
	if err != nil {
		return errors.Trace(err)
	}
	logger.Tracef(context.TODO(), "rendered controller unit agent config: %d bytes", len(unitAgentConfigFileContent))

	// Build and render the controller runtime config for the CAAS controller
	// pod. This file provides Dqlite startup values before the database is
	// available, without requiring access to machine-agent config.
	logSinkBurst, logSinkRefill, err := controllerruntimeconfig.ParseLogSinkRateLimits(c.pcfg.AgentEnvironment)
	if err != nil {
		return errors.Annotate(err, "parsing log-sink rate limits")
	}
	runtimeCfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:                c.pcfg.ControllerId,
		ControllerUUID:              c.pcfg.ControllerTag.Id(),
		ControllerModelUUID:         c.pcfg.APIInfo.ModelTag.Id(),
		DataDir:                     c.pcfg.DataDir + "/controller",
		IsK8SController:             true,
		SocketDir:                   c.pcfg.DataDir + "/controller/sockets",
		SharedAgentDir:              c.pcfg.DataDir + "/controller",
		LogDir:                      c.pcfg.LogDir,
		APIPort:                     c.pcfg.Bootstrap.ControllerAgentInfo.APIPort,
		AgentPassword:               c.pcfg.APIInfo.Password,
		ControllerNodePassword:      c.controllerNodePassword,
		LoggingConfig:               c.pcfg.Bootstrap.ControllerModelConfig.LoggingConfig(),
		LoggingOverride:             c.pcfg.AgentEnvironment[agent.LoggingOverride],
		LokiEndpoint:                c.agentConfig.LokiEndpoint(),
		LokiCACert:                  c.agentConfig.LokiCACert(),
		LokiInsecureSkipVerify:      c.agentConfig.LokiInsecureSkipVerify(),
		LokiOrgID:                   c.agentConfig.LokiOrgID(),
		QueryTracingEnabled:         c.pcfg.Controller.QueryTracingEnabled(),
		QueryTracingThreshold:       c.pcfg.Controller.QueryTracingThreshold(),
		DqliteBusyTimeout:           c.pcfg.Controller.DqliteBusyTimeout(),
		CACert:                      c.pcfg.APIInfo.CACert,
		CAPrivateKey:                c.pcfg.Bootstrap.ControllerAgentInfo.CAPrivateKey,
		ControllerCert:              c.pcfg.Bootstrap.ControllerAgentInfo.Cert,
		ControllerPrivateKey:        c.pcfg.Bootstrap.ControllerAgentInfo.PrivateKey,
		SystemIdentity:              c.pcfg.Bootstrap.ControllerAgentInfo.SystemIdentity,
		LogSinkRateLimitBurst:       logSinkBurst,
		LogSinkRateLimitRefill:      logSinkRefill,
		APIAddresses:                c.pcfg.APIHostAddrs(),
		AgentLogfileMaxSizeMB:       c.pcfg.Controller.AgentLogfileMaxSizeMB(),
		AgentLogfileMaxBackups:      c.pcfg.Controller.AgentLogfileMaxBackups(),
		CharmRevisionUpdateInterval: c.pcfg.AgentEnvironment[agent.CharmRevisionUpdateInterval],
	}
	runtimeCfgContent, err := controllerruntimeconfig.RenderControllerRuntimeConfig(runtimeCfg)
	if err != nil {
		return errors.Annotate(err, "rendering controller runtime config")
	}

	cm, err := c.getControllerConfigMap(ctx)
	if err != nil {
		return errors.Trace(err)
	}
	cm.Data[constants.ControllerAgentConfigFilename] = string(agentConfigFileContent)
	cm.Data[constants.ControllerUnitAgentConfigFilename] = string(unitAgentConfigFileContent)
	cm.Data[constants.ControllerNonceConfigMapKey(0)] = c.nonce
	cm.Data[controllerruntimeconfig.Filename] = string(runtimeCfgContent)
	if c.pcfg.Bootstrap.RecoveryMode {
		if c.pcfg.Bootstrap.RecoveryArchivePath == "" {
			return errors.NotValidf("recovery mode without recovery archive path")
		}
		if c.pcfg.Bootstrap.RecoveryArchiveSHA256 == "" {
			return errors.NotValidf("recovery mode without recovery archive checksum")
		}
		if c.pcfg.Bootstrap.AgentVersion == semversion.Zero {
			return errors.NotValidf("recovery mode without agent version")
		}
		controllerID := c.pcfg.ControllerId
		if controllerID == "" {
			controllerID = agent.BootstrapControllerId
		}
		paramsData, err := (internalrecovery.Params{
			ArchivePath:  path.Join(c.pcfg.DataDir, internalrecovery.ArchiveFile),
			SHA256:       c.pcfg.Bootstrap.RecoveryArchiveSHA256,
			AgentVersion: c.pcfg.Bootstrap.AgentVersion,
			ControllerID: controllerID,
		}).MarshalWithoutNode()
		if err != nil {
			return errors.Annotate(err, "marshalling recovery params")
		}
		cm.Data["recovery-params"] = string(paramsData)
	}

	logger.Tracef(context.TODO(), "ensuring agent.conf configmap %q", cm.Name)
	cleanUp, err := c.broker.ensureConfigMap(ctx, cm)
	c.addCleanUp(func() {
		logger.Debugf(context.TODO(), "deleting %q template-agent.conf", cm.Name)
		cleanUp()
	})
	return errors.Trace(err)
}

func (c *controllerStack) ensureControllerApplicationSecret(ctx context.Context) error {
	controllerUnitPassword := c.unitAgentConfig.OldPassword()
	apiInfo, ok := c.unitAgentConfig.APIInfo()
	if ok {
		controllerUnitPassword = apiInfo.Password
	}

	secretData := application.ApplicationConfigSecretData(
		environsbootstrap.ControllerApplicationName,
		c.broker.ModelUUID(),
		caas.ApplicationConfig{
			IntroductionSecret:   c.applicationPassword,
			ControllerAddresses:  net.JoinHostPort(c.resourceNameService, strconv.Itoa(c.portAPIServer)),
			ControllerCertBundle: c.pcfg.APIInfo.CACert,
		},
	)
	secretData[constants.EnvJujuK8sUnitPassword] = []byte(controllerUnitPassword)

	secret := &core.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        c.appSecretName(),
			Namespace:   c.broker.namespace,
			Labels:      c.stackLabels,
			Annotations: c.stackAnnotations,
		},
		Type: core.SecretTypeOpaque,
		Data: secretData,
	}
	cleanUp, err := c.broker.ensureSecret(ctx, secret)
	c.addCleanUp(func() {
		logger.Debugf(context.TODO(), "deleting %q secret", c.appSecretName())
		cleanUp()
	})
	return errors.Trace(err)
}

// ensureControllerServiceAccount is responsible for making sure the in cluster
// service account for the controller exists and is upto date. Returns the name
// of the service account create, cleanup functions and any errors.
func ensureControllerServiceAccount(
	ctx context.Context,
	client kubernetes.Interface,
	namespace string,
	controllerUUID string,
	labels map[string]string,
	annotations map[string]string,
) (string, []func(), error) {
	sa := resources.NewServiceAccount(client.CoreV1().ServiceAccounts(namespace), namespace, environsbootstrap.ControllerApplicationName,
		&core.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Labels: providerutils.LabelsMerge(
					labels,
					providerutils.LabelsJujuModelOperatorDisableWebhook,
				),
				Annotations: annotations,
			},
			AutomountServiceAccountToken: new(true),
		})

	cleanUps, err := sa.Ensure(ctx)
	if err != nil {
		return sa.Name, cleanUps, errors.Trace(err)
	}

	// name cluster role binding after the controller namespace.
	clusterRoleBindingName := namespace
	crb := resources.NewClusterRoleBinding(client.RbacV1().ClusterRoleBindings(), clusterRoleBindingName, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name: clusterRoleBindingName,
			Labels: providerutils.LabelsForModel(environsbootstrap.ControllerModelName, "",
				controllerUUID, constants.LastLabelVersion),
			Annotations: annotations,
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "cluster-admin",
		},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      environsbootstrap.ControllerApplicationName,
			Namespace: namespace,
		}},
	})

	crbCleanUps, err := crb.Ensure(ctx)
	cleanUps = append(cleanUps, crbCleanUps...)
	return sa.Name, cleanUps, errors.Trace(err)
}

func (c *controllerStack) createControllerStatefulset(ctx context.Context) error {
	numberOfPods := int32(1) // TODO(caas): HA mode!
	templateAnnotations := maps.Clone(c.stackAnnotations)
	templateAnnotations[providerutils.AnnotationVersionKey(constants.LastLabelVersion)] = c.pcfg.JujuVersion.String()
	templateAnnotations[providerutils.AnnotationModelUUIDKey(constants.LastLabelVersion)] = c.broker.ModelUUID()
	controllerStatefulSet := &apps.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: c.stackName,
			Labels: providerutils.LabelsMerge(
				c.stackLabels,
				providerutils.LabelsJujuModelOperatorDisableWebhook,
			),
			Namespace:   c.broker.Namespace(),
			Annotations: c.stackAnnotations,
		},
		Spec: apps.StatefulSetSpec{
			ServiceName:         c.resourceNameHeadlessService,
			Replicas:            &numberOfPods,
			PodManagementPolicy: apps.ParallelPodManagement,
			Selector: &metav1.LabelSelector{
				MatchLabels: c.selectorLabels,
			},
			Template: core.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: providerutils.LabelsMerge(
						c.selectorLabels,
						providerutils.LabelsJujuModelOperatorDisableWebhook,
					),
					Name:        c.pcfg.GetPodName(), // This really should not be set.
					Namespace:   c.broker.Namespace(),
					Annotations: templateAnnotations,
				},
			},
		},
	}

	controllerSpec, err := c.buildContainerSpecForController()
	if err != nil {
		return errors.Trace(err)
	}
	controllerStatefulSet.Spec.Template.Spec = *controllerSpec
	if err := c.buildStorageSpecForController(ctx, controllerStatefulSet); err != nil {
		return errors.Trace(err)
	}

	logger.Tracef(context.TODO(), "creating controller statefulset %q with %d replicas",
		controllerStatefulSet.Name, numberOfPods)
	c.addCleanUp(func() {
		logger.Debugf(ctx, "deleting %q statefulset", controllerStatefulSet.Name)
		if err := c.broker.deleteStatefulSet(ctx, controllerStatefulSet.Name); err != nil {
			logger.Warningf(ctx,
				"could not clean up statefulset %q, it may be left dangling: %v",
				controllerStatefulSet.Name, err)
		}
	})
	w, err := c.broker.WatchUnits(c.stackName)
	if err != nil {
		return errors.Trace(err)
	}
	defer w.Kill()

	if _, err = c.broker.createStatefulSet(ctx, controllerStatefulSet); err != nil {
		return errors.Trace(err)
	}

	for i := int32(0); i < numberOfPods; i++ {
		podName := c.pcfg.GetPodName() // TODO(caas): HA mode!
		if err = c.waitForPod(ctx, w, podName); err != nil {
			return errors.Trace(err)
		}
		if err = c.uploadLocalControllerCharmWithRetry(ctx, podName); err != nil {
			return errors.Annotate(err, "uploading local controller charm")
		}
		if err = c.uploadRecoveryArchiveWithRetry(ctx, podName); err != nil {
			return errors.Annotate(err, "uploading recovery archive")
		}
	}
	return nil
}

func (c *controllerStack) waitForPod(ctx context.Context, podWatcher watcher.NotifyWatcher, podName string) error {
	timeout := c.broker.clock.NewTimer(c.timeout)
	defer timeout.Stop()

	podEventWatcher, err := c.broker.watchEvents(podName, "Pod")
	if err != nil {
		return errors.Trace(err)
	}
	defer podEventWatcher.Kill()

	printedMsg := set.NewStrings()
	printPodEvents := func() error {
		events, err := c.broker.getEvents(ctx, podName, "Pod")
		if err != nil {
			return errors.Trace(err)
		}
		for _, evt := range events {
			// clean the messages to prevent duplicated records.
			// we don't care which image is been pulling/pulled and this reason should be printed once only.
			switch evt.Reason {
			case PullingImage:
				evt.Message = "Downloading images"
			case PulledImage:
				evt.Message = "Pulled images"
			case StartedContainer:
				if evt.InvolvedObject.FieldPath == fmt.Sprintf("spec.containers{%s}", apiServerContainerName) {
					evt.Message = "Started controller container"
				}
			}
			if evt.Type == core.EventTypeNormal && !printedMsg.Contains(evt.Message) {
				printedMsg.Add(evt.Message)
				logger.Debugf(context.TODO(), evt.Message)
				if evt.Reason == PullingImage {
					c.logger.Infof(evt.Message)
				}
			}
		}
		return nil
	}

	unschedulableReason := func(pod *core.Pod) error {
		// TODO: handle reason for unschedulable state such as node taints (HA)
		// Volumes
		for _, volume := range pod.Spec.Volumes {
			if pvcSource := volume.PersistentVolumeClaim; pvcSource != nil {
				pvc, err := c.broker.getPVC(ctx, pvcSource.ClaimName)
				if err != nil {
					return errors.Annotatef(err, "failed to get pvc %s", pvcSource.ClaimName)
				}
				if pvc.Status.Phase == core.ClaimPending {
					events, err := c.broker.getEvents(ctx, pvc.Name, "PersistentVolumeClaim")
					if err != nil {
						return errors.Annotate(err, "failed to get pvc events")
					}
					numEvents := len(events)
					if numEvents > 0 {
						lastEvent := events[numEvents-1]
						return errors.Errorf("pvc %s pending due to %s - %s",
							pvc.Name, lastEvent.Reason, lastEvent.Message)
					}
				}
			}
		}
		return nil
	}

	pendingReason := func(ctx context.Context) error {
		pod, err := c.broker.getPod(ctx, podName)
		if err != nil {
			return errors.Trace(err)
		}
		for _, cond := range pod.Status.Conditions {
			switch cond.Type {
			case core.PodScheduled:
				if cond.Reason == core.PodReasonUnschedulable {
					err := unschedulableReason(pod)
					if err != nil {
						return errors.Annotate(err, "unschedulable")
					}
					return errors.Errorf("unschedulable: %v", cond.Message)
				}
			}
		}
		if pod.Status.Phase == core.PodPending {
			return errors.Errorf("pending: %v - %v", pod.Status.Reason, pod.Status.Message)
		}
		return nil
	}

	checkStatus := func(ctx context.Context, pod *core.Pod) (bool, error) {
		switch pod.Status.Phase {
		case core.PodRunning:
			return true, nil
		case core.PodFailed:
			return false, errors.Annotate(pendingReason(ctx), "controller pod failed")
		case core.PodSucceeded:
			return false, errors.Errorf("controller pod terminated unexpectedly")
		}
		return false, nil
	}

	_ = printPodEvents()
	for {
		if environsbootstrap.IsContextDone(ctx) {
			return environsbootstrap.Cancelled()
		}
		select {
		case <-ctx.Done():
			return environsbootstrap.Cancelled()
		case <-podWatcher.Changes():
			_ = printPodEvents()
			pod, err := c.broker.getPod(ctx, podName)
			if errors.Is(err, errors.NotFound) {
				logger.Debugf(context.TODO(), "pod %q is not provisioned yet", podName)
				continue
			}
			if err != nil {
				return errors.Annotate(err, "fetching pods' status for controller")
			}
			done, err := checkStatus(ctx, pod)
			if err != nil {
				return errors.Trace(err)
			}
			if done {
				c.logger.Infof("Starting controller pod")
				return nil
			}
		case <-podEventWatcher.Changes():
			_ = printPodEvents()
		case <-timeout.Chan():
			err := pendingReason(ctx)
			if err != nil {
				return errors.Annotatef(err, "timed out waiting for controller pod")
			}
			return errors.Timeoutf("timed out waiting for controller pod")
		}
	}
}

func (c *controllerStack) buildStorageSpecForController(ctx context.Context, statefulset *apps.StatefulSet) error {
	sc, err := c.broker.getStorageClass(ctx, c.storageClass)
	if err != nil {
		return errors.Trace(err)
	}
	// try to find <namespace>-<c.storageClass>,
	// if it's not found, then fallback to c.storageClass.
	c.storageClass = sc.GetName()

	// build persistent volume claim.
	statefulset.Spec.VolumeClaimTemplates = append(statefulset.Spec.VolumeClaimTemplates, core.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:        storageName,
			Labels:      c.stackLabels,
			Annotations: c.stackAnnotations,
		},
		Spec: core.PersistentVolumeClaimSpec{
			StorageClassName: &c.storageClass,
			AccessModes:      []core.PersistentVolumeAccessMode{core.ReadWriteOnce},
			Resources: core.VolumeResourceRequirements{
				Requests: core.ResourceList{
					core.ResourceStorage: c.storageSize,
				},
			},
		},
	})

	vols := []core.Volume{{
		Name: apiServerScratchStorageName,
		VolumeSource: core.VolumeSource{
			EmptyDir: &core.EmptyDirVolumeSource{},
		},
	}, {
		// add volume agent.conf configmap.
		Name: c.resourceNameVolAgentConf,
		VolumeSource: core.VolumeSource{
			ConfigMap: &core.ConfigMapVolumeSource{
				LocalObjectReference: core.LocalObjectReference{
					Name: c.resourceNameConfigMap,
				},
			},
		},
	}, {
		// add volume bootstrap-params configmap.
		Name: c.resourceNameVolBootstrapParams,
		VolumeSource: core.VolumeSource{
			ConfigMap: &core.ConfigMapVolumeSource{
				LocalObjectReference: core.LocalObjectReference{
					Name: c.resourceNameConfigMap,
				},
				Items: []core.KeyToPath{
					{
						Key:  cloudconfig.FileNameBootstrapParams,
						Path: cloudconfig.FileNameBootstrapParams,
					},
				},
			},
		},
	}}

	statefulset.Spec.Template.Spec.Volumes = append(statefulset.Spec.Template.Spec.Volumes, vols...)
	return nil
}

func (c *controllerStack) appSecretName() string {
	return c.stackName + "-application-config"
}

func (c *controllerStack) controllerContainers(setupCmd, controllerCmd, machineCmd, controllerImage string, jujudEnv map[string]string) ([]core.Container, error) {
	var containerSpec []core.Container

	// add container API server.
	pebbleLayer, err := splitControllerPebbleLayer(controllerCmd, machineCmd, jujudEnv)
	if err != nil {
		return nil, errors.Annotate(err, "writing jujud pebble layer")
	}
	apiContainer := core.Container{
		Name:            apiServerContainerName,
		ImagePullPolicy: core.PullIfNotPresent,
		Image:           controllerImage,
		Command: []string{
			"/bin/sh",
		},
		Args: []string{
			"-c",
			fmt.Sprintf(
				caas.APIServerStartUpSh,
				c.pcfg.DataDir,
				setupCmd,
				pebbleLayer,
				pebble.ApiServerHealthCheckPort,
			),
		},
		WorkingDir: c.pcfg.DataDir,
		EnvFrom: []core.EnvFromSource{{
			SecretRef: &core.SecretEnvSource{
				LocalObjectReference: core.LocalObjectReference{
					Name: c.appSecretName(),
				},
			},
		}},
		Env: []core.EnvVar{{
			Name:  "JUJU_CONTAINER_NAME",
			Value: apiServerContainerName,
		}, {
			Name:  "PEBBLE_SOCKET",
			Value: "/charm/container/pebble.socket",
		}},
		StartupProbe: &core.Probe{
			ProbeHandler:        pebble.StartupHandler(pebble.ApiServerHealthCheckPort),
			InitialDelaySeconds: apiServerStartupProbeInitialDelay,
			TimeoutSeconds:      apiServerStartupProbeTimeout,
			PeriodSeconds:       apiServerStartupProbePeriod,
			SuccessThreshold:    apiServerStartupProbeSuccess,
			FailureThreshold:    c.startupProbeFailureThreshold(),
		},
		LivenessProbe: &core.Probe{
			ProbeHandler:        pebble.LivenessHandler(pebble.ApiServerHealthCheckPort),
			InitialDelaySeconds: apiServerLivenessProbeInitialDelay,
			TimeoutSeconds:      apiServerLivenessProbeTimeout,
			PeriodSeconds:       apiServerLivenessProbePeriod,
			SuccessThreshold:    apiServerLivenessProbeSuccess,
			FailureThreshold:    apiServerLivenessProbeFailure,
		},
		ReadinessProbe: &core.Probe{
			ProbeHandler:        pebble.APIServerReadinessHandler(c.portAPIServer),
			InitialDelaySeconds: apiServerLivenessProbeInitialDelay,
			TimeoutSeconds:      apiServerLivenessProbeTimeout,
			PeriodSeconds:       apiServerLivenessProbePeriod,
			SuccessThreshold:    apiServerLivenessProbeSuccess,
			FailureThreshold:    apiServerLivenessProbeFailure,
		},
		SecurityContext: &core.SecurityContext{
			RunAsUser:              pointer.Int64(constants.JujuUserID),
			RunAsGroup:             pointer.Int64(constants.JujuGroupID),
			ReadOnlyRootFilesystem: pointer.Bool(true),
		},
		VolumeMounts: []core.VolumeMount{
			{
				Name:      apiServerScratchStorageName,
				MountPath: "/tmp",
				SubPath:   "tmp",
			},
			{
				Name:      apiServerScratchStorageName,
				MountPath: "/var/lib/pebble",
				SubPath:   "var/lib/pebble",
			},
			{
				Name:      apiServerScratchStorageName,
				MountPath: "/var/log/juju",
				SubPath:   "var/log/juju",
			},
			{
				Name:      storageName,
				MountPath: c.pcfg.DataDir,
			},
			{
				Name:      c.resourceNameVolBootstrapParams,
				MountPath: path.Join(c.pcfg.DataDir, cloudconfig.FileNameBootstrapParams),
				SubPath:   cloudconfig.FileNameBootstrapParams,
				ReadOnly:  true,
			},
			{
				Name:      constants.CharmVolumeName,
				MountPath: "/charm/container",
				SubPath:   fmt.Sprintf("charm/containers/%s", apiServerContainerName),
			},
			{
				Name:      constants.CharmVolumeName,
				MountPath: "/etc/profile.d/juju-introspection.sh",
				SubPath:   "containeragent/etc/profile.d/juju-introspection.sh",
				ReadOnly:  true,
			},
			{
				Name:      constants.CharmVolumeName,
				MountPath: paths.JujuIntrospect(paths.OSUnixLike),
				SubPath:   "charm/bin/containeragent",
				ReadOnly:  true,
			},
			{
				Name:      constants.CharmVolumeName,
				MountPath: paths.JujuExec(paths.OSUnixLike),
				SubPath:   "charm/bin/containeragent",
				ReadOnly:  true,
			},
			{
				Name:      constants.CharmVolumeName,
				MountPath: paths.JujuDumpLogs(paths.OSUnixLike),
				SubPath:   "charm/bin/containeragent",
				ReadOnly:  true,
			},
		},
	}
	apiContainer.Env = append(apiContainer.Env, proxyEnvironment(c.pcfg.ProxySettings)...)
	if features := featureflag.AsEnvironmentValue(); features != "" {
		apiContainer.Env = append(apiContainer.Env, core.EnvVar{
			Name:  osenv.JujuFeatureFlagEnvKey,
			Value: features,
		})
	}

	containerSpec = append(containerSpec, apiContainer)
	return containerSpec, nil
}

// proxyEnvironment returns the container environment variables that configure
// the jujud process (and the bootstrap-state command it runs) to use the
// model's proxy settings. The charmhub client used to download the controller
// charm resolves proxies from the process environment, so these must be set
// before bootstrap-state runs.
func proxyEnvironment(settings proxy.Settings) []core.EnvVar {
	var env []core.EnvVar
	add := func(name, value string) {
		if value == "" {
			return
		}
		env = append(env,
			core.EnvVar{Name: name, Value: value},
			core.EnvVar{Name: strings.ToUpper(name), Value: value},
		)
	}
	add("http_proxy", settings.Http)
	add("https_proxy", settings.Https)
	add("ftp_proxy", settings.Ftp)
	add("no_proxy", settings.FullNoProxy())
	return env
}

// splitControllerPebbleLayer returns the Pebble layer yaml for running the jujud
// service. This will be written to a file in the Pebble layers directory.
func splitControllerPebbleLayer(controllerCmd, machineCmd string, env map[string]string) ([]byte, error) {
	layer := plan.Layer{
		Summary: "split controller services",
		Services: map[string]*plan.Service{
			"jujud": {
				Override: plan.ReplaceOverride,
				Summary:  "Juju controller",
				Command:  controllerCmd,
				Startup:  plan.StartupEnabled,
			},
			"jujuagentd": {
				Override: plan.ReplaceOverride,
				Summary:  "Juju machine agent",
				Command:  machineCmd,
				Startup:  plan.StartupEnabled,
			},
		},
	}
	if env != nil {
		layer.Services["jujud"].Environment = env
		layer.Services["jujuagentd"].Environment = env
	}

	return yaml.Marshal(layer)
}

func (c *controllerStack) buildContainerSpecForController() (*core.PodSpec, error) {
	loggingOption := "--show-log"
	if loggo.GetLogger("").LogLevel() == loggo.DEBUG {
		// If the bootstrap command was requested with --debug, then the root
		// logger will be set to DEBUG. If it is, then we use --debug here too.
		loggingOption = "--debug"
	}

	var jujudEnv map[string]string = nil
	featureFlags := featureflag.AsEnvironmentValue()
	if featureFlags != "" {
		jujudEnv = map[string]string{osenv.JujuFeatureFlagEnvKey: featureFlags}
	}

	// The StatefulSet pod template is shared by every replica. Derive the
	// controller ID from the pod ordinal and reserve bootstrap-state for
	// controller-0. Later replicas have their runtime.conf seeded by the
	// charm before this container starts.
	bootstrapStateCmd := fmt.Sprintf(
		"%s bootstrap-state --data-dir $JUJU_CONTROLLER_DIR %s --timeout %s",
		path.Join("$JUJU_TOOLS_DIR", "jujud"),
		loggingOption,
		c.timeout.String(),
	)
	if featureFlags != "" {
		bootstrapStateCmd = fmt.Sprintf("%s=%s %s", osenv.JujuFeatureFlagEnvKey, featureFlags, bootstrapStateCmd)
	}
	// Use the system-identity file as the "bootstrap done" marker. It is
	// written by runFromRuntimeConf after bootstrap-state completes, and
	// is not pre-staged by the seed container (unlike runtime.conf).
	systemIdentityPath := path.Join("$JUJU_CONTROLLER_DIR", agent.SystemIdentity)
	var bootstrapSetup string
	if isLocalControllerCharmPath(c.pcfg.Bootstrap.ControllerCharmPath) {
		charmArchivePath := path.Join("$JUJU_CONTROLLER_DIR", "charms", environsbootstrap.ControllerCharmArchive)
		bootstrapSetup = fmt.Sprintf(
			"if ! test -e %s; then mkdir -p %s; until test -e %s; do sleep 1; done; %s; fi",
			systemIdentityPath,
			path.Dir(charmArchivePath),
			charmArchivePath,
			bootstrapStateCmd,
		)
	} else {
		bootstrapSetup = fmt.Sprintf("test -e %s || %s", systemIdentityPath, bootstrapStateCmd)
	}
	// The StatefulSet pod template is kept across controller reconciliations,
	// so non-zero HA replicas added after recovery still wait here for their
	// introduced agent.conf.
	setupCmd := fmt.Sprintf(
		`export JUJU_BOOTSTRAP_PARAMS_PATH="$JUJU_DATA_DIR/bootstrap-params"; controller_id="${HOSTNAME##*-}"; if [ "${controller_id}" = "0" ]; then %s; else until test -e "$JUJU_CONTROLLER_DIR/%s"; do sleep 1; done; fi`,
		bootstrapSetup,
		controllerruntimeconfig.Filename,
	)

	controllerCmd := fmt.Sprintf(
		`/bin/sh -c 'controller_id="${HOSTNAME##*-}"; exec %s controller --data-dir "$JUJU_CONTROLLER_DIR" --controller-id "${controller_id}" --log-to-stderr %s'`,
		path.Join("$JUJU_TOOLS_DIR", "jujud"),
		loggingOption,
	)
	machineCmd := fmt.Sprintf(
		`/bin/sh -c 'machine_id="${HOSTNAME##*-}"; exec %s machine --data-dir "$JUJU_DATA_DIR" --machine-id "${machine_id}" --log-to-stderr %s'`,
		path.Join("$JUJU_TOOLS_DIR", "jujuagentd"),
		loggingOption,
	)

	return c.buildContainerSpecForCommands(setupCmd, controllerCmd, machineCmd, jujudEnv)
}

func (c *controllerStack) buildContainerSpecForCommands(setupCmd, controllerCmd, machineCmd string, jujudEnv map[string]string) (*core.PodSpec, error) {
	controllerImage, err := c.pcfg.GetControllerImagePath()
	if err != nil {
		return nil, errors.Trace(err)
	}

	containers, err := c.controllerContainers(setupCmd, controllerCmd, machineCmd, controllerImage, jujudEnv)
	if err != nil {
		return nil, errors.Trace(err)
	}

	enableServiceLinks := enableServiceLinksFromConfig(c.broker.Config())

	controllerApp := application.NewApplication(
		environsbootstrap.ControllerApplicationName,
		c.broker.namespace,
		c.broker.ModelUUID(),
		environsbootstrap.ControllerModelName,
		constants.LastLabelVersion,
		caas.DeploymentStateful,
		c.broker.client(),
		c.broker.extendedClient(),
		c.broker.dynamicClient(),
		c.broker.newWatcher,
		c.broker.clock,
		c.broker.controllerUUID,
		func() bool { return enableServiceLinks },
	)

	defaultBase := version.DefaultSupportedLTSBase()
	repo, err := docker.NewImageRepoDetails(c.pcfg.Controller.CAASImageRepo())
	if err != nil {
		return nil, errors.Annotatef(err, "parsing %s", controller.CAASImageRepo)
	}
	charmBaseImage, err := podcfg.ImageForBase(repo.Repository, charm.Base{
		Name: strings.ToLower(defaultBase.OS),
		Channel: charm.Channel{
			Track: defaultBase.Channel.Track,
			Risk:  charm.Stable,
		},
	})
	if err != nil {
		return nil, errors.Annotate(err, "getting image for base")
	}

	controllerConstraints := c.pcfg.Bootstrap.BootstrapMachineConstraints
	if !controllerConstraints.HasArch() {
		// Match application-domain architecture normalization: an application
		// without an explicit architecture uses its selected charm architecture.
		arch := corearch.DefaultArchitecture
		controllerConstraints.Arch = &arch
	}

	cfg := caas.ApplicationConfig{
		Controller:           true,
		AgentVersion:         c.pcfg.JujuVersion,
		AgentImagePath:       controllerImage,
		CharmBaseImagePath:   charmBaseImage,
		IsPrivateImageRepo:   repo.IsPrivate(),
		CharmModifiedVersion: 0,
		InitialScale:         1,
		Constraints:          controllerConstraints,
		ExistingContainers:   []string{apiServerContainerName},
		// TODO(wallyworld) - use storage so the volumes don't need to be manually set up
		// Filesystems: nil,
		CharmUser: caas.RunAsNonRoot,
	}
	spec, err := controllerApp.ApplicationPodSpec(cfg)
	if err != nil {
		return nil, errors.Annotate(err, "creating controller pod spec")
	}
	spec.Containers = append(spec.Containers, containers...)

	dataDirMount := core.VolumeMount{
		Name:      storageName,
		MountPath: c.pcfg.DataDir,
	}
	controllerConfigSeed := core.Container{
		Name:            "controller-config-seed",
		ImagePullPolicy: core.PullIfNotPresent,
		Image:           controllerImage,
		Command:         []string{"/bin/sh", "-c"},
		Args: []string{fmt.Sprintf(`
set -eu
controller_id="${%s##*-}"
if [ "${controller_id}" = "0" ]; then
    if [ ! -e "%s/%s" ]; then
        cp "%s/%s" "%s/%s"
    fi
    machine_conf_dir="%s/agents/machine-0"
    controller_conf_dir="%s/controller"
    mkdir -p "${machine_conf_dir}"
    mkdir -p "${controller_conf_dir}"
    if [ ! -e "${machine_conf_dir}/%s" ]; then
        cp "%s/%s" "${machine_conf_dir}/%s"
        chmod 600 "${machine_conf_dir}/%s"
    fi
    if [ ! -e "${controller_conf_dir}/%s" ]; then
        cp "%s/%s" "${controller_conf_dir}/%s"
    fi
    if [ -e "%s/bootstrap-params" ]; then
        cp "%s/bootstrap-params" "${controller_conf_dir}/bootstrap-params"
    fi
    recovery_params="%s/%s"
    if [ -e "%s/recovery-params" ] && [ ! -e "${recovery_params}" ]; then
        mkdir -p "%s"
        install -m 600 "%s/recovery-params" "${recovery_params}.tmp"
        mv -f "${recovery_params}.tmp" "${recovery_params}"
    fi
fi
seed_nonce="%s-${controller_id}"
if [ -e "${seed_nonce}" ]; then
    cp "${seed_nonce}" "%s"
fi
`,
			constants.EnvJujuK8sPodName,
			c.pcfg.DataDir,
			constants.TemplateFileNameAgentConf,
			controllerConfigSeedDir,
			constants.ControllerUnitAgentConfigFilename,
			c.pcfg.DataDir,
			constants.TemplateFileNameAgentConf,
			c.pcfg.DataDir,
			c.pcfg.DataDir,
			agentconstants.AgentConfigFilename,
			controllerConfigSeedDir,
			constants.ControllerAgentConfigFilename,
			agentconstants.AgentConfigFilename,
			agentconstants.AgentConfigFilename,
			controllerruntimeconfig.Filename,
			controllerConfigSeedDir,
			controllerruntimeconfig.Filename,
			controllerruntimeconfig.Filename,
			c.pcfg.DataDir,
			c.pcfg.DataDir,
			c.pcfg.DataDir,
			internalrecovery.ParamsFile,
			controllerConfigSeedDir,
			path.Join(c.pcfg.DataDir, path.Dir(internalrecovery.ParamsFile)),
			controllerConfigSeedDir,
			controllerConfigSeedDir+"/"+constants.ControllerNonceFilename,
			constants.ControllerNonceFilePath,
		)},
		Env: []core.EnvVar{
			{
				Name: constants.EnvJujuK8sPodName,
				ValueFrom: &core.EnvVarSource{
					FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"},
				},
			},
		},
		VolumeMounts: []core.VolumeMount{
			dataDirMount,
			{
				Name:      c.resourceNameVolAgentConf,
				MountPath: controllerConfigSeedDir,
				ReadOnly:  true,
			},
		},
		SecurityContext: &core.SecurityContext{
			RunAsUser:  pointer.Int64(constants.JujuUserID),
			RunAsGroup: pointer.Int64(constants.JujuGroupID),
		},
	}
	spec.InitContainers = append([]core.Container{controllerConfigSeed}, spec.InitContainers...)

	for i, ct := range spec.InitContainers {
		if ct.Name != constants.ApplicationInitContainer {
			continue
		}
		for j, mount := range ct.VolumeMounts {
			if mount.MountPath == c.pcfg.DataDir {
				ct.VolumeMounts = append(ct.VolumeMounts[:j], ct.VolumeMounts[j+1:]...)
				break
			}
		}
		ct.VolumeMounts = append(ct.VolumeMounts, dataDirMount)
		spec.InitContainers[i] = ct
	}
	for i, ct := range spec.Containers {
		// Modify "charm" container spec
		if ct.Name != constants.ApplicationCharmContainer {
			continue
		}

		// Replace the /var/lib/juju mount
		for j, mount := range ct.VolumeMounts {
			if mount.MountPath == c.pcfg.DataDir {
				ct.VolumeMounts = append(ct.VolumeMounts[:j], ct.VolumeMounts[j+1:]...)
				break
			}
		}
		ct.VolumeMounts = append(ct.VolumeMounts, dataDirMount)

		spec.Containers[i] = ct
	}
	return spec, nil
}

// startupProbeFailureThreshold allows recovery to import the archive before
// Pebble starts, followed by the normal grace period for API startup.
func (c *controllerStack) startupProbeFailureThreshold() int32 {
	if c.pcfg.Bootstrap == nil || !c.pcfg.Bootstrap.RecoveryMode || c.pcfg.Bootstrap.Timeout <= 0 {
		return apiServerStartupProbeFailure
	}
	period := time.Duration(apiServerStartupProbePeriod) * time.Second
	recoveryAttempts := c.pcfg.Bootstrap.Timeout / period
	if c.pcfg.Bootstrap.Timeout%period != 0 {
		recoveryAttempts++
	}
	return apiServerStartupProbeFailure + int32(recoveryAttempts)
}
