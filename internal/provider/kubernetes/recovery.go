// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package kubernetes

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/juju/errors"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/internal/cloudconfig/podcfg"
	internalerrors "github.com/juju/juju/internal/errors"
	k8sexec "github.com/juju/juju/internal/provider/kubernetes/exec"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

const recoveryAgentPollDelay = 500 * time.Millisecond

// recoveryPodSetup builds the controller-0 startup shell snippet for a
// recovery allocation. Once recover-state records InitialisedFile, subsequent
// restarts skip archive waiting and recover-state and start Pebble directly.
// Before InitialisedFile exists, a retained initialisation-started marker
// means an earlier initialisation did not complete and fails closed without
// replaying recover-state or starting Pebble. Once state import completes and
// removes the recovery directory (leaving agent.conf in place without
// recovery/params), restarts likewise skip recovery setup and start Pebble
// directly; otherwise setup waits for the uploaded archive and propagates any
// recover-state exit status.
func recoveryPodSetup(agentConfigPath, bootstrapStateCmd string) string {
	return fmt.Sprintf(
		`if test -f "$JUJU_DATA_DIR/%s"; then :; `+
			`elif test -e "$JUJU_DATA_DIR/%s"; then `+
			`echo "recovery initialisation was already started; provision a new replacement" >&2; exit 1; `+
			`elif test -f "%s" && ! test -e "$JUJU_DATA_DIR/%s"; then :; `+
			`else `+
			`until test -e "$JUJU_DATA_DIR/%s"; do sleep 1; done; `+
			`%s || exit $?; `+
			`fi`,
		internalrecovery.InitialisedFile,
		internalrecovery.StartedFile,
		agentConfigPath,
		internalrecovery.ParamsFile,
		internalrecovery.ArchiveFile,
		bootstrapStateCmd,
	)
}

// WaitForRecoveryAgent waits until the replacement Kubernetes controller agent
// has observed its recovery import fence, or until startup fails, times out or
// is cancelled.
func (k *kubernetesClient) WaitForRecoveryAgent(
	ctx context.Context,
	pcfg *podcfg.ControllerPodConfig,
) error {
	execClient, err := k.controllerExecClient()
	if err != nil {
		return internalerrors.Capture(err)
	}
	return waitForRecoveryAgent(ctx, execClient, pcfg)
}

// waitForRecoveryAgent polls the replacement controller's api-server container
// until both the recovery marker and the agent's wait acknowledgement exist as
// regular files, or until a non-retryable exec error, timeout or cancellation
// occurs.
func waitForRecoveryAgent(
	ctx context.Context,
	execClient k8sexec.Executor,
	pcfg *podcfg.ControllerPodConfig,
) error {
	if pcfg == nil || pcfg.Bootstrap == nil {
		return errors.NotValidf("missing controller pod bootstrap config")
	}
	if pcfg.DataDir == "" {
		return errors.NotValidf("missing controller pod data directory")
	}

	podName := pcfg.GetPodName()
	probe := []string{
		"test", "-f", path.Join(pcfg.DataDir, agent.RecoveryParamsFile),
		"&&",
		"test", "-f", path.Join(pcfg.DataDir, agent.RecoveryAgentWaitingFile),
	}

	waitCtx, cancel := context.WithTimeout(ctx, pcfg.Bootstrap.Timeout)
	defer cancel()

	for {
		if err := waitCtx.Err(); err != nil {
			return internalerrors.Capture(err)
		}
		var stderr bytes.Buffer
		err := execClient.Exec(waitCtx, k8sexec.ExecParams{
			PodName:       podName,
			ContainerName: apiServerContainerName,
			Commands:      probe,
			Stderr:        &stderr,
		}, nil)
		if err == nil {
			return nil
		}
		if waitErr := waitCtx.Err(); waitErr != nil {
			return internalerrors.Capture(waitErr)
		}
		if !isRetryableRecoveryProbeError(err) {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return internalerrors.Errorf("%s: %w", msg, err)
			}
			return internalerrors.Capture(err)
		}

		timer := time.NewTimer(recoveryAgentPollDelay)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return internalerrors.Capture(waitCtx.Err())
		case <-timer.C:
		}
	}
}

// isRetryableRecoveryProbeError reports whether err from the recovery fence
// probe indicates that the container is still starting or the markers are not
// present yet, as opposed to an exec or permission failure.
func isRetryableRecoveryProbeError(err error) bool {
	if k8sexec.IsContainerNotRunningError(err) {
		return true
	}
	var notRunning *k8sexec.ContainerNotRunningError
	if internalerrors.As(err, &notRunning) {
		return true
	}
	var exitErr k8sexec.ExitError
	if internalerrors.As(err, &exitErr) {
		return exitErr.ExitStatus() == 1
	}
	if exitErr, ok := errors.Cause(err).(k8sexec.ExitError); ok {
		return exitErr.ExitStatus() == 1
	}
	return false
}
