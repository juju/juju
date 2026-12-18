// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package azure_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"strings"
	stdtesting "testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v6"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/keyvault/armkeyvault"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources"
	"github.com/juju/clock/testclock"
	"github.com/juju/loggo/v3"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/api"
	"github.com/juju/juju/controller"
	corearch "github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/model"
	corenetwork "github.com/juju/juju/core/network"
	"github.com/juju/juju/core/network/ipfamily"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/bootstrap"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/environs/imagemetadata"
	"github.com/juju/juju/environs/simplestreams"
	"github.com/juju/juju/environs/sync"
	"github.com/juju/juju/environs/tags"
	envtesting "github.com/juju/juju/environs/testing"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/provider/azure"
	"github.com/juju/juju/internal/provider/azure/internal/armtemplates"
	"github.com/juju/juju/internal/provider/azure/internal/azuretesting"
	"github.com/juju/juju/internal/provider/azure/internal/errorutils"
	"github.com/juju/juju/internal/ssh"
	jujustorage "github.com/juju/juju/internal/storage"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/tools"
	"github.com/juju/juju/internal/uuid"
	jujutesting "github.com/juju/juju/juju/testing"
)

var (
	jammyImageReferenceGen2 = armcompute.ImageReference{
		Publisher: new("Canonical"),
		Offer:     new("0001-com-ubuntu-server-jammy"),
		SKU:       new("22_04-lts-gen2"),
		Version:   new("latest"),
	}
	jammyImageReferenceArm64 = armcompute.ImageReference{
		Publisher: new("Canonical"),
		Offer:     new("0001-com-ubuntu-server-jammy"),
		SKU:       new("22_04-lts-arm64"),
		Version:   new("latest"),
	}
)

func toValue[T any](v *T) T {
	if v == nil {
		return *new(T)
	}
	return *v
}

func toMapPtr(in map[string]string) map[string]*string {
	result := make(map[string]*string)
	for k, v := range in {
		result[k] = new(v)
	}
	return result
}

type keyBundle struct {
	Key *jsonWebKey `json:"key"`
}

type jsonWebKey struct {
	Kid *string `json:"kid"`
	Kty string  `json:"kty"`
}

type environSuite struct {
	testing.BaseSuite

	provider   environs.EnvironProvider
	requests   []*http.Request
	sender     azuretesting.Senders
	retryClock mockClock

	controllerUUID   string
	envTags          map[string]string
	vmTags           map[string]string
	group            *armresources.ResourceGroup
	skus             []*armcompute.ResourceSKU
	ubuntuServerSKUs []armcompute.VirtualMachineImageResource
	commonDeployment *armresources.DeploymentExtended
	deployment       *armresources.Deployment
	sshPublicKeys    []*armcompute.SSHPublicKey
	linuxOsProfile   armcompute.OSProfile

	credentialInvalidator environs.CredentialInvalidator
	invalidatedCredential bool
}

func TestEnvironSuite(t *stdtesting.T) {
	tc.Run(t, &environSuite{})
}

func (s *environSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)
	s.sender = nil
	s.requests = nil
	s.retryClock = mockClock{Clock: testclock.NewClock(time.Time{})}

	s.provider = newProvider(c, azure.ProviderConfig{
		Sender:           azuretesting.NewSerialSender(&s.sender),
		RequestInspector: &azuretesting.RequestRecorderPolicy{Requests: &s.requests},
		RetryClock: &testclock.AutoAdvancingClock{
			Clock: &s.retryClock, Advance: s.retryClock.Advance,
		},
		CreateTokenCredential: func(appId, appPassword, tenantID string, opts azcore.ClientOptions) (azcore.TokenCredential, error) {
			return &azuretesting.FakeCredential{}, nil
		},
	})

	s.controllerUUID = testing.ControllerTag.Id()
	s.envTags = map[string]string{
		"juju-model-uuid":      testing.ModelTag.Id(),
		"juju-controller-uuid": s.controllerUUID,
	}
	s.vmTags = map[string]string{
		"juju-model-uuid":      testing.ModelTag.Id(),
		"juju-controller-uuid": s.controllerUUID,
		"juju-machine-name":    "juju-06f00d-0",
	}

	s.group = &armresources.ResourceGroup{
		Location: new("westus"),
		Tags:     toMapPtr(s.envTags),
		Properties: &armresources.ResourceGroupProperties{
			ProvisioningState: new("Succeeded"),
		},
	}

	resourceSKUs := []*armcompute.ResourceSKU{{
		Name:         new("Standard_A1"),
		Locations:    to.SliceOfPtrs("westus"),
		ResourceType: new("virtualMachines"),
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("MemoryGB"),
			Value: new("1.75"),
		}, {
			Name:  new("vCPUs"),
			Value: new("1"),
		}, {
			Name:  new("OSVhdSizeMB"),
			Value: new("1047552"),
		}},
	}, {
		Name:         new("Standard_D1"),
		Locations:    to.SliceOfPtrs("westus"),
		ResourceType: new("virtualMachines"),
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("MemoryGB"),
			Value: new("3.5"),
		}, {
			Name:  new("vCPUs"),
			Value: new("1"),
		}, {
			Name:  new("OSVhdSizeMB"),
			Value: new("1047552"),
		}},
	}, {
		Name:         new("Standard_D2"),
		Locations:    to.SliceOfPtrs("westus"),
		ResourceType: new("virtualMachines"),
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("MemoryGB"),
			Value: new("7"),
		}, {
			Name:  new("vCPUs"),
			Value: new("2"),
		}, {
			Name:  new("OSVhdSizeMB"),
			Value: new("1047552"),
		}},
	}, {
		Name:         new("Standard_D666"),
		Locations:    to.SliceOfPtrs("westus"),
		ResourceType: new("virtualMachines"),
		Restrictions: []*armcompute.ResourceSKURestrictions{{
			ReasonCode: new(armcompute.ResourceSKURestrictionsReasonCodeNotAvailableForSubscription),
		}},
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("MemoryGB"),
			Value: new("7"),
		}, {
			Name:  new("vCPUs"),
			Value: new("2"),
		}, {
			Name:  new("OSVhdSizeMB"),
			Value: new("1047552"),
		}},
	}, {
		Name:         new("Standard_D8ps_v5"),
		Locations:    to.SliceOfPtrs("westus"),
		ResourceType: new("virtualMachines"),
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("MemoryGB"),
			Value: new("32"),
		}, {
			Name:  new("vCPUs"),
			Value: new("8"),
		}, {
			Name:  new("OSVhdSizeMB"),
			Value: new("1047552"),
		}},
		Family: new("standardDPSv5Family"),
	}}
	s.skus = resourceSKUs

	s.ubuntuServerSKUs = []armcompute.VirtualMachineImageResource{
		{Name: new("12.04-lts")},
		{Name: new("12.10")},
		{Name: new("14.04-lts")},
		{Name: new("15.04")},
		{Name: new("15.10")},
		{Name: new("16.04-lts")},
		{Name: new("18.04-lts")},
		{Name: new("20_04-lts")},
		{Name: new("22_04-lts")},
		{Name: new("22_04-lts-gen2")},
		{Name: new("22_04-lts-arm64")},
	}

	s.commonDeployment = &armresources.DeploymentExtended{
		Properties: &armresources.DeploymentPropertiesExtended{
			ProvisioningState: new(armresources.ProvisioningStateSucceeded),
		},
		Tags: map[string]*string{
			"juju-model-uuid": new(testing.ModelTag.Id()),
		},
	}

	s.deployment = nil

	s.sshPublicKeys = []*armcompute.SSHPublicKey{{
		Path:    new("/home/ubuntu/.ssh/authorized_keys"),
		KeyData: new(testing.FakeAuthKeys),
	}}
	s.linuxOsProfile = armcompute.OSProfile{
		ComputerName:  new("juju-06f00d-0"),
		CustomData:    new("<juju-goes-here>"),
		AdminUsername: new("ubuntu"),
		LinuxConfiguration: &armcompute.LinuxConfiguration{
			DisablePasswordAuthentication: new(true),
			SSH: &armcompute.SSHConfiguration{
				PublicKeys: s.sshPublicKeys,
			},
		},
	}

	s.invalidatedCredential = false
	s.credentialInvalidator = azure.CredentialInvalidator(func(context.Context, environs.CredentialInvalidReason) error {
		s.invalidatedCredential = true
		return nil
	})
}

func (s *environSuite) authorizedKeyString(c *tc.C) string {
	authKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authKeys = append(authKeys, *key.KeyData)
	}
	return ssh.MakeAuthorizedKeysString(authKeys)
}

func (s *environSuite) openEnviron(c *tc.C, attrs ...testing.Attrs) environs.Environ {
	env := openEnviron(c, s.provider, s.credentialInvalidator, &s.sender, attrs...)
	s.requests = nil
	return env
}

func openEnviron(
	c *tc.C,
	provider environs.EnvironProvider,
	invalidator environs.CredentialInvalidator,
	sender *azuretesting.Senders,
	attrs ...testing.Attrs,
) environs.Environ {
	// Opening the environment should not incur network communication,
	// so we don't set s.sender until after opening.
	cfg := makeTestModelConfig(c, attrs...)
	*sender = azuretesting.Senders{
		discoverAuthSender(),
		makeResourceGroupNotFoundSender(fmt.Sprintf(".*/resourcegroups/juju-%s-model-deadbeef-.*", cfg.Name())),
	}
	env, err := environs.Open(c.Context(), provider, environs.OpenParams{
		Cloud:  fakeCloudSpec(),
		Config: cfg,
	}, invalidator)
	c.Assert(err, tc.ErrorIsNil)
	return env
}

func prepareForBootstrap(
	c *tc.C,
	ctx environs.BootstrapContext,
	provider environs.EnvironProvider,
	invalidator environs.CredentialInvalidator,
	sender *azuretesting.Senders,
	attrs ...testing.Attrs,
) environs.Environ {
	// Opening the environment should not incur network communication,
	// so we don't set s.sender until after opening.
	modelConfigProvider := provider.(environs.ModelConfigProvider)
	defaults, err := modelConfigProvider.ModelConfigDefaults(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	cfg := makeTestModelConfig(c, append(attrs, defaults)...)

	*sender = azuretesting.Senders{
		discoverAuthSender(),
		makeResourceGroupNotFoundSender(".*/resourcegroups/juju-testmodel-model-deadbeef-.*"),
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
	}
	env, err := environs.Open(c.Context(), provider, environs.OpenParams{
		Cloud:  fakeCloudSpec(),
		Config: cfg,
	}, invalidator)
	c.Assert(err, tc.ErrorIsNil)

	*sender = azuretesting.Senders{}
	err = env.PrepareForBootstrap(ctx, "controller-1")
	c.Assert(err, tc.ErrorIsNil)
	return env
}

func fakeCloudSpec() environscloudspec.CloudSpec {
	return environscloudspec.CloudSpec{
		Type:             "azure",
		Name:             "azure",
		Region:           "westus",
		Endpoint:         "https://api.azurestack.local",
		IdentityEndpoint: "https://login.microsoftonline.com",
		StorageEndpoint:  "https://storage.azurestack.local",
		Credential:       fakeServicePrincipalCredential(),
	}
}

func discoverAuthSender() *azuretesting.MockSender {
	sender := &azuretesting.MockSender{
		PathPattern: ".*/subscriptions/(" + fakeSubscriptionId + "|" + fakeManagedSubscriptionId + ")",
	}
	resp := azuretesting.NewResponseWithStatus("", http.StatusUnauthorized) //nolint:bodyclose
	azuretesting.SetResponseHeaderValues(resp, "WWW-Authenticate", []string{
		fmt.Sprintf(
			`authorization_uri="https://testing.invalid/%s"`,
			fakeTenantId,
		),
	})
	sender.AppendResponse(resp)
	return sender
}

func (s *environSuite) initResourceGroupSenders(resourceGroupName string) azuretesting.Senders {
	senders := azuretesting.Senders{makeSender(".*/resourcegroups/"+resourceGroupName, s.group)}
	return senders
}

type startInstanceSenderParams struct {
	bootstrap               bool
	controller              bool
	subnets                 []*armnetwork.Subnet
	diskEncryptionSetName   string
	vaultName               string
	vaultKeyName            string
	existingNetwork         string
	withQuotaRetry          bool
	withHypervisorGenRetry  bool
	withConflictRetry       bool
	existingAvailabilitySet bool
	existingCommon          bool
	hasSpaceConstraints     bool
}

func (s *environSuite) startInstanceSenders(c *tc.C, args startInstanceSenderParams) azuretesting.Senders {
	senders := azuretesting.Senders{}
	if args.existingAvailabilitySet {
		senders = append(senders, makeSender("/availabilitySets/mysql", &armcompute.AvailabilitySet{}))
	} else {
		senders = append(senders, s.resourceSKUsSender())
		if s.ubuntuServerSKUs != nil {
			senders = append(senders, makeSender(".*/Canonical/.*/0001-com-ubuntu-server-jammy/skus", s.ubuntuServerSKUs))
		}
	}

	if !args.bootstrap {
		// When starting an instance, we must wait for the common
		// deployment to complete.
		if !args.existingAvailabilitySet && !args.existingCommon {
			senders = append(senders, makeSender("/deployments/common", s.commonDeployment))
		}

		if args.vaultName != "" {
			senders = append(senders, makeSender("/diskEncryptionSets/"+args.diskEncryptionSetName, &armcompute.DiskEncryptionSet{
				Identity: &armcompute.EncryptionSetIdentity{
					PrincipalID: new("foo"),
					TenantID:    new(fakeTenantId),
				},
			}))
			vaultName := args.vaultName + "-deadbeef"
			deletedVaultSender := azuretesting.MockSender{}
			deletedVaultSender.PathPattern = ".*/locations/westus/deletedVaults/" + vaultName
			deletedVaultSender.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus( //nolint:bodyclose
				"vault not found", http.StatusNotFound,
			), 1)
			senders = append(senders, &deletedVaultSender)
			senders = append(senders, makeSender("/vaults/"+vaultName, &armkeyvault.Vault{
				ID:   new("vault-id"),
				Name: new(vaultName),
				Properties: &armkeyvault.VaultProperties{
					VaultURI: new("https://vault-uri"),
				},
			}))
			senders = append(senders, makeSender(fmt.Sprintf("keys/%s/create", args.vaultKeyName), &keyBundle{
				Key: &jsonWebKey{Kid: new("https://key-url")},
			}))
		}
	}

	if !args.hasSpaceConstraints && (!args.bootstrap || args.existingNetwork != "") {
		vnetName := "juju-internal-network"
		if args.bootstrap {
			vnetName = args.existingNetwork
			senders = append(senders, makeSender("/deployments/common", s.commonDeployment))
		}
		if len(args.subnets) == 0 {
			subnetName := "juju-internal-subnet"
			if args.bootstrap || args.controller {
				subnetName = "juju-controller-subnet"
			}
			args.subnets = []*armnetwork.Subnet{{
				ID:   new(fmt.Sprintf("/virtualNetworks/%s/subnet/%s", vnetName, subnetName)),
				Name: new(subnetName),
				Properties: &armnetwork.SubnetPropertiesFormat{
					AddressPrefix: new("192.168.0.0/20"),
				},
			}}
		}
		senders = append(senders, makeSender(fmt.Sprintf("/virtualNetworks/%s/subnets", vnetName), armnetwork.SubnetListResult{
			Value: args.subnets,
		}))
	}
	if args.withQuotaRetry {
		quotaErr := newAzureResponseError(c, http.StatusBadRequest, "QuotaExceeded", "")
		senders = append(senders, s.makeErrorSender("/deployments/juju-06f00d-0", quotaErr, 1))
		return senders
	}
	if args.withHypervisorGenRetry {
		requestError := errorutils.RequestError{
			ServiceError: &errorutils.ServiceError{
				Code:    "BadRequest",
				Message: "The selected VM size 'Standard_D2_v2' cannot boot Hypervisor Generation '2'. If this was a Create operation please check that the Hypervisor Generation of the Image matches the Hypervisor Generation of the selected VM Size. If this was an Update operation please select a Hypervisor Generation '2' VM Size. For more information, see https://aka.ms/azuregen2vm",
			},
		}
		rErr, err := json.Marshal(requestError)
		c.Assert(err, tc.ErrorIsNil)
		hypervisorGenErr := newAzureResponseError(c, http.StatusBadRequest,
			"DeploymentFailed", string(rErr),
		)
		senders = append(senders, s.makeErrorSender("/deployments/juju-06f00d-0", hypervisorGenErr, 1))
		return senders
	}
	if args.withConflictRetry {
		conflictErr := newAzureResponseError(c, http.StatusConflict, "Conflict", "")
		senders = append(senders, s.makeErrorSender("/deployments/juju-06f00d-0", conflictErr, 1))
		return senders
	}
	senders = append(senders, makeSender("/deployments/juju-06f00d-0", s.deployment))
	return senders
}

func (s *environSuite) startInstanceSendersNoSizes() azuretesting.Senders {
	senders := azuretesting.Senders{}
	if s.ubuntuServerSKUs != nil {
		senders = append(senders, makeSender(".*/Canonical/.*/0001-com-ubuntu-server-jammy/skus", s.ubuntuServerSKUs))
	}
	senders = append(senders, makeSender("/deployments/juju-06f00d-0", s.deployment))
	return senders
}

func (s *environSuite) networkInterfacesSender(nics ...*armnetwork.Interface) *azuretesting.MockSender {
	return makeSender(".*/networkInterfaces", armnetwork.InterfaceListResult{Value: nics})
}

func (s *environSuite) publicIPAddressesSender(pips ...*armnetwork.PublicIPAddress) *azuretesting.MockSender {
	return makeSender(".*/publicIPAddresses", armnetwork.PublicIPAddressListResult{Value: pips})
}

func (s *environSuite) resourceSKUsSender() *azuretesting.MockSender {
	return makeSender(".*/skus", armcompute.ResourceSKUsResult{Value: s.skus})
}

func makeResourceGroupNotFoundSender(pattern string) *azuretesting.MockSender {
	sender := azuretesting.MockSender{}
	sender.PathPattern = pattern
	sender.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus( //nolint:bodyclose
		"resource group not found", http.StatusNotFound,
	), 1)
	return &sender
}

func makeSender(pattern string, v any) *azuretesting.MockSender {
	sender := azuretesting.NewSenderWithValue(v)
	sender.PathPattern = pattern
	return sender
}

func makeSenderWithStatus(pattern string, statusCode int) *azuretesting.MockSender {
	sender := azuretesting.MockSender{}
	sender.PathPattern = pattern
	sender.AppendResponse(azuretesting.NewResponseWithStatus("", statusCode)) //nolint:bodyclose
	return &sender
}

func newAzureResponseError(c *tc.C, code int, status, message string) error {
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	requestError := errorutils.RequestError{
		ServiceError: &errorutils.ServiceError{
			Code: "DeployError",
			Details: []errorutils.ServiceErrorDetail{
				{Code: status, Message: message},
			},
		},
	}
	body, err := json.Marshal(requestError)
	c.Assert(err, tc.ErrorIsNil)
	return &azcore.ResponseError{
		ErrorCode:  status,
		StatusCode: code,
		RawResponse: &http.Response{
			Request: &http.Request{
				URL: &url.URL{},
			},
			Header:     header,
			StatusCode: code,
			Body:       io.NopCloser(bytes.NewBuffer(body)),
		},
	}
}

func (s *environSuite) makeErrorSender(pattern string, err error, repeat int) *azuretesting.MockSender {
	sender := &azuretesting.MockSender{}
	sender.PathPattern = pattern
	sender.SetAndRepeatError(err, repeat)
	return sender
}

func makeStartInstanceParams(c *tc.C, controllerUUID string, base corebase.Base) environs.StartInstanceParams {
	machineTag := names.NewMachineTag("0")
	apiInfo := &api.Info{
		Addrs:    []string{"localhost:17777"},
		CACert:   testing.CACert,
		Password: "admin",
		Tag:      machineTag,
		ModelTag: testing.ModelTag,
	}

	icfg, err := instancecfg.NewInstanceConfig(
		names.NewControllerTag(controllerUUID),
		machineTag.Id(), "yanonce", imagemetadata.ReleasedStream,
		base, apiInfo,
	)

	c.Assert(err, tc.ErrorIsNil)
	icfg.ControllerConfig = controller.Config{}
	icfg.Tags = map[string]string{
		tags.JujuModel:      testing.ModelTag.Id(),
		tags.JujuController: controllerUUID,
	}

	return environs.StartInstanceParams{
		ControllerUUID: controllerUUID,
		Tools:          makeToolsList(base.OS),
		InstanceConfig: icfg,
	}
}

func makeToolsList(osType string) tools.List {
	var toolsVersion semversion.Binary
	toolsVersion.Number = semversion.MustParse("1.26.0")
	toolsVersion.Arch = corearch.AMD64
	toolsVersion.Release = osType
	return tools.List{{
		Version: toolsVersion,
		URL:     fmt.Sprintf("http://example.com/tools/juju-%s.tgz", toolsVersion),
		SHA256:  "1234567890abcdef",
		Size:    1024,
	}}
}

func unmarshalRequestBody(c *tc.C, req *http.Request, out any) {
	bytes, err := io.ReadAll(req.Body)
	c.Assert(err, tc.ErrorIsNil)
	err = json.Unmarshal(bytes, out)
	c.Assert(err, tc.ErrorIsNil)
}

func assertRequestBody(c *tc.C, req *http.Request, expect any) {
	unmarshalled := reflect.New(reflect.TypeOf(expect).Elem()).Interface()
	unmarshalRequestBody(c, req, unmarshalled)
	c.Assert(unmarshalled, tc.DeepEquals, expect)
}

type mockClock struct {
	testhelpers.Stub
	*testclock.Clock
}

func (c *mockClock) After(d time.Duration) <-chan time.Time {
	c.MethodCall(c, "After", d)
	c.PopNoErr()
	return c.Clock.After(d)
}

func (s *environSuite) TestOpen(c *tc.C) {
	env := s.openEnviron(c)
	c.Assert(env, tc.NotNil)
}

func (s *environSuite) TestStartInstance(c *tc.C) {
	s.assertStartInstance(c, nil, nil, true, false, false, false)
}

func (s *environSuite) TestStartInstancePrivateIP(c *tc.C) {
	s.assertStartInstance(c, nil, nil, false, false, false, false)
}

func (s *environSuite) TestStartInstanceRootDiskSmallerThanMin(c *tc.C) {
	wantedRootDisk := 22
	s.assertStartInstance(c, &wantedRootDisk, nil, true, false, false, false)
}

func (s *environSuite) TestStartInstanceRootDiskLargerThanMin(c *tc.C) {
	wantedRootDisk := 40
	s.assertStartInstance(c, &wantedRootDisk, nil, true, false, false, false)
}

func (s *environSuite) TestStartInstanceQuotaRetry(c *tc.C) {
	s.assertStartInstance(c, nil, nil, false, true, false, false)
}

func (s *environSuite) TestStartInstanceHypervisorGenRetry(c *tc.C) {
	s.assertStartInstance(c, nil, nil, false, false, true, false)
}

func (s *environSuite) TestStartInstanceConflictRetry(c *tc.C) {
	s.assertStartInstance(c, nil, nil, false, false, false, true)
}

func (s *environSuite) TestStartInstanceRootDiskAccountTypeSetsStorageAccountType(c *tc.C) {
	rootDiskSourceParams := map[string]any{
		"encrypted":                "true",
		"disk-encryption-set-name": "my-des",
		"account-type":             "Premium_LRS",
	}
	s.assertStartInstance(c, nil, rootDiskSourceParams, true, false, false, false)
}

func (s *environSuite) assertStartInstance(
	c *tc.C, wantedRootDisk *int, rootDiskSourceParams map[string]any,
	publicIP, withQuotaRetry, withHypervisorGenRetry, withConflictRetry bool,
) {
	env := s.openEnviron(c)

	args := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	if withConflictRetry {
		s.vmTags[tags.JujuUnitsDeployed] = "mysql/0 wordpress/0"
		args.InstanceConfig.Tags[tags.JujuUnitsDeployed] = "mysql/0 wordpress/0"
	}
	args.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)
	diskEncryptionSetName := ""
	vaultName := ""
	vaultKeyName := ""
	var storageAccountType *armcompute.StorageAccountType
	if len(rootDiskSourceParams) > 0 {
		encrypted, _ := rootDiskSourceParams["encrypted"].(string)
		if encrypted == "true" {
			args.RootDisk = &jujustorage.VolumeParams{
				Attributes: rootDiskSourceParams,
			}
			diskEncryptionSetName, _ = rootDiskSourceParams["disk-encryption-set-name"].(string)
			vaultName, _ = rootDiskSourceParams["vault-name-prefix"].(string)
			vaultKeyName, _ = rootDiskSourceParams["vault-key-name"].(string)
			rds, exists := rootDiskSourceParams["account-type"].(string)
			if exists {
				storageAccountType = new(armcompute.StorageAccountType(rds))
			}
		}
	}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap:              false,
		diskEncryptionSetName:  diskEncryptionSetName,
		vaultName:              vaultName,
		vaultKeyName:           vaultKeyName,
		withQuotaRetry:         withQuotaRetry,
		withHypervisorGenRetry: withHypervisorGenRetry,
		withConflictRetry:      withConflictRetry,
	})
	if withConflictRetry {
		// Retry after a conflict - the same instance creation senders are
		// used except that the availability set now exists.
		s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{
			bootstrap:               false,
			diskEncryptionSetName:   diskEncryptionSetName,
			vaultName:               vaultName,
			vaultKeyName:            vaultKeyName,
			withQuotaRetry:          withQuotaRetry,
			existingAvailabilitySet: true,
		})...)
	}
	if withHypervisorGenRetry {
		// Retry after a hypervisor generation error - the same instance creation senders are
		// used except that the VM size is changed.
		// s.sender = append(s.sender, makeSender(".*/deployments/juju-06f00d-0/cancel", http.StatusNoContent))
		s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{
			bootstrap:             false,
			diskEncryptionSetName: diskEncryptionSetName,
			vaultName:             vaultName,
			vaultKeyName:          vaultKeyName,
			existingCommon:        true,
		})...)

	}
	if withQuotaRetry {
		// Retry after a quota error - the same instance creation senders are
		// used except that the availability set now exists.
		s.sender = append(s.sender, makeSenderWithStatus(".*/deployments/juju-06f00d-0/cancel", http.StatusNoContent))
		s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{
			bootstrap:             false,
			diskEncryptionSetName: diskEncryptionSetName,
			vaultName:             vaultName,
			vaultKeyName:          vaultKeyName,
			existingCommon:        true,
		})...)
	}
	s.requests = nil
	expectedRootDisk := uint64(30 * 1024) // 30 GiB
	expectedDiskSize := 32
	if wantedRootDisk != nil {
		cons := constraints.MustParse(fmt.Sprintf("root-disk=%dG", *wantedRootDisk))
		args.Constraints = cons
		if *wantedRootDisk > 30 {
			expectedRootDisk = uint64(*wantedRootDisk * 1024)
			expectedDiskSize = *wantedRootDisk + 2
		}
	}
	if !publicIP {
		args.Constraints.AllocatePublicIP = &publicIP
	}
	testRootDiskSource := "test-storage-pool"
	args.Constraints.RootDiskSource = &testRootDiskSource

	result, err := env.StartInstance(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)
	c.Assert(result.Instance, tc.NotNil)
	c.Assert(result.NetworkInfo, tc.HasLen, 0)
	c.Assert(result.Volumes, tc.HasLen, 0)
	c.Assert(result.VolumeAttachments, tc.HasLen, 0)

	arch := corearch.DefaultArchitecture
	mem := uint64(1792)
	if withQuotaRetry {
		mem = uint64(3584)
	}
	cpuCores := uint64(1)
	c.Assert(result.Hardware, tc.DeepEquals, &instance.HardwareCharacteristics{
		Arch:           &arch,
		Mem:            &mem,
		RootDisk:       &expectedRootDisk,
		CpuCores:       &cpuCores,
		RootDiskSource: &testRootDiskSource,
	})
	startParams := assertStartInstanceRequestsParams{
		imageReference:         &jammyImageReferenceGen2,
		diskSizeGB:             expectedDiskSize,
		osProfile:              &s.linuxOsProfile,
		instanceType:           "Standard_A1",
		publicIP:               publicIP,
		diskEncryptionSet:      diskEncryptionSetName,
		vaultName:              vaultName,
		withQuotaRetry:         withQuotaRetry,
		withHypervisorGenRetry: withHypervisorGenRetry,
		withConflictRetry:      withConflictRetry,
		storageAccountType:     storageAccountType,
	}
	if withConflictRetry {
		startParams.availabilitySetName = "mysql"
	}
	s.assertStartInstanceRequests(c, s.requests, startParams)
}

func (s *environSuite) TestStartInstanceNoAuthorizedKeys(c *tc.C) {
	env := s.openEnviron(c)
	cfg, err := env.Config().Remove([]string{"authorized-keys"})
	c.Assert(err, tc.ErrorIsNil)
	err = env.SetConfig(c.Context(), cfg)
	c.Assert(err, tc.ErrorIsNil)

	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)
	_, err = env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)

	s.linuxOsProfile.LinuxConfiguration.SSH.PublicKeys = []*armcompute.SSHPublicKey{{
		Path:    new("/home/ubuntu/.ssh/authorized_keys"),
		KeyData: new(testing.FakeAuthKeys),
	}}
	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference: &jammyImageReferenceGen2,
		diskSizeGB:     32,
		osProfile:      &s.linuxOsProfile,
		instanceType:   "Standard_A1",
		publicIP:       true,
	})
}

func (s *environSuite) createSenderWithUnauthorisedStatusCode(c *tc.C) {
	unauthSender := &azuretesting.MockSender{}
	unauthSender.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus("401 Unauthorized", http.StatusUnauthorized), 3) //nolint:bodyclose
	s.sender = azuretesting.Senders{unauthSender, unauthSender, unauthSender}
}

func (s *environSuite) TestStartInstanceInvalidCredential(c *tc.C) {
	env := s.openEnviron(c)
	cfg, err := env.Config().Remove([]string{"authorized-keys"})
	c.Assert(err, tc.ErrorIsNil)
	err = env.SetConfig(c.Context(), cfg)
	c.Assert(err, tc.ErrorIsNil)

	s.createSenderWithUnauthorisedStatusCode(c)
	s.requests = nil
	c.Assert(s.invalidatedCredential, tc.IsFalse)

	_, err = env.StartInstance(c.Context(), makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04")))
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)
}

func (s *environSuite) TestStartControllerInstance(c *tc.C) {
	env := s.openEnviron(c)

	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap:  false,
		controller: true,
	})

	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.InstanceConfig.Jobs = []model.MachineJob{model.JobManageModel}
	params.InstanceConfig.ControllerConfig["api-port"] = 17070
	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestStartInstanceCommonDeployment(c *tc.C) {
	// StartInstance waits for the "common" deployment to complete
	// successfully before creating the VM deployment. If the deployment
	// is seen to be in a terminal state, the process will stop
	// immediately.
	s.commonDeployment.Properties.ProvisioningState = new(armresources.ProvisioningStateFailed)

	env := s.openEnviron(c)
	senders := s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.sender = senders
	s.requests = nil

	_, err := env.StartInstance(c.Context(), makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04")))
	c.Assert(err, tc.ErrorMatches,
		`creating virtual machine "juju-06f00d-0": `+
			`waiting for common resources to be created: `+
			`"common" resource deployment status is "Failed"`)
}

func (s *environSuite) TestStartInstanceCommonDeploymentRetryTimeout(c *tc.C) {
	// StartInstance waits for the "common" deployment to complete
	// successfully before creating the VM deployment.
	s.commonDeployment.Properties.ProvisioningState = new(armresources.ProvisioningStateCreating)

	env := s.openEnviron(c)
	senders := s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})

	const failures = 60 // 5 minutes / 5 seconds
	head, tail := senders[:2], senders[2:]
	for range failures {
		head = append(head, makeSender("/deployments/common", s.commonDeployment))
	}
	senders = append(head, tail...)
	s.sender = senders
	s.requests = nil

	_, err := env.StartInstance(c.Context(), makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04")))
	c.Assert(err, tc.ErrorMatches,
		`creating virtual machine "juju-06f00d-0": `+
			`waiting for common resources to be created: `+
			`max duration exceeded: deployment incomplete`)

	var expectedCalls []testhelpers.StubCall
	for range failures {
		expectedCalls = append(expectedCalls, testhelpers.StubCall{
			FuncName: "After", Args: []any{5 * time.Second},
		})
	}
	s.retryClock.CheckCalls(c, expectedCalls)
}

func (s *environSuite) TestStartInstanceServiceAvailabilitySet(c *tc.C) {
	env := s.openEnviron(c)
	s.vmTags[tags.JujuUnitsDeployed] = "mysql/0 wordpress/0"
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.InstanceConfig.Tags[tags.JujuUnitsDeployed] = "mysql/0 wordpress/0"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		availabilitySetName: "mysql",
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_A1",
		publicIP:            true,
	})
}

func (s *environSuite) TestStartInstanceWithSpaceConstraints(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false, hasSpaceConstraints: true})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.Spaces = &[]string{"foo", "bar"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1": nil},
		{"/path/to/subnet2": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_A1",
		publicIP:            true,
		subnets:             []string{"/path/to/subnet1", "/path/to/subnet2"},
		hasSpaceConstraints: true,
	})
}

func (s *environSuite) TestStartInstanceWithInvalidPlacement(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Placement = "foo"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches, `creating virtual machine "juju-06f00d-0": unknown placement directive: foo`)
}

func (s *environSuite) TestStartInstanceWithInvalidSubnet(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Placement = "subnet=foo"

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches, `creating virtual machine "juju-06f00d-0": subnet "foo" not found`)
}

func (s *environSuite) TestStartInstanceWithPlacementNoSpacesConstraint(c *tc.C) {
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}, {
		ID:   new("/path/to/subnet2"),
		Name: new("subnet2"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.1.0/20"),
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Placement = "subnet=subnet2"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:  &jammyImageReferenceGen2,
		diskSizeGB:      32,
		osProfile:       &s.linuxOsProfile,
		instanceType:    "Standard_A1",
		publicIP:        true,
		subnets:         []string{"/path/to/subnet2"},
		placementSubnet: "subnet2",
	})
}

func (s *environSuite) TestStartInstanceWithPlacement(c *tc.C) {
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}, {
		ID:   new("/path/to/subnet2"),
		Name: new("subnet2"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.1.0/20"),
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.Spaces = &[]string{"foo", "bar"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1": nil},
		{"/path/to/subnet2": nil},
	}
	params.Placement = "subnet=subnet2"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:  &jammyImageReferenceGen2,
		diskSizeGB:      32,
		osProfile:       &s.linuxOsProfile,
		instanceType:    "Standard_A1",
		publicIP:        true,
		subnets:         []string{"/path/to/subnet2"},
		placementSubnet: "subnet2",
	})
}

// numExpectedStartInstanceRequests is the number of expected requests base
// by StartInstance method calls. The number is one less for Bootstrap, which
// does not require a query on the common deployment.
const (
	numExpectedStartInstanceRequests          = 5
	numExpectedBootstrapStartInstanceRequests = 4
)

type assertStartInstanceRequestsParams struct {
	autocert               bool
	availabilitySetName    string
	imageReference         *armcompute.ImageReference
	vmExtension            *armcompute.VirtualMachineExtensionProperties
	diskSizeGB             int
	diskEncryptionSet      string
	vaultName              string
	osProfile              *armcompute.OSProfile
	needsProviderInit      bool
	resourceGroupName      string
	instanceType           string
	publicIP               bool
	existingNetwork        string
	subnets                []string
	placementSubnet        string
	withQuotaRetry         bool
	withHypervisorGenRetry bool
	withConflictRetry      bool
	hasSpaceConstraints    bool
	managedIdentity        string
	storageAccountType     *armcompute.StorageAccountType
	dualStackIPFamily      bool // ip-family=dual: expect IPv6 PIP + IPv6 NIC IP config
}

func (s *environSuite) assertStartInstanceRequests(
	c *tc.C,
	requests []*http.Request,
	args assertStartInstanceRequestsParams,
) startInstanceRequests {
	nsgId := `[resourceId('Microsoft.Network/networkSecurityGroups', 'juju-internal-nsg')]`
	securityRules := []*armnetwork.SecurityRule{{
		Name: new("SSHInbound"),
		Properties: &armnetwork.SecurityRulePropertiesFormat{
			Description:              new("Allow SSH access to all machines"),
			Protocol:                 new(armnetwork.SecurityRuleProtocolTCP),
			SourceAddressPrefix:      new("*"),
			SourcePortRange:          new("*"),
			DestinationAddressPrefix: new("*"),
			DestinationPortRange:     new("22"),
			Access:                   new(armnetwork.SecurityRuleAccessAllow),
			Priority:                 new(int32(100)),
			Direction:                new(armnetwork.SecurityRuleDirectionInbound),
		},
	}}
	if args.autocert {
		// Since a DNS name has been provided, Let's Encrypt is enabled.
		// Therefore ports 443 (for the API server) and 80 (for the HTTP
		// challenge) are accessible.
		securityRules = append(securityRules, &armnetwork.SecurityRule{
			Name: new("JujuAPIInbound443"),
			Properties: &armnetwork.SecurityRulePropertiesFormat{
				Description:              new("Allow API connections to controller machines"),
				Protocol:                 new(armnetwork.SecurityRuleProtocolTCP),
				SourceAddressPrefix:      new("*"),
				SourcePortRange:          new("*"),
				DestinationAddressPrefix: new("192.168.16.0/20"),
				DestinationPortRange:     new("443"),
				Access:                   new(armnetwork.SecurityRuleAccessAllow),
				Priority:                 new(int32(101)),
				Direction:                new(armnetwork.SecurityRuleDirectionInbound),
			},
		}, &armnetwork.SecurityRule{
			Name: new("JujuAPIInbound443IPv6"),
			Properties: &armnetwork.SecurityRulePropertiesFormat{
				Description:              new("Allow API connections to controller machines (IPv6)"),
				Protocol:                 to.Ptr(armnetwork.SecurityRuleProtocolTCP),
				SourceAddressPrefix:      new("*"),
				SourcePortRange:          new("*"),
				DestinationAddressPrefix: new("fd00:0:0:10::/64"),
				DestinationPortRange:     new("443"),
				Access:                   to.Ptr(armnetwork.SecurityRuleAccessAllow),
				Priority:                 new(int32(102)),
				Direction:                to.Ptr(armnetwork.SecurityRuleDirectionInbound),
			},
		}, &armnetwork.SecurityRule{
			Name: new("JujuAPIInbound80"),
			Properties: &armnetwork.SecurityRulePropertiesFormat{
				Description:              new("Allow API connections to controller machines"),
				Protocol:                 new(armnetwork.SecurityRuleProtocolTCP),
				SourceAddressPrefix:      new("*"),
				SourcePortRange:          new("*"),
				DestinationAddressPrefix: new("192.168.16.0/20"),
				DestinationPortRange:     new("80"),
				Access:                   new(armnetwork.SecurityRuleAccessAllow),
				Priority:                 new(int32(103)),
				Direction:                new(armnetwork.SecurityRuleDirectionInbound),
			},
		}, &armnetwork.SecurityRule{
			Name: new("JujuAPIInbound80IPv6"),
			Properties: &armnetwork.SecurityRulePropertiesFormat{
				Description:              new("Allow API connections to controller machines (IPv6)"),
				Protocol:                 new(armnetwork.SecurityRuleProtocolTCP),
				SourceAddressPrefix:      new("*"),
				SourcePortRange:          new("*"),
				DestinationAddressPrefix: new("fd00:0:0:10::/64"),
				DestinationPortRange:     new("80"),
				Access:                   new(armnetwork.SecurityRuleAccessAllow),
				Priority:                 new(int32(104)),
				Direction:                new(armnetwork.SecurityRuleDirectionInbound),
			},
		})
	} else {
		port := fmt.Sprint(testing.FakeControllerConfig()["api-port"])
		securityRules = append(securityRules, &armnetwork.SecurityRule{
			Name: new("JujuAPIInbound" + port),
			Properties: &armnetwork.SecurityRulePropertiesFormat{
				Description:              new("Allow API connections to controller machines"),
				Protocol:                 new(armnetwork.SecurityRuleProtocolTCP),
				SourceAddressPrefix:      new("*"),
				SourcePortRange:          new("*"),
				DestinationAddressPrefix: new("192.168.16.0/20"),
				DestinationPortRange:     new(port),
				Access:                   new(armnetwork.SecurityRuleAccessAllow),
				Priority:                 new(int32(101)),
				Direction:                new(armnetwork.SecurityRuleDirectionInbound),
			},
		}, &armnetwork.SecurityRule{
			Name: new("JujuAPIInbound" + port + "IPv6"),
			Properties: &armnetwork.SecurityRulePropertiesFormat{
				Description:              new("Allow API connections to controller machines (IPv6)"),
				Protocol:                 to.Ptr(armnetwork.SecurityRuleProtocolTCP),
				SourceAddressPrefix:      new("*"),
				SourcePortRange:          new("*"),
				DestinationAddressPrefix: new("fd00:0:0:10::/64"),
				DestinationPortRange:     new(port),
				Access:                   to.Ptr(armnetwork.SecurityRuleAccessAllow),
				Priority:                 new(int32(102)),
				Direction:                to.Ptr(armnetwork.SecurityRuleDirectionInbound),
			},
		})
	}
	subnets := []*armnetwork.Subnet{{
		Name: new("juju-internal-subnet"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
			NetworkSecurityGroup: &armnetwork.SecurityGroup{
				ID: new(nsgId),
			},
		},
	}, {
		Name: new("juju-controller-subnet"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("192.168.16.0/20"), new("fd00:0:0:10::/64")},
			NetworkSecurityGroup: &armnetwork.SecurityGroup{
				ID: new(nsgId),
			},
		},
	}}

	bootstrapping := false
	subnetName := "juju-internal-subnet"
	if args.availabilitySetName == "juju-controller" {
		subnetName = "juju-controller-subnet"
		bootstrapping = true
	}
	if args.placementSubnet != "" {
		subnetName = args.placementSubnet
	}

	var templateResources []armtemplates.Resource
	var vmDependsOn []string
	if bootstrapping {
		if args.existingNetwork == "" {
			addressPrefixes := to.SliceOfPtrs("192.168.0.0/20", "fd00::/48", "192.168.16.0/20")
			templateResources = append(templateResources, armtemplates.Resource{
				APIVersion: azure.NetworkAPIVersion,
				Type:       "Microsoft.Network/networkSecurityGroups",
				Name:       "juju-internal-nsg",
				Location:   "westus",
				Tags:       s.envTags,
				Properties: &armnetwork.SecurityGroupPropertiesFormat{
					SecurityRules: securityRules,
				},
			})
			if args.placementSubnet == "" {
				templateResources = append(templateResources, armtemplates.Resource{
					APIVersion: azure.NetworkAPIVersion,
					Type:       "Microsoft.Network/virtualNetworks",
					Name:       "juju-internal-network",
					Location:   "westus",
					Tags:       s.envTags,
					Properties: &armnetwork.VirtualNetworkPropertiesFormat{
						AddressSpace: &armnetwork.AddressSpace{addressPrefixes},
						Subnets:      subnets,
					},
					DependsOn: []string{
						"[resourceId('Microsoft.Network/networkSecurityGroups', 'juju-internal-nsg')]"},
				})
			}
		}
	}

	var availabilitySetSubResource *armcompute.SubResource
	if args.availabilitySetName != "" {
		availabilitySetId := fmt.Sprintf(
			`[resourceId('Microsoft.Compute/availabilitySets','%s')]`,
			args.availabilitySetName,
		)
		availabilitySetProperties := &armcompute.AvailabilitySetProperties{
			PlatformFaultDomainCount: new(int32(3)),
		}
		templateResources = append(templateResources, armtemplates.Resource{
			APIVersion: azure.ComputeAPIVersion,
			Type:       "Microsoft.Compute/availabilitySets",
			Name:       args.availabilitySetName,
			Location:   "westus",
			Tags:       s.envTags,
			Properties: availabilitySetProperties,
			Sku:        &armtemplates.Sku{Name: "Aligned"},
		})
		availabilitySetSubResource = &armcompute.SubResource{
			ID: new(availabilitySetId),
		}
		vmDependsOn = append(vmDependsOn, availabilitySetId)
	}

	internalNetwork := "juju-internal-network"
	if args.existingNetwork != "" {
		internalNetwork = args.existingNetwork
	}
	rgName := "juju-testmodel-deadbeef"
	if args.resourceGroupName != "" {
		rgName = args.resourceGroupName
	}
	var subnetIds = args.subnets
	if len(subnetIds) == 0 {
		if bootstrapping {
			if args.existingNetwork == "" {
				subnetIds = []string{fmt.Sprintf(
					`[concat(resourceId('%s', 'Microsoft.Network/virtualNetworks', '%s'), '/subnets/%s')]`,
					rgName,
					internalNetwork,
					subnetName,
				)}
			} else {
				subnetIds = []string{fmt.Sprintf("/virtualNetworks/%s/subnet/juju-controller-subnet", internalNetwork)}
			}
		} else {
			subnetIds = []string{fmt.Sprintf("/virtualNetworks/%s/subnet/juju-internal-subnet", internalNetwork)}
		}
	}

	var nicDependsOn []string
	if bootstrapping && args.existingNetwork == "" {
		nicDependsOn = append(nicDependsOn,
			`[resourceId('Microsoft.Network/networkSecurityGroups', 'juju-internal-nsg')]`,
		)
		if args.existingNetwork == "" {
			nicDependsOn = append(nicDependsOn,
				fmt.Sprintf(`[resourceId('%s', 'Microsoft.Network/virtualNetworks', 'juju-internal-network')]`, rgName),
			)
		}
	}
	var publicIPAddress *armnetwork.PublicIPAddress
	var ipv6PublicIPAddress *armnetwork.PublicIPAddress
	if args.publicIP {
		publicIPAddressId := `[resourceId('Microsoft.Network/publicIPAddresses', 'juju-06f00d-0-public-ip')]`
		publicIPAddress = &armnetwork.PublicIPAddress{
			ID: new(publicIPAddressId),
		}
		if args.dualStackIPFamily {
			ipv6PIPId := `[resourceId('Microsoft.Network/publicIPAddresses', 'juju-06f00d-0-public-ip-ipv6')]`
			ipv6PublicIPAddress = &armnetwork.PublicIPAddress{
				ID: new(ipv6PIPId),
			}
		}
	}

	var nicResources []armtemplates.Resource
	var nics []*armcompute.NetworkInterfaceReference
	for i, subnetId := range subnetIds {
		primary := i == 0
		name := "primary"
		if i > 0 {
			name = fmt.Sprintf("interface-%d", i)
		}
		ipConfigurations := []*armnetwork.InterfaceIPConfiguration{{
			Name: new(name),
			Properties: &armnetwork.InterfaceIPConfigurationPropertiesFormat{
				Primary:                   new(primary),
				PrivateIPAllocationMethod: new(armnetwork.IPAllocationMethodDynamic),
				Subnet:                    &armnetwork.Subnet{ID: new(subnetId)},
			},
		}}
		if primary && publicIPAddress != nil {
			ipConfigurations[0].Properties.PublicIPAddress = publicIPAddress
			nicDependsOn = append(nicDependsOn, *publicIPAddress.ID)
		}
		// For dual-stack, add an IPv6 IP configuration to the primary NIC.
		if primary && args.dualStackIPFamily {
			ipv6Props := &armnetwork.InterfaceIPConfigurationPropertiesFormat{
				Primary:                   new(false),
				PrivateIPAddressVersion:   to.Ptr(armnetwork.IPVersionIPv6),
				PrivateIPAllocationMethod: to.Ptr(armnetwork.IPAllocationMethodDynamic),
				Subnet:                    &armnetwork.Subnet{ID: new(subnetId)},
			}
			if ipv6PublicIPAddress != nil {
				ipv6Props.PublicIPAddress = ipv6PublicIPAddress
				nicDependsOn = append(nicDependsOn, *ipv6PublicIPAddress.ID)
			}
			ipConfigurations = append(ipConfigurations, &armnetwork.InterfaceIPConfiguration{
				Name:       new("primary-ipv6"),
				Properties: ipv6Props,
			})
		}

		nicId := fmt.Sprintf(`[resourceId('Microsoft.Network/networkInterfaces', 'juju-06f00d-0-%s')]`, name)
		nics = append(nics, &armcompute.NetworkInterfaceReference{
			ID: new(nicId),
			Properties: &armcompute.NetworkInterfaceReferenceProperties{
				Primary: new(primary),
			},
		})
		vmDependsOn = append(vmDependsOn, nicId)
		nicResources = append(nicResources, armtemplates.Resource{
			APIVersion: azure.NetworkAPIVersion,
			Type:       "Microsoft.Network/networkInterfaces",
			Name:       "juju-06f00d-0-" + name,
			Location:   "westus",
			Tags:       s.vmTags,
			Properties: &armnetwork.InterfacePropertiesFormat{
				IPConfigurations: ipConfigurations,
			},
			DependsOn: nicDependsOn,
		})
	}

	storageAccountType := new(armcompute.StorageAccountTypesStandardSSDLRS)
	if args.storageAccountType != nil {
		storageAccountType = (*armcompute.StorageAccountTypes)(args.storageAccountType)
	}

	osDisk := &armcompute.OSDisk{
		Name:         new("juju-06f00d-0"),
		CreateOption: new(armcompute.DiskCreateOptionTypesFromImage),
		Caching:      new(armcompute.CachingTypesReadWrite),
		DiskSizeGB:   new(int32(args.diskSizeGB)),
		ManagedDisk: &armcompute.ManagedDiskParameters{
			StorageAccountType: storageAccountType,
		},
	}
	if args.diskEncryptionSet != "" {
		osDisk.ManagedDisk.DiskEncryptionSet = &armcompute.DiskEncryptionSetParameters{
			ID: new(
				fmt.Sprintf("[resourceId('Microsoft.Compute/diskEncryptionSets', '%s')]", args.diskEncryptionSet)),
		}
	}

	if args.publicIP {
		templateResources = append(templateResources, armtemplates.Resource{
			APIVersion: azure.NetworkAPIVersion,
			Type:       "Microsoft.Network/publicIPAddresses",
			Name:       "juju-06f00d-0-public-ip",
			Location:   "westus",
			Tags:       s.vmTags,
			Properties: &armnetwork.PublicIPAddressPropertiesFormat{
				PublicIPAllocationMethod: new(armnetwork.IPAllocationMethodStatic),
				PublicIPAddressVersion:   new(armnetwork.IPVersionIPv4),
			},
			Sku: &armtemplates.Sku{Name: "Standard"},
		})
		if args.dualStackIPFamily {
			templateResources = append(templateResources, armtemplates.Resource{
				APIVersion: azure.NetworkAPIVersion,
				Type:       "Microsoft.Network/publicIPAddresses",
				Name:       "juju-06f00d-0-public-ip-ipv6",
				Location:   "westus",
				Tags:       s.vmTags,
				Properties: &armnetwork.PublicIPAddressPropertiesFormat{
					PublicIPAllocationMethod: to.Ptr(armnetwork.IPAllocationMethodStatic),
					PublicIPAddressVersion:   to.Ptr(armnetwork.IPVersionIPv6),
				},
				Sku: &armtemplates.Sku{Name: "Standard"},
			})
		}
	}
	templateResources = append(templateResources, nicResources...)
	vmTemplate := armtemplates.Resource{
		APIVersion: azure.ComputeAPIVersion,
		Type:       "Microsoft.Compute/virtualMachines",
		Name:       "juju-06f00d-0",
		Location:   "westus",
		Tags:       s.vmTags,
		Properties: &armcompute.VirtualMachineProperties{
			HardwareProfile: &armcompute.HardwareProfile{
				VMSize: new(armcompute.VirtualMachineSizeTypes(args.instanceType)),
			},
			StorageProfile: &armcompute.StorageProfile{
				ImageReference: args.imageReference,
				OSDisk:         osDisk,
			},
			OSProfile: args.osProfile,
			NetworkProfile: &armcompute.NetworkProfile{
				NetworkInterfaces: nics,
			},
			AvailabilitySet: availabilitySetSubResource,
		},
		DependsOn: vmDependsOn,
	}
	if args.managedIdentity != "" {
		vmTemplate.Identity = &armcompute.VirtualMachineIdentity{
			Type: new(armcompute.ResourceIdentityTypeUserAssigned),
			UserAssignedIdentities: map[string]*armcompute.UserAssignedIdentitiesValue{
				fmt.Sprintf(
					"/subscriptions/%s/resourcegroups/%s/providers/Microsoft.ManagedIdentity/userAssignedIdentities/%s",
					fakeManagedSubscriptionId, resourceGroupName, args.managedIdentity): nil,
			},
		}
	}
	templateResources = append(templateResources, vmTemplate)
	if args.vmExtension != nil {
		templateResources = append(templateResources, armtemplates.Resource{
			APIVersion: azure.ComputeAPIVersion,
			Type:       "Microsoft.Compute/virtualMachines/extensions",
			Name:       "juju-06f00d-0/JujuCustomScriptExtension",
			Location:   "westus",
			Tags:       s.vmTags,
			Properties: args.vmExtension,
			DependsOn:  []string{"Microsoft.Compute/virtualMachines/juju-06f00d-0"},
		})
	}
	templateMap := map[string]any{
		"$schema":        "https://schema.management.azure.com/schemas/2015-01-01/deploymentTemplate.json#",
		"contentVersion": "1.0.0.0",
		"resources":      templateResources,
	}
	deployment := &armresources.Deployment{
		Properties: &armresources.DeploymentProperties{
			Template: &templateMap,
			Mode:     new(armresources.DeploymentModeIncremental),
		},
	}

	var i int
	nexti := func() int {
		i++
		return i - 1
	}

	// Validate HTTP request bodies.
	var startInstanceRequests startInstanceRequests
	if args.vmExtension != nil {
		// It must be Windows or CentOS, so
		// there should be no image query.
		c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests-1)
		c.Assert(requests[nexti()].Method, tc.Equals, "GET") // vmSizes
		startInstanceRequests.vmSizes = requests[0]
	} else {
		if bootstrapping {
			if args.existingNetwork == "" {
				c.Assert(requests, tc.HasLen, numExpectedBootstrapStartInstanceRequests-1)
			} else {
				c.Assert(requests, tc.HasLen, numExpectedBootstrapStartInstanceRequests+1)
			}
		} else {
			if args.diskEncryptionSet != "" && args.vaultName != "" {
				c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests+4)
			} else if args.hasSpaceConstraints {
				if args.dualStackIPFamily {
					// Dual + space constraint adds a subnets-list
					// request from findSubnetByID resolution.
					c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests)
				} else {
					c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests-1)
				}
			} else if args.withConflictRetry {
				c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests+3)
			} else if args.withQuotaRetry {
				c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests+5)
			} else if args.withHypervisorGenRetry {
				c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests+4)
			} else {
				c.Assert(requests, tc.HasLen, numExpectedStartInstanceRequests)
			}
		}
		if args.needsProviderInit {
			if args.resourceGroupName != "" {
				c.Assert(requests[nexti()].Method, tc.Equals, "GET") // resource groups
			} else {
				c.Assert(requests[nexti()].Method, tc.Equals, "PUT") // resource groups
			}
			c.Assert(requests[nexti()].Method, tc.Equals, "GET") // skus
			startInstanceRequests.resourceGroups = requests[0]
			startInstanceRequests.skus = requests[1]
		} else {
			c.Assert(requests[nexti()].Method, tc.Equals, "GET") // vmSizes
			c.Assert(requests[nexti()].Method, tc.Equals, "GET") // skus
			startInstanceRequests.vmSizes = requests[0]
			startInstanceRequests.skus = requests[1]
		}
	}
	if !bootstrapping {
		c.Assert(requests[nexti()].Method, tc.Equals, "GET") // wait for common deployment
		if len(args.subnets) == 0 {
			c.Assert(requests[nexti()].Method, tc.Equals, "GET") // subnets
		}
		if args.hasSpaceConstraints && args.dualStackIPFamily {
			c.Assert(requests[nexti()].Method, tc.Equals, "GET") // subnets (findSubnetByID)
		}
	}
	if args.placementSubnet != "" {
		c.Assert(requests[nexti()].Method, tc.Equals, "GET") // get subnets
	}
	if args.vaultName != "" {
		c.Assert(requests[nexti()].Method, tc.Equals, "GET")  // deleted vaults
		c.Assert(requests[nexti()].Method, tc.Equals, "PUT")  // create vault
		c.Assert(requests[nexti()].Method, tc.Equals, "POST") // get token
		c.Assert(requests[nexti()].Method, tc.Equals, "GET")  // newly created vault
	}
	if bootstrapping && args.existingNetwork != "" {
		c.Assert(requests[nexti()].Method, tc.Equals, "GET") // wait for common deployment
		c.Assert(requests[nexti()].Method, tc.Equals, "GET") // subnets
	}
	ideployment := nexti()
	c.Assert(requests[ideployment].Method, tc.Equals, "PUT") // create deployment
	startInstanceRequests.deployment = requests[ideployment]

	// Marshal/unmarshal the deployment we expect, so it's in map form.
	var expected armresources.Deployment
	data, err := json.Marshal(&deployment)
	c.Assert(err, tc.ErrorIsNil)
	err = json.Unmarshal(data, &expected)
	c.Assert(err, tc.ErrorIsNil)

	// Check that we send what we expect. CustomData is non-deterministic,
	// so don't compare it.
	// TODO(axw) shouldn't CustomData be deterministic? Look into this.
	var actual armresources.Deployment
	unmarshalRequestBody(c, startInstanceRequests.deployment, &actual)
	c.Assert(actual.Properties, tc.NotNil)
	c.Assert(actual.Properties.Template, tc.NotNil)
	resources, ok := actual.Properties.Template.(map[string]any)["resources"].([]any)
	c.Assert(ok, tc.IsTrue)
	c.Assert(resources, tc.HasLen, len(templateResources))

	vmResourceIndex := len(resources) - 1
	if args.vmExtension != nil {
		vmResourceIndex--
	}
	vmResource := resources[vmResourceIndex].(map[string]any)
	vmResourceProperties := vmResource["properties"].(map[string]any)
	osProfile := vmResourceProperties["osProfile"].(map[string]any)
	osProfile["customData"] = "<juju-goes-here>"

	// Fix the round tripping of the vm identities.
	resources, ok = expected.Properties.Template.(map[string]any)["resources"].([]any)
	c.Assert(ok, tc.IsTrue)
	identity, _ := resources[vmResourceIndex].(map[string]any)["identity"]
	if identity != nil {
		userAssignedIdentities, _ := identity.(map[string]any)["userAssignedIdentities"].(map[string]any)
		for k := range userAssignedIdentities {
			userAssignedIdentities[k] = map[string]any{}
		}
	}

	c.Assert(actual, tc.DeepEquals, expected)

	return startInstanceRequests
}

type startInstanceRequests struct {
	resourceGroups *http.Request
	vmSizes        *http.Request
	skus           *http.Request
	deployment     *http.Request
}

const resourceGroupName = "juju-testmodel-deadbeef"

func (s *environSuite) TestBootstrap(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = s.initResourceGroupSenders(resourceGroupName)
	s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: true})...)
	s.requests = nil
	result, err := env.Bootstrap(ctx, environs.BootstrapParams{
		AuthorizedKeys:          authorizedKeys,
		ControllerConfig:        testing.FakeControllerConfig(),
		AvailableTools:          makeToolsList("ubuntu"),
		BootstrapBase:           corebase.MustParseBaseFromString("ubuntu@22.04"),
		BootstrapConstraints:    constraints.MustParse("mem=3.5G"),
		SupportedBootstrapBases: testing.FakeSupportedJujuBases,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Arch, tc.Equals, "amd64")
	c.Assert(result.Base.DisplayString(), tc.Equals, "ubuntu@22.04")

	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		availabilitySetName: "juju-controller",
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_D1",
		publicIP:            true,
	})
}

func (s *environSuite) TestBootstrapPrivateIP(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = s.initResourceGroupSenders(resourceGroupName)
	s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: true})...)
	s.requests = nil
	result, err := env.Bootstrap(ctx, environs.BootstrapParams{
		AuthorizedKeys:          authorizedKeys,
		ControllerConfig:        testing.FakeControllerConfig(),
		AvailableTools:          makeToolsList("ubuntu"),
		BootstrapBase:           corebase.MustParseBaseFromString("ubuntu@22.04"),
		BootstrapConstraints:    constraints.MustParse("mem=3.5G allocate-public-ip=false"),
		SupportedBootstrapBases: testing.FakeSupportedJujuBases,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Arch, tc.Equals, "amd64")
	c.Assert(result.Base.DisplayString(), tc.Equals, "ubuntu@22.04")

	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		availabilitySetName: "juju-controller",
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_D1",
	})
}

func (s *environSuite) TestBootstrapCustomNetwork(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender, testing.Attrs{"network": "mynetwork"})

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = s.initResourceGroupSenders(resourceGroupName)
	s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: true, existingNetwork: "mynetwork"})...)
	s.requests = nil
	result, err := env.Bootstrap(ctx, environs.BootstrapParams{
		AuthorizedKeys:          authorizedKeys,
		ControllerConfig:        testing.FakeControllerConfig(),
		AvailableTools:          makeToolsList("ubuntu"),
		BootstrapBase:           corebase.MustParseBaseFromString("ubuntu@22.04"),
		BootstrapConstraints:    constraints.MustParse("mem=3.5G"),
		SupportedBootstrapBases: testing.FakeSupportedJujuBases,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Arch, tc.Equals, "amd64")
	c.Assert(result.Base.DisplayString(), tc.Equals, "ubuntu@22.04")

	// 2 extra requests for network setup.
	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests+2)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		availabilitySetName: "juju-controller",
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_D1",
		publicIP:            true,
		existingNetwork:     "mynetwork",
	})
}

func (s *environSuite) TestBootstrapUserSpecifiedManagedIdentity(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = s.initResourceGroupSenders(resourceGroupName)
	s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: true})...)
	s.requests = nil
	result, err := env.Bootstrap(ctx, environs.BootstrapParams{
		AuthorizedKeys:          authorizedKeys,
		ControllerConfig:        testing.FakeControllerConfig(),
		AvailableTools:          makeToolsList("ubuntu"),
		BootstrapBase:           corebase.MustParseBaseFromString("ubuntu@22.04"),
		BootstrapConstraints:    constraints.MustParse("mem=3.5G instance-role=myidentity"),
		SupportedBootstrapBases: testing.FakeSupportedJujuBases,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Arch, tc.Equals, "amd64")
	c.Assert(result.Base.DisplayString(), tc.Equals, "ubuntu@22.04")

	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		availabilitySetName: "juju-controller",
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_D1",
		publicIP:            true,
		managedIdentity:     "myidentity",
	})
}

func (s *environSuite) TestBootstrapWithInvalidCredential(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.createSenderWithUnauthorisedStatusCode(c)
	s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: true})...)
	s.requests = nil

	c.Assert(s.invalidatedCredential, tc.IsFalse)
	_, err := env.Bootstrap(ctx, environs.BootstrapParams{
		AuthorizedKeys:          authorizedKeys,
		ControllerConfig:        testing.FakeControllerConfig(),
		AvailableTools:          makeToolsList("ubuntu"),
		BootstrapBase:           corebase.MustParseBaseFromString("ubuntu@22.04"),
		BootstrapConstraints:    constraints.MustParse("mem=3.5G"),
		SupportedBootstrapBases: testing.FakeSupportedJujuBases,
	})
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)

	// Successful bootstrap expects 4 but we expect to bail out after getting an authorised error.
	c.Assert(s.requests, tc.HasLen, 1)
}

func (s *environSuite) TestBootstrapInstanceConstraints(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = append(s.sender, s.resourceSKUsSender())
	s.sender = append(s.sender, s.initResourceGroupSenders(resourceGroupName)...)
	s.sender = append(s.sender, s.startInstanceSendersNoSizes()...)
	s.requests = nil
	err := bootstrap.Bootstrap(
		ctx, env, bootstrap.BootstrapParams{
			ControllerModelAuthorizedKeys: authorizedKeys,
			BootstrapSSHAuthorizedKeys:    authorizedKeys,
			ControllerConfig:              testing.FakeControllerConfig(),
			AdminSecret:                   jujutesting.AdminSecret,
			CAPrivateKey:                  testing.CAKey,
			BootstrapBase:                 corebase.MustParseBaseFromString("ubuntu@22.04"),
			BuildAgentTarball: func(
				build bool, _ string, _ func(semversion.Number) semversion.Number,
			) (*sync.BuiltAgent, error) {
				c.Assert(build, tc.IsFalse)
				return &sync.BuiltAgent{Dir: c.MkDir()}, nil
			},
			SupportedBootstrapBases: testing.FakeSupportedJujuBases,
		},
	)

	var imageReference *armcompute.ImageReference
	var instanceType string
	if corearch.HostArch() == "amd64" {
		imageReference = &jammyImageReferenceGen2
		instanceType = "Standard_D1"
	} else if corearch.HostArch() == "arm64" {
		imageReference = &jammyImageReferenceArm64
		instanceType = "Standard_D8ps_v5"
	} else {
		// If we aren't on amd64/arm64, this should correctly fail. See also:
		// lp#1638706: environSuite.TestBootstrapInstanceConstraints fails on rare archs and series
		wantErr := fmt.Sprintf("model %q of type %s does not support instances running on %q",
			env.Config().Name(),
			env.Config().Type(),
			corearch.HostArch())
		c.Assert(err, tc.ErrorMatches, wantErr)
		return
	}
	// amd64 should pass the rest of the test.
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		availabilitySetName: "juju-controller",
		imageReference:      imageReference,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		needsProviderInit:   true,
		instanceType:        instanceType,
		publicIP:            true,
	})
}

func (s *environSuite) TestBootstrapCustomResourceGroup(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender, testing.Attrs{"resource-group-name": "foo"})

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = append(s.sender, s.resourceSKUsSender())
	s.sender = append(s.sender, s.initResourceGroupSenders("foo")...)
	s.sender = append(s.sender, s.startInstanceSendersNoSizes()...)
	s.requests = nil
	err := bootstrap.Bootstrap(
		ctx, env, bootstrap.BootstrapParams{
			ControllerModelAuthorizedKeys: authorizedKeys,
			BootstrapSSHAuthorizedKeys:    authorizedKeys,
			ControllerConfig:              testing.FakeControllerConfig(),
			AdminSecret:                   jujutesting.AdminSecret,
			CAPrivateKey:                  testing.CAKey,
			BootstrapBase:                 corebase.MustParseBaseFromString("ubuntu@22.04"),
			BuildAgentTarball: func(
				build bool, _ string, _ func(semversion.Number) semversion.Number,
			) (*sync.BuiltAgent, error) {
				c.Assert(build, tc.IsFalse)
				return &sync.BuiltAgent{Dir: c.MkDir()}, nil
			},
			SupportedBootstrapBases: testing.FakeSupportedJujuBases,
		},
	)
	var imageReference *armcompute.ImageReference
	var instanceType string
	if corearch.HostArch() == "amd64" {
		imageReference = &jammyImageReferenceGen2
		instanceType = "Standard_D1"
	} else if corearch.HostArch() == "arm64" {
		imageReference = &jammyImageReferenceArm64
		instanceType = "Standard_D8ps_v5"
	} else {
		// If we aren't on amd64/arm64, this should correctly fail. See also:
		// lp#1638706: environSuite.TestBootstrapInstanceConstraints fails on rare archs and series
		wantErr := fmt.Sprintf("model %q of type %s does not support instances running on %q",
			env.Config().Name(),
			env.Config().Type(),
			corearch.HostArch())
		c.Assert(err, tc.ErrorMatches, wantErr)
		return
	}
	// amd64 should pass the rest of the test.
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		availabilitySetName: "juju-controller",
		imageReference:      imageReference,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		needsProviderInit:   true,
		resourceGroupName:   "foo",
		instanceType:        instanceType,
		publicIP:            true,
	})
}

func (s *environSuite) TestBootstrapWithAutocert(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	s.sender = s.initResourceGroupSenders(resourceGroupName)
	s.sender = append(s.sender, s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: true})...)
	s.requests = nil
	config := testing.FakeControllerConfig()
	config["api-port"] = 443
	config["autocert-dns-name"] = "example.com"

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	result, err := env.Bootstrap(ctx, environs.BootstrapParams{
		AuthorizedKeys:          authorizedKeys,
		ControllerConfig:        config,
		AvailableTools:          makeToolsList("ubuntu"),
		BootstrapBase:           corebase.MustParseBaseFromString("ubuntu@22.04"),
		BootstrapConstraints:    constraints.MustParse("mem=3.5G"),
		SupportedBootstrapBases: testing.FakeSupportedJujuBases,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Arch, tc.Equals, "amd64")
	c.Assert(result.Base.DisplayString(), tc.Equals, "ubuntu@22.04")

	c.Assert(len(s.requests), tc.Equals, numExpectedBootstrapStartInstanceRequests)
	s.vmTags[tags.JujuIsController] = "true"
	s.assertStartInstanceRequests(c, s.requests[1:], assertStartInstanceRequestsParams{
		autocert:            true,
		availabilitySetName: "juju-controller",
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_D1",
		publicIP:            true,
	})
}

func (s *environSuite) TestAllRunningInstancesResourceGroupNotFound(c *tc.C) {
	env := s.openEnviron(c)
	sender := &azuretesting.MockSender{}
	sender.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus( //nolint:bodyclose
		"resource group not found", http.StatusNotFound,
	), 2)
	s.sender = azuretesting.Senders{sender, sender}
	_, err := env.AllRunningInstances(c.Context())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestAllRunningInstancesIgnoresCommonDeployment(c *tc.C) {
	env := s.openEnviron(c)

	dependencies := []*armresources.Dependency{{
		ID: new("whatever"),
	}}
	deployments := []*armresources.DeploymentExtended{{
		// common deployment should be ignored
		Name: new("common"),
		Properties: &armresources.DeploymentPropertiesExtended{
			ProvisioningState: new(armresources.ProvisioningStateSucceeded),
			Dependencies:      dependencies,
		},
	}}
	s.sender = azuretesting.Senders{
		makeSender("/deployments", armresources.DeploymentListResult{Value: deployments}),
		makeSender("/virtualMachines", armcompute.VirtualMachineListResult{}),
	}

	instances, err := env.AllRunningInstances(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(instances, tc.HasLen, 0)
}

func (s *environSuite) TestStopInstancesNotFound(c *tc.C) {
	env := s.openEnviron(c)
	sender0 := &azuretesting.MockSender{}
	sender0.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus( //nolint:bodyclose
		"vm not found", http.StatusNotFound,
	), 2)
	sender1 := &azuretesting.MockSender{}
	sender1.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus( //nolint:bodyclose
		"vm not found", http.StatusNotFound,
	), 2)
	s.sender = azuretesting.Senders{sender0, sender1}
	err := env.StopInstances(c.Context(), "a", "b")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestStopInstancesInvalidCredential(c *tc.C) {
	env := s.openEnviron(c)
	s.createSenderWithUnauthorisedStatusCode(c)
	c.Assert(s.invalidatedCredential, tc.IsFalse)
	err := env.StopInstances(c.Context(), "a")
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)
	c.Assert(s.requests, tc.HasLen, 1)
}

func (s *environSuite) TestStopInstancesNoSecurityGroup(c *tc.C) {
	env := s.openEnviron(c)

	// Make a NIC with the Juju security group so we can
	nic0IPConfiguration := makeIPConfiguration("192.168.0.4")
	nic0IPConfiguration.Properties.Primary = new(true)
	internalSubnetId := path.Join(
		"/subscriptions", fakeManagedSubscriptionId,
		"resourceGroups/juju-testmodel-model-deadbeef-0bad-400d-8000-4b1d0d06f00d",
		"providers/Microsoft.Network/virtualNetworks/juju-internal-network/subnets/juju-internal-subnet",
	)
	nic0IPConfiguration.Properties.Subnet = &armnetwork.Subnet{
		ID:         &internalSubnetId,
		Properties: &armnetwork.SubnetPropertiesFormat{},
	}
	nic0IPConfiguration.Properties.PublicIPAddress = &armnetwork.PublicIPAddress{}
	nic0 := makeNetworkInterface("nic-0", "juju-06f00d-0", nic0IPConfiguration)
	s.sender = azuretesting.Senders{
		makeSenderWithStatus(".*/deployments/juju-06f00d-0/cancel", http.StatusNoContent), // Cancel
		s.networkInterfacesSender(nic0),                                            // GET: no NICs
		s.publicIPAddressesSender(),                                                // GET: no public IPs
		makeSender(".*/virtualMachines/juju-06f00d-0", nil),                        // DELETE
		makeSender(".*/disks/juju-06f00d-0", nil),                                  // DELETE
		makeSender(internalSubnetId, nic0IPConfiguration.Properties.Subnet),        // GET: subnets to get security group
		makeSender(".*/networkInterfaces/nic-0", nil),                              // DELETE
		makeSenderWithStatus(".*/deployments/juju-06f00d-0", http.StatusNoContent), // DELETE
	}
	err := env.StopInstances(c.Context(), "juju-06f00d-0")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestStopInstances(c *tc.C) {
	env := s.openEnviron(c)

	// Security group has rules for juju-06f00d-0, as well as a rule that doesn't match.
	nsg := makeSecurityGroup(
		makeSecurityRule("juju-06f00d-0-80", "192.168.0.4", "80"),
		makeSecurityRule("juju-06f00d-0-1000-2000", "192.168.0.4", "1000-2000"),
		makeSecurityRule("machine-42", "192.168.0.5", "*"),
	)

	// Create an IP configuration with a public IP reference. This will
	// cause an update to the NIC to detach public IPs.
	nic0IPConfiguration := makeIPConfiguration("192.168.0.4")
	nic0IPConfiguration.Properties.PublicIPAddress = &armnetwork.PublicIPAddress{}
	nic0IPConfiguration.Properties.Primary = new(true)
	nic0 := makeNetworkInterface("nic-0", "juju-06f00d-0", nic0IPConfiguration)
	nic0.Properties.NetworkSecurityGroup = &nsg

	s.sender = azuretesting.Senders{
		makeSenderWithStatus(".*/deployments/juju-06f00d-0/cancel", http.StatusNoContent), // POST
		s.networkInterfacesSender(nic0),
		s.publicIPAddressesSender(makePublicIPAddress("pip-0", "juju-06f00d-0", "1.2.3.4")),
		makeSender(".*/virtualMachines/juju-06f00d-0", nil),                                                 // DELETE
		makeSender(".*/disks/juju-06f00d-0", nil),                                                           // GET
		makeSender(".*/networkSecurityGroups/juju-internal-nsg/securityRules/juju-06f00d-0-80", nil),        // DELETE
		makeSender(".*/networkSecurityGroups/juju-internal-nsg/securityRules/juju-06f00d-0-1000-2000", nil), // DELETE
		makeSender(".*/networkInterfaces/nic-0", nil),                                                       // DELETE
		makeSender(".*/publicIPAddresses/pip-0", nil),                                                       // DELETE
		makeSenderWithStatus(".*/deployments/juju-06f00d-0", http.StatusNoContent),                          // DELETE
	}

	err := env.StopInstances(c.Context(), "juju-06f00d-0")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestStopInstancesMultiple(c *tc.C) {
	env := s.openEnviron(c)

	vmDeleteSender0 := s.makeErrorSender(".*/virtualMachines/juju-06f00d-[01]", errors.New("blargh"), 2)
	vmDeleteSender1 := s.makeErrorSender(".*/virtualMachines/juju-06f00d-[01]", errors.New("blargh"), 2)

	s.sender = azuretesting.Senders{
		makeSenderWithStatus(".*/deployments/juju-06f00d-[01]/cancel", http.StatusNoContent), // POST
		makeSenderWithStatus(".*/deployments/juju-06f00d-[01]/cancel", http.StatusNoContent), // POST

		// We should only query the NICs and public IPs
		// regardless of how many instances are deleted.
		s.networkInterfacesSender(),
		s.publicIPAddressesSender(),

		vmDeleteSender0,
		vmDeleteSender1,
	}
	err := env.StopInstances(c.Context(), "juju-06f00d-0", "juju-06f00d-1")
	c.Assert(err, tc.ErrorMatches, `deleting instance "juju-06f00d-[01]":.*blargh`)
}

func (s *environSuite) TestStopInstancesDeploymentNotFound(c *tc.C) {
	env := s.openEnviron(c)

	cancelSender := &azuretesting.MockSender{}
	cancelSender.AppendAndRepeatResponse(azuretesting.NewResponseWithStatus( //nolint:bodyclose
		"deployment not found", http.StatusNotFound,
	), 2)
	s.sender = azuretesting.Senders{cancelSender}
	err := env.StopInstances(c.Context(), "juju-06f00d-0")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestConstraintsValidatorUnsupported(c *tc.C) {
	validator := s.constraintsValidator(c)
	unsupported, err := validator.Validate(constraints.MustParse(
		"arch=amd64 tags=foo cpu-power=100 virt-type=lxd",
	))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(unsupported, tc.SameContents, []string{"tags", "cpu-power", "virt-type"})
}

func (s *environSuite) TestConstraintsValidatorIPFamilyIPv4(c *tc.C) {
	validator := s.constraintsValidator(c)
	_, err := validator.Validate(constraints.MustParse("ip-family=ipv4"))
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestConstraintsValidatorIPFamilyDual(c *tc.C) {
	validator := s.constraintsValidator(c)
	_, err := validator.Validate(constraints.MustParse("ip-family=dual"))
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestConstraintsValidatorIPFamilyIPv6Rejected(c *tc.C) {
	validator := s.constraintsValidator(c)
	_, err := validator.Validate(constraints.MustParse("ip-family=ipv6"))
	c.Assert(err, tc.ErrorMatches,
		"invalid constraint value: ip-family=ipv6\nvalid values are: ipv4 dual",
	)
}

func (s *environSuite) TestPrecheckInstanceIPFamilyDualBasicSKURejected(c *tc.C) {
	env := s.openEnviron(c, testing.Attrs{"load-balancer-sku-name": "Basic"})
	err := env.PrecheckInstance(c.Context(), environs.PrecheckInstanceParams{
		Constraints: constraints.MustParse("ip-family=dual"),
	})
	c.Assert(err, tc.ErrorMatches,
		"ip-family=dual requires load-balancer-sku-name=Standard on Azure; "+
			"Basic SKU is not supported for this configuration",
	)
}

func (s *environSuite) TestPrecheckInstanceIPFamilyDualStandardSKUAccepted(c *tc.C) {
	env := s.openEnviron(c)
	err := env.PrecheckInstance(c.Context(), environs.PrecheckInstanceParams{
		Constraints: constraints.MustParse("ip-family=dual"),
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestPrecheckInstanceIPFamilyIPv4BasicSKUAccepted(c *tc.C) {
	env := s.openEnviron(c, testing.Attrs{"load-balancer-sku-name": "Basic"})
	err := env.PrecheckInstance(c.Context(), environs.PrecheckInstanceParams{
		Constraints: constraints.MustParse("ip-family=ipv4"),
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestBootstrapIPFamilyDualBasicSKURejected(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender, testing.Attrs{"load-balancer-sku-name": "Basic"})

	// ConstraintsValidator is invoked before Bootstrap and needs the SKU
	// listing to succeed so that the bootstrap-specific conflict check in
	// azureEnviron.Bootstrap is reached.
	s.sender = append(s.sender, s.resourceSKUsSender())

	err := bootstrap.Bootstrap(
		ctx, env, bootstrap.BootstrapParams{
			ControllerConfig:     testing.FakeControllerConfig(),
			AdminSecret:          jujutesting.AdminSecret,
			CAPrivateKey:         testing.CAKey,
			BootstrapBase:        corebase.MustParseBaseFromString("ubuntu@22.04"),
			BootstrapConstraints: constraints.MustParse("ip-family=dual"),
			BuildAgentTarball: func(
				build bool, _ string, _ func(semversion.Number) semversion.Number,
			) (*sync.BuiltAgent, error) {
				c.Assert(build, tc.IsFalse)
				return &sync.BuiltAgent{Dir: c.MkDir()}, nil
			},
			SupportedBootstrapBases: testing.FakeSupportedJujuBases,
		},
	)
	c.Assert(err, tc.ErrorMatches,
		"ip-family=dual requires load-balancer-sku-name=Standard on Azure; "+
			"Basic SKU is not supported for this configuration",
	)
}

func (s *environSuite) TestBootstrapIPFamilyDualStandardSKUAccepted(c *tc.C) {
	defer envtesting.DisableFinishBootstrap(c)()

	ctx := envtesting.BootstrapTestContext(c)
	env := prepareForBootstrap(c, ctx, s.provider, s.credentialInvalidator, &s.sender)

	authorizedKeys := make([]string, 0, len(s.sshPublicKeys))
	for _, key := range s.sshPublicKeys {
		authorizedKeys = append(authorizedKeys, *key.KeyData)
	}

	s.sender = append(s.sender, s.resourceSKUsSender())
	s.sender = append(s.sender, s.initResourceGroupSenders(resourceGroupName)...)
	s.sender = append(s.sender, s.startInstanceSendersNoSizes()...)
	s.requests = nil
	err := bootstrap.Bootstrap(
		ctx, env, bootstrap.BootstrapParams{
			ControllerModelAuthorizedKeys: authorizedKeys,
			ControllerConfig:              testing.FakeControllerConfig(),
			AdminSecret:                   jujutesting.AdminSecret,
			CAPrivateKey:                  testing.CAKey,
			BootstrapBase:                 corebase.MustParseBaseFromString("ubuntu@22.04"),
			BootstrapConstraints:          constraints.MustParse("ip-family=dual"),
			BuildAgentTarball: func(
				build bool, _ string, _ func(semversion.Number) semversion.Number,
			) (*sync.BuiltAgent, error) {
				c.Assert(build, tc.IsFalse)
				return &sync.BuiltAgent{Dir: c.MkDir()}, nil
			},
			SupportedBootstrapBases: testing.FakeSupportedJujuBases,
		},
	)

	if corearch.HostArch() != "amd64" && corearch.HostArch() != "arm64" {
		// Non amd64/arm64 architectures are not supported for bootstrap.
		c.Assert(err, tc.ErrorMatches,
			fmt.Sprintf("model %q of type %s does not support instances running on %q",
				env.Config().Name(),
				env.Config().Type(),
				corearch.HostArch(),
			),
		)
		return
	}
	c.Assert(err, tc.ErrorIsNil)
}

func (s *environSuite) TestStartInstanceIPFamilyDualBootstrapPlacementIPv4OnlySubnet(c *tc.C) {
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}, {
		ID:   new("/path/to/subnet2"),
		Name: new("subnet2"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("10.0.0.0/24"),
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Placement = "subnet=subnet2"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)
	params.InstanceConfig.Bootstrap = &instancecfg.BootstrapConfig{}

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "subnet2" does not support ip-family=dual: no IPv6 /64 prefix found; add a /64 IPv6 prefix to the subnet or use ip-family=ipv4`)
}

func (s *environSuite) TestStartInstanceIPFamilyDual(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets: []*armnetwork.Subnet{{
			ID:   new("/virtualNetworks/juju-internal-network/subnet/juju-internal-subnet"),
			Name: new("juju-internal-subnet"),
			Properties: &armnetwork.SubnetPropertiesFormat{
				AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
			},
		}},
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:    &jammyImageReferenceGen2,
		diskSizeGB:        32,
		osProfile:         &s.linuxOsProfile,
		instanceType:      "Standard_A1",
		publicIP:          true,
		dualStackIPFamily: true,
	})
}

func (s *environSuite) TestStartInstanceIPFamilyIPv4(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.IPv4)
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference: &jammyImageReferenceGen2,
		diskSizeGB:     32,
		osProfile:      &s.linuxOsProfile,
		instanceType:   "Standard_A1",
		publicIP:       true,
	})
}

func (s *environSuite) TestStartInstanceIPFamilyDualNoPublicIP(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets: []*armnetwork.Subnet{{
			ID:   new("/virtualNetworks/juju-internal-network/subnet/juju-internal-subnet"),
			Name: new("juju-internal-subnet"),
			Properties: &armnetwork.SubnetPropertiesFormat{
				AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
			},
		}},
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Constraints.AllocatePublicIP = new(bool)
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:    &jammyImageReferenceGen2,
		diskSizeGB:        32,
		osProfile:         &s.linuxOsProfile,
		instanceType:      "Standard_A1",
		publicIP:          false,
		dualStackIPFamily: true,
	})
}

func (s *environSuite) TestStartInstanceIPFamilyDualPlacementIPv6Subnet(c *tc.C) {
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}, {
		ID:   new("/path/to/subnet2"),
		Name: new("subnet2"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("10.0.0.0/24"), new("fd00::/64")},
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Placement = "subnet=subnet2"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:    &jammyImageReferenceGen2,
		diskSizeGB:        32,
		osProfile:         &s.linuxOsProfile,
		instanceType:      "Standard_A1",
		publicIP:          true,
		subnets:           []string{"/path/to/subnet2"},
		placementSubnet:   "subnet2",
		dualStackIPFamily: true,
	})
}

func (s *environSuite) TestStartInstanceIPFamilyDualPlacementIPv4OnlySubnet(c *tc.C) {
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}, {
		ID:   new("/path/to/subnet2"),
		Name: new("subnet2"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("10.0.0.0/24"),
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Placement = "subnet=subnet2"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "subnet2" does not support ip-family=dual: no IPv6 /64 prefix found; add a /64 IPv6 prefix to the subnet or use ip-family=ipv4`)
}

func (s *environSuite) TestStartInstanceIPFamilyDualPlacementNon64IPv6Subnet(c *tc.C) {
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}, {
		ID:   new("/path/to/subnet3"),
		Name: new("subnet3"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("10.0.0.0/24"), new("fd00::/56")}, // IPv6 /56, not /64
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Placement = "subnet=subnet3"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "subnet3" does not support ip-family=dual: no IPv6 /64 prefix found; add a /64 IPv6 prefix to the subnet or use ip-family=ipv4`)
}

func (s *environSuite) TestStartInstanceIPFamilyDualSpaceConstraintIPv4OnlySubnet(c *tc.C) {
	// When ip-family=dual is set with a space constraint and the selected
	// subnet is IPv4-only, the provider should fail validation early
	// instead of deferring to Azure.
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefix: new("192.168.0.0/20"),
		},
	}}
	// Build senders manually because the space-constraint + dual path
	// makes extra API calls (common-deployment + subnets-list for
	// findSubnetByID). Senders are consumed sequentially:
	//   tenantID, RG → consumed by openEnviron
	//   resourceSKUs, ubuntuSKUs, common-deployment, subnets-list
	//   → consumed by StartInstance
	s.sender = azuretesting.Senders{
		makeSender(".*/skus", armcompute.ResourceSKUsResult{Value: s.skus}),
		makeSender(".*/Canonical/.*/0001-com-ubuntu-server-jammy/skus", s.ubuntuServerSKUs),
		makeSender("/deployments/common", s.commonDeployment),
		makeSender("/virtualNetworks/juju-internal-network/subnets", armnetwork.SubnetListResult{
			Value: subnets,
		}),
	}
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Constraints.Spaces = &[]string{"foo"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "subnet1" does not support ip-family=dual: no IPv6 /64 prefix found; add a /64 IPv6 prefix to the subnet or use ip-family=ipv4`)
}

func (s *environSuite) TestStartInstanceIPFamilyDualPlacementWithSpaceConstraint(c *tc.C) {
	// When ip-family=dual is set with both a space constraint and a placement
	// directive, and the space contains only the :ipv6-suffixed variant of a
	// dual-stack subnet, the provider must still resolve the placement subnet
	// correctly.  Previously, the bare placement ID did not match the
	// :ipv6-suffixed SubnetsToZones key, causing a spurious "subnet not found"
	// error.
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Constraints.Spaces = &[]string{"beta"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1:ipv6": nil},
	}
	params.Placement = "subnet=subnet1"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:    &jammyImageReferenceGen2,
		diskSizeGB:        32,
		osProfile:         &s.linuxOsProfile,
		instanceType:      "Standard_A1",
		publicIP:          true,
		subnets:           []string{"/path/to/subnet1"},
		placementSubnet:   "subnet1",
		dualStackIPFamily: true,
	})
}

func (s *environSuite) TestStartInstanceIPFamilyDualLegacyIPv4OnlySubnet(c *tc.C) {
	// When ip-family=dual is set without placement, the provider validates
	// the resolved default subnet. If it is IPv4-only, validation should fail
	// early rather than deferring to Azure.
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "juju-internal-subnet" does not support ip-family=dual: no IPv6 /64 prefix found; add a /64 IPv6 prefix to the subnet or use ip-family=ipv4`)
}

func (s *environSuite) TestStartInstanceIPFamilyDualSpaceConstraintDualStackSubnet(c *tc.C) {
	// When ip-family=dual is set with a space constraint and the selected
	// subnet is dual-stack, the provider should succeed.
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
		},
	}}
	s.sender = azuretesting.Senders{
		makeSender(".*/skus", armcompute.ResourceSKUsResult{Value: s.skus}),
		makeSender(".*/Canonical/.*/0001-com-ubuntu-server-jammy/skus", s.ubuntuServerSKUs),
		makeSender("/deployments/common", s.commonDeployment),
		makeSender("/virtualNetworks/juju-internal-network/subnets", armnetwork.SubnetListResult{
			Value: subnets,
		}),
		makeSender("/deployments/juju-06f00d-0", s.deployment),
	}
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Constraints.Spaces = &[]string{"foo"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_A1",
		publicIP:            true,
		subnets:             []string{"/path/to/subnet1"},
		hasSpaceConstraints: true,
		dualStackIPFamily:   true,
	})
}

func (s *environSuite) TestStartInstanceIPFamilyDualSpaceConstraintSubnetResolutionMiss(c *tc.C) {
	// When ip-family=dual is set with a space constraint and the
	// selected subnet ID cannot be resolved against Azure's subnets,
	// the provider should log a warning, skip the IPv6 /64 pre-check,
	// and proceed — relying on Azure to reject the NIC if the subnet
	// lacks IPv6.
	env := s.openEnviron(c)
	s.sender = azuretesting.Senders{
		makeSender(".*/skus", armcompute.ResourceSKUsResult{Value: s.skus}),
		makeSender(".*/Canonical/.*/0001-com-ubuntu-server-jammy/skus", s.ubuntuServerSKUs),
		makeSender("/deployments/common", s.commonDeployment),
		makeSender("/virtualNetworks/juju-internal-network/subnets", armnetwork.SubnetListResult{
			Value: []*armnetwork.Subnet{},
		}),
		makeSender("/deployments/juju-06f00d-0", s.deployment),
	}
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Constraints.Spaces = &[]string{"foo"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)
}

func (s *environSuite) TestStartInstanceIPv6SpaceConstraintIPv4Family(c *tc.C) {
	// When a space contains only the :ipv6 variant of a dual-stack subnet
	// and ip-family=ipv4 is set, the provider must reject the constraint
	// rather than silently provisioning IPv4-only.
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.IPv4)
	params.Constraints.Spaces = &[]string{"beta"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1:ipv6": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "/path/to/subnet1" was selected via an IPv6-only space; set ip-family=dual to provision an IPv6 address`)
}

func (s *environSuite) TestStartInstanceIPv6SpaceConstraintDefaultFamily(c *tc.C) {
	// When a space contains only the :ipv6 variant of a dual-stack subnet
	// and ip-family is not set (default), the provider must reject the
	// constraint rather than silently provisioning IPv4-only.
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.Spaces = &[]string{"beta"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1:ipv6": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "/path/to/subnet1" was selected via an IPv6-only space; set ip-family=dual to provision an IPv6 address`)
}

func (s *environSuite) TestStartInstanceIPv6SpaceConstraintPlacement(c *tc.C) {
	// When placement targets a subnet whose space only has the :ipv6
	// variant and ip-family is not set, the provider must still detect
	// the violation. Previously the :ipv6 suffix was silently dropped
	// at the placement-dedup merge.
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
		},
	}}
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{
		bootstrap: false,
		subnets:   subnets,
	})
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.Spaces = &[]string{"beta"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1:ipv6": nil},
	}
	params.Placement = "subnet=subnet1"
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	_, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorMatches,
		`.*subnet "/path/to/subnet1" was selected via an IPv6-only space; set ip-family=dual to provision an IPv6 address`)
}

func (s *environSuite) TestStartInstanceIPv6SpaceConstraintDualFamily(c *tc.C) {
	// When ip-family=dual is set and the space contains only the :ipv6
	// variant, provisioning should succeed with IPv6 on the primary NIC.
	env := s.openEnviron(c)
	subnets := []*armnetwork.Subnet{{
		ID:   new("/path/to/subnet1"),
		Name: new("subnet1"),
		Properties: &armnetwork.SubnetPropertiesFormat{
			AddressPrefixes: []*string{new("192.168.0.0/20"), new("fd00::/64")},
		},
	}}
	s.sender = azuretesting.Senders{
		makeSender(".*/skus", armcompute.ResourceSKUsResult{Value: s.skus}),
		makeSender(".*/Canonical/.*/0001-com-ubuntu-server-jammy/skus", s.ubuntuServerSKUs),
		makeSender("/deployments/common", s.commonDeployment),
		makeSender("/virtualNetworks/juju-internal-network/subnets", armnetwork.SubnetListResult{
			Value: subnets,
		}),
		makeSender("/deployments/juju-06f00d-0", s.deployment),
	}
	s.requests = nil
	params := makeStartInstanceParams(c, s.controllerUUID, corebase.MakeDefaultBase("ubuntu", "22.04"))
	params.Constraints.IPFamily = to.Ptr(ipfamily.Dual)
	params.Constraints.Spaces = &[]string{"beta"}
	params.SubnetsToZones = []map[corenetwork.Id][]string{
		{"/path/to/subnet1:ipv6": nil},
	}
	params.InstanceConfig.AuthorizedKeys = s.authorizedKeyString(c)

	result, err := env.StartInstance(c.Context(), params)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.NotNil)

	s.assertStartInstanceRequests(c, s.requests, assertStartInstanceRequestsParams{
		imageReference:      &jammyImageReferenceGen2,
		diskSizeGB:          32,
		osProfile:           &s.linuxOsProfile,
		instanceType:        "Standard_A1",
		publicIP:            true,
		subnets:             []string{"/path/to/subnet1"},
		hasSpaceConstraints: true,
		dualStackIPFamily:   true,
	})
}

func (s *environSuite) TestConstraintsValidatorVocabulary(c *tc.C) {
	validator := s.constraintsValidator(c)
	_, err := validator.Validate(constraints.MustParse("arch=s390x"))
	c.Assert(err, tc.ErrorMatches,
		"invalid constraint value: arch=s390x\nvalid values are: amd64 arm64",
	)
	_, err = validator.Validate(constraints.MustParse("instance-type=t1.micro"))
	c.Assert(err, tc.ErrorMatches,
		"invalid constraint value: instance-type=t1.micro\nvalid values are: A1 D1 D2 D8ps_v5 Standard_A1 Standard_D1 Standard_D2 Standard_D8ps_v5",
	)
}

func (s *environSuite) TestConstraintsValidatorMerge(c *tc.C) {
	validator := s.constraintsValidator(c)
	cons, err := validator.Merge(
		constraints.MustParse("mem=3G arch=amd64"),
		constraints.MustParse("instance-type=D1"),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cons.String(), tc.Equals, "instance-type=D1")
}

func (s *environSuite) TestConstraintsConflict(c *tc.C) {
	validator := s.constraintsValidator(c)
	_, err := validator.Validate(constraints.MustParse("arch=amd64 instance-type=Standard_D1"))
	c.Assert(err, tc.ErrorIsNil)
	_, err = validator.Validate(constraints.MustParse("arch=arm64 instance-type=Standard_D1"))
	c.Assert(err, tc.ErrorMatches, `ambiguous constraints: "arch" overlaps with "instance-type": instance-type="Standard_D1" expected arch="amd64" not "arm64"`)
}

func (s *environSuite) constraintsValidator(c *tc.C) constraints.Validator {
	env := s.openEnviron(c)
	s.sender = azuretesting.Senders{s.resourceSKUsSender()}
	validator, err := env.ConstraintsValidator(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	return validator
}

func (s *environSuite) TestHasRegion(c *tc.C) {
	env := s.openEnviron(c)
	c.Assert(env, tc.Implements, new(simplestreams.HasRegion))
	cloudSpec, err := env.(simplestreams.HasRegion).Region()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cloudSpec, tc.Equals, simplestreams.CloudSpec{
		Region:   "westus",
		Endpoint: "https://api.azurestack.local",
	})
}

func (s *environSuite) TestDestroyHostedModel(c *tc.C) {
	env := s.openEnviron(c, testing.Attrs{"controller-uuid": uuid.MustNewUUID().String()})
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-"+testing.ModelTag.Id()[:8], nil), // DELETE
	}
	err := env.Destroy(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 1)
	c.Assert(s.requests[0].Method, tc.Equals, "DELETE")
}

func (s *environSuite) TestDestroyHostedModelCustomResourceGroup(c *tc.C) {
	env := s.openEnviron(c,
		testing.Attrs{"controller-uuid": uuid.MustNewUUID().String(), "resource-group-name": "foo"})
	res := []*armresources.GenericResourceExpanded{{
		ID:   new("id-0"),
		Name: new("juju-06f00d-0"),
		Type: new("Microsoft.Compute/virtualMachines"),
	}, {
		ID:   new("id-0"),
		Name: new("juju-06f00d-0-disk"),
		Type: new("Microsoft.Compute/disks"),
	}, {
		ID:   new("networkSecurityGroups/nsg-0"),
		Name: new("nsg-0"),
		Type: new("Microsoft.Network/networkSecurityGroups"),
	}, {
		ID:   new("vaults/secret-0"),
		Name: new("secret-0"),
		Type: new("Microsoft.KeyVault/vaults"),
	}}
	resourceListResult := armresources.ResourceListResult{Value: res}

	nic0IPConfiguration := makeIPConfiguration("192.168.0.4")
	nic0IPConfiguration.Properties.PublicIPAddress = &armnetwork.PublicIPAddress{}
	nic0 := makeNetworkInterface("nic-0", "juju-06f00d-0", nic0IPConfiguration)

	s.sender = azuretesting.Senders{
		makeSender(".*/providers", makeNetworkProviderResult()),                           // GET API versions
		makeSender(".*/resourceGroups/foo/resources.*", resourceListResult),               // GET
		makeSenderWithStatus(".*/deployments/juju-06f00d-0/cancel", http.StatusNoContent), // POST
		s.networkInterfacesSender(nic0),
		s.publicIPAddressesSender(makePublicIPAddress("pip-0", "juju-06f00d-0", "1.2.3.4")),
		makeSender(".*/virtualMachines/juju-06f00d-0", nil),                                                              // DELETE
		makeSender(".*/disks/juju-06f00d-0", nil),                                                                        // DELETE
		makeSender(".*/networkInterfaces/nic-0", nil),                                                                    // DELETE
		makeSender(".*/publicIPAddresses/pip-0", nil),                                                                    // DELETE
		makeSenderWithStatus(".*/deployments/juju-06f00d-0", http.StatusNoContent),                                       // DELETE
		s.makeErrorSender("/networkSecurityGroups/nsg-0", newAzureResponseError(c, http.StatusConflict, "InUse", ""), 1), // DELETE
		makeSender("/networkSecurityGroups/nsg-0", nil),                                                                  // DELETE
		makeSender(".*/vaults/secret-0", nil),                                                                            // DELETE
	}
	err := env.Destroy(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 13)
	c.Assert(s.requests[0].Method, tc.Equals, "GET")
	c.Assert(s.requests[1].Method, tc.Equals, "GET")
	c.Assert(s.requests[1].URL.Query().Get("$filter"), tc.Equals, fmt.Sprintf(
		"tagName eq 'juju-model-uuid' and tagValue eq '%s'",
		testing.ModelTag.Id(),
	))
	c.Assert(s.requests[9].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[10].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[11].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[12].Method, tc.Equals, "DELETE")
}

func (s *environSuite) TestDestroyHostedModelCustomResourceGroupFilterFallback(c *tc.C) {
	env := s.openEnviron(c,
		testing.Attrs{"controller-uuid": uuid.MustNewUUID().String(), "resource-group-name": "foo"})

	res := []*armresources.GenericResourceExpanded{{
		ID:   new("networkSecurityGroups/nsg-0"),
		Name: new("nsg-0"),
		Type: new("Microsoft.Network/networkSecurityGroups"),
	}, {
		ID:   new("networkSecurityGroups/nsg-1"),
		Name: new("nsg-1"),
		Type: new("Microsoft.Network/networkSecurityGroups"),
	}}
	resourceListResult := armresources.ResourceListResult{Value: res}

	// When the tag-filtered list returns nothing, deleteResourcesInGroup must
	// fall back to listing all resources and filtering client-side by tag.
	// Only resources tagged as belonging to this model are deleted.
	s.sender = azuretesting.Senders{
		makeSender(".*/providers", makeNetworkProviderResult()),                            // GET API versions
		makeSender(".*/resourceGroups/foo/resources.*", armresources.ResourceListResult{}), // GET with filter, empty
		makeSender(".*/resourceGroups/foo/resources.*", resourceListResult),                // GET without filter
		makeSender(".*/networkSecurityGroups/nsg-0", armresources.GenericResource{ // GET resource by ID (model)
			Tags: map[string]*string{tags.JujuModel: new(testing.ModelTag.Id())},
		}),
		makeSender(".*/networkSecurityGroups/nsg-1", armresources.GenericResource{ // GET resource by ID (foreign model)
			Tags: map[string]*string{tags.JujuModel: new("00000000-0000-0000-0000-000000000000")},
		}),
		makeSender("/networkSecurityGroups/nsg-0", nil), // DELETE
	}
	err := env.Destroy(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 6)
	c.Assert(s.requests[0].Method, tc.Equals, "GET")
	c.Assert(s.requests[1].Method, tc.Equals, "GET")
	c.Assert(s.requests[1].URL.Query().Get("$filter"), tc.Equals, fmt.Sprintf(
		"tagName eq 'juju-model-uuid' and tagValue eq '%s'",
		testing.ModelTag.Id(),
	))
	c.Assert(s.requests[2].Method, tc.Equals, "GET")
	_, hasFilter := s.requests[2].URL.Query()["$filter"]
	c.Assert(hasFilter, tc.IsFalse)
	c.Assert(s.requests[3].Method, tc.Equals, "GET")
	c.Assert(s.requests[3].URL.Query().Get("api-version"), tc.Equals, "2021-12-01")
	c.Assert(s.requests[4].Method, tc.Equals, "GET")
	c.Assert(s.requests[5].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[5].URL.Query().Get("api-version"), tc.Equals, "2021-12-01")
}

func (s *environSuite) TestDestroyHostedModelCustomResourceGroupInUseRetry(c *tc.C) {
	env := s.openEnviron(c,
		testing.Attrs{"controller-uuid": uuid.MustNewUUID().String(), "resource-group-name": "foo"})

	res := []*armresources.GenericResourceExpanded{{
		ID:   new("networkSecurityGroups/nsg-0"),
		Name: new("nsg-0"),
		Type: new("Microsoft.Network/networkSecurityGroups"),
	}, {
		ID:   new("networkSecurityGroups/nsg-1"),
		Name: new("nsg-1"),
		Type: new("Microsoft.Network/networkSecurityGroups"),
	}}
	resourceListResult := armresources.ResourceListResult{Value: res}

	inUseErr := newAzureResponseError(c, http.StatusConflict, "InUse", "in use")

	// On the first pass one NSG is deleted while the other is in use, so the
	// pre-sized remainingResources slice contains a nil hole that must be
	// compacted before the second pass retries the in-use resource. The first
	// DELETE to arrive returns InUse regardless of which NSG it targets.
	s.sender = azuretesting.Senders{
		makeSender(".*/providers", makeNetworkProviderResult()),             // GET API versions
		makeSender(".*/resourceGroups/foo/resources.*", resourceListResult), // GET with filter
		s.makeErrorSender("/networkSecurityGroups/nsg-[01]", inUseErr, 1),   // DELETE (InUse), pass 1
		makeSender("/networkSecurityGroups/nsg-[01]", nil),                  // DELETE (ok), pass 1
		makeSender("/networkSecurityGroups/nsg-[01]", nil),                  // DELETE (ok), pass 2
	}
	err := env.Destroy(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 5)
	c.Assert(s.requests[0].Method, tc.Equals, "GET")
	c.Assert(s.requests[1].Method, tc.Equals, "GET")
	c.Assert(s.requests[2].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[3].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[4].Method, tc.Equals, "DELETE")
}

func (s *environSuite) TestDestroyHostedModelCustomResourceGroupMultipleTypes(c *tc.C) {
	env := s.openEnviron(c,
		testing.Attrs{"controller-uuid": uuid.MustNewUUID().String(), "resource-group-name": "foo"})

	res := []*armresources.GenericResourceExpanded{{
		ID:   new("networkSecurityGroups/nsg-0"),
		Name: new("nsg-0"),
		Type: new("Microsoft.Network/networkSecurityGroups"),
	}, {
		ID:   new("storageAccounts/sa-0"),
		Name: new("sa-0"),
		Type: new("Microsoft.Storage/storageAccounts"),
	}}
	resourceListResult := armresources.ResourceListResult{Value: res}

	providers := armresources.ProviderListResult{Value: []*armresources.Provider{{
		Namespace: new("Microsoft.Network"),
		ResourceTypes: []*armresources.ProviderResourceType{{
			ResourceType: new("networkSecurityGroups"),
			APIVersions:  to.SliceOfPtrs("2021-12-01"),
		}},
	}, {
		Namespace: new("Microsoft.Storage"),
		ResourceTypes: []*armresources.ProviderResourceType{{
			ResourceType: new("storageAccounts"),
			APIVersions:  to.SliceOfPtrs("2023-01-01"),
		}},
	}}}

	// The two resources are deleted concurrently, each using the API version
	// matching its own type.
	deleteSender := &azuretesting.MockSender{}
	deleteSender.PathPattern = "(networkSecurityGroups/nsg-0|storageAccounts/sa-0)"
	deleteSender.AppendResponse(azuretesting.NewResponse()) //nolint:bodyclose
	deleteSender.AppendResponse(azuretesting.NewResponse()) //nolint:bodyclose

	s.sender = azuretesting.Senders{
		makeSender(".*/providers", providers),                               // GET API versions
		makeSender(".*/resourceGroups/foo/resources.*", resourceListResult), // GET with filter
		deleteSender,
	}
	err := env.Destroy(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 4)

	deleteVersions := make(map[string]string)
	for _, req := range s.requests {
		if req.Method == "DELETE" {
			deleteVersions[req.URL.Path] = req.URL.Query().Get("api-version")
		}
	}
	c.Assert(deleteVersions, tc.DeepEquals, map[string]string{
		"/networkSecurityGroups/nsg-0": "2021-12-01",
		"/storageAccounts/sa-0":        "2023-01-01",
	})
}

func (s *environSuite) TestDestroyHostedModelWithInvalidCredential(c *tc.C) {
	env := s.openEnviron(c, testing.Attrs{"controller-uuid": uuid.MustNewUUID().String()})
	s.createSenderWithUnauthorisedStatusCode(c)
	c.Assert(s.invalidatedCredential, tc.IsFalse)
	err := env.Destroy(c.Context())
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)
	c.Assert(s.requests, tc.HasLen, 1)
	c.Assert(s.requests[0].Method, tc.Equals, "DELETE")
}

func (s *environSuite) TestDestroyController(c *tc.C) {
	groups := []*armresources.ResourceGroup{{
		Name: new("group1"),
	}, {
		Name: new("group2"),
	}}
	result := armresources.ResourceGroupListResult{Value: groups}

	env := s.openEnviron(c)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups", result),                        // GET
		makeSender(".*/resourcegroups/group[12]", nil),                 // DELETE
		makeSender(".*/resourcegroups/group[12]", nil),                 // DELETE
		makeSender(".*/roleDefinitions*", nil),                         // GET
		makeSender(".*/roleAssignments*", nil),                         // GET
		makeSender(".*/userAssignedIdentities/juju-controller-*", nil), // DELETE
	}
	err := env.DestroyController(c.Context(), s.controllerUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(s.requests, tc.HasLen, 6)
	c.Assert(s.requests[0].Method, tc.Equals, "GET")
	c.Assert(s.requests[0].URL.Query().Get("$filter"), tc.Equals, fmt.Sprintf(
		"tagName eq 'juju-controller-uuid' and tagValue eq '%s'",
		testing.ControllerTag.Id(),
	))
	c.Assert(s.requests[1].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[2].Method, tc.Equals, "DELETE")

	// Groups are deleted concurrently, so there's no known order.
	groupsDeleted := []string{
		path.Base(s.requests[1].URL.Path),
		path.Base(s.requests[2].URL.Path),
	}
	c.Assert(groupsDeleted, tc.SameContents, []string{"group1", "group2"})

	c.Assert(s.requests[3].Method, tc.Equals, "GET")
	c.Assert(s.requests[4].Method, tc.Equals, "GET")
	c.Assert(s.requests[5].Method, tc.Equals, "DELETE")
	c.Assert(path.Base(s.requests[5].URL.Path), tc.Equals, "juju-controller-"+testing.ControllerTag.Id())
}

func (s *environSuite) TestDestroyControllerCustomResourceGroup(c *tc.C) {
	env := s.openEnviron(c, testing.Attrs{"resource-group-name": "foo"})
	resources := armresources.ResourceListResult{
		Value: []*armresources.GenericResourceExpanded{{
			ID:   new("networkSecurityGroups/nsg-0"),
			Name: new("nsg-0"),
			Type: new("Microsoft.Network/networkSecurityGroups"),
		}},
	}

	s.sender = azuretesting.Senders{
		makeSender(".*/providers", makeNetworkProviderResult()),        // GET API versions
		makeSender(".*/resourceGroups/foo/resources.*", resources),     // GET
		makeSender("/networkSecurityGroups/nsg-0", nil),                // DELETE
		makeSender(".*/roleDefinitions*", nil),                         // GET
		makeSender(".*/roleAssignments*", nil),                         // GET
		makeSender(".*/userAssignedIdentities/juju-controller-*", nil), // DELETE
	}

	err := env.DestroyController(c.Context(), s.controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 6)
	c.Check(s.requests[0].Method, tc.Equals, "GET")
	c.Check(s.requests[1].Method, tc.Equals, "GET")
	c.Check(s.requests[1].URL.Query().Get("$filter"), tc.Equals, fmt.Sprintf(
		"tagName eq 'juju-model-uuid' and tagValue eq '%s'",
		testing.ModelTag.Id(),
	))
	c.Check(s.requests[2].Method, tc.Equals, "DELETE")
	c.Check(s.requests[2].URL.Path, tc.Equals, "/networkSecurityGroups/nsg-0")
	c.Check(s.requests[2].URL.Query().Get("api-version"), tc.Equals, "2021-12-01")
}

func (s *environSuite) TestDestroyControllerManagedIdentityDeleteSuccess(c *tc.C) {
	groups := []*armresources.ResourceGroup{{
		Name: new("group1"),
	}}
	result := armresources.ResourceGroupListResult{Value: groups}

	var logWriter loggo.TestWriter
	writerName := "TestDestroyControllerManagedIdentityDeleteSuccess"
	c.Assert(loggo.RegisterWriter(writerName, &logWriter), tc.ErrorIsNil)
	defer func() {
		loggo.RemoveWriter(writerName)
	}()

	env := s.openEnviron(c)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups", result),                        // GET
		makeSender(".*/resourcegroups/group1", nil),                    // DELETE
		makeSender(".*/roleDefinitions*", nil),                         // GET
		makeSender(".*/roleAssignments*", nil),                         // GET
		makeSender(".*/userAssignedIdentities/juju-controller-*", nil), // DELETE (success)
	}
	err := env.DestroyController(c.Context(), s.controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 5)

	for _, entry := range logWriter.Log() {
		c.Check(entry.Message, tc.Not(tc.Matches), ".*cannot delete managed identity.*")
	}
}

func (s *environSuite) TestDestroyControllerManagedIdentityDeleteError(c *tc.C) {
	groups := []*armresources.ResourceGroup{{
		Name: new("group1"),
	}}
	result := armresources.ResourceGroupListResult{Value: groups}

	var logWriter loggo.TestWriter
	writerName := "TestDestroyControllerManagedIdentityDeleteError"
	c.Assert(loggo.RegisterWriter(writerName, &logWriter), tc.ErrorIsNil)
	defer func() {
		loggo.RemoveWriter(writerName)
	}()

	identityDeleteErr := newAzureResponseError(c, http.StatusForbidden, "Forbidden", "access denied")

	env := s.openEnviron(c)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups", result),                                                // GET
		makeSender(".*/resourcegroups/group1", nil),                                            // DELETE
		makeSender(".*/roleDefinitions*", nil),                                                 // GET
		makeSender(".*/roleAssignments*", nil),                                                 // GET
		s.makeErrorSender(".*/userAssignedIdentities/juju-controller-*", identityDeleteErr, 1), // DELETE (error)
	}
	err := env.DestroyController(c.Context(), s.controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 5)

	var found bool
	expectedMsg := `cannot delete managed identity "juju-controller-` + testing.ControllerTag.Id() + `"`
	for _, entry := range logWriter.Log() {
		if entry.Level == loggo.WARNING && strings.Contains(entry.Message, expectedMsg) {
			found = true
			break
		}
	}
	c.Check(found, tc.IsTrue)
}

func (s *environSuite) TestDestroyControllerManagedIdentityDeleteNotFound(c *tc.C) {
	groups := []*armresources.ResourceGroup{{
		Name: new("group1"),
	}}
	result := armresources.ResourceGroupListResult{Value: groups}

	var logWriter loggo.TestWriter
	writerName := "TestDestroyControllerManagedIdentityDeleteNotFound"
	c.Assert(loggo.RegisterWriter(writerName, &logWriter), tc.ErrorIsNil)
	defer func() {
		loggo.RemoveWriter(writerName)
	}()

	identityDeleteErr := newAzureResponseError(c, http.StatusNotFound, "NotFound", "not found")

	env := s.openEnviron(c)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups", result),                                                // GET
		makeSender(".*/resourcegroups/group1", nil),                                            // DELETE
		makeSender(".*/roleDefinitions*", nil),                                                 // GET
		makeSender(".*/roleAssignments*", nil),                                                 // GET
		s.makeErrorSender(".*/userAssignedIdentities/juju-controller-*", identityDeleteErr, 1), // DELETE (not found)
	}
	err := env.DestroyController(c.Context(), s.controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.requests, tc.HasLen, 5)

	for _, entry := range logWriter.Log() {
		c.Check(entry.Message, tc.Not(tc.Matches), ".*cannot delete managed identity.*")
	}
}

func (s *environSuite) TestDestroyControllerWithInvalidCredential(c *tc.C) {
	env := s.openEnviron(c)
	s.createSenderWithUnauthorisedStatusCode(c)

	c.Assert(s.invalidatedCredential, tc.IsFalse)
	err := env.DestroyController(c.Context(), s.controllerUUID)
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)

	c.Assert(s.requests, tc.HasLen, 1)
	c.Assert(s.requests[0].Method, tc.Equals, "GET")
	c.Assert(s.requests[0].URL.Query().Get("$filter"), tc.Equals, fmt.Sprintf(
		"tagName eq 'juju-controller-uuid' and tagValue eq '%s'",
		testing.ControllerTag.Id(),
	))
}

func (s *environSuite) TestDestroyControllerErrors(c *tc.C) {
	groups := []*armresources.ResourceGroup{
		{Name: new("group1")},
		{Name: new("group2")},
	}
	result := armresources.ResourceGroupListResult{Value: groups}

	makeErrorSender := func(err string) *azuretesting.MockSender {
		errorSender := s.makeErrorSender(".*/resourcegroups/group[12].*", errors.New(err), 2)
		return errorSender
	}

	env := s.openEnviron(c)
	s.requests = nil
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups", result), // GET
		makeErrorSender("foo"),                  // DELETE
		makeErrorSender("bar"),                  // DELETE
	}
	destroyErr := env.DestroyController(c.Context(), s.controllerUUID)
	// checked below, once we know the order of deletions.

	c.Assert(s.requests, tc.HasLen, 3)
	c.Assert(s.requests[0].Method, tc.Equals, "GET")
	c.Assert(s.requests[1].Method, tc.Equals, "DELETE")
	c.Assert(s.requests[2].Method, tc.Equals, "DELETE")

	// Groups are deleted concurrently, so there's no known order.
	groupsDeleted := []string{
		path.Base(s.requests[1].URL.Path),
		path.Base(s.requests[2].URL.Path),
	}
	c.Assert(groupsDeleted, tc.SameContents, []string{"group1", "group2"})

	c.Check(destroyErr, tc.ErrorMatches,
		`deleting resource group "group1":.*; `+
			`deleting resource group "group2":.*`)
	c.Check(destroyErr, tc.ErrorMatches, ".*(foo|bar).*")
}

func (s *environSuite) TestInstanceInformation(c *tc.C) {
	env := s.openEnviron(c)
	s.sender = s.startInstanceSenders(c, startInstanceSenderParams{bootstrap: false})
	types, err := env.InstanceTypes(c.Context(), constraints.Value{})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(types.InstanceTypes, tc.HasLen, 6)

	cons := constraints.MustParse("mem=4G")
	types, err = env.InstanceTypes(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(types.InstanceTypes, tc.HasLen, 4)
}

func (s *environSuite) TestInstanceInformationWithInvalidCredential(c *tc.C) {
	env := s.openEnviron(c)
	s.createSenderWithUnauthorisedStatusCode(c)

	c.Assert(s.invalidatedCredential, tc.IsFalse)
	_, err := env.InstanceTypes(c.Context(), constraints.Value{})
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)
}

func (s *environSuite) TestAdoptResources(c *tc.C) {
	providersResult := makeProvidersResult()
	resourcesResult := makeResourcesResult()

	res1 := resourcesResult.Value[0]
	res1.Properties = &map[string]any{"has-properties": true}

	res2 := resourcesResult.Value[1]
	res2.Properties = &map[string]any{"has-properties": true}

	env := s.openEnviron(c)

	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		makeSender(".*/resourcegroups/juju-testmodel-.*", nil),

		makeSender(".*/providers", providersResult),
		makeSender(".*/resourceGroups/juju-testmodel-.*/resources", resourcesResult),

		// First request is the get, second is the update. (The
		// lowercase resourcegroups here is a quirk of the
		// autogenerated Go SDK.)
		makeSender(".*/resourcegroups/.*/providers/Beck.Replica/liars/scissor/boxing-day-blues", res1),
		makeSender(".*/resourcegroups/.*/providers/Beck.Replica/liars/scissor/boxing-day-blues", res1),

		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.2.4"))
	c.Assert(err, tc.ErrorIsNil)

	// Check that properties and tags are preserved and the correct
	// API version is sent.
	checkAPIVersion := func(ix uint, expectedMethod, expectedVersion string) {
		req := s.requests[ix]
		c.Check(req.Method, tc.Equals, expectedMethod)
		c.Check(req.URL.Query().Get("api-version"), tc.Equals, expectedVersion)
	}
	// Resource group get and update.
	checkAPIVersion(0, "GET", "2021-04-01")
	checkAPIVersion(1, "PUT", "2021-04-01")
	// Resources.
	checkAPIVersion(4, "GET", "2021-07-01")
	checkAPIVersion(5, "PUT", "2021-07-01")
	checkAPIVersion(6, "GET", "2021-07-01")
	checkAPIVersion(7, "PUT", "2021-07-01")

	checkTagsAndProperties := func(ix uint) {
		req := s.requests[ix]
		data := make([]byte, req.ContentLength)
		_, err := req.Body.Read(data)
		c.Assert(err, tc.ErrorIsNil)

		var resource armresources.GenericResource
		err = json.Unmarshal(data, &resource)
		c.Assert(err, tc.ErrorIsNil)

		rTags := resource.Tags
		c.Check(toValue(rTags["something else"]), tc.Equals, "good")
		c.Check(toValue(rTags[tags.JujuController]), tc.Equals, "new-controller")
		c.Check(resource.Properties, tc.DeepEquals, map[string]any{"has-properties": true})
	}
	checkTagsAndProperties(5)
	checkTagsAndProperties(7)

	// Also check the tags are right for the resource group.
	req := s.requests[1] // the resource group update.
	data := make([]byte, req.ContentLength)
	_, err = req.Body.Read(data)
	c.Assert(err, tc.ErrorIsNil)
	var group armresources.ResourceGroup
	err = json.Unmarshal(data, &group)
	c.Assert(err, tc.ErrorIsNil)

	// Check that the provisioning state wasn't sent back.
	c.Check((*group.Properties).ProvisioningState, tc.IsNil)

	gTags := group.Tags
	c.Check(toValue(gTags["something else"]), tc.Equals, "good")
	c.Check(toValue(gTags[tags.JujuController]), tc.Equals, "new-controller")
	c.Check(toValue(gTags[tags.JujuModel]), tc.Equals, "deadbeef-0bad-400d-8000-4b1d0d06f00d")
}

func makeProvidersResult() armresources.ProviderListResult {
	providers := []*armresources.Provider{{
		Namespace: new("Beck.Replica"),
		ResourceTypes: []*armresources.ProviderResourceType{{
			ResourceType: new("battles/ladida"),
			APIVersions:  to.SliceOfPtrs("2016-12-15", "2014-02-02"),
		}, {
			ResourceType: new("liars/scissor"),
			APIVersions:  to.SliceOfPtrs("2021-07-01", "2015-03-02"),
		}},
	}, {
		Namespace: new("Tuneyards.Bizness"),
		ResourceTypes: []*armresources.ProviderResourceType{{
			ResourceType: new("slaves/debbie"),
			APIVersions:  to.SliceOfPtrs("2016-12-14", "2014-04-02"),
		}, {
			ResourceType: new("micachu"),
			APIVersions:  to.SliceOfPtrs("2021-07-01", "2015-05-02"),
		}},
	}}
	return armresources.ProviderListResult{Value: providers}
}

func makeNetworkProviderResult() armresources.ProviderListResult {
	return armresources.ProviderListResult{Value: []*armresources.Provider{{
		Namespace: new("Microsoft.Network"),
		ResourceTypes: []*armresources.ProviderResourceType{{
			ResourceType: new("networkSecurityGroups"),
			APIVersions:  to.SliceOfPtrs("2021-12-01"),
		}, {
			ResourceType: new("virtualNetworks"),
			APIVersions:  to.SliceOfPtrs("2021-12-01"),
		}},
	}}}
}

func makeResourcesResult() armresources.ResourceListResult {
	theResources := []*armresources.GenericResourceExpanded{{
		ID:       new("/subscriptions/foo/resourcegroups/bar/providers/Beck.Replica/liars/scissor/boxing-day-blues"),
		Name:     new("boxing-day-blues"),
		Type:     new("Beck.Replica/liars/scissor"),
		Location: new("westus"),
		Tags: map[string]*string{
			tags.JujuController: new("old-controller"),
			"something else":    new("good"),
		},
	}, {
		ID:       new("/subscriptions/foo/resourcegroups/bar/providers/Tuneyards.Bizness/micachu/drop-dead"),
		Name:     new("drop-dead"),
		Type:     new("Tuneyards.Bizness/micachu"),
		Location: new("westus"),
		Tags: map[string]*string{
			tags.JujuController: new("old-controller"),
			"something else":    new("good"),
		},
	}}
	return armresources.ResourceListResult{Value: theResources}
}

func makeResourceGroupResult() *armresources.ResourceGroup {
	return &armresources.ResourceGroup{
		Name:     new("charles"),
		Location: new("westus"),
		Properties: &armresources.ResourceGroupProperties{
			ProvisioningState: new("very yes"),
		},
		Tags: map[string]*string{
			tags.JujuController: new("old-controller"),
			tags.JujuModel:      new("deadbeef-0bad-400d-8000-4b1d0d06f00d"),
			"something else":    new("good"),
		},
	}
}

func (s *environSuite) TestAdoptResourcesErrorGettingGroup(c *tc.C) {
	env := s.openEnviron(c)
	sender := s.makeErrorSender(
		".*/resourcegroups/juju-testmodel-.*",
		errors.New("uhoh"),
		4)
	s.sender = azuretesting.Senders{sender}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.0.0"))
	c.Assert(err, tc.ErrorMatches, ".*uhoh$")
	c.Assert(s.requests, tc.HasLen, 1)
}

func (s *environSuite) TestAdoptResourcesErrorUpdatingGroup(c *tc.C) {
	env := s.openEnviron(c)
	errorSender := s.makeErrorSender(
		".*/resourcegroups/juju-testmodel-.*",
		errors.New("uhoh"),
		2)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		errorSender,
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.0.0"))
	c.Assert(err, tc.ErrorMatches, ".*uhoh$")
	c.Assert(s.requests, tc.HasLen, 2)
}

func (s *environSuite) TestAdoptResourcesErrorGettingVersions(c *tc.C) {
	env := s.openEnviron(c)
	errorSender := s.makeErrorSender(
		".*/providers",
		errors.New("uhoh"),
		2)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		makeSender(".*/resourcegroups/juju-testmodel-.*", nil),
		errorSender,
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.0.0"))
	c.Assert(err, tc.ErrorMatches, ".*uhoh$")
	c.Assert(s.requests, tc.HasLen, 3)
}

func (s *environSuite) TestAdoptResourcesErrorListingResources(c *tc.C) {
	env := s.openEnviron(c)
	errorSender := s.makeErrorSender(
		".*/resourceGroups/juju-testmodel-.*/resources",
		errors.New("ouch!"),
		2)
	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		makeSender(".*/resourcegroups/juju-testmodel-.*", nil),
		makeSender(".*/providers", armresources.ProviderListResult{}),
		errorSender,
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.0.0"))
	c.Assert(err, tc.ErrorMatches, ".*ouch!$")
	c.Assert(s.requests, tc.HasLen, 4)
}

func (s *environSuite) TestAdoptResourcesWithInvalidCredential(c *tc.C) {
	env := s.openEnviron(c)
	s.createSenderWithUnauthorisedStatusCode(c)

	c.Assert(s.invalidatedCredential, tc.IsFalse)
	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.0.0"))
	c.Assert(err, tc.NotNil)
	c.Assert(s.invalidatedCredential, tc.IsTrue)
}

func (s *environSuite) TestAdoptResourcesNoUpdateNeeded(c *tc.C) {
	providersResult := makeProvidersResult()
	resourcesResult := makeResourcesResult()

	// Give the first resource the right controller tag so it doesn't need updating.
	res1 := resourcesResult.Value[0]
	res1.Tags[tags.JujuController] = new("new-controller")
	res2 := resourcesResult.Value[1]

	env := s.openEnviron(c)

	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		makeSender(".*/resourcegroups/juju-testmodel-.*", nil),
		makeSender(".*/providers", providersResult),
		makeSender(".*/resourceGroups/juju-testmodel-.*/resources", resourcesResult),

		// Doesn't bother updating res1, continues to do res2.
		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.2.4"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.requests, tc.HasLen, 6)
}

func (s *environSuite) TestAdoptResourcesErrorGettingFullResource(c *tc.C) {
	providersResult := makeProvidersResult()
	resourcesResult := makeResourcesResult()

	res2 := resourcesResult.Value[1]

	env := s.openEnviron(c)

	errorSender := s.makeErrorSender(
		".*/resourcegroups/.*/providers/Beck.Replica/liars/scissor/boxing-day-blues",
		errors.New("flagrant error! virus=very yes"),
		1)

	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		makeSender(".*/resourcegroups/juju-testmodel-.*", nil),
		makeSender(".*/providers", providersResult),
		makeSender(".*/resourceGroups/juju-testmodel-.*/resources", resourcesResult),

		// The first resource yields an error but the update continues.
		errorSender,

		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.2.4"))
	c.Check(err, tc.ErrorMatches, `failed to update controller for some resources: \[boxing-day-blues\]`)
	c.Check(s.requests, tc.HasLen, 7)
}

func (s *environSuite) TestAdoptResourcesErrorUpdating(c *tc.C) {
	providersResult := makeProvidersResult()
	resourcesResult := makeResourcesResult()

	res1 := resourcesResult.Value[0]
	res2 := resourcesResult.Value[1]

	env := s.openEnviron(c)

	errorSender := s.makeErrorSender(
		".*/resourcegroups/.*/providers/Beck.Replica/liars/scissor/boxing-day-blues",
		errors.New("oopsie"),
		2)

	s.sender = azuretesting.Senders{
		makeSender(".*/resourcegroups/juju-testmodel-.*", makeResourceGroupResult()),
		makeSender(".*/resourcegroups/juju-testmodel-.*", nil),
		makeSender(".*/providers", providersResult),
		makeSender(".*/resourceGroups/juju-testmodel-.*/resources", resourcesResult),

		// Updating the first resource yields an error but the update continues.
		makeSender(".*/resourcegroups/.*/providers/Beck.Replica/liars/scissor/boxing-day-blues", res1),
		errorSender,

		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
		makeSender(".*/resourcegroups/.*/providers/Tuneyards.Bizness/micachu/drop-dead", res2),
	}

	err := env.AdoptResources(c.Context(), "new-controller", semversion.MustParse("1.2.4"))
	c.Check(err, tc.ErrorMatches, `failed to update controller for some resources: \[boxing-day-blues\]`)
	c.Check(s.requests, tc.HasLen, 8)
}

func (s *environSuite) TestStartInstanceEncryptedRootDiskExistingDES(c *tc.C) {
	rootDiskParams := map[string]any{
		"encrypted":                "true",
		"disk-encryption-set-name": "my-disk-encryption-set",
	}
	s.assertStartInstance(c, nil, rootDiskParams, true, false, false, false)
}

func (s *environSuite) TestStartInstanceEncryptedRootDisk(c *tc.C) {
	rootDiskParams := map[string]any{
		"encrypted":                "true",
		"disk-encryption-set-name": "my-disk-encryption-set",
		"vault-name-prefix":        "my-vault",
		"vault-key-name":           "shhhh",
	}
	s.assertStartInstance(c, nil, rootDiskParams, true, false, false, false)
}

func (s *environSuite) TestGetArchFromResourceSKUARM64(c *tc.C) {
	arch := azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("standardDPSv5Family"),
	})
	c.Assert(arch, tc.Equals, corearch.ARM64)

	arch = azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("standardDPLSv5Family"),
	})
	c.Assert(arch, tc.Equals, corearch.ARM64)

	arch = azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("standardEPSv5Family"),
	})
	c.Assert(arch, tc.Equals, corearch.ARM64)
}

func (s *environSuite) TestGetArchFromResourceSKUCapability(c *tc.C) {
	// The CpuArchitectureType capability decides the architecture, whatever
	// the family. The v6 and local disk v5 families below are Arm64 based but
	// are not in the fallback family list.
	for _, family := range []string{
		"standardDPSv6Family",
		"standardDPLSv6Family",
		"standardDPDSv6Family",
		"standardEPDSv6Family",
		"standardDPDSv5Family",
	} {
		arch := azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
			Family: new(family),
			Capabilities: []*armcompute.ResourceSKUCapabilities{{
				Name:  new("vCPUs"),
				Value: new("4"),
			}, {
				Name:  new("CpuArchitectureType"),
				Value: new("Arm64"),
			}},
		})
		c.Check(arch, tc.Equals, corearch.ARM64, tc.Commentf("family %s", family))
	}

	arch := azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("standardDSv5Family"),
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("CpuArchitectureType"),
			Value: new("x64"),
		}},
	})
	c.Assert(arch, tc.Equals, corearch.AMD64)

	// An unknown value falls back to the family list.
	arch = azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("standardDPSv5Family"),
		Capabilities: []*armcompute.ResourceSKUCapabilities{{
			Name:  new("CpuArchitectureType"),
			Value: new(""),
		}},
	})
	c.Assert(arch, tc.Equals, corearch.ARM64)
}

func (s *environSuite) TestGetArchFromResourceSKUAMD64(c *tc.C) {
	arch := azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new(""),
	})
	c.Assert(arch, tc.Equals, corearch.AMD64)

	arch = azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("StandardNCadsH100v5Family"),
	})
	c.Assert(arch, tc.Equals, corearch.AMD64)

	arch = azure.GetArchFromResourceSKU(&armcompute.ResourceSKU{
		Family: new("StandardNCADSA100v4Family"),
	})
	c.Assert(arch, tc.Equals, corearch.AMD64)
}

func (s *environSuite) TestSupportsRulesWithIPV6CIDRs(c *tc.C) {
	env := s.openEnviron(c)

	// Azure should support IPv6 CIDRs in firewall rules.
	fwQuerier, ok := env.(environs.FirewallFeatureQuerier)
	c.Assert(ok, tc.IsTrue)

	supported, err := fwQuerier.SupportsRulesWithIPV6CIDRs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(supported, tc.IsTrue)
}
