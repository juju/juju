// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package proxy

import (
	"context"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/retry"
	"github.com/mitchellh/mapstructure"
	"k8s.io/client-go/rest"

	"github.com/juju/juju/caas/kubernetes"
	proxyerrors "github.com/juju/juju/internal/proxy/errors"
)

type Proxier struct {
	config     ProxierConfig
	tunnel     *kubernetes.Tunnel
	restConfig rest.Config
}

type ProxierConfig struct {
	APIHost             string `yaml:"api-host" mapstructure:"api-host"`
	CAData              string `yaml:"ca-cert" mapstructure:"ca-cert"`
	Namespace           string `yaml:"namespace" mapstructure:"namespace"`
	RemotePort          string `yaml:"remote-port" mapstructure:"remote-port"`
	Service             string `yaml:"service" mapstructure:"service"`
	ServiceAccountToken string `yaml:"service-account-token" mapstructure:"service-account-token"`
}

const (
	ProxierTypeKey = "kubernetes-port-forward"
)

func (p *Proxier) Host() string {
	return "127.0.0.1"
}

func NewProxier(config ProxierConfig) *Proxier {
	p := &Proxier{config: config}
	p.updateRESTConfig()
	return p
}

// Insecure sets the proxy to be insecure.
func (p *Proxier) Insecure() {
	p.config.CAData = ""
	p.updateRESTConfig()
}

func (p *Proxier) updateRESTConfig() {
	restConfig := rest.Config{
		BearerToken:     p.config.ServiceAccountToken,
		Host:            p.config.APIHost,
		TLSClientConfig: rest.TLSClientConfig{},
	}
	if p.config.CAData != "" {
		restConfig.TLSClientConfig.CAData = []byte(p.config.CAData)
	} else {
		restConfig.TLSClientConfig.Insecure = true
	}
	p.restConfig = restConfig
}

func NewProxierConfig() *ProxierConfig {
	return &ProxierConfig{}
}

func NewProxierFromRawConfig(rawConf any) (*Proxier, error) {
	conf, valid := rawConf.(*ProxierConfig)
	if !valid {
		return nil, errors.NewNotValid(nil, "config is not of type *ProxierConfig")
	}

	return NewProxier(*conf), nil
}

// SetAPIHost updates the proxy info to use a different host address.
func (p *Proxier) SetAPIHost(host string) {
	p.restConfig.Host = host
	p.config.APIHost = host
}

// RawConfig implements Proxier RawConfig interface.
func (p *Proxier) RawConfig() (map[string]any, error) {
	rval := map[string]any{}
	err := mapstructure.Decode(&p.config, &rval)
	return rval, errors.Trace(err)
}

// MarshalYAML implements the yaml Marshaler interface
func (p *Proxier) MarshalYAML() (any, error) {
	return &p.config, nil
}

func (p *Proxier) Port() string {
	return p.tunnel.LocalPort
}

// ProxyError reports asynchronous port-forwarding errors observed after the
// tunnel was reported as ready.
func (p *Proxier) ProxyError() error {
	if p.tunnel == nil {
		return nil
	}
	return p.tunnel.ForwardError()
}

// etcdserverLeaderChanged is the substring of the error etcd/the k8s API
// server reports mid-request during a leadership election. It is transient
// and worth retrying rather than failing the connection outright.
const etcdserverLeaderChanged = "etcdserver: leader changed"

// isTransientProxyStartError reports whether err is a transient error
// encountered while forwarding a port to the k8s proxy, such as the api
// server reporting a leadership change mid-request, that is worth retrying
// rather than failing the connection outright.
func isTransientProxyStartError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), etcdserverLeaderChanged)
}

func (p *Proxier) Start(ctx context.Context) (err error) {
	defer func() {
		err = errors.Annotate(err, "connecting k8s proxy")
	}()

	// A Tunnel is single-use: every failure path inside ForwardPort closes
	// it, so a retry must build a fresh Tunnel per attempt rather than
	// calling ForwardPort again on an already-closed one. p.tunnel is only
	// assigned once an attempt actually succeeds, so Port() keeps reading
	// the tunnel that is actually forwarding.
	err = retry.Call(retry.CallArgs{
		Func: func() error {
			tunnel, err := kubernetes.NewTunnelForConfig(
				&p.restConfig,
				kubernetes.TunnelKindServices,
				p.config.Namespace,
				p.config.Service,
				p.config.RemotePort,
			)
			if err != nil {
				return errors.Trace(err)
			}
			if err := tunnel.ForwardPort(ctx); err != nil {
				return errors.Trace(err)
			}
			p.tunnel = tunnel
			return nil
		},
		IsFatalError: func(err error) bool {
			return !isTransientProxyStartError(err)
		},
		Attempts: 3,
		Delay:    time.Second,
		Clock:    clock.WallClock,
		Stop:     ctx.Done(),
	})

	urlErr, ok := errors.Cause(unwrapRetryError(err)).(*url.Error)
	if !ok {
		return errors.Trace(err)
	}
	if _, ok = urlErr.Err.(*net.OpError); !ok {
		return errors.Trace(err)
	}
	return proxyerrors.NewProxyConnectError(err, p.Type())
}

// unwrapRetryError returns the error that classification in Start should
// inspect. retry.Call wraps the last attempt's error in an attemptsExceeded
// error once Attempts is hit, so that case is unwrapped back to the real
// cause. A fatal error, by contrast, is returned directly by Call and needs
// no unwrapping.
func unwrapRetryError(err error) error {
	if retry.IsAttemptsExceeded(err) {
		return retry.LastError(err)
	}
	return err
}

func (p *Proxier) Stop() {
	if p.tunnel != nil {
		p.tunnel.Close()
	}
}

func (p *Proxier) Type() string {
	return ProxierTypeKey
}
