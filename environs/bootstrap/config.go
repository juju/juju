// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/juju/errors"
	"github.com/juju/schema"
	"github.com/juju/utils/v4"
	"golang.org/x/crypto/ssh"

	"github.com/juju/juju/caas"
	"github.com/juju/juju/controller"
	coreconfig "github.com/juju/juju/core/config"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/internal/configschema"
	"github.com/juju/juju/internal/pki"
	internalssh "github.com/juju/juju/internal/ssh"
	"github.com/juju/juju/juju/osenv"
)

const (
	// AdminSecretKey is the attribute key for the administrator password.
	AdminSecretKey = "admin-secret"

	// authorizedKeysDelimiter denotes the delimiter used when reading the value
	// for [AuthorizedKeysKey] to separate multiple ssh public keys.
	authorizedKeysDelimiter = ';'

	// AuthorizedKeysKey is the key used for supplying additional authorized
	// keys to be allowed to the controller model during bootstrap.
	AuthorizedKeysKey = "authorized-keys"

	// AuthorizedKeysPathKey is the key used for supplying a path to an
	// authorized key file that will be used for adding additional authorized
	// keys to the controller model during bootstrap.
	AuthorizedKeysPathKey = AuthorizedKeysKey + "-path"

	// CACertKey is the attribute key for the controller's CA certificate.
	CACertKey = "ca-cert"

	// CAPrivateKeyKey is the key for the controller's CA certificate private key.
	CAPrivateKeyKey = "ca-private-key"

	// SSHServerHostKey is the host key used for the embedded SSH server.
	SSHServerHostKeyKey = "ssh-server-host-key"

	// ControllerQualifierKey is the attribute key for the name used to qualify
	// the controller model as "<name>@jaas", so that it can be exposed
	// through JAAS.
	ControllerQualifierKey = "controller-qualifier"

	// BootstrapTimeoutKey is the attribute key for the amount of time to wait
	// for bootstrap to complete.
	BootstrapTimeoutKey = "bootstrap-timeout"

	// BootstrapRetryDelayKey is the attribute key for the amount of time
	// in between attempts to connect to a bootstrap machine address.
	BootstrapRetryDelayKey = "bootstrap-retry-delay"

	// BootstrapAddressesDelayKey is the attribute key for the amount of
	// time in between refreshing the bootstrap machine addresses.
	BootstrapAddressesDelayKey = "bootstrap-addresses-delay"

	// ControllerServiceType is for k8s controllers to override
	// the opinionated service type for a given cluster.
	ControllerServiceType = "controller-service-type"

	// ControllerExternalName sets the external name
	// for a k8s controller of type external.
	ControllerExternalName = "controller-external-name"

	// ControllerExternalIPs is used to specify a comma separated
	// list of external IPs for a k8s controller of type external.
	ControllerExternalIPs = "controller-external-ips"

	// WorkloadStorageKey was the 3.x cloud config attribute recording the
	// name of the Kubernetes storage class used to provision workload
	// storage for a Kubernetes cloud. The key is removed in 4.0: it is
	// registered here only so 3.x cloud definitions are routed (and
	// ignored, with a warning) rather than leaking into model config.
	// Workload storage is nominated with the
	// storage-default-filesystem-source model config and a matching
	// storage pool. The same value is defined, with the Kubernetes
	// provider context, in internal/provider/kubernetes/constants.
	WorkloadStorageKey = "workload-storage"

	// OperatorStorageKey was the 3.x cloud config attribute used to record
	// the storage class for operator (podspec) storage. Operator storage is
	// no longer supported; the key is registered here only so 3.x cloud
	// definitions are routed (and ignored) rather than leaking into model
	// config. The same value is defined in
	// internal/provider/kubernetes/constants.
	OperatorStorageKey = "operator-storage"
)

const (
	// Attribute Defaults

	// DefaultBootstrapSSHTimeout is the amount of time to wait
	// contacting a controller, in seconds.
	DefaultBootstrapSSHTimeout = 1200

	// DefaultBootstrapSSHRetryDelay is the amount of time between
	// attempts to connect to an address, in seconds.
	DefaultBootstrapSSHRetryDelay = 5

	// DefaultBootstrapSSHAddressesDelay is the amount of time betwee
	// refreshing the addresses, in seconds. Not too frequent, as we
	// refresh addresses from the provider each time.
	DefaultBootstrapSSHAddressesDelay = 10
)

// JAASQualifierDomain is the domain appended to the controller-qualifier
// value to form the controller model qualifier. The domain is reserved by
// JAAS, so a controller model can't collide with a real user's models.
const JAASQualifierDomain = "jaas"

// BootstrapConfigAttributes are attributes which may be defined by the
// user at bootstrap time, but should not be present in general controller
// config or model config.
var BootstrapConfigAttributes = []string{
	AdminSecretKey,
	AuthorizedKeysKey,
	AuthorizedKeysPathKey,
	CACertKey,
	CAPrivateKeyKey,
	SSHServerHostKeyKey,
	ControllerQualifierKey,
	BootstrapTimeoutKey,
	BootstrapRetryDelayKey,
	BootstrapAddressesDelayKey,
	ControllerServiceType,
	ControllerExternalName,
	ControllerExternalIPs,
	WorkloadStorageKey,
	OperatorStorageKey,
}

// BootstrapConfigSchema returns the schema used for config items during
// bootstrap.
func BootstrapConfigSchema() configschema.Fields {
	return configschema.Fields{
		// TODO (tlm): It is unclear why we define this schema twice in this file.
		// Take a look at [configSchema] that repeats this information again and is
		// what is actually used by this file. This information is purely used for
		// display purposed in help for the bootstrap command.
		//
		// Ideally we can just merge these two schemas together and stop repeating
		// ourselves.
		AdminSecretKey: {
			Description: "Sets the Juju administrator password",
			Type:        configschema.Tstring,
		},
		AuthorizedKeysKey: {
			Description: "Additional authorized SSH public keys for the " +
				"initial controller model, as found in a " +
				"~/.ssh/authorized_keys file. Multiple keys are delimited by ';'",
			Type: configschema.Tstring,
		},
		AuthorizedKeysPathKey: {
			Description: fmt.Sprintf(
				"Additional authorized SSH public keys to be read "+
					"from a ~/.ssh/authorized_keys file. Keys defined in this "+
					"file are appended to those already defined in %s",
				AuthorizedKeysKey,
			),
			Type: configschema.Tstring,
		},
		CACertKey: {
			Description: fmt.Sprintf(
				"Sets the bootstrapped controllers CA cert to use and issue "+
					"certificates from, used in conjunction with %s",
				CAPrivateKeyKey),
			Type: configschema.Tstring,
		},
		CAPrivateKeyKey: {
			Description: fmt.Sprintf(
				"Sets the bootstrapped controllers CA cert private key to sign "+
					"certificates with, used in conjunction with %s",
				CACertKey),
			Type: configschema.Tstring,
		},
		SSHServerHostKeyKey: {
			Description: "Sets the bootstrapped controller's SSH server host key",
			Type:        configschema.Tstring,
		},
		ControllerQualifierKey: {
			Description: fmt.Sprintf(
				"Qualifies the controller model as '<value>@%s' instead of "+
					"'admin', so it can be exposed through JAAS. Requires %s. "+
					"Cannot be changed after bootstrap",
				JAASQualifierDomain, controller.LoginTokenRefreshURL),
			Type: configschema.Tstring,
		},
		BootstrapTimeoutKey: {
			Description: "Controls how long Juju will wait for a bootstrap to " +
				"complete before considering it failed in seconds",
			Type: configschema.Tint,
		},
		BootstrapRetryDelayKey: {
			Description: "Controls the amount of time in seconds between attempts " +
				"to connect to a bootstrap machine address",
			Type: configschema.Tint,
		},
		BootstrapAddressesDelayKey: {
			Description: "Controls the amount of time in seconds in between " +
				"refreshing the bootstrap machine addresses",
			Type: configschema.Tint,
		},
		ControllerServiceType: {
			Description: "Controls the kubernetes service type for Juju " +
				"controllers, see\n" +
				"https://kubernetes.io/docs/reference/kubernetes-api/service-resources/service-v1/#ServiceSpec\n" +
				"valid values are one of cluster, loadbalancer, external",
			Type: configschema.Tstring,
		},
		ControllerExternalName: {
			Description: "Sets the external name for a k8s controller of type " +
				"external",
			Type: configschema.Tstring,
		},
		ControllerExternalIPs: {
			Description: "Specifies a comma separated list of external IPs for a " +
				"k8s controller of type external",
			Type: configschema.Tlist,
		},
		WorkloadStorageKey: {
			Description: "A 3.x Kubernetes cloud attribute, removed in Juju 4.0 " +
				"and accepted only so existing cloud definitions remain valid; " +
				"the value is ignored.",
			Type: configschema.Tstring,
		},
	}
}

// IsBootstrapAttribute reports whether or not the specified
// attribute name is only relevant during bootstrap.
func IsBootstrapAttribute(attr string) bool {
	return slices.Contains(BootstrapConfigAttributes, attr)
}

// Config contains bootstrap-specific configuration.
type Config struct {
	AdminSecret string
	// AuthorizedKeys is a set of additional authorized keys to be used during
	// bootstrap.
	AuthorizedKeys   []string
	CACert           string
	CAPrivateKey     string
	SSHServerHostKey string
	// ControllerQualifier, if set, qualifies the controller model as
	// "<ControllerQualifier>@jaas". See [Config.ControllerModelQualifier].
	ControllerQualifier     string
	ControllerServiceType   string
	ControllerExternalName  string
	ControllerExternalIPs   []string
	BootstrapTimeout        time.Duration
	BootstrapRetryDelay     time.Duration
	BootstrapAddressesDelay time.Duration
}

// Validate validates the controller configuration.
func (c Config) Validate() error {
	if c.AdminSecret == "" {
		return errors.NotValidf("empty " + AdminSecretKey)
	}
	if _, err := tls.X509KeyPair([]byte(c.CACert), []byte(c.CAPrivateKey)); err != nil {
		return errors.Annotatef(err, "validating %s and %s", CACertKey, CAPrivateKeyKey)
	}
	if c.BootstrapTimeout <= 0 {
		return errors.NotValidf("%s of %s", BootstrapTimeoutKey, c.BootstrapTimeout)
	}
	if c.BootstrapRetryDelay <= 0 {
		return errors.NotValidf("%s of %s", BootstrapRetryDelayKey, c.BootstrapRetryDelay)
	}
	if c.BootstrapAddressesDelay <= 0 {
		return errors.NotValidf("%s of %s", BootstrapAddressesDelayKey, c.BootstrapAddressesDelay)
	}
	if len(c.ControllerExternalIPs) > 0 &&
		c.ControllerServiceType != string(caas.ServiceExternal) &&
		c.ControllerServiceType != string(caas.ServiceLoadBalancer) {
		return errors.NewNotValid(nil, fmt.Sprintf("external IPs require a service type of %q or %q", caas.ServiceExternal, caas.ServiceLoadBalancer))
	}
	if len(c.ControllerExternalIPs) > 1 && c.ControllerServiceType == string(caas.ServiceLoadBalancer) {
		return errors.NewNotValid(nil, fmt.Sprintf("only 1 external IP is allowed with service type %q", caas.ServiceLoadBalancer))
	}
	if c.SSHServerHostKey != "" {
		// The errors given by this can be kind of misleading, if the key is not
		// of the correct format, it will say "no key found", which is not very
		// helpful. What it really means is "no valid key found".
		if _, err := ssh.ParsePrivateKey([]byte(c.SSHServerHostKey)); err != nil {
			return errors.Annotatef(err, "validating %s", SSHServerHostKeyKey)
		}
	}
	if c.ControllerQualifier != "" {
		// The @jaas domain is always appended, so the value must be a bare
		// name.
		if strings.Contains(c.ControllerQualifier, "@") {
			return errors.NewNotValid(nil, fmt.Sprintf(
				"%s %q must not include a domain, %q is appended automatically",
				ControllerQualifierKey, c.ControllerQualifier, "@"+JAASQualifierDomain,
			))
		}
		if qualifier := c.ControllerModelQualifier(); qualifier.Validate() != nil {
			return errors.NewNotValid(nil, fmt.Sprintf(
				"%s %q: %q is not a valid model qualifier",
				ControllerQualifierKey, c.ControllerQualifier, qualifier,
			))
		}
	}
	return nil
}

// ControllerModelQualifier returns the qualifier for the controller model.
// It is empty unless controller-qualifier is set, in which case it is
// "<controller-qualifier>@jaas".
func (c Config) ControllerModelQualifier() model.Qualifier {
	if c.ControllerQualifier == "" {
		return ""
	}
	return model.Qualifier(c.ControllerQualifier + "@" + JAASQualifierDomain)
}

// NewConfig creates a new Config from the supplied attributes.
// Default values will be used where defaults are available.
//
// If ca-cert, ca-private-key or ssh-server-host-key are not set,
// then we will check if ca-cert-path, ca-private-key-path ssh-server-host-key-path,
// are set, and read the contents. If none of those are set, we will look for files
// in well-defined locations: $JUJU_DATA/ca-cert.pem, and
// $JUJU_DATA/ca-private-key.pem. If none of these are set, an
// error is returned.
func NewConfig(attrs map[string]any) (Config, error) {
	cfg, err := coreconfig.NewConfig(attrs, configSchema, configDefaults)
	if err != nil {
		return Config{}, errors.Trace(err)
	}
	attrs = cfg.Attributes()
	config := Config{
		BootstrapTimeout:        time.Duration(attrs[BootstrapTimeoutKey].(int)) * time.Second,
		BootstrapRetryDelay:     time.Duration(attrs[BootstrapRetryDelayKey].(int)) * time.Second,
		BootstrapAddressesDelay: time.Duration(attrs[BootstrapAddressesDelayKey].(int)) * time.Second,
	}
	if controllerServiceType, ok := attrs[ControllerServiceType].(string); ok {
		config.ControllerServiceType = controllerServiceType
	}
	if controllerExternalName, ok := attrs[ControllerExternalName].(string); ok {
		config.ControllerExternalName = controllerExternalName
	}
	if controllerQualifier, ok := attrs[ControllerQualifierKey].(string); ok {
		config.ControllerQualifier = controllerQualifier
	}
	if externalIps, ok := attrs[ControllerExternalIPs].([]any); ok {
		for _, ip := range externalIps {
			config.ControllerExternalIPs = append(config.ControllerExternalIPs, ip.(string))
		}
	}
	if adminSecret, ok := attrs[AdminSecretKey].(string); ok {
		config.AdminSecret = adminSecret
	} else {
		// Generate a random admin secret.
		buf := make([]byte, 16)
		if _, err := io.ReadFull(rand.Reader, buf); err != nil {
			return Config{}, errors.Annotate(err, "generating random "+AdminSecretKey)
		}
		config.AdminSecret = fmt.Sprintf("%x", buf)
	}

	if caCert, ok := attrs[CACertKey].(string); ok {
		config.CACert = caCert
	} else {
		var userSpecified bool
		var err error
		config.CACert, userSpecified, err = readFileAttr(attrs, CACertKey, CACertKey+".pem")
		if err != nil && (userSpecified || !os.IsNotExist(errors.Cause(err))) {
			return Config{}, errors.Annotatef(err, "reading %q from file", CACertKey)
		}
	}

	if caPrivateKey, ok := attrs[CAPrivateKeyKey].(string); ok {
		config.CAPrivateKey = caPrivateKey
	} else {
		var userSpecified bool
		var err error
		config.CAPrivateKey, userSpecified, err = readFileAttr(attrs, CAPrivateKeyKey, CAPrivateKeyKey+".pem")
		if err != nil && (userSpecified || !os.IsNotExist(errors.Cause(err))) {
			return Config{}, errors.Annotatef(err, "reading %q from file", CAPrivateKeyKey)
		}
	}

	if config.CACert == "" && config.CAPrivateKey == "" {
		// Generate a new CA certificate and private key.
		// TODO(perrito666) 2016-05-02 lp:1558657
		signer, err := pki.DefaultKeyProfile()
		if err != nil {
			return Config{}, errors.Annotate(err, "generating new CA key pair")
		}

		ca, err := pki.NewCA("juju-ca", signer)
		if err != nil {
			return Config{}, errors.Annotate(err, "generating new CA")
		}

		caKeyPem, err := pki.SignerToPemString(signer)
		if err != nil {
			return Config{}, errors.Annotate(err, "converting private key to pem")
		}

		caCertPem, err := pki.CertificateToPemString(pki.DefaultPemHeaders, ca)
		if err != nil {
			return Config{}, errors.Annotate(err, "converting certificate to pem")
		}

		config.CACert = caCertPem
		config.CAPrivateKey = caKeyPem
	}

	// If authorized keys is not returned we will just get back the zero value
	// of a string which is safe to parse.
	authorizedKeys, _ := attrs[AuthorizedKeysKey].(string)
	config.AuthorizedKeys, err = internalssh.SplitAuthorizedKeysByDelimiter(authorizedKeysDelimiter, authorizedKeys)
	if err != nil {
		return Config{}, fmt.Errorf("cannot parse and split authorized keys: %w", err)
	}

	if authorizedKeysFilePath, ok := attrs[AuthorizedKeysPathKey].(string); ok {
		file, err := os.Open(authorizedKeysFilePath)
		if err != nil {
			return Config{}, fmt.Errorf(
				"cannot open authorised key file %q: %w",
				authorizedKeysFilePath, err,
			)
		}
		defer file.Close()

		keys, err := internalssh.SplitAuthorizedKeysReader(file)
		if err != nil {
			return Config{}, fmt.Errorf(
				"cannot split authorized key file %q: %w",
				authorizedKeysFilePath, err,
			)
		}

		config.AuthorizedKeys = append(config.AuthorizedKeys, keys...)
	}

	// Try get the key from the attribute map or try load it from file.
	// If it isn't present, this is OK, we allow the controller to generate it
	// on "jujuagentd bootstrap-state" command.
	if sshServerHostKey, ok := attrs[SSHServerHostKeyKey].(string); ok {
		config.SSHServerHostKey = sshServerHostKey
	} else {
		var userSpecified bool
		var err error
		config.SSHServerHostKey, userSpecified, err = readFileAttr(attrs, SSHServerHostKeyKey, SSHServerHostKeyKey)
		if err != nil && (userSpecified || !os.IsNotExist(errors.Cause(err))) {
			return Config{}, errors.Annotatef(err, "reading %q from file", SSHServerHostKeyKey)
		}
	}

	return config, config.Validate()
}

// readFileAttr reads the contents of an attribute from a file, if the
// corresponding "-path" attribute is set, or otherwise from a default
// path.
func readFileAttr(attrs map[string]any, key, defaultPath string) (content string, userSpecified bool, _ error) {
	path, ok := attrs[key+"-path"].(string)
	if ok {
		userSpecified = true
	} else {
		path = defaultPath
	}
	absPath, err := utils.NormalizePath(path)
	if err != nil {
		return "", userSpecified, errors.Trace(err)
	}
	if !filepath.IsAbs(absPath) {
		absPath = osenv.JujuXDGDataHomePath(absPath)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", userSpecified, errors.Annotatef(err, "%q not set, and could not read from %q", key, path)
	}
	if len(data) == 0 {
		return "", userSpecified, errors.Errorf("file %q is empty", path)
	}
	return string(data), userSpecified, nil
}

var configSchema = configschema.Fields{
	AdminSecretKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	AuthorizedKeysKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	AuthorizedKeysPathKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	CACertKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	CACertKey + "-path": {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	CAPrivateKeyKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	CAPrivateKeyKey + "-path": {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	SSHServerHostKeyKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	SSHServerHostKeyKey + "-path": {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	ControllerQualifierKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	ControllerExternalName: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	ControllerExternalIPs: {
		Type:  configschema.Tlist,
		Group: configschema.JujuGroup,
	},
	ControllerServiceType: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
		Values: []any{
			string(caas.ServiceCluster),
			string(caas.ServiceLoadBalancer),
			string(caas.ServiceExternal),
		},
	},
	// WorkloadStorageKey and OperatorStorageKey are 3.x Kubernetes cloud
	// attributes, removed in 4.0. Both remain registered (and
	// bootstrap-only) so 3.x cloud definitions are valid but ignored when
	// constructing the controller model's storage configuration.
	WorkloadStorageKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
		Description: `
A 3.x Kubernetes cloud attribute, removed in Juju 4.0 and accepted
only so existing cloud definitions remain valid; the value is ignored.
Nominate workload storage by scheduling a Kubernetes storage pool and
making it the default filesystem source: --storage-pool name=<pool>
--storage-pool type=kubernetes --storage-pool storage-class=<class>
and --config storage-default-filesystem-source=<pool>.`,
	},
	OperatorStorageKey: {
		Type:  configschema.Tstring,
		Group: configschema.JujuGroup,
	},
	BootstrapTimeoutKey: {
		Type:  configschema.Tint,
		Group: configschema.JujuGroup,
	},
	BootstrapRetryDelayKey: {
		Type:  configschema.Tint,
		Group: configschema.JujuGroup,
	},
	BootstrapAddressesDelayKey: {
		Type:  configschema.Tint,
		Group: configschema.JujuGroup,
	},
}

var configDefaults = schema.Defaults{
	AdminSecretKey:                schema.Omit,
	AuthorizedKeysKey:             schema.Omit,
	AuthorizedKeysPathKey:         schema.Omit,
	CACertKey:                     schema.Omit,
	CACertKey + "-path":           schema.Omit,
	CAPrivateKeyKey:               schema.Omit,
	CAPrivateKeyKey + "-path":     schema.Omit,
	SSHServerHostKeyKey:           schema.Omit,
	SSHServerHostKeyKey + "-path": schema.Omit,
	ControllerQualifierKey:        schema.Omit,
	ControllerServiceType:         schema.Omit,
	ControllerExternalName:        schema.Omit,
	ControllerExternalIPs:         schema.Omit,
	WorkloadStorageKey:            schema.Omit,
	OperatorStorageKey:            schema.Omit,
	BootstrapTimeoutKey:           DefaultBootstrapSSHTimeout,
	BootstrapRetryDelayKey:        DefaultBootstrapSSHRetryDelay,
	BootstrapAddressesDelayKey:    DefaultBootstrapSSHAddressesDelay,
}
