// Copyright 2015 Canonical Ltd.
// Copyright 2015 Cloudbase Solutions SRL
// Licensed under the AGPLv3, see LICENCE file for details.

package cloudinit

import (
	"slices"
	"strings"
)

// addPackageCommandsCommon is a helper function which applies the given
// packaging-related options to the given CloudConfig.
func addPackageCommandsCommon(
	cfg CloudConfig,
	proxyCfg PackageManagerProxyConfig,
	addUpdateScripts bool,
	addUpgradeScripts bool,
) error {
	// Set the package mirror.
	if proxyCfg.AptMirror() != "" {
		cfg.SetPackageMirror(proxyCfg.AptMirror())
	}

	// Bring packages up-to-date.
	cfg.SetSystemUpdate(addUpdateScripts)
	cfg.SetSystemUpgrade(addUpgradeScripts)

	// Always run this step - this is where we install packages that juju
	// requires.
	cfg.addRequiredPackages()

	// TODO(bogdanteleaga): Deal with proxy settings on CentOS
	return cfg.updateProxySettings(proxyCfg)
}

// renderScriptCommon is a helper function which generates a bash script that
// applies all the settings given by the provided CloudConfig when run.
func renderScriptCommon(cfg CloudConfig) (string, error) {
	// TODO(axw): 2013-08-23 bug 1215777
	// Carry out configuration for ssh-keys-per-user,
	// machine-updates-authkeys, using cloud-init config.
	//
	// We should work with smoser to get a supported
	// command in (or next to) cloud-init for manually
	// invoking cloud-config. This would address the
	// above comment by removing the need to generate a
	// script "by hand".

	// Bootcmds must be run before anything else,
	// as they may affect package installation.
	bootcmds := cfg.BootCmds()

	// Depending on cfg, potentially add package sources and packages.
	pkgcmds, err := cfg.getCommandsForAddingPackages()
	if err != nil {
		return "", err
	}

	setup := slices.Concat(bootcmds, pkgcmds, cfg.RunCmds())
	// We must initialise progress reporting before entering
	// the subshell and redirecting stderr.
	script := []string{"#!/bin/bash", "set -e", InitProgressCmd()}
	stdout, stderr := cfg.Output(OutAll)
	if stderr != "" {
		setup = redirectScriptOutput(setup, stdout)
		setup = redirectScriptOutput(setup, stderr)
	} else {
		setup = redirectScriptOutput(setup, stdout+" 2>&1")
	}
	return strings.Join(append(script, setup...), "\n"), nil
}

func redirectScriptOutput(commands []string, output string) []string {
	logger, piped := strings.CutPrefix(strings.TrimLeft(output, " \t"), "|")
	if !piped {
		return slices.Concat([]string{"("}, commands, []string{") " + output})
	}
	pipe := "|"
	if strings.HasPrefix(logger, "&") {
		pipe = "|&"
		logger = logger[1:]
	}

	// Group the logger so its own shell operators stay on the right of the
	// pipe. The subshell's EXIT trap sees both statuses even under set -e.
	// A setup error takes precedence over a logging error.
	return slices.Concat([]string{
		"(",
		`trap 'exit "$(( PIPESTATUS[0] ? PIPESTATUS[0] : PIPESTATUS[1] ))"' EXIT`,
		"(",
	}, commands, []string{") " + pipe + " (", logger, ")", ")"})
}

func copyStringSlice(s []string) []string {
	if s == nil {
		return nil
	}
	res := make([]string, len(s))
	copy(res, s)
	return res
}
