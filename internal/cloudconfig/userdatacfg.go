// Copyright 2012, 2013, 2014, 2015 Canonical Ltd.
// Copyright 2014, 2015 Cloudbase Solutions SRL
// Licensed under the AGPLv3, see LICENCE file for details.

package cloudconfig

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	stdos "os"
	"path"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/proxy"
	"github.com/juju/utils/v4"
	"gopkg.in/yaml.v2"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/core/os/ostype"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/environs/simplestreams"
	"github.com/juju/juju/internal/cloudconfig/cloudinit"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	internallogger "github.com/juju/juju/internal/logger"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

var logger = internallogger.GetLogger("juju.cloudconfig")

const (
	// fileSchemePrefix is the prefix for file:// URLs.
	fileSchemePrefix  = "file://"
	httpSchemePrefix  = "http://"
	httpsSchemePrefix = "https://"

	// NonceFile is written by cloud-init as the last thing it does.
	// The file will contain the machine's nonce. The filename is
	// relative to the Juju data-dir.
	NonceFile = "nonce.txt"

	// FileNameBootstrapParams is the name of bootstrap params file.
	//
	// Deprecated: use controllerruntimeconfig.FileNameBootstrapParams.
	FileNameBootstrapParams = controllerruntimeconfig.FileNameBootstrapParams

	// curlCommand is the base curl command used to download tools.
	curlCommand = "curl -sSf"

	// Larger backups use the file-backed transporter rather than retaining
	// their entire contents in the generated cloud-init configuration.
	maxInlineRecoveryFileSize = 32 << 20

	// toolsDownloadWaitTime is the number of seconds to wait between
	// each iterations of download attempts.
	toolsDownloadWaitTime = 15

	// toolsDownloadTemplate is a bash template that generates a
	// bash command to cycle through a list of URLs to download tools.
	toolsDownloadTemplate = `{{$curl := .ToolsDownloadCommand}}
n=1
while true; do
{{range .URLs}}
    echo "Attempt $n to download agent binaries from {{shquote .}}...\n"
    {{$curl}} {{shquote .}} && echo "Agent binaries downloaded successfully." && break
{{end}}
    echo "Download failed, retrying in {{.ToolsDownloadWaitTime}}s"
    sleep {{.ToolsDownloadWaitTime}}
    n=$((n+1))
done`

	// removeServicesScript is written to /sbin and can be used to remove
	// all Juju services from a machine.
	// Once this script is run, logic to check whether such a machine is already
	// provisioned should return false and the machine can be reused as a target
	// for either bootstrap or add-machine.
	removeServicesScript = `#!/bin/bash

# WARNING
# This script will clean a host previously used to run a Juju controller/machine.
# Running this on a live installation will render Juju inoperable.

for path_to_unit in $(ls /etc/systemd/system/juju*); do
  echo "removing juju service: $path_to_unit"
  unit=$(basename "$path_to_unit")
  systemctl stop "$unit"
  systemctl disable "$unit"
  systemctl daemon-reload
  rm -f "$path_to_unit"
done

echo "removing /var/lib/juju/tools/*"
rm -rf /var/lib/juju/tools/*

echo "removing /var/lib/juju/db/*"
rm -rf /var/lib/juju/db/*

echo "removing /var/lib/juju/dqlite/*"
rm -rf /var/lib/juju/dqlite/*

echo "removing /var/lib/juju/raft/*"
rm -rf /var/lib/juju/raft/*

echo "removing /var/run/juju/*"
rm -rf /var/run/juju/*
`
	// We look to see if the proxy line is there already as
	// the unmanaged provider may have had it already.
	// We write this file out whether we are using the legacy proxy
	// or the juju proxy to deal with runtime changes. The proxy updater worker
	// only modifies /etc/juju-proxy.conf, so if changes are written to that file
	// we need to make sure the profile.d file exists to reflect these changes.
	// If the new juju proxies are used, the legacy proxies will not be set, and the
	// /etc/juju-proxy.conf file will be empty.
	JujuProxyProfileScript = `
if [ ! -e /etc/profile.d/juju-proxy.sh ]; then
  (
    echo
    echo '# Added by juju'
    echo
    echo '[ -f /etc/juju-proxy.conf ] && . /etc/juju-proxy.conf'
    echo
  ) >> /etc/profile.d/juju-proxy.sh
fi
`
)

// UbuntuGroups is the set of unix groups to add the "ubuntu" user to
// when initializing an Ubuntu system.
var UbuntuGroups = []string{
	"adm", "audio", "cdrom", "dialout", "dip",
	"floppy", "netdev", "plugdev", "sudo", "video",
}

// UserdataConfig is the bridge between instancecfg and cloudinit
// It supports different levels of configuration for instances
type UserdataConfig interface {
	// Configure is a convenience function that updates the cloudinit.Config
	// with appropriate configuration. It will run ConfigureBasic() and
	// ConfigureJuju()
	Configure() error

	// ConfigureBasic updates the provided cloudinit.Config with
	// basic configuration to initialise an OS image.
	ConfigureBasic() error

	// ConfigureJuju updates the provided cloudinit.Config with configuration
	// to initialise a Juju machine agent.
	ConfigureJuju() error

	// ConfigureCustomOverrides updates the provided cloudinit.Config with
	// user provided cloudinit data.  Data provided will overwrite current
	// values with three exceptions: preruncmd was handled in ConfigureBasic()
	// and packages and postruncmd were handled in ConfigureJuju().
	ConfigureCustomOverrides() error
}

// NewUserdataConfig is supposed to take in an instanceConfig as well as a
// cloudinit.cloudConfig and add attributes in the cloudinit structure based on
// the values inside instanceConfig and on the series
func NewUserdataConfig(icfg *instancecfg.InstanceConfig, conf cloudinit.CloudConfig) (UserdataConfig, error) {
	// TODO(ericsnow) bug #1426217
	// Protect icfg and conf better.
	operatingSystem := ostype.OSTypeForName(icfg.Base.OS)
	if operatingSystem != ostype.Ubuntu {
		return nil, errors.NotSupportedf("OS %s", icfg.Base.OS)
	}

	return &userdataConfig{
		tag:  names.NewMachineTag(icfg.MachineId),
		icfg: icfg,
		conf: conf,
	}, nil
}

type userdataConfig struct {
	tag  names.Tag
	icfg *instancecfg.InstanceConfig
	conf cloudinit.CloudConfig
}

// Configure updates the provided cloudinit.Config with
// configuration to initialize a Juju machine agent.
func (w *userdataConfig) Configure() error {
	if err := w.ConfigureBasic(); err != nil {
		return err
	}
	if err := w.ConfigureJuju(); err != nil {
		return err
	}
	return w.ConfigureCustomOverrides()
}

// ConfigureBasic updates the provided cloudinit.Config with
// basic configuration to initialise an OS image, such that it can
// be connected to via SSH, and log to a standard location.
//
// Any potentially failing operation should not be added to the
// configuration, but should instead be done in ConfigureJuju.
//
// Note: we don't do apt update/upgrade here so as not to have to wait on
// apt to finish when performing the second half of image initialisation.
// Doing it later brings the benefit of feedback in the face of errors,
// but adds to the running time of initialisation due to lack of activity
// between image bringup and start of agent installation.
func (w *userdataConfig) ConfigureBasic() error {
	// Keep preruncmd at the beginning of any runcmd's that juju adds
	if preruncmds, ok := w.icfg.CloudInitUserData["preruncmd"].([]any); ok {
		for i := len(preruncmds) - 1; i >= 0; i -= 1 {
			cmd, err := runCmdToString(preruncmds[i])
			if err != nil {
				return errors.Annotate(err, "invalid preruncmd")
			}
			w.conf.PrependRunCmd(cmd)
		}
	}
	w.conf.AddRunCmd(
		"set -xe", // ensure we run all the scripts or abort.
	)
	SetUbuntuUser(w.conf, w.icfg.AuthorizedKeys)

	if w.icfg.Bootstrap != nil {
		// For the bootstrap machine only, we set the host keys
		// except when manually provisioning.
		icfgKeys := w.icfg.Bootstrap.InitialSSHHostKeys
		var keys cloudinit.SSHKeys
		for _, hostKey := range icfgKeys {
			keys = append(keys, cloudinit.SSHKey{
				Private:            hostKey.Private,
				Public:             hostKey.Public,
				PublicKeyAlgorithm: hostKey.PublicKeyAlgorithm,
			})
		}
		err := w.conf.SetSSHKeys(keys)
		if err != nil {
			return errors.Annotate(err, "setting ssh keys")
		}
	}

	w.conf.SetOutput(cloudinit.OutAll, "| tee -a "+w.icfg.CloudInitOutputLog, "")
	// Create a file in a well-defined location containing the machine's
	// nonce. The presence and contents of this file will be verified
	// during bootstrap.
	//
	// Note: this must be the last runcmd we do in ConfigureBasic, as
	// the presence of the nonce file is used to gate the remainder
	// of synchronous bootstrap.
	noncefile := path.Join(w.icfg.DataDir, NonceFile)
	w.conf.AddRunTextFile(noncefile, w.icfg.MachineNonce, 0o644)
	return nil
}

func (w *userdataConfig) setDataDirPermissions() string {
	user := "syslog"
	return fmt.Sprintf("chown %s:adm %s", user, w.icfg.LogDir)
}

// ConfigureJuju updates the provided cloudinit.Config with configuration
// to initialise a Juju machine agent.
func (w *userdataConfig) ConfigureJuju() error {
	if err := w.icfg.VerifyConfig(); err != nil {
		return err
	}

	// To keep postruncmd at the end of any runcmd's that juju adds,
	// this block must stay at the top. The `set +xe` switch reverting the
	// flags set after preruncmd (LP: #1978454) is appended with the user
	// commands: only they run with tracing and exit-on-error disabled.
	// Switching any earlier would mask a failed Juju setup command, such
	// as state initialisation, behind a later successful one.
	if postruncmds, ok := w.icfg.CloudInitUserData["postruncmd"].([]any); ok {
		cmds := make([]string, len(postruncmds))
		for i, v := range postruncmds {
			cmd, err := runCmdToString(v)
			if err != nil {
				return errors.Annotate(err, "invalid postruncmd")
			}
			cmds[i] = cmd
		}
		if len(cmds) > 0 {
			defer w.conf.AddScripts(append([]string{"set +xe"}, cmds...)...)
		}
	}

	// Initialise progress reporting. We need to do separately for runcmd
	// and (possibly, below) for bootcmd, as they may be run in different
	// shell sessions.
	initProgressCmd := cloudinit.InitProgressCmd()
	w.conf.AddRunCmd(initProgressCmd)

	// If we're doing synchronous bootstrap or manual provisioning, then
	// ConfigureBasic won't have been invoked; thus, the output log won't
	// have been set. We don't want to show the log to the user, so simply
	// append to the log file rather than teeing.
	if stdout, _ := w.conf.Output(cloudinit.OutAll); stdout == "" {
		w.conf.SetOutput(cloudinit.OutAll, ">> "+w.icfg.CloudInitOutputLog, "")
		w.conf.AddBootCmd(initProgressCmd)
		w.conf.AddBootCmd(cloudinit.LogProgressCmd("Logging to %s on the bootstrap machine", w.icfg.CloudInitOutputLog))
	}

	if w.icfg.Bootstrap != nil && len(w.icfg.Bootstrap.InitialSSHHostKeys) > 0 {
		// Before anything else, we must regenerate the SSH host keys.
		// During bootstrap we provide our own keys, but to prevent keys being
		// sniffed from metadata by user applications that shouldn't have access,
		// we regenerate them.
		w.conf.AddBootCmd(cloudinit.LogProgressCmd("Regenerating SSH host keys"))
		w.conf.AddBootCmd(`rm /etc/ssh/ssh_host_*_key*`)
		w.conf.AddBootCmd(`ssh-keygen -t rsa -N "" -f /etc/ssh/ssh_host_rsa_key`)
		w.conf.AddBootCmd(`ssh-keygen -t ecdsa -N "" -f /etc/ssh/ssh_host_ecdsa_key`)
		// We drop DSA due to it not really being supported by default anymore,
		// we also softly fail on ed25519 as it may not be supported by the target
		// machine.
		w.conf.AddBootCmd(`ssh-keygen -t ed25519 -N "" -f /etc/ssh/ssh_host_ed25519_key || true`)
		// Reload the ssh service to ensure that the newly generated keys are
		// loaded into the ssh daemon.
		w.conf.AddBootCmd(`service ssh reload`)
	}

	if err := w.conf.AddPackageCommands(
		packageManagerProxySettings{
			aptProxy:            w.icfg.AptProxySettings,
			aptMirror:           w.icfg.AptMirror,
			snapProxy:           w.icfg.SnapProxySettings,
			snapStoreAssertions: w.icfg.SnapStoreAssertions,
			snapStoreProxyID:    w.icfg.SnapStoreProxyID,
			snapStoreProxyURL:   w.icfg.SnapStoreProxyURL,
		},
		w.icfg.EnableOSRefreshUpdate,
		w.icfg.EnableOSUpgrade,
	); err != nil {
		return errors.Trace(err)
	}

	// Write out the normal proxy settings so that the settings are
	// sourced by bash, and ssh through that.
	w.conf.AddScripts(JujuProxyProfileScript)
	if w.icfg.LegacyProxySettings.HasProxySet() {
		exportedProxyEnv := w.icfg.LegacyProxySettings.AsScriptEnvironment()
		w.conf.AddScripts(strings.Split(exportedProxyEnv, "\n")...)
		w.conf.AddScripts(
			fmt.Sprintf(
				`(echo %s > /etc/juju-proxy.conf && chmod 0644 /etc/juju-proxy.conf)`,
				shquote(w.icfg.LegacyProxySettings.AsScriptEnvironment()),
			),
		)

		// Write out systemd proxy settings
		w.conf.AddScripts(fmt.Sprintf(`echo %[1]s > /etc/juju-proxy-systemd.conf`,
			shquote(w.icfg.LegacyProxySettings.AsSystemdDefaultEnv())))
	}

	if w.icfg.PublicImageSigningKey != "" {
		keyFile := filepath.Join(agent.DefaultPaths.ConfDir, simplestreams.SimplestreamsPublicKeyFile)
		w.conf.AddRunTextFile(keyFile, w.icfg.PublicImageSigningKey, 0o644)
	}

	// Make the lock dir and change the ownership of the lock dir itself to
	// ubuntu:ubuntu from root:root so the juju-exec command run as the ubuntu
	// user is able to get access to the hook execution lock (like the uniter
	// itself does.)
	lockDir := path.Join(w.icfg.DataDir, "locks")
	w.conf.AddScripts(
		fmt.Sprintf("mkdir -p %s", lockDir),
		// We only try to change ownership if there is an ubuntu user defined.
		fmt.Sprintf("(id ubuntu &> /dev/null) && chown ubuntu:ubuntu %s", lockDir),
		fmt.Sprintf("mkdir -p %s", w.icfg.LogDir),
		w.setDataDirPermissions(),
	)

	// Make a directory for the tools to live in.
	w.conf.AddScripts(
		"bin="+shquote(w.icfg.JujuTools()),
		"mkdir -p $bin",
	)

	// Fetch the tools and unarchive them into it.
	if err := w.addDownloadToolsCmds(); err != nil {
		return errors.Trace(err)
	}

	// We add the machine agent's configuration info
	// before running bootstrap-state so that bootstrap-state
	// has a chance to rewrite it to change the password.
	// It would be cleaner to change bootstrap-state to
	// be responsible for starting the machine agent itself,
	// but this would not be backwardly compatible.
	machineTag := names.NewMachineTag(w.icfg.MachineId)
	_, err := w.addAgentInfo(machineTag)
	if err != nil {
		return errors.Trace(err)
	}

	if w.icfg.Bootstrap != nil {
		if err = w.addLocalControllerCharmsUpload(); err != nil {
			return errors.Trace(err)
		}
		if err = w.addControllerSnapUpload(); err != nil {
			return errors.Trace(err)
		}
		if err = w.addControllerSnapInstall(); err != nil {
			return errors.Trace(err)
		}
		if err := w.configureSnapBootstrap(); err != nil {
			return errors.Trace(err)
		}
	}

	// Append cloudinit-userdata packages to the end of the juju created ones.
	if packagesToAdd, ok := w.icfg.CloudInitUserData["packages"].([]any); ok {
		for _, v := range packagesToAdd {
			if pack, ok := v.(string); ok {
				w.conf.AddPackage(pack)
			}
		}
	}

	w.conf.AddRunTextFile("/sbin/remove-juju-services", removeServicesScript, 0o755)

	return w.addMachineAgentToBoot()
}

// runCmdToString converts a postruncmd or preruncmd value to a string.
// Per https://cloudinit.readthedocs.io/en/latest/topics/examples.html,
// these run commands can be either a string or a list of strings.
func runCmdToString(v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case []any: // beware! won't be be []string
		strs := make([]string, len(v))
		for i, sv := range v {
			ss, ok := sv.(string)
			if !ok {
				return "", errors.Errorf("expected list of strings, got list containing %T", sv)
			}
			strs[i] = ss
		}
		return utils.CommandString(strs...), nil
	default:
		return "", errors.Errorf("expected string or list of strings, got %T", v)
	}
}

// Not all cloudinit-userdata attr are allowed to override, these attr have been
// dealt with in ConfigureBasic() and ConfigureJuju().
func isAllowedOverrideAttr(attr string) bool {
	switch attr {
	case "packages", "preruncmd", "postruncmd":
		return false
	}
	return true
}

func (w *userdataConfig) formatCurlProxyArguments() (proxyArgs string) {
	tools := w.icfg.ToolsList()[0]
	var proxySettings proxy.Settings
	if w.icfg.JujuProxySettings.HasProxySet() {
		proxySettings = w.icfg.JujuProxySettings
	} else if w.icfg.LegacyProxySettings.HasProxySet() {
		proxySettings = w.icfg.LegacyProxySettings
	}
	if strings.HasPrefix(tools.URL, httpSchemePrefix) && proxySettings.Http != "" {
		proxyUrl := proxySettings.Http
		proxyArgs += fmt.Sprintf(" --proxy %s", proxyUrl)
	} else if strings.HasPrefix(tools.URL, httpsSchemePrefix) && proxySettings.Https != "" {
		proxyUrl := proxySettings.Https
		// curl automatically uses HTTP CONNECT for URLs containing HTTPS
		proxyArgs += fmt.Sprintf(" --proxy %s", proxyUrl)
	}
	if proxySettings.NoProxy != "" {
		proxyArgs += fmt.Sprintf(" --noproxy %s", proxySettings.NoProxy)
	}
	return
}

// ConfigureCustomOverrides implements UserdataConfig.ConfigureCustomOverrides
func (w *userdataConfig) ConfigureCustomOverrides() error {
	for k, v := range w.icfg.CloudInitUserData {
		// preruncmd was handled in ConfigureBasic()
		// packages and postruncmd have been handled in ConfigureJuju()
		if isAllowedOverrideAttr(k) {
			w.conf.SetAttr(k, v)
		}
	}
	return nil
}

// snapInitStagingDir is the host-visible staging directory used by cloud-init
// to stage runtime.conf and bootstrap-params before jujud.init runs. This path
// is stable under /var/snap/jujud/common because cloud-init runs outside the
// snap context and cannot use $SNAP_COMMON shell variables.
const snapInitStagingDir = "/var/snap/jujud/common/.snap-init"

// SnapInitStagingDir is the exported form of snapInitStagingDir for use in
// tests.
const SnapInitStagingDir = snapInitStagingDir

// configureSnapBootstrap generates the complete ordered local-dangerous
// cloud-init handoff for a snap-managed IAAS bootstrap controller:
//
//  1. The snap was already uploaded and installed (--dangerous) by
//     addControllerSnapUpload / addControllerSnapInstall.
//  2. Connect plugs for all pre-daemon apps.
//  3. Stop and disable the auto-started service.
//  4. Stage agent tools, the controller charm, and controller snap archive
//     into snap data, then remove staged host sources.
//  5. Configure the controller: write staged files, copy host os-release,
//     run jujud.init and jujud.bootstrap-state within a trap-protected
//     script that guarantees cleanup of the staging directory regardless
//     of exit status.
//  6. Start and enable jujud.
func (w *userdataConfig) configureSnapBootstrap() error {
	bootstrapParams, err := w.icfg.Bootstrap.StateInitializationParams.Marshal()
	if err != nil {
		return errors.Annotate(err, "marshalling bootstrap params")
	}

	logSinkBurst, logSinkRefill, err := controllerruntimeconfig.ParseLogSinkRateLimits(w.icfg.AgentEnvironment)
	if err != nil {
		return errors.Annotate(err, "parsing log-sink rate limits")
	}

	// Build the runtime config with token placeholders for the snap-private
	// path fields. The init command resolves these inside the snap context.
	runtimeCfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:                agent.BootstrapControllerId,
		ControllerUUID:              w.icfg.ControllerTag.Id(),
		ControllerModelUUID:         w.icfg.APIInfo.ModelTag.Id(),
		DataDir:                     w.icfg.DataDir, // will be replaced by token
		LogDir:                      w.icfg.LogDir,  // will be replaced by token
		APIPort:                     w.icfg.Bootstrap.ControllerAgentInfo.APIPort,
		AgentPassword:               w.icfg.APIInfo.Password,
		LoggingConfig:               w.icfg.Bootstrap.ControllerModelConfig.LoggingConfig(),
		LoggingOverride:             w.icfg.AgentEnvironment[agent.LoggingOverride],
		LokiEndpoint:                w.icfg.LokiEndpoint,
		LokiCACert:                  w.icfg.LokiCACert,
		LokiInsecureSkipVerify:      w.icfg.LokiInsecureSkipVerify,
		LokiOrgID:                   w.icfg.LokiOrgID,
		QueryTracingEnabled:         w.icfg.ControllerConfig.QueryTracingEnabled(),
		QueryTracingThreshold:       w.icfg.ControllerConfig.QueryTracingThreshold(),
		DqliteBusyTimeout:           w.icfg.ControllerConfig.DqliteBusyTimeout(),
		CACert:                      w.icfg.APIInfo.CACert,
		CAPrivateKey:                w.icfg.Bootstrap.ControllerAgentInfo.CAPrivateKey,
		ControllerCert:              w.icfg.Bootstrap.ControllerAgentInfo.Cert,
		ControllerPrivateKey:        w.icfg.Bootstrap.ControllerAgentInfo.PrivateKey,
		SystemIdentity:              w.icfg.Bootstrap.ControllerAgentInfo.SystemIdentity,
		LogSinkRateLimitBurst:       logSinkBurst,
		LogSinkRateLimitRefill:      logSinkRefill,
		APIAddresses:                w.icfg.APIHostAddrs(),
		AgentLogfileMaxSizeMB:       w.icfg.ControllerConfig.AgentLogfileMaxSizeMB(),
		AgentLogfileMaxBackups:      w.icfg.ControllerConfig.AgentLogfileMaxBackups(),
		CharmRevisionUpdateInterval: w.icfg.AgentEnvironment[agent.CharmRevisionUpdateInterval],
		// SocketDir and SharedAgentDir are intentionally left empty here;
		// RenderStagedControllerRuntimeConfig will set the token values.
	}
	stagedRuntimeCfg := controllerruntimeconfig.RenderStagedControllerRuntimeConfig(runtimeCfg)
	stagedRuntimeCfgContent, err := yaml.Marshal(stagedRuntimeCfg)
	if err != nil {
		return errors.Annotate(err, "rendering staged controller runtime config")
	}

	// Step 3: Connect plugs required by all pre-daemon snap apps used in the
	// cloud-init flow. Both apps.jujud (daemon) and apps.bootstrap-state declare
	// "network", and apps.jujud also declares "network-bind". Snapd shares plugs
	// with the same name across all apps within a snap, so connecting
	// jujud:network covers both the daemon and bootstrap-state.
	w.conf.AddRunCmd(cloudinit.LogProgressCmd("Connecting snap interfaces for controller snap"))
	w.conf.AddRunCmd(fmt.Sprintf("snap connect %s:network", bootstrap.ControllerSnapPackageName))
	w.conf.AddRunCmd(fmt.Sprintf("snap connect %s:network-bind", bootstrap.ControllerSnapPackageName))

	// Step 4: Stop the auto-started snap service and prevent retry until
	// snap-private files are in place.
	w.conf.AddRunCmd(fmt.Sprintf("snap stop %s --disable", bootstrap.ControllerSnapPackageName))

	if w.icfg.Bootstrap.RecoveryMode && w.icfg.Bootstrap.RecoveryArchivePath != "" {
		// The snap owns the destination. Stage the archive only after snapd
		// has created its common directory and before jujud.init consumes it.
		if err := w.addRecoveryArchive(); err != nil {
			return errors.Trace(err)
		}
	}

	// Stage host-written agent tools into snap-private storage so the confined
	// controller can seed the agent-binary store. Host cloud-init writes tools
	// under /var/lib/juju/tools (ubuntu series); the snap base is core26 and
	// cannot read /var/lib/juju.
	w.conf.AddRunCmd(cloudinit.LogProgressCmd("Staging agent tools into snap data"))
	w.conf.AddRunCmd(fmt.Sprintf(
		`set -e
tools_src=%s
snap_data=$(readlink -f /var/snap/%s/current)
mkdir -p "$snap_data/tools"
tools_base=$(basename "$tools_src")
rm -rf "$snap_data/tools/$tools_base"
cp -a "$tools_src" "$snap_data/tools/"
# Also alias genericlinux series for HostOSTypeName under core bases before
# host-os-release is consulted, and as a safety net.
arch="${tools_base##*-}"
rest="${tools_base%%%%-$arch}"
release="${rest##*-}"
number="${rest%%-*}"
if [ "$release" != "genericlinux" ]; then
  alias="${number}-genericlinux-${arch}"
  rm -rf "$snap_data/tools/$alias"
  cp -a "$snap_data/tools/$tools_base" "$snap_data/tools/$alias"
fi
ls -la "$snap_data/tools"
`,
		shquote(w.icfg.JujuTools()),
		bootstrap.ControllerSnapPackageName,
	))

	if w.icfg.Bootstrap.ControllerCharm != "" {
		w.conf.AddRunCmd(cloudinit.LogProgressCmd("Staging controller charm into snap data"))
		w.conf.AddRunCmd(fmt.Sprintf(
			`set -e
charm_src=%s
snap_data=$(readlink -f /var/snap/%s/current)
install -D -m 0644 "$charm_src" "$snap_data/charms/%s"
ls -la "$snap_data/charms"
	`,
			shquote(path.Join(w.icfg.CharmDir(), bootstrap.ControllerCharmArchive)),
			bootstrap.ControllerSnapPackageName,
			bootstrap.ControllerCharmArchive,
		))
	}

	// Stage controller snap archive into snap-private storage so the confined
	// bootstrap worker can create the controller charm's one paired-material
	// resource. Every supported source mode leaves the snap at
	// SnapDir()/ControllerSnapArchive; asserted-local and store modes also leave
	// ControllerSnapAssertArchive there. Do not remove either host source until
	// every required private copy succeeds.
	hasControllerSnap := w.icfg.Bootstrap.ControllerSnapPath != "" ||
		w.icfg.Bootstrap.ControllerSnapRevision != 0
	if hasControllerSnap {
		snapSource := path.Join(w.icfg.SnapDir(), bootstrap.ControllerSnapArchive)
		assertSource := path.Join(w.icfg.SnapDir(), bootstrap.ControllerSnapAssertArchive)
		snapDataDir := path.Join("/var/snap", bootstrap.ControllerSnapPackageName, "current")
		snapDestination := bootstrap.ControllerSnapStagingPath(snapDataDir)
		// Unasserted local material has no host assertion, and its hand-off must
		// not mention a private assertion destination at all; asserted-local and
		// store modes have assertion material to stage.
		var assertDestination string
		if w.icfg.Bootstrap.ControllerSnapAssertPath != "" ||
			w.icfg.Bootstrap.ControllerSnapRevision != 0 {
			assertDestination = bootstrap.ControllerSnapAssertStagingPath(snapDataDir)
		}
		w.conf.AddRunCmd(cloudinit.LogProgressCmd("Staging controller snap archive into snap data"))
		// Render one `sh -ec` transaction: install snap; conditionally install
		// assertion; then rm -f both host sources. Quote every source and
		// destination with shquote. Do not split cleanup into a later runcmd.
		w.conf.AddRunCmd(renderSnapMaterialHandoff(
			snapSource, snapDestination, assertSource, assertDestination))
	}

	// Step 5: Write the staged files with owner-only permissions, stage host OS
	// identity, run jujud.init and the state command (bootstrap-state, or
	// recover-state for recovery allocations) within a single
	// trap-protected script. The trap guarantees the staging directory is
	// removed regardless of exit status, preventing credentials from persisting
	// on disk on failure. Cloud-init must never write directly into the
	// revision-specific snap data directory, so we use the stable staging path.
	//
	// Bootstrap invokes "snap run" via SSH as ubuntu then sudo. Snapd often
	// leaves the confined process cwd at /home/ubuntu, which strict AppArmor
	// cannot getcwd/stat. The jujud-init wrapper and jujud Main both chdir to
	// SNAP_COMMON before DefaultContext. Do not wrap snap run in a host-side
	// file redirect: confined stdio to redirected files is dropped.
	stagedRuntimeConfPath := path.Join(snapInitStagingDir, controllerruntimeconfig.Filename)
	stagedBootstrapParamsPath := path.Join(snapInitStagingDir, controllerruntimeconfig.FileNameBootstrapParams)
	stagedRecoveryParamsPath := path.Join(snapInitStagingDir, agent.RecoveryParamsFile)

	// Recovery allocations stage recovery/params alongside the bootstrap
	// params so jujud init delivers it into $SNAP_COMMON. Its presence makes
	// the data directory a recovery target. The state command is recover-state
	// instead of bootstrap-state, and carries no timeout.
	stateCmd := "bootstrap-state"
	timeoutArg := fmt.Sprintf(" --timeout %s", shquote(w.icfg.Bootstrap.Timeout.String()))
	recoveryStaging := ""
	if w.icfg.Bootstrap.StateInitializationParams.RecoveryMode {
		stateCmd = "recover-state"
		timeoutArg = ""
		if w.icfg.Bootstrap.RecoveryArchivePath == "" {
			recoveryStaging = fmt.Sprintf(`
install -D -m 600 /dev/null %[1]s
echo '' > %[1]s`, shquote(stagedRecoveryParamsPath))
		} else {
			paramsData, err := (internalrecovery.Params{
				ArchivePath: path.Join(
					"/var/snap", bootstrap.ControllerSnapPackageName, "common", internalrecovery.ArchiveFile,
				),
				SHA256:       w.icfg.Bootstrap.RecoveryArchiveSHA256,
				AgentVersion: w.icfg.Bootstrap.AgentVersion,
				ControllerID: w.icfg.MachineId,
				Node:         w.icfg.Bootstrap.StateInitializationParams,
			}).Marshal()
			if err != nil {
				return errors.Annotate(err, "marshalling recovery params")
			}
			recoveryStaging = fmt.Sprintf(`
install -D -m 600 /dev/null %[1]s
echo %[2]s > %[1]s`, shquote(stagedRecoveryParamsPath), shquote(string(paramsData)))
		}
	}

	w.conf.AddRunCmd(cloudinit.LogProgressCmd("Configuring snap controller"))
	w.conf.AddRunCmd(fmt.Sprintf(
		`set -e
mkdir -p -m 700 %[1]s
trap 'rm -rf %[1]s' EXIT
install -D -m 600 /dev/null %[2]s
echo %[3]s > %[2]s
install -D -m 600 /dev/null %[4]s
echo %[5]s > %[4]s
%[6]s
cp -L /etc/os-release /var/snap/%[7]s/common/host-os-release
snap run %[7]s.init %[1]s
snap run %[7]s.%[8]s%[9]s`,
		shquote(snapInitStagingDir),
		shquote(stagedRuntimeConfPath),
		shquote(string(stagedRuntimeCfgContent)),
		shquote(stagedBootstrapParamsPath),
		shquote(string(bootstrapParams)),
		recoveryStaging,
		bootstrap.ControllerSnapPackageName,
		stateCmd,
		timeoutArg,
	))

	// Step 6: Start and enable the initialized snap controller daemon.
	w.conf.AddRunCmd(cloudinit.LogProgressCmd("Starting snap controller"))
	w.conf.AddRunCmd(fmt.Sprintf("snap start %s --enable", bootstrap.ControllerSnapPackageName))

	return nil
}

// renderSnapMaterialHandoff renders the single fail-fast shell transaction
// that stages the controller snap archive into snap-private storage and then
// removes both host sources. When assertDestination is non-empty the host
// assertion is copied too, guarded by its existence at run time; the cleanup
// always names both host source paths, so removing an absent assertion is
// harmless. Any failed copy aborts the transaction before the cleanup, so a
// partial hand-off never deletes host material it failed to stage.
func renderSnapMaterialHandoff(snapSource, snapDestination, assertSource, assertDestination string) string {
	script := fmt.Sprintf("install -D -m 0644 %[1]s %[2]s\n", shquote(snapSource), shquote(snapDestination))
	if assertDestination != "" {
		script += fmt.Sprintf(`
if [ -e %[1]s ]; then
	install -D -m 0644 %[1]s %[2]s
fi
`,
			shquote(assertSource), shquote(assertDestination))
	}
	script += fmt.Sprintf("rm -f %[1]s %[2]s", shquote(snapSource), shquote(assertSource))
	return "sh -ec " + shquote(script)
}

func (w *userdataConfig) addLocalControllerCharmsUpload() error {
	if w.icfg.Bootstrap == nil {
		return nil
	}

	charmPath := w.icfg.Bootstrap.ControllerCharm

	if charmPath == "" {
		return nil
	}

	logger.Infof(context.TODO(), "preparing to upload controller charm from %v", charmPath)
	charmData, err := stdos.ReadFile(charmPath)
	if err != nil {
		return errors.Trace(err)
	}
	w.conf.AddRunBinaryFile(path.Join(w.icfg.CharmDir(), bootstrap.ControllerCharmArchive), charmData, 0o644)

	return nil
}

// addControllerSnapUpload embeds the controller snap (and optional assertion
// file) from the local filesystem into the cloud-init payload so that they are
// available in the instance's snap directory at boot time.
// The install mode (normal vs dangerous) is determined by the presence of the
// assertion file: if no assertion is provided the snap is installed in
// dangerous mode.
func (w *userdataConfig) addControllerSnapUpload() error {
	if w.icfg.Bootstrap == nil {
		return nil
	}

	snapPath := w.icfg.Bootstrap.ControllerSnapPath
	if snapPath == "" {
		return nil
	}

	snapData, err := stdos.ReadFile(snapPath)
	if err != nil {
		return errors.Trace(err)
	}

	f := path.Join(w.icfg.SnapDir(), bootstrap.ControllerSnapArchive)
	w.conf.AddRunBinaryFile(f, snapData, 0o644)
	logger.Debugf(context.TODO(), "added controller snap archive to cloud-init with path %q", f)

	assertPath := w.icfg.Bootstrap.ControllerSnapAssertPath
	if assertPath == "" {
		return nil
	}

	assertData, err := stdos.ReadFile(assertPath)
	if err != nil {
		return errors.Trace(err)
	}
	f = path.Join(w.icfg.SnapDir(), bootstrap.ControllerSnapAssertArchive)
	w.conf.AddRunBinaryFile(f, assertData, 0o644)
	logger.Debugf(context.TODO(), "added controller snap assert to cloud-init with path %q", f)

	return nil
}

// addControllerSnapInstall appends cloud-init run commands that install the
// controller snap that was previously uploaded by addControllerSnapUpload.
// The machine only ever installs from the file the client uploaded; it never
// contacts the store. A file install tracks no channel, so snapd never
// auto-refreshes a running controller, for every source mode. When an
// assertion file is present the snap is acknowledged before installation;
// otherwise --dangerous is used to allow sideloading from a local path without
// an assertion.
func (w *userdataConfig) addControllerSnapInstall() error {
	if w.icfg.Bootstrap == nil {
		return nil
	}

	// A store-based source mode pins an exact revision that the machine
	// downloads itself during provisioning.
	if w.icfg.Bootstrap.ControllerSnapRevision != 0 {
		return w.addControllerSnapStoreInstall()
	}

	if w.icfg.Bootstrap.ControllerSnapPath == "" {
		return nil
	}

	snapFile := path.Join(w.icfg.SnapDir(), bootstrap.ControllerSnapArchive)
	assertPath := w.icfg.Bootstrap.ControllerSnapAssertPath

	w.conf.AddRunCmd(cloudinit.LogProgressCmd("Installing controller snap from local path %q", snapFile))
	if assertPath != "" {
		assertFile := path.Join(w.icfg.SnapDir(), bootstrap.ControllerSnapAssertArchive)
		w.conf.AddRunCmd(fmt.Sprintf("snap ack %s", assertFile))
		w.conf.AddRunCmd(fmt.Sprintf("snap install %s", snapFile))
		logger.Debugf(context.TODO(), "added snap install commands (with assertion) for %q", snapFile)
		w.addSnapVersionCheck(bootstrap.ControllerSnapPackageName, w.icfg.Bootstrap.ControllerSnapExpectedVersion)
	} else {
		w.conf.AddRunCmd(fmt.Sprintf("snap install --dangerous %s", snapFile))
		logger.Debugf(context.TODO(), "added snap install --dangerous command for %q", snapFile)
		w.addSnapVersionCheck(bootstrap.ControllerSnapPackageName, w.icfg.Bootstrap.ControllerSnapExpectedVersion)
	}

	return nil
}

// addControllerSnapStoreInstall appends cloud-init run commands that download
// the exact controller snap revision the client resolved, then acknowledge and
// install it from the downloaded file. Downloading a pinned revision means the
// machine cannot receive a different revision than the one the client validated
// (an edge channel that moves between resolution and provisioning cannot drift).
// A file install tracks no channel, so snapd never auto-refreshes a running
// controller.
func (w *userdataConfig) addControllerSnapStoreInstall() error {
	packageName := bootstrap.ControllerSnapPackageName
	revision := w.icfg.Bootstrap.ControllerSnapRevision

	snapDir := w.icfg.SnapDir()
	snapFile := path.Join(snapDir, packageName+".snap")
	assertFile := path.Join(snapDir, packageName+".assert")

	w.conf.AddRunCmd(fmt.Sprintf("mkdir -p %s", shquote(snapDir)))
	w.conf.AddRunCmd(cloudinit.LogProgressCmd(
		"Downloading controller snap %q revision %d", packageName, revision,
	))
	w.conf.AddRunCmd(fmt.Sprintf(
		"(cd %s && snap download %s --revision=%d --basename=%s)",
		shquote(snapDir), shquote(packageName), revision, shquote(packageName),
	))
	w.conf.AddRunCmd(fmt.Sprintf("snap ack %s", shquote(assertFile)))
	w.conf.AddRunCmd(fmt.Sprintf("snap install %s", shquote(snapFile)))
	w.addSnapVersionCheck(packageName, w.icfg.Bootstrap.ControllerSnapExpectedVersion)

	return nil
}

func (w *userdataConfig) addSnapVersionCheck(packageName, expected string) {
	if expected == "" {
		return
	}
	w.conf.AddRunCmd(cloudinit.LogProgressCmd(
		"Validating installed controller snap version matches %q", expected,
	))
	w.conf.AddRunCmd(fmt.Sprintf(
		`installed_version=$(snap list %s | awk 'NR>1 {print $2; exit}'); test "$installed_version" = %s || (echo "controller snap version mismatch: expected %s, got $installed_version"; exit 1)`,
		shquote(packageName), shquote(expected), shquote(expected),
	))
}

// addLocalBinaryFile uses the ordinary binary-file API for small files and
// the same transporter with a file-backed source for larger ones.
// addRecoveryArchive stages the archive for jujud.init to copy into snap
// confinement. The destination is published only after its expected digest is
// verified. This handoff is distinct from recover-state's temporary dump
// staging while it replays the archive.
func (w *userdataConfig) addRecoveryArchive() error {
	checksum := strings.TrimPrefix(w.icfg.Bootstrap.RecoveryArchiveSHA256, "sha256-")
	if len(checksum) != sha256.Size*2 {
		return errors.New("invalid recovery archive checksum")
	}
	if _, err := hex.DecodeString(checksum); err != nil {
		return errors.Annotate(err, "invalid recovery archive checksum")
	}
	checksum = strings.ToLower(checksum)
	destination := path.Join(snapInitStagingDir, internalrecovery.ArchiveFile)
	partial := destination + ".partial"
	if err := w.addLocalBinaryFile(partial, w.icfg.Bootstrap.RecoveryArchivePath, 0o600); err != nil {
		return errors.Annotate(err, "staging recovery archive")
	}

	w.conf.AddScripts(
		fmt.Sprintf("recovery_sha256=$(sha256sum %s) || exit 1", shquote(partial)),
		fmt.Sprintf(`[ "${recovery_sha256%%%% *}" = %s ] || { echo "recovery archive checksum mismatch" >&2; exit 1; }`, shquote(checksum)),
		fmt.Sprintf("mv -f %s %s", shquote(partial), shquote(destination)),
	)
	return nil
}

func (w *userdataConfig) addLocalBinaryFile(destination, source string, mode uint) error {
	file, err := stdos.Open(source)
	if err != nil {
		return errors.Annotate(err, "opening local file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return errors.Annotate(err, "reading local file metadata")
	}
	if !info.Mode().IsRegular() {
		return errors.New("local file is not a regular file")
	}
	if info.Size() <= maxInlineRecoveryFileSize {
		data, err := io.ReadAll(io.LimitReader(file, maxInlineRecoveryFileSize+1))
		if err != nil {
			return errors.Annotate(err, "reading local file")
		}
		if len(data) <= maxInlineRecoveryFileSize {
			w.conf.AddRunBinaryFile(destination, data, mode)
			return nil
		}
	}
	return errors.Trace(w.conf.AddRunBinaryFileFromPath(destination, source, mode))
}

func (w *userdataConfig) addDownloadToolsCmds() error {
	tools := w.icfg.ToolsList()[0]
	if strings.HasPrefix(tools.URL, fileSchemePrefix) {
		source := tools.URL[len(fileSchemePrefix):]
		destination := path.Join(w.icfg.JujuTools(), "tools.tar.gz")
		if w.icfg.Bootstrap != nil && w.icfg.Bootstrap.RecoveryMode {
			if err := w.addLocalBinaryFile(destination, source, 0o644); err != nil {
				return errors.Annotate(err, "staging recovery agent")
			}
		} else {
			toolsData, err := stdos.ReadFile(source)
			if err != nil {
				return err
			}
			w.conf.AddRunBinaryFile(destination, toolsData, 0o644)
		}
	} else {
		curlCommand := curlCommand
		var urls []string
		for _, tools := range w.icfg.ToolsList() {
			urls = append(urls, tools.URL)
		}
		if w.icfg.Bootstrap != nil {
			curlCommand += " --retry 10"
			if w.icfg.DisableSSLHostnameVerification {
				curlCommand += " --insecure"
			}

			curlProxyArgs := w.formatCurlProxyArguments()
			curlCommand += curlProxyArgs
		} else {
			// Allow up to 20 seconds for curl to make a connection. This prevents
			// slow/broken routes from holding up others.
			//
			// TODO(axw) 2017-02-14 #1654943
			// When we model spaces everywhere, we should give
			// priority to the URLs that we know are accessible
			// based on space overlap.
			curlCommand += " --connect-timeout 20"

			// Don't go through the proxy when downloading tools from the controllers
			curlCommand += ` --noproxy "*"`

			// Our API server certificates are unusable by curl (invalid subject name),
			// so we must disable certificate validation. It doesn't actually
			// matter, because there is no sensitive information being transmitted
			// and we verify the tools' hash after.
			curlCommand += " --insecure"
		}
		curlCommand += " -o $bin/tools.tar.gz"
		w.conf.AddRunCmd(cloudinit.LogProgressCmd("Fetching Juju agent version %s for %s", tools.Version.Number, tools.Version.Arch))
		logger.Infof(context.TODO(), "Fetching agent: <%s>", urls)
		w.conf.AddRunCmd(toolsDownloadCommand(curlCommand, urls))
	}

	w.conf.AddScripts(
		fmt.Sprintf("sha256sum $bin/tools.tar.gz > $bin/juju%s.sha256", tools.Version),
		fmt.Sprintf(`grep '%s' $bin/juju%s.sha256 || (echo "Tools checksum mismatch"; exit 1)`,
			tools.SHA256, tools.Version),
		"tar zxf $bin/tools.tar.gz -C $bin --no-same-owner",
	)

	toolsJson, err := json.Marshal(tools)
	if err != nil {
		return err
	}
	w.conf.AddScripts(
		fmt.Sprintf("echo -n %s > $bin/downloaded-tools.txt", shquote(string(toolsJson))),
	)

	return nil
}

// toolsDownloadCommand takes a curl command minus the source URL,
// and generates a command that will cycle through the URLs until
// one succeeds.
func toolsDownloadCommand(curlCommand string, urls []string) string {
	parsedTemplate := template.Must(
		template.New("ToolsDownload").Funcs(
			template.FuncMap{"shquote": shquote},
		).Parse(toolsDownloadTemplate),
	)
	var buf bytes.Buffer
	err := parsedTemplate.Execute(&buf, map[string]any{
		"ToolsDownloadCommand":  curlCommand,
		"ToolsDownloadWaitTime": toolsDownloadWaitTime,
		"URLs":                  urls,
	})
	if err != nil {
		panic(errors.Annotate(err, "agent binaries download template error"))
	}
	return buf.String()
}

// addAgentInfo adds agent-required information to the agent's directory
// and returns the agent directory name.
func (c *userdataConfig) addAgentInfo(tag names.Tag) (agent.Config, error) {
	acfg, err := c.icfg.AgentConfig(tag, c.icfg.AgentVersion().Number)
	if err != nil {
		return nil, errors.Trace(err)
	}
	acfg.SetValue(agent.AgentServiceName, c.icfg.MachineAgentServiceName)
	cmds, err := acfg.WriteCommands(c.conf.ShellRenderer())
	if err != nil {
		return nil, errors.Annotate(err, "failed to write commands")
	}
	c.conf.AddScripts(fmt.Sprintf("if [ ! -e %s ]; then", shquote(agent.ConfigPath(c.icfg.DataDir, tag))))
	c.conf.AddScripts(cmds...)
	c.conf.AddScripts("fi")
	return acfg, nil
}

func (c *userdataConfig) addMachineAgentToBoot() error {
	svc, err := c.icfg.InitService(c.conf.ShellRenderer())
	if err != nil {
		return errors.Trace(err)
	}

	// Make the agent run via a symbolic link to the actual tools
	// directory, so it can upgrade itself without needing to change
	// the init script.
	toolsDir := c.icfg.ToolsDir(c.conf.ShellRenderer())
	c.conf.AddScripts(c.toolsSymlinkCommand(toolsDir))

	name := c.tag.String()
	cmds, err := svc.InstallCommands()
	if err != nil {
		return errors.Annotatef(err, "cannot make cloud-init init script for the %s agent", name)
	}
	svcName := c.icfg.MachineAgentServiceName
	if c.icfg.Bootstrap != nil && c.icfg.Bootstrap.StateInitializationParams.RecoveryMode {
		// Recovery: install the machine agent service but do not start
		// it. Until the recovery import completes there is no controller
		// database or API for it to connect to, so starting it would only
		// produce error loops. A later recovery stage enables the service.
		c.conf.AddRunCmd(cloudinit.LogProgressCmd("Installing Juju machine agent (service %s) without starting it (recovery)", svcName))
	} else {
		startCmds, err := svc.StartCommands()
		if err != nil {
			return errors.Annotatef(err, "cannot make cloud-init init script for the %s agent", name)
		}
		cmds = append(cmds, startCmds...)
		c.conf.AddRunCmd(cloudinit.LogProgressCmd("Starting Juju machine agent (service %s)", svcName))
	}
	c.conf.AddScripts(cmds...)
	return nil
}

// SetUbuntuUser creates an "ubuntu" use for unix systems so the juju client
// can access the machine using ssh with the configuration we expect.
// It may make sense in the future to add a "juju" user instead across
// all distributions.
func SetUbuntuUser(conf cloudinit.CloudConfig, authorizedKeys string) {
	targetOS := ostype.OSTypeForName(conf.GetOS())
	var groups []string
	if targetOS == ostype.Ubuntu {
		groups = UbuntuGroups
	}
	conf.AddUser(&cloudinit.User{
		Name:              "ubuntu",
		Groups:            groups,
		Shell:             "/bin/bash",
		Sudo:              "ALL=(ALL) NOPASSWD:ALL",
		SSHAuthorizedKeys: authorizedKeys,
	})
}

// TODO(ericsnow) toolsSymlinkCommand should just be replaced with a
// call to shell.Renderer.Symlink.

func (c *userdataConfig) toolsSymlinkCommand(toolsDir string) string {
	return fmt.Sprintf(
		"ln -s %v %s",
		c.icfg.AgentVersion(),
		shquote(toolsDir),
	)
}

func shquote(p string) string {
	return utils.ShQuote(p)
}

// packageManagerProxySettings implements cloudinit.PackageManagerProxyConfig.
type packageManagerProxySettings struct {
	aptProxy            proxy.Settings
	aptMirror           string
	snapProxy           proxy.Settings
	snapStoreAssertions string
	snapStoreProxyID    string
	snapStoreProxyURL   string
}

// AptProxy implements cloudinit.PackageManagerProxyConfig.
func (p packageManagerProxySettings) AptProxy() proxy.Settings { return p.aptProxy }

// AptMirror implements cloudinit.PackageManagerConfig.
func (p packageManagerProxySettings) AptMirror() string { return p.aptMirror }

// SnapProxy implements cloudinit.PackageManagerProxyConfig.
func (p packageManagerProxySettings) SnapProxy() proxy.Settings { return p.snapProxy }

// SnapStoreAssertions implements cloudinit.PackageManagerProxyConfig.
func (p packageManagerProxySettings) SnapStoreAssertions() string { return p.snapStoreAssertions }

// SnapStoreProxyID implements cloudinit.PackageManagerProxyConfig.
func (p packageManagerProxySettings) SnapStoreProxyID() string { return p.snapStoreProxyID }

// SnapStoreProxyURL implements cloudinit.PackageManagerProxyConfig.
func (p packageManagerProxySettings) SnapStoreProxyURL() string { return p.snapStoreProxyURL }
