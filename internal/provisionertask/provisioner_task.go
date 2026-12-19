// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package provisionertask

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/juju/collections/set"
	"github.com/juju/collections/transform"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"

	"github.com/juju/juju/api"
	apiprovisioner "github.com/juju/juju/api/agent/provisioner"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/life"
	"github.com/juju/juju/core/logger"
	corenetwork "github.com/juju/juju/core/network"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/status"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/workerpool"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/environs/imagemetadata"
	"github.com/juju/juju/environs/instances"
	"github.com/juju/juju/environs/simplestreams"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/password"
	providercommon "github.com/juju/juju/internal/provider/common"
	"github.com/juju/juju/internal/storage"
	coretools "github.com/juju/juju/internal/tools"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/internal/wrench"
	"github.com/juju/juju/rpc/params"
)

type ProvisionerTask interface {
	worker.Worker

	// SetNumProvisionWorkers resizes the pool of provision workers.
	SetNumProvisionWorkers(numWorkers int)
}

// MachinesAPI describes API methods required to access machine provisioning info.
type MachinesAPI interface {
	Machines(context.Context, ...names.MachineTag) ([]apiprovisioner.MachineResult, error)
	MachinesWithTransientErrors(context.Context) ([]apiprovisioner.MachineStatusResult, error)
	WatchMachineErrorRetry(context.Context) (watcher.NotifyWatcher, error)
	WatchModelMachines(context.Context) (watcher.StringsWatcher, error)
	ProvisioningInfo(_ context.Context, machineTags []names.MachineTag) (params.ProvisioningInfoResults, error)
}

// DistributionGroupFinder provides access to machine distribution groups.
type DistributionGroupFinder interface {
	DistributionGroupByMachineId(context.Context, ...names.MachineTag) ([]apiprovisioner.DistributionGroupResult, error)
}

// ToolsFinder is an interface used for finding tools to run on
// provisioned instances.
type ToolsFinder interface {
	// FindTools returns a list of tools matching the specified
	// version, os, and architecture. If arch is empty, the
	// implementation is expected to use a well documented default.
	FindTools(ctx context.Context, version semversion.Number, os string, arch string) (coretools.List, error)
}

// ControllerAPI describes API methods for querying a controller.
type ControllerAPI interface {
	ControllerConfig(context.Context) (controller.Config, error)
	CACert(context.Context) (string, error)
	ModelUUID(context.Context) (string, error)
	ModelConfig(context.Context) (*config.Config, error)
	WatchForModelConfigChanges(context.Context) (watcher.NotifyWatcher, error)
	APIAddresses(context.Context) ([]string, error)
}

// ContainerManagerConfigGetter describes methods for retrieving model config
// needed for configuring the container manager.
type ContainerManagerConfigGetter interface {
	ContainerManagerConfig(context.Context, params.ContainerManagerConfigParams) (params.ContainerManagerConfig, error)
}

// RetryStrategy defines the retry behavior when encountering a retryable
// error during provisioning.
//
// TODO(katco): 2016-08-09: lp:1611427
type RetryStrategy struct {
	RetryDelay time.Duration
	RetryCount int
}

// GetMachineInstanceInfoSetter provides the interface for setting the
// instance info of a machine. It takes a machine provisioner API as input
// so it can be used when we don't have a machine service available.
type GetMachineInstanceInfoSetter func(machineProvisioner apiprovisioner.MachineProvisioner) func(
	ctx context.Context,
	id instance.Id,
	displayName string,
	nonce string,
	characteristics *instance.HardwareCharacteristics,
	networkConfig []params.NetworkConfig,
	volumes []params.Volume,
	volumeAttachments map[string]params.VolumeAttachmentInfo,
) error

// TaskConfig holds the initialisation data for a ProvisionerTask instance.
type TaskConfig struct {
	ControllerUUID               string
	ModelUUID                    string
	Logger                       logger.Logger
	ControllerAPI                ControllerAPI
	MachinesAPI                  MachinesAPI
	GetMachineInstanceInfoSetter GetMachineInstanceInfoSetter
	DistributionGroupFinder      DistributionGroupFinder
	ToolsFinder                  ToolsFinder
	MachineWatcher               watcher.StringsWatcher
	RetryWatcher                 watcher.NotifyWatcher
	Broker                       environs.InstanceBroker
	ImageStream                  string
	RetryStartInstanceStrategy   RetryStrategy
	NumProvisionWorkers          int
	EventProcessedCb             func(string)
}

// NewProvisionerTask creates a new ProvisionerTask instance. The
// MachineWatcher is expected to be started before this function returns.
func NewProvisionerTask(cfg TaskConfig) (ProvisionerTask, error) {
	machineChanges := cfg.MachineWatcher.Changes()
	workers := []worker.Worker{cfg.MachineWatcher}
	var retryChanges watcher.NotifyChannel
	if cfg.RetryWatcher != nil {
		retryChanges = cfg.RetryWatcher.Changes()
		workers = append(workers, cfg.RetryWatcher)
	}
	task := &provisionerTask{
		controllerUUID:               cfg.ControllerUUID,
		modelUUID:                    cfg.ModelUUID,
		logger:                       cfg.Logger,
		controllerAPI:                cfg.ControllerAPI,
		machinesAPI:                  cfg.MachinesAPI,
		getMachineInstanceInfoSetter: cfg.GetMachineInstanceInfoSetter,
		distributionGroupFinder:      cfg.DistributionGroupFinder,
		toolsFinder:                  cfg.ToolsFinder,
		machineChanges:               machineChanges,
		retryChanges:                 retryChanges,
		broker:                       cfg.Broker,
		machines:                     make(map[string]apiprovisioner.MachineProvisioner),
		machinesStarting:             make(map[string]bool),
		machinesStopDeferred:         make(map[string]bool),
		machinesStopping:             make(map[string]bool),
		machinesStopped:              make(map[string]bool),
		availabilityZoneMachines:     make([]*AvailabilityZoneMachine, 0),
		stuckMachines:                make(map[string]int),
		imageStream:                  cfg.ImageStream,
		retryStartInstanceStrategy:   cfg.RetryStartInstanceStrategy,
		wp:                           workerpool.NewWorkerPool(cfg.Logger, cfg.NumProvisionWorkers),
		wpSizeChan:                   make(chan int, 1),
		eventProcessedCb:             cfg.EventProcessedCb,
	}
	err := catacomb.Invoke(catacomb.Plan{
		Name: "provisioner-task",
		Site: &task.catacomb,
		Work: task.loop,
		Init: workers,
	})
	if err != nil {
		return nil, errors.Trace(err)
	}
	return task, nil
}

// The list of events that are passed into the eventProcessed callback by the
// provisioner task.
const (
	eventTypeProcessedMachines         = "processed-machines"
	eventTypeRetriedMachinesWithErrors = "retried-machines-with-errors"
	eventTypeResizedWorkerPool         = "resized-worker-pool"
	eventTypeQueuedStopInstances       = "queued-stop-instances"
)

type provisionerTask struct {
	catacomb catacomb.Catacomb

	controllerUUID               string
	modelUUID                    string
	logger                       logger.Logger
	controllerAPI                ControllerAPI
	machinesAPI                  MachinesAPI
	getMachineInstanceInfoSetter GetMachineInstanceInfoSetter
	distributionGroupFinder      DistributionGroupFinder
	toolsFinder                  ToolsFinder
	machineChanges               watcher.StringsChannel
	retryChanges                 watcher.NotifyChannel
	broker                       environs.InstanceBroker
	imageStream                  string
	retryStartInstanceStrategy   RetryStrategy

	machinesMutex            sync.RWMutex
	machines                 map[string]apiprovisioner.MachineProvisioner // machine ID -> machine
	machinesStarting         map[string]bool                              // machine IDs currently being started.
	machinesStopping         map[string]bool                              // machine IDs currently being stopped.
	machinesStopped          map[string]bool                              // machine IDs currently being stopped.
	machinesStopDeferred     map[string]bool                              // machine IDs which were set as dead while starting. They will be stopped once they are online.
	availabilityZoneMachines []*AvailabilityZoneMachine
	instances                map[instance.Id]instances.Instance // instanceID -> instance

	// stuckMachines holds the IDs of dying machines that could not be marked
	// dead, with the number of attempts made so far. It is rebuilt after each
	// batch, retaining unprocessed entries only for machine watcher events.
	// Entries are kept only when there is a retry watcher, and are dropped at
	// StuckMachineMaxAttempts. Only the loop goroutine accesses this map.
	stuckMachines map[string]int

	// A worker pool for starting/stopping instances in parallel.
	wp         *workerpool.WorkerPool
	wpSizeChan chan int

	// eventProcessedCb is an optional, externally-registered callback that
	// will be invoked when the task main loop successfully processes an event.
	// The event type is provided as the first arg to the callback.
	eventProcessedCb func(string)
}

// Kill implements worker.Worker.Kill.
func (task *provisionerTask) Kill() {
	task.catacomb.Kill(nil)
}

// Wait implements worker.Worker.Wait.
func (task *provisionerTask) Wait() error {
	return task.catacomb.Wait()
}

func (task *provisionerTask) loop() (taskErr error) {
	ctx := task.scopedContext()

	task.logger.Infof(ctx, "entering provisioner task loop; using provisioner pool with %d workers", task.wp.Size())
	defer func() {
		wpErr := task.wp.Close()
		if taskErr == nil {
			taskErr = wpErr
		}
		task.logger.Infof(ctx, "exiting provisioner task loop; err: %v", taskErr)
	}()

	// When the watcher is started, it will have the initial changes be all
	// the machines that are relevant. Also, since this is available straight
	// away, we know there will be some changes right off the bat.
	for {
		select {
		case <-task.catacomb.Dying():
			return task.catacomb.ErrDying()

		case ids, ok := <-task.machineChanges:
			if !ok {
				return errors.New("machine watcher closed channel")
			}

			if err := task.processMachines(ctx, ids); err != nil {
				return errors.Annotate(err, "processing updated machines")
			}

			task.notifyEventProcessedCallback(eventTypeProcessedMachines)

		case numWorkers := <-task.wpSizeChan:
			if task.wp.Size() == numWorkers {
				continue // nothing to do
			}

			// Stop the current pool (checking for any pending
			// errors) and create a new one.
			task.logger.Infof(ctx, "resizing provision worker pool size to %d", numWorkers)
			if err := task.wp.Close(); err != nil {
				return err
			}
			task.wp = workerpool.NewWorkerPool(task.logger, numWorkers)
			task.notifyEventProcessedCallback(eventTypeResizedWorkerPool)

		case <-task.retryChanges:
			if err := task.processMachinesWithTransientErrors(ctx); err != nil {
				return errors.Annotate(err, "processing machines with transient errors")
			}
			// Try again to mark the stuck machines dead, as nothing else
			// signals when what was blocking them has gone. Only this tries
			// them again, as changes to other machines can come at any time
			// and in any number.
			if len(task.stuckMachines) > 0 {
				stuckIDs := slices.Sorted(maps.Keys(task.stuckMachines))
				if err := task.processMachines(ctx, stuckIDs); err != nil {
					return errors.Annotate(err, "processing stuck machines")
				}
			}
			task.notifyEventProcessedCallback(eventTypeRetriedMachinesWithErrors)

		case <-task.wp.Done():
			// The worker pool has detected one or more errors and
			// is in the process of shutting down. Collect and
			// report any emitted errors.
			err := task.wp.Close()
			select {
			case <-task.catacomb.Dying():
				// If the provisioner task is dying, then we do not care about
				// the reason why the worker pool is done, just log those
				// errors.
				task.logger.Debugf(
					ctx, "worker pool error while provisioner task dying; err: %v",
					err,
				)
				return task.catacomb.ErrDying()
			default:
			}
			return err
		}
	}
}

func (task *provisionerTask) notifyEventProcessedCallback(evtType string) {
	if task.eventProcessedCb != nil {
		task.eventProcessedCb(evtType)
	}
}

// SetNumProvisionWorkers queues a pool resize request to be processed by the
// provisioner task main loop.
func (task *provisionerTask) SetNumProvisionWorkers(numWorkers int) {
	select {
	case task.wpSizeChan <- numWorkers:
	case <-task.catacomb.Dying():
	}
}

func (task *provisionerTask) processMachinesWithTransientErrors(ctx context.Context) error {
	results, err := task.machinesAPI.MachinesWithTransientErrors(ctx)
	if err != nil || len(results) == 0 {
		return nil
	}
	task.logger.Tracef(ctx, "processMachinesWithTransientErrors(%v)", results)
	var pending []apiprovisioner.MachineProvisioner
	for _, result := range results {
		if result.Status.Error != nil {
			task.logger.Errorf(ctx, "cannot retry provisioning of machine %q: %v", result.Machine.Id(), result.Status.Error)
			continue
		}
		machine := result.Machine
		if err := machine.SetStatus(ctx, status.Pending, "", nil); err != nil {
			task.logger.Errorf(ctx, "cannot reset status of machine %q: %v", machine.Id(), err)
			continue
		}
		if err := machine.SetInstanceStatus(ctx, status.Provisioning, "", nil); err != nil {
			task.logger.Errorf(ctx, "cannot reset instance status of machine %q: %v", machine.Id(), err)
			continue
		}
		task.machinesMutex.Lock()
		task.machines[machine.Id()] = machine
		task.machinesMutex.Unlock()
		pending = append(pending, machine)
	}
	return task.queueStartMachines(ctx, pending)
}

// ErrMachineStuck is the type of the error returned by classifyMachine for a
// dying machine that could not be marked dead yet.
const ErrMachineStuck = errors.ConstError("machine is stuck")

// StuckMachineMaxAttempts is the number of attempts made to mark a stuck
// machine dead, the first when it is found stuck and the others on the retry
// signal, before it is dropped from the stuck machines.
const StuckMachineMaxAttempts = 5

func (task *provisionerTask) processMachines(ctx context.Context, ids []string) error {
	// Process each machine once, even if a watcher reports duplicate IDs.
	ids = set.NewStrings(ids...).SortedValues()
	task.logger.Debugf(ctx, "processing machines %v", ids)

	// Populate the tasks maps of current instances and machines.
	if err := task.populateMachineMaps(ctx, ids); err != nil {
		return errors.Trace(err)
	}

	// Without the lock, check if the workerpool is idle.
	idleCtx, idleCtxCancel := context.WithTimeout(ctx, time.Second)
	defer idleCtxCancel()
	if task.wp.Idle(idleCtx) {
		// If the workerpool is idle, we can forget about any stopped machines.
		task.forgetStoppedMachines()
	}

	// Maintain zone-machine distributions.
	err := task.updateAvailabilityZoneMachines(ctx)
	if err != nil && !errors.Is(err, errors.NotImplemented) {
		return errors.Annotate(err, "updating AZ distributions")
	}

	// Find machines without an instance ID or that are stuck or dead.
	machines, err := task.pendingOrDead(ctx, ids)
	if err != nil {
		return errors.Trace(err)
	}

	task.reconcileStuckMachines(ctx, ids, machines.stuck)

	// Queue removal of any dead machines that are not already being
	// stopped or flagged for deferred stopping once they are online.
	if err := task.queueRemovalOfDeadMachines(ctx, machines.dead); err != nil {
		return errors.Trace(err)
	}

	// Queue start requests for any other pending instances.
	return errors.Trace(task.queueStartMachines(ctx, machines.pending))
}

// reconcileStuckMachines rebuilds the retry map from the batch's fresh results.
// A retry processes all tracked IDs, so only machines still stuck survive.
// Machine watcher events contain deltas, so entries outside that batch retain
// their counts. Missing, skipped and successfully classified machines are
// dropped.
//
// A machine that has used all its attempts is dropped, and logged once. This
// is safe, as it is only left dying and nothing else needs it to be tracked.
// Its ID is not expected to be seen as stuck again, as machine changes only
// follow a change of life, and a dying machine next becomes dead or is
// removed. Only when the provisioner is restarted are all the machines
// reported again, and then it starts with a fresh count, and at that point,
// using force is probably the wisest action.
func (task *provisionerTask) reconcileStuckMachines(ctx context.Context, ids, stuck []string) {
	previous := task.stuckMachines
	task.stuckMachines = make(map[string]int)
	if task.retryChanges == nil {
		// Without a retry watcher these entries could remain forever. Machine
		// watcher events will still process the machines when reported again.
		return
	}

	processed := set.NewStrings(ids...)
	for id, attempts := range previous {
		if !processed.Contains(id) {
			task.stuckMachines[id] = attempts
		}
	}
	for _, id := range stuck {
		attempts := previous[id] + 1
		if attempts >= StuckMachineMaxAttempts {
			// A later machine watcher event, including the initial event after
			// a restart, can trigger a fresh attempt. Neither guarantees that
			// the dependencies preventing removal have gone.
			task.logger.Errorf(ctx,
				"giving up automatic retries marking dying machine %q dead after %d attempts, "+
					"use force to remove the machine",
				id, attempts)
			continue
		}
		task.stuckMachines[id] = attempts
	}
}

func instanceIds(instances []instances.Instance) []string {
	ids := make([]string, 0, len(instances))
	for _, inst := range instances {
		ids = append(ids, string(inst.Id()))
	}
	return ids
}

// populateMachineMaps updates task.instances. Also updates task.machines map
// if a list of IDs is given.
func (task *provisionerTask) populateMachineMaps(ctx context.Context, ids []string) error {
	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()

	allInstances, err := task.broker.AllRunningInstances(ctx)
	if err != nil {
		return errors.Annotate(err, "getting all instances from broker")
	}
	instances := make(map[instance.Id]instances.Instance)
	for _, i := range allInstances {
		instances[i.Id()] = i
	}
	task.instances = instances

	// Update the machines map with new data for each of the machines in the
	// change list.
	machineTags := make([]names.MachineTag, len(ids))
	for i, id := range ids {
		machineTags[i] = names.NewMachineTag(id)
	}
	machines, err := task.machinesAPI.Machines(ctx, machineTags...)
	if err != nil {
		return errors.Annotatef(err, "getting machines %v", ids)
	}

	for i, result := range machines {
		switch {
		case result.Err == nil:
			task.machines[result.Machine.Id()] = result.Machine
		case params.IsCodeNotFoundOrCodeUnauthorized(result.Err):
			task.logger.Debugf(ctx, "machine %q not found in state", ids[i])
			delete(task.machines, ids[i])
		default:
			return errors.Annotatef(result.Err, "getting machine %v", ids[i])
		}
	}
	task.logger.Tracef(ctx, "provisioner task machine map %v", task.machines)
	return nil
}

// forgetStoppedMachines removes stopped machine flag if the machine is gone.
func (task *provisionerTask) forgetStoppedMachines() {
	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()
	for name := range task.machinesStopped {
		if _, ok := task.machines[name]; !ok {
			delete(task.machinesStopped, name)
		}
	}
}

// classifiedMachines groups machines by what the provisioner needs to do
// with them.
type classifiedMachines struct {
	// pending are machines that have no instance and need one started.
	pending []apiprovisioner.MachineProvisioner
	// stuck are the IDs of dying machines that could not be marked dead yet,
	// because they still host units, containers or storage. Marking them dead
	// is tried again on a later pass.
	stuck []string
	// dead are machines whose instances need to be stopped and removed.
	dead []apiprovisioner.MachineProvisioner
}

// pendingOrDead looks up machines with ids and returns those that do not
// have an instance id assigned yet, those that are dead, and those that are
// dying but cannot be marked dead yet. Any machines that are currently being
// stopped or have been marked for deferred stopping once they are online will
// be skipped. Any error classifying a machine other than it being stuck is
// returned, and stops the other machines being classified.
func (task *provisionerTask) pendingOrDead(
	ctx context.Context, ids []string,
) (classifiedMachines, error) {
	task.machinesMutex.RLock()
	defer task.machinesMutex.RUnlock()

	var batch classifiedMachines
	for _, id := range ids {
		// Ignore machines that have been either queued for deferred
		// stopping or are currently stopping.
		if _, found := task.machinesStopDeferred[id]; found {
			task.logger.Tracef(ctx, "pendingOrDead: ignoring machine %q; machine has deferred stop flag set", id)
			continue
		} else if _, found := task.machinesStopping[id]; found {
			task.logger.Tracef(ctx, "pendingOrDead: ignoring machine %q; machine is currently being stopped", id)
			continue
		} else if _, found := task.machinesStopped[id]; found {
			task.logger.Tracef(ctx, "pendingOrDead: ignoring machine %q; machine is already stopped", id)
			continue
		}

		machine, found := task.machines[id]
		if !found {
			task.logger.Infof(ctx, "machine %q not found", id)
			continue
		}
		var classification MachineClassification
		classification, err := classifyMachine(ctx, task.logger, machine)
		if errors.Is(err, ErrMachineStuck) {
			// Returning the error would stop the other machines being
			// provisioned, see #22192.
			task.logger.Warningf(ctx, "cannot mark dying machine %q dead yet: %v", id, err)
			batch.stuck = append(batch.stuck, id)
			continue
		} else if err != nil {
			return classifiedMachines{}, errors.Trace(err)
		}
		switch classification {
		case Pending:
			// Starts clear this flag under the write lock only after
			// registering the instance, so it is consistent with the
			// instance ID read above. Checking it later would allow a
			// start to finish after classification and be repeated.
			if task.machinesStarting[id] {
				task.logger.Tracef(ctx, "pendingOrDead: ignoring machine %q; machine is currently being started", id)
				continue
			}
			batch.pending = append(batch.pending, machine)
		case Dead:
			batch.dead = append(batch.dead, machine)
		}
	}

	task.logger.Debugf(ctx, "pending: %v, stuck: %v, dead: %v", batch.pending, batch.stuck, batch.dead)
	return batch, nil
}

func (task *provisionerTask) scopedContext() context.Context {
	return task.catacomb.Context(context.Background())
}

// ClassifiableMachine is an interface that provides methods to classify a
// machine based on its life cycle state and instance ID. It is used to
// determine if a machine is pending, dead, or has no instance ID assigned.
type ClassifiableMachine interface {
	Life() life.Value
	Id() string
	InstanceId(context.Context) (instance.Id, error)
	EnsureDead(context.Context) error
	Status(context.Context) (status.Status, string, error)
	InstanceStatus(context.Context) (status.Status, string, error)
}

// MachineClassification represents the classification of a machine based on
// its life cycle state. It can be None, Pending, or Dead.
type MachineClassification string

const (
	None    MachineClassification = "none"
	Pending MachineClassification = "Pending"
	Dead    MachineClassification = "Dead"
)

func classifyMachine(ctx context.Context, logger logger.Logger, machine ClassifiableMachine) (
	MachineClassification, error) {
	switch machine.Life() {
	case life.Dying:
		if _, err := machine.InstanceId(ctx); err == nil {
			return None, nil
		} else if !params.IsCodeNotProvisioned(err) {
			return None, errors.Annotatef(err, "loading dying machine id:%s, details:%v", machine.Id(), machine)
		}
		logger.Infof(ctx, "killing dying, unprovisioned machine %q", machine)
		if err := machine.EnsureDead(ctx); err != nil {
			// Returning the error would stop the other machines being
			// provisioned, see #22192. It is the type of the error that tells
			// the caller, and the caller logs the cause.
			return None, errors.WithType(err, ErrMachineStuck)
		}
		fallthrough
	case life.Dead:
		return Dead, nil
	}
	instId, err := machine.InstanceId(ctx)
	if err != nil {
		if !params.IsCodeNotProvisioned(err) {
			return None, errors.Annotatef(err, "loading machine id:%s, details:%v", machine.Id(), machine)
		}
		machineStatus, _, err := machine.Status(ctx)
		if err != nil {
			logger.Infof(ctx, "cannot get machine id:%s, details:%v, err:%v", machine.Id(), machine, err)
			return None, nil
		}
		if machineStatus == status.Pending {
			logger.Infof(ctx, "found machine pending provisioning id:%s, details:%v", machine.Id(), machine)
			return Pending, nil
		}
		instanceStatus, _, err := machine.InstanceStatus(ctx)
		if err != nil {
			logger.Infof(ctx, "cannot read instance status id:%s, details:%v, err:%v", machine.Id(), machine, err)
			return None, nil
		}
		if instanceStatus == status.Provisioning {
			logger.Infof(ctx, "found machine provisioning id:%s, details:%v", machine.Id(), machine)
			return Pending, nil
		}
		return None, nil
	}
	logger.Infof(ctx, "machine %s already started as instance %q", machine.Id(), instId)

	return None, nil
}

// filterAndQueueRemovalOfDeadMachines scans the list of dead machines and:
//   - Sets the deferred stop flag for machines that are still online
//   - Filters out any machines that are either stopping or have the deferred
//     stop flag set.
//   - Marks the remaining machines as stopping and queues a request for them to
//     be cleaned up.
func (task *provisionerTask) queueRemovalOfDeadMachines(
	ctx context.Context,
	dead []apiprovisioner.MachineProvisioner,
) error {
	if len(dead) == 0 {
		// nothing to do
		return nil
	}

	task.machinesMutex.Lock()
	// Flag any machines in the dead list that are still being started so
	// they will be stopped once they come online.
	task.lockedDeferStopForNotYetStartedMachines(dead)
	// Collect the list of machines to stop.
	dead = task.lockedCollectStopListAndMark(dead)
	// Collect the instances for all provisioned machines that are dead.
	instanceClassification := task.lockedInstancesForDeadMachines(ctx, dead)
	task.lockedForgetMissingMachines(instanceClassification.missing)
	task.lockedDeferAlreadyStopping(instanceClassification.redefer)
	task.machinesMutex.Unlock()

	// Don't remove machines that need deferring again.
	redeferIDs := transform.Slice(instanceClassification.redefer, apiprovisioner.MachineProvisioner.Id)
	missingIDs := transform.Slice(instanceClassification.missing, apiprovisioner.MachineProvisioner.Id)
	dead = slices.DeleteFunc(dead, func(m apiprovisioner.MachineProvisioner) bool {
		id := m.Id()
		return slices.Contains(redeferIDs, id) || slices.Contains(missingIDs, id)
	})

	// We know that there are dead machines, but none of them have an
	// assigned instance, so there is nothing to stop in terms of an
	// instance, but we still need to mark the machines for removal.
	for _, machine := range instanceClassification.orphaned {
		task.logger.Infof(ctx, "removing dead machine with no machine ID")
		if err := machine.MarkForRemoval(ctx); err != nil {
			task.logger.Errorf(ctx, "failed to remove dead machine %q: %v", machine.Id(), err)
		}
	}

	if len(instanceClassification.instances) == 0 &&
		len(dead) == 0 &&
		len(instanceClassification.redefer) == 0 {
		// Nothing to do.
		return nil
	}

	provTask := workerpool.Task{
		Type: "stop-instances",
		Process: func() error {
			if len(instanceClassification.instances) > 0 {
				task.logger.Infof(ctx, "stopping known instances %v", instanceIds(instanceClassification.instances))
			}

			// It is important that we stop unknown instances before starting
			// pending ones, because if we start an instance and then fail to
			// set its InstanceId on the machine.
			// We don't want to start a new instance for the same machine ID.
			stopErr := task.doStopInstances(ctx, instanceClassification.instances)

			removable := dead
			if stopErr != nil {
				// Unless the broker names the instances that failed, assume
				// they all did. A machine whose instance failed to stop is left
				// for the retry that follows the returned error; it must not
				// hold back the removal of the other machines.
				var failed set.Strings
				var typedErr *environs.StopInstancesError
				if errors.As(stopErr, &typedErr) {
					failed = set.NewStrings(transform.Slice(typedErr.Failed, instance.Id.String)...)
				} else {
					failed = set.NewStrings(instanceIds(instanceClassification.instances)...)
				}
				removable = slices.DeleteFunc(slices.Clone(dead), func(m apiprovisioner.MachineProvisioner) bool {
					instID, ok := instanceClassification.instanceIDByMachine[m.Id()]
					return ok && failed.Contains(string(instID))
				})
			}

			// Remove any dead machines from state.
			for _, machine := range removable {
				task.logger.Infof(ctx, "removing dead machine %q", machine.Id())
				if err := machine.MarkForRemoval(ctx); err != nil {
					task.logger.Errorf(ctx, "failed to remove dead machine %q: %v", machine.Id(), err)
				}
			}

			task.machinesMutex.Lock()
			for _, machine := range removable {
				machID := machine.Id()
				task.lockedRemoveMachineFromAZMap(machine)
				delete(task.machines, machID)
				delete(task.machinesStopping, machID)
				task.machinesStopped[machID] = true
			}
			task.machinesMutex.Unlock()

			if stopErr != nil {
				return errors.Trace(stopErr)
			}

			if len(instanceClassification.redefer) > 0 {
				// Re-trigger machines that failed to prepare for removal.
				task.logger.Debugf(
					ctx, "triggering removal of deferred machines %v",
					redeferIDs,
				)
				return task.queueRemovalOfDeadMachines(ctx, instanceClassification.redefer)
			}

			return nil
		},
	}

	select {
	case task.wp.Queue() <- provTask:
		// successfully enqueued removal request
		task.notifyEventProcessedCallback(eventTypeQueuedStopInstances)
		return nil
	case <-task.catacomb.Dying():
		return task.catacomb.ErrDying()
	case <-task.wp.Done():
		// Capture and surface asynchronous worker pool errors.
		return task.wp.Close()
	}
}

// Filter the provided dead machines and remove any machines marked for
// deferred stopping, machines that are currently being stopped and any
// machines that they have not finished starting.
// This method also marks the filtered list of machines as stopping.
func (task *provisionerTask) lockedCollectStopListAndMark(dead []apiprovisioner.MachineProvisioner) []apiprovisioner.MachineProvisioner {
	var deadMachines []apiprovisioner.MachineProvisioner

	for _, machine := range dead {
		machID := machine.Id()

		// Ignore any machines that are stopped, starting or already stopping.
		if task.machinesStopped[machID] {
			continue
		}
		if task.machinesStopping[machID] {
			continue
		}
		if task.machinesStarting[machID] {
			continue
		}
		// Even if the machine was deferred stopped but not longer starting,
		// stop it.
		task.machinesStopping[machID] = true
		delete(task.machinesStopDeferred, machID)

		// This machine should be queued for deletion.
		deadMachines = append(deadMachines, machine)
	}

	return deadMachines
}

func (task *provisionerTask) lockedForgetMissingMachines(missing []apiprovisioner.MachineProvisioner) {
	for _, machine := range missing {
		task.lockedRemoveMachineFromAZMap(machine)
		machID := machine.Id()
		delete(task.machines, machID)
		delete(task.machinesStopping, machID)
		delete(task.machinesStopped, machID)
		delete(task.machinesStopDeferred, machID)
	}
}

// lockedDeferAlreadyStopping puts a machine back into the deferred stop.
func (task *provisionerTask) lockedDeferAlreadyStopping(
	redefer []apiprovisioner.MachineProvisioner,
) {
	for _, machine := range redefer {
		machID := machine.Id()
		task.machinesStopDeferred[machID] = true
		delete(task.machinesStopping, machID)
	}
}

// Iterate the list of dead machines and flag the ones that are still being
// started so they can be immediately stopped once they come online.
func (task *provisionerTask) lockedDeferStopForNotYetStartedMachines(dead []apiprovisioner.MachineProvisioner) {
	for _, machine := range dead {
		machID := machine.Id()
		if task.machinesStarting[machID] {
			task.machinesStopDeferred[machID] = true
		}
	}
}

type machineInstancesClassification struct {
	// missing are machines that have been removed entirely from state.
	missing []apiprovisioner.MachineProvisioner
	// orphaned are machines that do not have an instance associated with them.
	orphaned []apiprovisioner.MachineProvisioner
	// redefer are machines that failed to be classified for some misc reason,
	// so we will try again later.
	redefer []apiprovisioner.MachineProvisioner
	// instances are the instances for the input machines which can be stopped.
	instances []instances.Instance
	// instanceIDByMachine holds the ID associated with each machine's instance.
	// Entries here correspond to entries in the instances field.
	instanceIDByMachine map[string]instance.Id
}

// instancesForDeadMachines returns a list of instances that correspond to
// machines with a life of "dead" in state. Missing machines and machines that
// have not finished starting are omitted from the list.
func (task *provisionerTask) lockedInstancesForDeadMachines(
	ctx context.Context, dead []apiprovisioner.MachineProvisioner,
) machineInstancesClassification {
	ret := machineInstancesClassification{
		instanceIDByMachine: make(map[string]instance.Id),
	}
	for _, machine := range dead {
		instID, err := machine.InstanceId(ctx)
		if params.IsCodeNotFound(err) {
			// A NotFound error indicates that the machine itself does not exist.
			// This means there is nothing to remove, so we should ignore this
			// machine.
			// This can happen in circumstances such as when a machine is removed
			// without ever having an instance provisioned.
			ret.missing = append(ret.missing, machine)
			continue
		} else if params.IsCodeNotProvisioned(err) {
			ret.orphaned = append(ret.orphaned, machine)
			continue
		} else if err == nil {
			keep, err := machine.KeepInstance(ctx)
			if err != nil {
				task.logger.Errorf(
					ctx, "cannot fetch machine %s keep-instance status from controller: %v",
					machine.Id(), err,
				)
				ret.redefer = append(ret.redefer, machine)
				continue
			}
			if keep {
				task.logger.Debugf(ctx, "machine %v is dead but keep-instance is true", instID)
				continue
			}
			// If the instance is not found we can't stop it.
			if inst, found := task.instances[instID]; found {
				ret.instances = append(ret.instances, inst)
				ret.instanceIDByMachine[machine.Id()] = instID
			}
		} else if err != nil {
			task.logger.Errorf(
				ctx, "cannot fetch machine %s instance ID from controller: %v",
				machine.Id(), err,
			)
			ret.redefer = append(ret.redefer, machine)
			continue
		}
	}
	return ret
}

func (task *provisionerTask) doStopInstances(ctx context.Context, instances []instances.Instance) error {
	// Although calling StopInstance with an empty slice should produce no change in the
	// provider, environs like dummy do not consider this a noop.
	if len(instances) == 0 {
		return nil
	}
	if wrench.IsActive("provisioner", "stop-instances") {
		return errors.New("wrench in the works")
	}

	ids := make([]instance.Id, len(instances))
	for i, inst := range instances {
		ids[i] = inst.Id()
	}
	if err := task.broker.StopInstances(ctx, ids...); err != nil {
		return errors.Annotate(err, "stopping instances")
	}
	return nil
}

func (task *provisionerTask) constructInstanceConfig(
	ctx context.Context,
	machine apiprovisioner.MachineProvisioner,
	pInfo *params.ProvisioningInfo,
	modelConfig *config.Config,
) (*instancecfg.InstanceConfig, error) {
	apiAddresses, err := task.controllerAPI.APIAddresses(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	caCert, err := task.controllerAPI.CACert(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	password, err := password.RandomPassword()
	if err != nil {
		return nil, fmt.Errorf("cannot make password for machine %v: %v", machine, err)
	}
	if err := machine.SetPassword(ctx, password); err != nil {
		return nil, fmt.Errorf("cannot set API password for machine %v: %v", machine, err)
	}
	apiInfo := &api.Info{
		Addrs:    apiAddresses,
		CACert:   caCert,
		ModelTag: names.NewModelTag(task.modelUUID),
		Tag:      machine.Tag(),
		Password: password,
	}

	// Generated a nonce for the new instance, with the format: "machine-#:UUID".
	// The first part is a badge, specifying the tag of the machine the provisioner
	// is running on, while the second part is a random UUID.
	nonce, err := uuid.NewUUID()
	if err != nil {
		return nil, errors.Annotate(err, "generating nonce for machine "+machine.Id())
	}

	base, err := corebase.ParseBase(pInfo.Base.Name, pInfo.Base.Channel)
	if err != nil {
		return nil, errors.Annotatef(err, "parsing machine base %q", pInfo.Base)
	}
	instanceConfig, err := instancecfg.NewInstanceConfig(
		names.NewControllerTag(controller.Config(pInfo.ControllerConfig).ControllerUUID()),
		machine.Id(),
		nonce.String(),
		task.imageStream,
		base,
		apiInfo,
	)
	if err != nil {
		return nil, errors.Trace(err)
	}

	instanceConfig.ControllerConfig = make(map[string]any)
	maps.Copy(instanceConfig.ControllerConfig, pInfo.ControllerConfig)

	instanceConfig.Tags = pInfo.Tags
	if len(pInfo.Jobs) > 0 {
		instanceConfig.Jobs = pInfo.Jobs
	}

	if instanceConfig.IsController() {
		publicKey, err := simplestreams.UserPublicSigningKey()
		if err != nil {
			return nil, errors.Trace(err)
		}
		instanceConfig.PublicImageSigningKey = publicKey
	}

	instanceConfig.CloudInitUserData = pInfo.CloudInitUserData
	instanceConfig.EnableOSRefreshUpdate = modelConfig.EnableOSRefreshUpdate()
	instanceConfig.EnableOSUpgrade = modelConfig.EnableOSUpgrade()

	// Inject the controller-wide Loki config so the machine agent starts in
	// the correct forwarding mode on first boot. When Loki is not active
	// both fields are empty and the agent falls back to logsink mode.
	instanceConfig.LokiEndpoint = pInfo.LokiEndpoint
	instanceConfig.LokiCACert = pInfo.LokiCACert
	instanceConfig.LokiInsecureSkipVerify = pInfo.LokiInsecureSkipVerify
	instanceConfig.LokiOrgID = pInfo.LokiOrgID

	// Inject the controller-wide tracing config so the machine agent
	// starts exporting telemetry on first boot. When tracing is not
	// configured all fields are empty/nil and the agent falls back to
	// defaults.
	instanceConfig.TracingHTTPEndpoint = pInfo.TracingHTTPEndpoint
	instanceConfig.TracingGRPCEndpoint = pInfo.TracingGRPCEndpoint
	instanceConfig.TracingCACertificate = pInfo.TracingCACertificate
	instanceConfig.TracingInsecureSkipVerify = pInfo.TracingInsecureSkipVerify
	instanceConfig.TracingStackTraces = pInfo.TracingStackTraces
	instanceConfig.TracingSampleRatio = pInfo.TracingSampleRatio
	instanceConfig.TracingTailSamplingThreshold = pInfo.TracingTailSamplingThreshold

	return instanceConfig, nil
}

func (task *provisionerTask) constructStartInstanceParams(
	controllerUUID string,
	machine apiprovisioner.MachineProvisioner,
	instanceConfig *instancecfg.InstanceConfig,
	provisioningInfo *params.ProvisioningInfo,
	possibleTools coretools.List,
) (environs.StartInstanceParams, error) {

	volumes := make([]storage.VolumeParams, len(provisioningInfo.Volumes))
	for i, v := range provisioningInfo.Volumes {
		volumeTag, err := names.ParseVolumeTag(v.VolumeTag)
		if err != nil {
			return environs.StartInstanceParams{}, errors.Trace(err)
		}
		if v.Attachment == nil {
			return environs.StartInstanceParams{}, errors.Errorf("volume params missing attachment")
		}
		machineTag, err := names.ParseMachineTag(v.Attachment.MachineTag)
		if err != nil {
			return environs.StartInstanceParams{}, errors.Trace(err)
		}
		if machineTag != machine.Tag() {
			return environs.StartInstanceParams{}, errors.Errorf("volume attachment params has invalid machine tag")
		}
		if v.Attachment.InstanceId != "" {
			return environs.StartInstanceParams{}, errors.Errorf("volume attachment params specifies instance ID")
		}
		volumes[i] = storage.VolumeParams{
			Tag:          volumeTag,
			Size:         v.SizeMiB,
			Provider:     storage.ProviderType(v.Provider),
			Attributes:   v.Attributes,
			ResourceTags: v.Tags,
			Attachment: &storage.VolumeAttachmentParams{
				AttachmentParams: storage.AttachmentParams{
					Machine:  machineTag,
					ReadOnly: v.Attachment.ReadOnly,
				},
				Volume: volumeTag,
			},
		}
	}
	volumeAttachments := make([]storage.VolumeAttachmentParams, len(provisioningInfo.VolumeAttachments))
	for i, v := range provisioningInfo.VolumeAttachments {
		volumeTag, err := names.ParseVolumeTag(v.VolumeTag)
		if err != nil {
			return environs.StartInstanceParams{}, errors.Trace(err)
		}
		machineTag, err := names.ParseMachineTag(v.MachineTag)
		if err != nil {
			return environs.StartInstanceParams{}, errors.Trace(err)
		}
		if machineTag != machine.Tag() {
			return environs.StartInstanceParams{}, errors.Errorf("volume attachment params has invalid machine tag")
		}
		if v.InstanceId != "" {
			return environs.StartInstanceParams{}, errors.Errorf("volume attachment params specifies instance ID")
		}
		if v.ProviderId == "" {
			return environs.StartInstanceParams{}, errors.Errorf(
				"volume attachment params does not specify volume provider ID",
			)
		}
		volumeAttachments[i] = storage.VolumeAttachmentParams{
			AttachmentParams: storage.AttachmentParams{
				Provider: storage.ProviderType(v.Provider),
				Machine:  machineTag,
				ReadOnly: v.ReadOnly,
			},
			Volume:   volumeTag,
			VolumeId: v.ProviderId,
		}
	}

	var endpointBindings map[string]corenetwork.Id
	if len(provisioningInfo.EndpointBindings) != 0 {
		endpointBindings = make(map[string]corenetwork.Id)
		for endpoint, space := range provisioningInfo.EndpointBindings {
			endpointBindings[endpoint] = corenetwork.Id(space)
		}
	}

	possibleImageMetadata := make([]*imagemetadata.ImageMetadata, len(provisioningInfo.ImageMetadata))
	for i, metadata := range provisioningInfo.ImageMetadata {
		possibleImageMetadata[i] = &imagemetadata.ImageMetadata{
			Id:          metadata.ImageId,
			Arch:        metadata.Arch,
			RegionAlias: metadata.Region,
			RegionName:  metadata.Region,
			Storage:     metadata.RootStorageType,
			Stream:      metadata.Stream,
			VirtType:    metadata.VirtType,
			Version:     metadata.Version,
		}
	}

	startInstanceParams := environs.StartInstanceParams{
		ControllerUUID:    controllerUUID,
		Constraints:       provisioningInfo.Constraints,
		Tools:             possibleTools,
		InstanceConfig:    instanceConfig,
		Placement:         provisioningInfo.Placement,
		Volumes:           volumes,
		VolumeAttachments: volumeAttachments,
		SubnetsToZones:    subnetZonesFromNetworkTopology(provisioningInfo.ProvisioningNetworkTopology),
		EndpointBindings:  endpointBindings,
		ImageMetadata:     possibleImageMetadata,
		StatusCallback:    machine.SetInstanceStatus,
		Abort:             task.catacomb.Dying(),
	}
	if provisioningInfo.RootDisk != nil {
		startInstanceParams.RootDisk = &storage.VolumeParams{
			Provider:   storage.ProviderType(provisioningInfo.RootDisk.Provider),
			Attributes: provisioningInfo.RootDisk.Attributes,
		}
	}

	return startInstanceParams, nil
}

// AvailabilityZoneMachine keeps track a single zone and which machines
// are in it, which machines have failed to use it and which machines
// shouldn't use it. This data is used to decide on how to distribute
// machines across availability zones.
//
// Exposed for testing.
type AvailabilityZoneMachine struct {
	ZoneName           string
	MachineIds         set.Strings
	FailedMachineIds   set.Strings
	ExcludedMachineIds set.Strings // Don't use these machines in the zone.
}

// MatchesConstraints against an AZ. If the constraints specifies Zones, make sure
// this AZ matches a listed ZoneName.
func (az *AvailabilityZoneMachine) MatchesConstraints(cons constraints.Value) bool {
	if !cons.HasZones() {
		return true
	}
	return slices.Contains(*cons.Zones, az.ZoneName)
}

// updateAvailabilityZoneMachines maintains a mapping of AZs to machines
// running in each zone.
// If the provider does not implement the ZonedEnviron interface, return nil.
func (task *provisionerTask) updateAvailabilityZoneMachines(ctx context.Context) error {
	zonedEnv, ok := task.broker.(providercommon.ZonedEnviron)
	if !ok {
		return nil
	}

	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()

	// Only populate from the provider if we have no data.
	// Otherwise, just check that we know all the current AZs.
	if len(task.availabilityZoneMachines) == 0 {
		if err := task.populateAvailabilityZoneMachines(ctx, zonedEnv); err != nil {
			return errors.Trace(err)
		}
	} else {
		if err := task.checkProviderAvailabilityZones(ctx, zonedEnv); err != nil {
			return errors.Trace(err)
		}
	}

	zones := make([]string, len(task.availabilityZoneMachines))
	for i, azm := range task.availabilityZoneMachines {
		zones[i] = azm.ZoneName
	}
	task.logger.Infof(ctx, "provisioning in zones: %v", zones)

	return nil
}

// populateAvailabilityZoneMachines populates the slice,
// availabilityZoneMachines, with each zone and the IDs of
// machines running in that zone, according to the provider.
func (task *provisionerTask) populateAvailabilityZoneMachines(
	ctx context.Context,
	zonedEnv providercommon.ZonedEnviron,
) error {
	availabilityZoneInstances, err := providercommon.AvailabilityZoneAllocations(zonedEnv, ctx, []instance.Id{})
	if err != nil {
		return errors.Trace(err)
	}

	instanceMachines := make(map[instance.Id]string)
	for _, machine := range task.machines {
		instId, err := machine.InstanceId(ctx)
		if err != nil {
			continue
		}
		instanceMachines[instId] = machine.Id()
	}

	// Translate instance IDs to machines IDs to aid distributing
	// to-be-created instances across availability zones.
	task.availabilityZoneMachines = make([]*AvailabilityZoneMachine, len(availabilityZoneInstances))
	for i, azInstances := range availabilityZoneInstances {
		machineIds := set.NewStrings()
		for _, instanceId := range azInstances.Instances {
			if id, ok := instanceMachines[instanceId]; ok {
				machineIds.Add(id)
			}
		}
		task.availabilityZoneMachines[i] = &AvailabilityZoneMachine{
			ZoneName:           azInstances.ZoneName,
			MachineIds:         machineIds,
			FailedMachineIds:   set.NewStrings(),
			ExcludedMachineIds: set.NewStrings(),
		}
	}
	return nil
}

// checkProviderAvailabilityZones queries the known AZs.
// If any are missing from the AZ-machines slice, add them.
// If we have entries that are not known by the provider to be available zones,
// check whether we have machines there.
// If so, log a warning, otherwise we can delete them safely.
func (task *provisionerTask) checkProviderAvailabilityZones(
	ctx context.Context, zonedEnv providercommon.ZonedEnviron,
) error {
	azs, err := zonedEnv.AvailabilityZones(ctx)
	if err != nil {
		return errors.Trace(err)
	}

	zones := set.NewStrings()
	for _, z := range azs {
		if z.Available() {
			zones.Add(z.Name())
		}
	}

	// Process all the zones that the provisioner knows about.
	newAZMs := task.availabilityZoneMachines[:0]
	for _, azm := range task.availabilityZoneMachines {
		// Provider has the zone as available, and we know it. All good.
		if zones.Contains(azm.ZoneName) {
			newAZMs = append(newAZMs, azm)
			zones.Remove(azm.ZoneName)
			continue
		}

		// If the zone isn't available, but we think we have machines there,
		// play it safe and retain the entry.
		if len(azm.MachineIds) > 0 {
			task.logger.Warningf(ctx, "machines %v are in zone %q, which is not available, or not known by the cloud",
				azm.MachineIds.Values(), azm.ZoneName)
			newAZMs = append(newAZMs, azm)
		}

		// Fallthrough is for the zone's entry to be dropped.
		// We don't retain it for newAZMs.
		// The new list is logged by the caller.
	}
	task.availabilityZoneMachines = newAZMs

	// Add any remaining zones to the list.
	// Since this method is only called if we have previously populated the
	// zone-machines slice, we can't have provisioned machines in the zone yet.
	for _, z := range zones.Values() {
		task.availabilityZoneMachines = append(task.availabilityZoneMachines, &AvailabilityZoneMachine{
			ZoneName:           z,
			MachineIds:         set.NewStrings(),
			FailedMachineIds:   set.NewStrings(),
			ExcludedMachineIds: set.NewStrings(),
		})
	}
	return nil
}

// populateDistributionGroupZoneMap returns a zone mapping which only includes
// machines in the same distribution group.  This is used to determine where new
// machines in that distribution group should be placed.
func (task *provisionerTask) populateDistributionGroupZoneMap(machineIds []string) []*AvailabilityZoneMachine {
	var dgAvailabilityZoneMachines []*AvailabilityZoneMachine
	dgSet := set.NewStrings(machineIds...)
	for _, azm := range task.availabilityZoneMachines {
		dgAvailabilityZoneMachines = append(dgAvailabilityZoneMachines, &AvailabilityZoneMachine{
			ZoneName:           azm.ZoneName,
			MachineIds:         azm.MachineIds.Intersection(dgSet),
			FailedMachineIds:   azm.FailedMachineIds,
			ExcludedMachineIds: azm.ExcludedMachineIds,
		})
	}
	return dgAvailabilityZoneMachines
}

// machineAvailabilityZoneDistribution returns a suggested availability zone
// for the specified machine to start in.
// If the current provider does not implement availability zones, "" and no
// error will be returned.
// Machines are spread across availability zones based on lowest population of
// the "available" zones, and any supplied zone constraints.
// Machines in the same DistributionGroup are placed in different zones,
// distributed based on lowest population of machines in that DistributionGroup.
// Machines are not placed in a zone they are excluded from.
// If availability zones are implemented and one isn't found, return NotFound error.
func (task *provisionerTask) machineAvailabilityZoneDistribution(
	ctx context.Context,
	machineId string, distGroupMachineIds []string, cons constraints.Value,
) (string, error) {
	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()

	if len(task.availabilityZoneMachines) == 0 {
		return "", nil
	}

	// Assign an initial zone to a machine based on lowest population,
	// accommodating any supplied zone constraints.
	// If the machine has a distribution group, assign based on lowest zone
	// population of the distribution group machine.
	// If more than one zone has the same number of machines, pick one of those at random.
	zoneMachines := task.availabilityZoneMachines
	if len(distGroupMachineIds) > 0 {
		zoneMachines = task.populateDistributionGroupZoneMap(distGroupMachineIds)
	}

	// Make a map of zone machines keyed on count.
	zoneMap := make(map[int][]*AvailabilityZoneMachine)
	for _, zm := range zoneMachines {
		machineCount := zm.MachineIds.Size()
		zoneMap[machineCount] = append(zoneMap[machineCount], zm)
	}
	// Sort the counts we have by size so
	// we can process starting with the lowest.
	var zoneCounts []int
	for k := range zoneMap {
		zoneCounts = append(zoneCounts, k)
	}
	sort.Ints(zoneCounts)

	var machineZone string
done:
	// Starting with the lowest count first, find a suitable AZ.
	for _, count := range zoneCounts {
		zmList := zoneMap[count]
		for len(zmList) > 0 {
			// Pick a random AZ to try.
			index := rand.Intn(len(zmList))
			zoneMachines := zmList[index]
			if !zoneMachines.MatchesConstraints(cons) {
				task.logger.Debugf(ctx, "machine %s does not match az %s: constraints do not match",
					machineId, zoneMachines.ZoneName)
			} else if zoneMachines.FailedMachineIds.Contains(machineId) {
				task.logger.Debugf(ctx, "machine %s does not match az %s: excluded in failed machine ids",
					machineId, zoneMachines.ZoneName)
			} else if zoneMachines.ExcludedMachineIds.Contains(machineId) {
				task.logger.Debugf(ctx, "machine %s does not match az %s: excluded machine id",
					machineId, zoneMachines.ZoneName)
			} else {
				// Success, we're out of here.
				machineZone = zoneMachines.ZoneName
				break done
			}
			// Zone not suitable so remove it from the list and try the next one.
			zmList = append(zmList[:index], zmList[index+1:]...)
		}
	}

	if machineZone == "" {
		return machineZone, errors.NotFoundf("suitable availability zone for machine %v", machineId)
	}

	for _, zoneMachines := range task.availabilityZoneMachines {
		if zoneMachines.ZoneName == machineZone {
			zoneMachines.MachineIds.Add(machineId)
			break
		}
	}
	return machineZone, nil
}

// queueStartMachines resolves the distribution groups for the provided
// machines and enqueues a request for starting each one. If the distribution
// group resolution fails for a particular machine, the method will set the
// machine status and immediately return with an error if that operation fails.
// Any provisioning-related errors are reported asynchronously by the worker
// pool.
func (task *provisionerTask) queueStartMachines(ctx context.Context, machines []apiprovisioner.MachineProvisioner) error {
	if len(machines) == 0 {
		return nil
	}

	// Get the distributionGroups for each machine now to avoid
	// successive calls to DistributionGroupByMachineId which will
	// return the same data.
	machineTags := make([]names.MachineTag, len(machines))
	for i, machine := range machines {
		machineTags[i] = machine.MachineTag()
	}
	machineDistributionGroups, err := task.distributionGroupFinder.DistributionGroupByMachineId(ctx, machineTags...)
	if err != nil {
		return errors.Trace(err)
	}

	// Get all the provisioning info at once, so that we don't make many
	// singular requests in parallel to an API that supports batching.
	// key the results by machine IDs for retrieval in the loop below.
	// We rely here on the API guarantee - that the returned results are
	// ordered to correspond to the call arguments.
	pInfoResults, err := task.machinesAPI.ProvisioningInfo(ctx, machineTags)
	if err != nil {
		return errors.Trace(err)
	}
	modelConfig, err := task.controllerAPI.ModelConfig(ctx)
	if err != nil {
		return errors.Trace(err)
	}
	modelAgentVersion, ok := modelConfig.AgentVersion()
	if !ok {
		return errors.New("failed to get model's agent version.")
	}
	task.logger.Debugf(ctx, "obtained provisioning info: %#v", pInfoResults)
	pInfoMap := make(map[string]params.ProvisioningInfoResult, len(pInfoResults.Results))
	for i, tag := range machineTags {
		pInfoMap[tag.Id()] = pInfoResults.Results[i]
	}

	for i, m := range machines {
		if machineDistributionGroups[i].Err != nil {
			if err := task.setErrorStatus(ctx, "fetching distribution groups for machine %q: %v", m, machineDistributionGroups[i].Err); err != nil {
				return errors.Trace(err)
			}
			continue
		}

		// Create and enqueue start instance request.  Keep track of
		// the pending request so that if a deletion request comes in
		// before the machine has completed provisioning we can defer
		// it until it does.
		task.machinesMutex.Lock()
		if alreadyStarting := task.machinesStarting[m.Id()]; alreadyStarting {
			task.machinesMutex.Unlock()
			task.logger.Debugf(ctx, "machine %q already being started", m.Id())
			// Already being started, skip.
			continue
		}
		task.machinesStarting[m.Id()] = true
		task.machinesMutex.Unlock()

		// Reassign the loop variable to prevent
		// overwriting the dispatched references.
		machine := m
		distGroup := machineDistributionGroups[i].MachineIds

		provTask := workerpool.Task{
			Type: fmt.Sprintf("start-instance %s", machine.Id()),
			Process: func() error {
				machID := machine.Id()

				if provisionErr := task.doStartMachine(
					ctx, machine, distGroup, pInfoMap[machID], modelConfig, &modelAgentVersion,
				); provisionErr != nil {
					return provisionErr
				}

				task.machinesMutex.Lock()
				delete(task.machinesStarting, machID)
				// If the provisioning succeeded but a deletion
				// request has been deferred queue it now.
				stopDeferred := task.machinesStopDeferred[machID]
				if stopDeferred {
					task.machinesMutex.Unlock()

					task.logger.Debugf(ctx, "triggering deferred stop of machine %q", machID)
					return task.queueRemovalOfDeadMachines(ctx, []apiprovisioner.MachineProvisioner{
						machine,
					})
				}
				task.machinesMutex.Unlock()

				return nil
			},
		}

		select {
		case task.wp.Queue() <- provTask:
			// successfully enqueued provision request
		case <-task.catacomb.Dying():
			return task.catacomb.ErrDying()
		case <-task.wp.Done():
			// Capture and surface asynchronous worker pool errors.
			return task.wp.Close()
		}
	}

	return nil
}

func (task *provisionerTask) setErrorStatus(ctx context.Context, msg string, machine apiprovisioner.MachineProvisioner, err error) error {
	task.logger.Errorf(ctx, msg, machine, err)
	errForStatus := errors.Cause(err)
	if err2 := machine.SetInstanceStatus(ctx, status.ProvisioningError, errForStatus.Error(), nil); err2 != nil {
		// Something is wrong with this machine, better report it back.
		return errors.Annotatef(err2, "setting error status for machine %q", machine)
	}
	return nil
}

func (task *provisionerTask) doStartMachine(
	ctx context.Context,
	machine apiprovisioner.MachineProvisioner,
	distributionGroupMachineIds []string,
	pInfoResult params.ProvisioningInfoResult,
	modelConfig *config.Config,
	modelAgentVersion *semversion.Number,
) (startErr error) {
	defer func() {
		if startErr == nil {
			return
		}

		// Mask the error if the machine has the deferred stop flag set.
		// A stop request will be triggered immediately once this
		// method returns.
		task.machinesMutex.RLock()
		defer task.machinesMutex.RUnlock()
		machID := machine.Id()
		if task.machinesStopDeferred[machID] {
			task.logger.Tracef(ctx, "doStartMachine: ignoring doStartMachine error (%v) for machine %q; machine has been marked dead while it was being started and has the deferred stop flag set", startErr, machID)
			startErr = nil
		}
	}()

	if err := machine.SetInstanceStatus(ctx, status.Provisioning, "starting", nil); err != nil {
		task.logger.Errorf(ctx, "%v", err)
	}

	startInstanceParams, err := task.setupToStartMachine(
		ctx, machine, modelAgentVersion, pInfoResult, modelConfig,
	)
	if err != nil {
		return errors.Trace(task.setErrorStatus(ctx, "%v %v", machine, err))
	}

	// Figure out if the zones available to use for a new instance are
	// restricted based on placement, and if so exclude those machines
	// from being started in any other zone.
	if err := task.populateExcludedMachines(ctx, machine.Id(), startInstanceParams); err != nil {
		return errors.Trace(err)
	}

	// TODO ProvisionerParallelization 2017-10-03
	// Improve the retry loop, newer methodology
	// Is rate limiting handled correctly?
	var result *environs.StartInstanceResult

	// Attempt creating the instance "retryCount" times. If the provider
	// supports availability zones and we're automatically distributing
	// across the zones, then we try each zone for every attempt, or until
	// one of the StartInstance calls returns an error satisfying
	// Is(err, environs.ErrAvailabilityZoneIndependent)
	for attemptsLeft := task.retryStartInstanceStrategy.RetryCount; attemptsLeft >= 0; {
		if startInstanceParams.AvailabilityZone, err = task.machineAvailabilityZoneDistribution(
			ctx,
			machine.Id(), distributionGroupMachineIds, startInstanceParams.Constraints,
		); err != nil {
			return task.setErrorStatus(ctx, "cannot start instance for machine %q: %v", machine, err)
		}
		if startInstanceParams.AvailabilityZone != "" {
			task.logger.Infof(ctx, "trying machine %s StartInstance in availability zone %s",
				machine, startInstanceParams.AvailabilityZone)
		}

		attemptResult, err := task.broker.StartInstance(ctx, startInstanceParams)
		if err == nil {
			result = attemptResult
			break
		} else if attemptsLeft <= 0 {
			// Set the state to error, so the machine will be skipped
			// next time until the error is resolved.
			task.machinesMutex.Lock()
			task.lockedRemoveMachineFromAZMap(machine)
			task.machinesMutex.Unlock()
			return task.setErrorStatus(ctx, "cannot start instance for machine %q: %v", machine, err)
		} else {
			if startInstanceParams.AvailabilityZone != "" {
				task.logger.Warningf(ctx, "machine %s failed to start in availability zone %s: %v",
					machine, startInstanceParams.AvailabilityZone, err)
			} else {
				task.logger.Warningf(ctx, "machine %s failed to start: %v", machine, err)
			}
		}

		retrying := true
		retryMsg := ""
		if startInstanceParams.AvailabilityZone != "" && !errors.Is(err, environs.ErrAvailabilityZoneIndependent) {
			// We've specified a zone, and the error may be specific to
			// that zone. Retry in another zone if there are any untried.
			azRemaining, err2 := task.markMachineFailedInAZ(machine,
				startInstanceParams.AvailabilityZone, startInstanceParams.Constraints)
			if err2 != nil {
				if err = task.setErrorStatus(ctx, "cannot start instance: %v", machine, err2); err != nil {
					task.logger.Errorf(ctx, "setting error status: %s", err)
				}
				return err2
			}
			if azRemaining {
				retryMsg = fmt.Sprintf(
					"failed to start machine %s in zone %q, retrying in %v with new availability zone: %s",
					machine, startInstanceParams.AvailabilityZone,
					task.retryStartInstanceStrategy.RetryDelay, err,
				)
				task.logger.Debugf(ctx, "%s", retryMsg)
				// There's still more zones to try, so don't decrement "attemptsLeft" yet.
				retrying = false
			} else {
				// All availability zones have been attempted for this iteration,
				// clear the failures for the next time around. A given zone may
				// succeed after a prior failure.
				task.clearMachineAZFailures(machine)
			}
		}
		if retrying {
			retryMsg = fmt.Sprintf(
				"failed to start machine %s (%s), retrying in %v (%d more attempts)",
				machine, err.Error(), task.retryStartInstanceStrategy.RetryDelay, attemptsLeft,
			)
			task.logger.Warningf(ctx, "%s", retryMsg)
			attemptsLeft--
		}

		if err3 := machine.SetInstanceStatus(ctx, status.Provisioning, retryMsg, nil); err3 != nil {
			task.logger.Warningf(ctx, "failed to set instance status: %v", err3)
		}

		select {
		case <-task.catacomb.Dying():
			return task.catacomb.ErrDying()
		case <-time.After(task.retryStartInstanceStrategy.RetryDelay):
		}
	}

	networkConfig := params.NetworkConfigFromInterfaceInfo(result.NetworkInfo)
	volumes := volumesToAPIServer(result.Volumes)
	volumeNameToAttachmentInfo := volumeAttachmentsToAPIServer(result.VolumeAttachments)
	instanceID := result.Instance.Id()

	if err := task.getMachineInstanceInfoSetter(machine)(
		ctx,
		instanceID,
		result.DisplayName,
		startInstanceParams.InstanceConfig.MachineNonce,
		result.Hardware,
		networkConfig,
		volumes,
		volumeNameToAttachmentInfo,
	); err != nil {
		// We need to stop the instance right away here, set error status and go on.
		if err2 := task.setErrorStatus(ctx, "cannot register instance for machine %v: %v", machine, err); err2 != nil {
			task.logger.Errorf(ctx, "%v", errors.Annotate(err2, "setting machine status"))
		}
		if err2 := task.broker.StopInstances(ctx, instanceID); err2 != nil {
			task.logger.Errorf(ctx, "%v", errors.Annotate(err2, "after failing to set instance info"))
		}
		return errors.Annotate(err, "setting instance info")
	}
	task.logger.Infof(ctx,
		"started machine %s as instance %s with hardware %q, network config %+v, "+
			"volumes %v, volume attachments %v, subnets to zones %v",
		machine,
		instanceID,
		result.Hardware,
		networkConfig,
		volumes,
		volumeNameToAttachmentInfo,
		startInstanceParams.SubnetsToZones,
	)
	return nil
}

// setupToStartMachine gathers the necessary information,
// based on the specified machine, to create ProvisioningInfo
// and StartInstanceParams to be used by startMachine.
func (task *provisionerTask) setupToStartMachine(
	ctx context.Context,
	machine apiprovisioner.MachineProvisioner,
	version *semversion.Number,
	pInfoResult params.ProvisioningInfoResult,
	modelConfig *config.Config,
) (environs.StartInstanceParams, error) {
	// Check that we have a result.
	// We should never have an empty result without an error,
	// but we guard for that conservatively.
	if pInfoResult.Error != nil {
		return environs.StartInstanceParams{}, *pInfoResult.Error
	}
	pInfo := pInfoResult.Result
	if pInfo == nil {
		return environs.StartInstanceParams{}, errors.Errorf("no provisioning info for machine %q", machine.Id())
	}

	instanceCfg, err := task.constructInstanceConfig(ctx, machine, pInfo, modelConfig)
	if err != nil {
		return environs.StartInstanceParams{}, errors.Annotatef(err, "creating instance config for machine %q", machine)
	}

	// We default to amd64 unless otherwise specified.
	// TODO: Use the machine platform to determine the architecture. We don't
	// necessarily know we want amd64 if no constraint is specified.
	agentArch := arch.DefaultArchitecture
	if pInfo.Constraints.Arch != nil {
		agentArch = *pInfo.Constraints.Arch
	}

	possibleTools, err := task.toolsFinder.FindTools(ctx, *version, pInfo.Base.Name, agentArch)
	if err != nil {
		return environs.StartInstanceParams{}, errors.Annotatef(err, "finding agent binaries for machine %q", machine)
	}

	startInstanceParams, err := task.constructStartInstanceParams(
		task.controllerUUID,
		machine,
		instanceCfg,
		pInfo,
		possibleTools,
	)
	if err != nil {
		return environs.StartInstanceParams{}, errors.Annotatef(err, "constructing params for machine %q", machine)
	}

	return startInstanceParams, nil
}

// populateExcludedMachines, translates the results of DeriveAvailabilityZones
// into availabilityZoneMachines.ExcludedMachineIds for machines not to be used
// in the given zone.
func (task *provisionerTask) populateExcludedMachines(ctx context.Context, machineId string, startInstanceParams environs.StartInstanceParams) error {
	zonedEnv, ok := task.broker.(providercommon.ZonedEnviron)
	if !ok {
		return nil
	}
	derivedZones, err := zonedEnv.DeriveAvailabilityZones(ctx, startInstanceParams)
	if err != nil {
		return errors.Trace(err)
	}
	if len(derivedZones) == 0 {
		return nil
	}
	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()
	useZones := set.NewStrings(derivedZones...)
	for _, zoneMachines := range task.availabilityZoneMachines {
		if !useZones.Contains(zoneMachines.ZoneName) {
			zoneMachines.ExcludedMachineIds.Add(machineId)
		}
	}
	return nil
}

// markMachineFailedInAZ moves the machine in zone from MachineIds to FailedMachineIds
// in availabilityZoneMachines, report if there are any availability zones not failed for
// the specified machine.
func (task *provisionerTask) markMachineFailedInAZ(machine apiprovisioner.MachineProvisioner, zone string,
	cons constraints.Value) (bool, error) {
	if zone == "" {
		return false, errors.New("no zone provided")
	}
	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()
	for _, zoneMachines := range task.availabilityZoneMachines {
		if zone == zoneMachines.ZoneName {
			zoneMachines.MachineIds.Remove(machine.Id())
			zoneMachines.FailedMachineIds.Add(machine.Id())
			break
		}
	}

	// Check if there are any zones left to try (that also match constraints).
	for _, zoneMachines := range task.availabilityZoneMachines {
		if zoneMachines.MatchesConstraints(cons) &&
			!zoneMachines.FailedMachineIds.Contains(machine.Id()) &&
			!zoneMachines.ExcludedMachineIds.Contains(machine.Id()) {
			return true, nil
		}
	}
	return false, nil
}

func (task *provisionerTask) clearMachineAZFailures(machine apiprovisioner.MachineProvisioner) {
	task.machinesMutex.Lock()
	defer task.machinesMutex.Unlock()
	for _, zoneMachines := range task.availabilityZoneMachines {
		zoneMachines.FailedMachineIds.Remove(machine.Id())
	}
}

// lockedRemoveMachineFromAZMap removes the specified machine from availabilityZoneMachines.
// It is assumed this is called when the machines are being deleted from state, or failed
// provisioning.
func (task *provisionerTask) lockedRemoveMachineFromAZMap(machine apiprovisioner.MachineProvisioner) {
	machineId := machine.Id()
	for _, zoneMachines := range task.availabilityZoneMachines {
		zoneMachines.MachineIds.Remove(machineId)
		zoneMachines.FailedMachineIds.Remove(machineId)
	}
}

// subnetZonesFromNetworkTopology denormalises the topology passed from the API
// server into a slice of subnet to AZ list maps, one for each listed space.
func subnetZonesFromNetworkTopology(topology params.ProvisioningNetworkTopology) []map[corenetwork.Id][]string {
	if len(topology.SpaceSubnets) == 0 {
		return nil
	}

	// We want to ensure consistent ordering of the return based on the spaces.
	spaceNames := make([]string, 0, len(topology.SpaceSubnets))
	for spaceName := range topology.SpaceSubnets {
		spaceNames = append(spaceNames, spaceName)
	}
	sort.Strings(spaceNames)

	subnetsToZones := make([]map[corenetwork.Id][]string, 0, len(spaceNames))
	for _, spaceName := range spaceNames {
		subnetAZs := make(map[corenetwork.Id][]string)
		for _, subnet := range topology.SpaceSubnets[spaceName] {
			subnetAZs[corenetwork.Id(subnet)] = topology.SubnetAZs[subnet]
		}
		subnetsToZones = append(subnetsToZones, subnetAZs)
	}
	return subnetsToZones
}

func volumesToAPIServer(volumes []storage.Volume) []params.Volume {
	result := make([]params.Volume, len(volumes))
	for i, v := range volumes {
		result[i] = params.Volume{
			VolumeTag: v.Tag.String(),
			Info: params.VolumeInfo{
				ProviderId: v.VolumeId,
				HardwareId: v.HardwareId,
				WWN:        v.WWN, // pool
				SizeMiB:    v.Size,
				Persistent: v.Persistent,
			},
		}
	}
	return result
}

func volumeAttachmentsToAPIServer(attachments []storage.VolumeAttachment) map[string]params.VolumeAttachmentInfo {
	result := make(map[string]params.VolumeAttachmentInfo)
	for _, a := range attachments {

		// Volume attachment plans are used in the OCI provider where actions
		// are required on the instance itself in order to complete attachments
		// of SCSI volumes.
		// TODO (manadart 2020-02-04): I believe this code path to be untested.
		var planInfo *params.VolumeAttachmentPlanInfo
		if a.PlanInfo != nil {
			planInfo = &params.VolumeAttachmentPlanInfo{
				DeviceType:       a.PlanInfo.DeviceType.String(),
				DeviceAttributes: a.PlanInfo.DeviceAttributes,
			}
		}

		result[a.Volume.String()] = params.VolumeAttachmentInfo{
			DeviceName: a.DeviceName,
			DeviceLink: a.DeviceLink,
			BusAddress: a.BusAddress,
			ReadOnly:   a.ReadOnly,
			PlanInfo:   planInfo,
		}
	}
	return result
}
