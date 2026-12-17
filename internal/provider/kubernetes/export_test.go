// Copyright 2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package kubernetes

import (
	"context"
	"sync"

	jujuclock "github.com/juju/clock"
	"github.com/juju/tc"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/caas"
	jujucloud "github.com/juju/juju/cloud"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/cloudconfig/podcfg"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	k8sexec "github.com/juju/juju/internal/provider/kubernetes/exec"
	"github.com/juju/juju/internal/storage"
)

var (
	FindControllerNamespace = findControllerNamespace
	GetLocalMicroK8sConfig  = getLocalMicroK8sConfig
	AttemptMicroK8sCloud    = attemptMicroK8sCloud
	EnsureMicroK8sSuitable  = ensureMicroK8sSuitable
	WaitForRecoveryAgent    = waitForRecoveryAgent
	NewK8sBroker            = newK8sBroker
	ProcessSecretData       = processSecretData

	LabelSetToRequirements                = labelSetToRequirements
	CompileK8sCloudCheckers               = compileK8sCloudCheckers
	CompileLifecycleModelTeardownSelector = compileLifecycleModelTeardownSelector

	UpdateStrategyForStatefulSet = updateStrategyForStatefulSet
	DecideKubeConfigDir          = decideKubeConfigDir
	IsLocalControllerCharmPath   = isLocalControllerCharmPath

	SplitControllerPebbleLayer = splitControllerPebbleLayer
)

type (
	KubernetesClient      = kubernetesClient
	ControllerServiceSpec = controllerServiceSpec
)

type ControllerStackerForTest interface {
	controllerStacker
	GetControllerAgentConfigContent(*tc.C) string
	GetControllerUnitAgentConfigContent(*tc.C) string
	GetControllerRuntimeConfigContent(*tc.C) string
	GetControllerUnitAgentPassword() string
	GetControllerApplicationPassword() string
	GetControllerNodePassword() string
	GetControllerNonce() string
	GetStorageSize() resource.Quantity
	GetControllerSvcSpec(string, *podcfg.BootstrapConfig) (*controllerServiceSpec, error)
	CreateControllerService(context.Context) error
	SetControllerAgentLokiConfig(string, *string, *bool, string)
	BuildContainerSpecForController(*tc.C) *core.PodSpec
	WaitForPod(context.Context, watcher.NotifyWatcher, string) error
	UploadLocalControllerCharm(context.Context, string) error
	UploadLocalControllerCharmWithRetry(context.Context, string) error
	UploadRecoveryArchive(context.Context, string) error
	UploadRecoveryArchiveWithRetry(context.Context, string) error
	EnsureControllerConfigmapBootstrapParams(context.Context) error
	EnsureControllerConfigmapAgentConf(context.Context) error
	CreateControllerStatefulset(context.Context) error
	ControllerExecClient() (k8sexec.Executor, error)
	SetControllerExecClientFactory(func() (k8sexec.Executor, error))
}

func (cs *controllerStack) GetControllerAgentConfigContent(c *tc.C) string {
	agentCfg, err := cs.agentConfig.Render()
	c.Assert(err, tc.ErrorIsNil)
	return string(agentCfg)
}

func (cs *controllerStack) GetControllerUnitAgentConfigContent(c *tc.C) string {
	agentCfg, err := cs.unitAgentConfig.Render()
	c.Assert(err, tc.ErrorIsNil)
	return string(agentCfg)
}

func (cs *controllerStack) GetControllerRuntimeConfigContent(c *tc.C) string {
	runtimeCfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:           cs.pcfg.ControllerId,
		ControllerUUID:         cs.pcfg.ControllerTag.Id(),
		ControllerModelUUID:    cs.pcfg.APIInfo.ModelTag.Id(),
		DataDir:                cs.pcfg.DataDir + "/controller",
		IsK8SController:        true,
		SocketDir:              cs.pcfg.DataDir + "/controller/sockets",
		SharedAgentDir:         cs.pcfg.DataDir + "/controller",
		LogDir:                 cs.pcfg.LogDir,
		APIPort:                cs.pcfg.Bootstrap.ControllerAgentInfo.APIPort,
		AgentPassword:          cs.pcfg.APIInfo.Password,
		ControllerNodePassword: cs.controllerNodePassword,
		LoggingConfig:          cs.pcfg.Bootstrap.ControllerModelConfig.LoggingConfig(),
		LoggingOverride:        cs.pcfg.AgentEnvironment[agent.LoggingOverride],
		LokiEndpoint:           cs.agentConfig.LokiEndpoint(),
		LokiCACert:             cs.agentConfig.LokiCACert(),
		LokiInsecureSkipVerify: cs.agentConfig.LokiInsecureSkipVerify(),
		LokiOrgID:              cs.agentConfig.LokiOrgID(),
		QueryTracingEnabled:    cs.pcfg.Controller.QueryTracingEnabled(),
		QueryTracingThreshold:  cs.pcfg.Controller.QueryTracingThreshold(),
		DqliteBusyTimeout:      cs.pcfg.Controller.DqliteBusyTimeout(),
		CACert:                 cs.pcfg.APIInfo.CACert,
		CAPrivateKey:           cs.pcfg.Bootstrap.ControllerAgentInfo.CAPrivateKey,
		ControllerCert:         cs.pcfg.Bootstrap.ControllerAgentInfo.Cert,
		ControllerPrivateKey:   cs.pcfg.Bootstrap.ControllerAgentInfo.PrivateKey,
		APIAddresses:           cs.pcfg.APIHostAddrs(),
		AgentLogfileMaxSizeMB:  cs.pcfg.Controller.AgentLogfileMaxSizeMB(),
		AgentLogfileMaxBackups: cs.pcfg.Controller.AgentLogfileMaxBackups(),
	}
	data, err := controllerruntimeconfig.RenderControllerRuntimeConfig(runtimeCfg)
	c.Assert(err, tc.ErrorIsNil)
	return string(data)
}

func (cs *controllerStack) GetControllerUnitAgentPassword() string {
	return cs.unitAgentConfig.OldPassword()
}

func (cs *controllerStack) GetControllerNonce() string {
	return cs.nonce
}

func (cs *controllerStack) GetControllerApplicationPassword() string {
	return cs.applicationPassword
}

// GetControllerNodePassword returns the random controller-node credential
// generated at bootstrap for the pod machine agent and the K8s bootstrap
// finalizer.
func (cs *controllerStack) GetControllerNodePassword() string {
	return cs.controllerNodePassword
}

func (cs *controllerStack) GetStorageSize() resource.Quantity {
	return cs.storageSize
}

func (cs *controllerStack) GetControllerSvcSpec(cloudType string, cfg *podcfg.BootstrapConfig) (*controllerServiceSpec, error) {
	return cs.getControllerSvcSpec(cloudType, cfg)
}

func (cs *controllerStack) CreateControllerService(ctx context.Context) error {
	return cs.createControllerService(ctx)
}

func (cs *controllerStack) SetControllerAgentLokiConfig(endpoint string, caCert *string, insecureSkipVerify *bool, orgID string) {
	cs.agentConfig.SetLokiConfig(endpoint, caCert, insecureSkipVerify, orgID)
}

func (cs *controllerStack) BuildContainerSpecForController(c *tc.C) *core.PodSpec {
	spec, err := cs.buildContainerSpecForController()
	c.Assert(err, tc.ErrorIsNil)
	return spec
}

func (cs *controllerStack) WaitForPod(ctx context.Context, w watcher.NotifyWatcher, name string) error {
	return cs.waitForPod(ctx, w, name)
}

func (cs *controllerStack) UploadLocalControllerCharm(ctx context.Context, podName string) error {
	return cs.uploadLocalControllerCharm(ctx, podName)
}

func (cs *controllerStack) UploadLocalControllerCharmWithRetry(ctx context.Context, podName string) error {
	return cs.uploadLocalControllerCharmWithRetry(ctx, podName)
}

func (cs *controllerStack) UploadRecoveryArchive(ctx context.Context, podName string) error {
	return cs.uploadRecoveryArchive(ctx, podName)
}

func (cs *controllerStack) UploadRecoveryArchiveWithRetry(ctx context.Context, podName string) error {
	return cs.uploadRecoveryArchiveWithRetry(ctx, podName)
}

func (cs *controllerStack) EnsureControllerConfigmapBootstrapParams(ctx context.Context) error {
	return cs.ensureControllerConfigmapBootstrapParams(ctx)
}

func (cs *controllerStack) EnsureControllerConfigmapAgentConf(ctx context.Context) error {
	return cs.ensureControllerConfigmapAgentConf(ctx)
}

func (cs *controllerStack) CreateControllerStatefulset(ctx context.Context) error {
	return cs.createControllerStatefulset(ctx)
}

func (cs *controllerStack) ControllerExecClient() (k8sexec.Executor, error) {
	return cs.broker.controllerExecClient()
}

func (cs *controllerStack) SetControllerExecClientFactory(factory func() (k8sexec.Executor, error)) {
	cs.controllerExecClientFactory = factory
}

func NewcontrollerStackForTest(
	ctx environs.BootstrapContext,
	stackName,
	storageClass string,
	broker *kubernetesClient,
	pcfg *podcfg.ControllerPodConfig,
) (ControllerStackerForTest, error) {
	cs, err := newControllerStack(ctx, stackName, storageClass, broker, pcfg)
	if err != nil {
		return nil, err
	}
	return cs.(*controllerStack), nil
}

func NewProvider() caas.ContainerEnvironProvider {
	return kubernetesEnvironProvider{}
}

func NewProviderWithFakes(
	runner CommandRunner,
	credentialGetter func(context.Context, CommandRunner) (jujucloud.Credential, error),
	getter func(CommandRunner) (jujucloud.Cloud, error),
	brokerGetter func(context.Context, environs.OpenParams, environs.CredentialInvalidator) (ClusterMetadataStorageChecker, error)) caas.ContainerEnvironProvider {
	return kubernetesEnvironProvider{
		environProviderCredentials: environProviderCredentials{
			cmdRunner:               runner,
			builtinCredentialGetter: credentialGetter,
		},
		cmdRunner:          runner,
		builtinCloudGetter: getter,
		brokerGetter:       brokerGetter,
	}
}

func NewProviderCredentials(
	getter func(context.Context, CommandRunner) (jujucloud.Credential, error),
) environProviderCredentials {
	return environProviderCredentials{
		builtinCredentialGetter: getter,
	}
}

func (k *kubernetesClient) DeleteClusterScopeResourcesModelTeardown(ctx context.Context, wg *sync.WaitGroup, errChan chan<- error) {
	k.deleteClusterScopeResourcesModelTeardown(ctx, wg, errChan)
}

func (k *kubernetesClient) DeleteClusterScopeAPIExtensionResourcesModelTeardown(ctx context.Context, selector k8slabels.Selector, clk jujuclock.Clock, wg *sync.WaitGroup, errChan chan<- error) {
	k.deleteClusterScopeAPIExtensionResourcesModelTeardown(ctx, selector, clk, wg, errChan)
}

func (k *kubernetesClient) DeleteNamespaceModelTeardown(ctx context.Context, wg *sync.WaitGroup, errChan chan<- error) {
	k.deleteNamespaceModelTeardown(ctx, wg, errChan)
}

func StorageProvider(k8sClient kubernetes.Interface, namespace string) storage.Provider {
	return &storageProvider{&kubernetesClient{clientUnlocked: k8sClient, namespace: namespace}}
}

func GetCloudProviderFromNodeMeta(node core.Node) (string, string) {
	return GetCloudRegionFromNodeMeta(node)
}

func (k *kubernetesClient) GetPod(ctx context.Context, podName string) (*core.Pod, error) {
	return k.getPod(ctx, podName)
}

func (k *kubernetesClient) GetStatefulSet(ctx context.Context, name string) (*apps.StatefulSet, error) {
	return k.getStatefulSet(ctx, name)
}

func (k *kubernetesClient) SetRestConfigForTest(cfg *rest.Config) {
	k.lock.Lock()
	defer k.lock.Unlock()
	k.k8sCfgUnlocked = cfg
}
