// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"fmt"
	"net"

	"github.com/juju/collections/transform"

	"github.com/juju/juju/core/application"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	"github.com/juju/juju/core/logger"
	corerelation "github.com/juju/juju/core/relation"
	corestatus "github.com/juju/juju/core/status"
	"github.com/juju/juju/core/trace"
	"github.com/juju/juju/core/unit"
	domainapplication "github.com/juju/juju/domain/application"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/relation"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	"github.com/juju/juju/domain/relation/internal"
	"github.com/juju/juju/domain/status"
	domainstorageprovisioning "github.com/juju/juju/domain/storageprovisioning"
	"github.com/juju/juju/domain/unitstate"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/statushistory"
)

// StatusHistory records the status of a juju entity to display as its
// status history when requested.
type StatusHistory interface {
	// RecordStatus records the given status information.
	// If the status data cannot be marshalled, it will not be recorded, instead
	// the error will be logged under the data_error key.
	RecordStatus(context.Context, statushistory.Namespace, corestatus.StatusInfo) error
}

// State describes retrieval and persistence methods for relations.
type State interface {
	WatcherState

	// SetSettingsSequences initialises missing settings sequences and raises
	// existing counters to at least the highest revision in each relation.
	SetSettingsSequences(ctx context.Context) error

	// ApplicationExists checks if the given application exists.
	ApplicationExists(ctx context.Context, applicationID application.UUID) error

	// ApplicationRelationsInfo returns all endpoint data for the application
	// with the input UUID.
	ApplicationRelationsInfo(
		ctx context.Context,
		applicationID application.UUID,
	) ([]relation.EndpointRelationData, error)

	// AddRelation establishes a relation between two endpoints identified
	// by ep1 and ep2 and returns the created endpoints.
	AddRelation(ctx context.Context, ep1, ep2 relation.CandidateEndpointIdentifier, cidrs ...string) (relation.Endpoint, relation.Endpoint, error)

	// GetSubordinateUnitCreationInfo returns the information required to
	// make the storage arguments for a subordinate unit, including the
	// storage directives of the subordinate application, and true, if
	// entering scope of the given relation with the given unit would create
	// one. If no subordinate unit would be created, false is returned.
	GetSubordinateUnitCreationInfo(
		ctx context.Context,
		relationUUID corerelation.UUID,
		unitName unit.Name,
	) (internal.SubordinateUnitCreationInfo, bool, error)

	// EnterScope indicates that the provided unit has joined the relation. When
	// the unit has already entered its relation scope, EnterScope will report
	// success but make no changes to state. The unit's settings are created in
	// the relation according to the supplied map.
	// Returns [relationerrors.RelationUnitAlreadyExists] if the unit is already
	// in the relation.
	//
	// If entering scope creates a subordinate unit, its storage is provisioned
	// using the supplied storage arguments. Zero-value storage arguments mean
	// that no storage is provisioned.
	EnterScope(
		ctx context.Context,
		relationUUID corerelation.UUID,
		unitName unit.Name,
		settings map[string]string,
		subordinateStorageArgs internal.SubordinateUnitStorageArgs,
	) (internal.SubordinateUnitStatusHistoryData, error)

	// SetRelationRemoteApplicationAndUnitSettings will set the application and
	// unit settings for a remote relation. If the unit has not yet entered
	// scope, it will force the unit to enter scope. All settings will be
	// replaced with the provided settings.
	// Nil application settings leave existing settings unchanged; a non-nil
	// empty map clears them.
	// This will ensure that the application, relation and units exist and that
	// they are alive.
	//
	// Additionally, it will prevent a unit from entering scope if:
	// - the relation is a peer relation
	// - the unit's application is a subordinate
	SetRelationRemoteApplicationAndUnitSettings(
		ctx context.Context,
		applicationUUID, relationUUID string,
		applicationSettings map[string]string,
		unitSettings map[string]map[string]string,
	) error

	// SetRemoteRelationSuspendedState sets the suspended state of the specified
	// remote relation in the local model.
	SetRemoteRelationSuspendedState(ctx context.Context, relationUUID string, suspended bool, reason string) error

	// SetRelationErrorStatus sets the relation status to Error. This method only
	// allows updating the status of cross-model relations.
	SetRelationErrorStatus(ctx context.Context, relationUUID string, message string) error

	// GetAllRelationDetails return RelationDetailResults for all relations
	// for the current model.
	GetAllRelationDetails(ctx context.Context) ([]relation.RelationDetailsResult, error)

	// GetConsumerRelationUnitsChange returns the versions of the relation units
	// settings and any departed units.
	GetConsumerRelationUnitsChange(
		ctx context.Context,
		relationUUID, applicationUUID string,
	) (relation.ConsumerRelationUnitsChange, error)

	// GetFullRelationUnitsChange returns RelationUnitChange for the given relation
	// application pair.
	GetFullRelationUnitsChange(
		ctx context.Context,
		relationUUID corerelation.UUID,
		applicationUUID application.UUID,
	) (relation.FullRelationUnitChange, error)

	// GetInScopeUnits returns the units of an application that are in scope for the
	// given relation.
	GetInScopeUnits(ctx context.Context, applicationUUID, relationUUID string) ([]string, error)

	// GetUnitSettingsForUnits returns the settings for the given units
	GetUnitSettingsForUnits(ctx context.Context, relationUUID string, unitNames []string) ([]relation.UnitSettings, error)

	// GetGoalStateRelationDataForApplication returns GoalStateRelationData for
	// all relations the given application is in, modulo peer relations.
	GetGoalStateRelationDataForApplication(
		ctx context.Context,
		applicationID application.UUID,
	) ([]relation.GoalStateRelationData, error)

	// GetPeerRelationUUIDByEndpointIdentifiers gets the UUID of a peer
	// relation specified by a single endpoint identifier.
	GetPeerRelationUUIDByEndpointIdentifiers(
		ctx context.Context,
		endpoint corerelation.EndpointIdentifier,
	) (corerelation.UUID, error)

	// GetRelationApplicationSettings returns the application settings
	// for the given application and relation identifier combination.
	GetRelationApplicationSettings(
		ctx context.Context,
		relationUUID corerelation.UUID,
		applicationID application.UUID,
	) (map[string]string, error)

	// GetRelationLifeSuspendedStatus returns a life/suspended status
	// struct for a specified relation uuid.
	GetRelationLifeSuspendedStatus(
		ctx context.Context,
		relationUUID string,
	) (internal.RelationLifeSuspendedStatus, error)

	// GetRelationUUIDByID returns the relation UUID based on the relation ID.
	GetRelationUUIDByID(ctx context.Context, relationID int) (corerelation.UUID, error)

	// GetRelationEndpoints returns the relation's endpoints.
	GetRelationEndpoints(
		ctx context.Context,
		relationUUID string,
	) ([]relation.Endpoint, error)

	// GetRelationEndpointUUID retrieves the unique identifier for a specific
	// relation endpoint based on the provided arguments.
	GetRelationEndpointUUID(ctx context.Context, args relation.GetRelationEndpointUUIDArgs) (corerelation.EndpointUUID, error)

	// GetRelationLifeSuspendedNameSpace returns the namespace for watching
	// a relation's life and suspended state.'
	GetRelationLifeSuspendedNameSpace() string

	// GetRegularRelationUUIDByEndpointIdentifiers gets the UUID of a regular
	// relation specified by two endpoint identifiers.
	GetRegularRelationUUIDByEndpointIdentifiers(
		ctx context.Context,
		endpoint1, endpoint2 corerelation.EndpointIdentifier,
	) (corerelation.UUID, error)

	// GetRelationsStatusForUnit returns RelationUnitStatus for all relations
	// the unit is part of.
	GetRelationsStatusForUnit(ctx context.Context, unitUUID unit.UUID) ([]relation.RelationUnitStatusResult, error)

	// GetRelationDetails returns relation details for the given relationUUID.
	GetRelationDetails(ctx context.Context, relationUUID corerelation.UUID) (relation.RelationDetailsResult, error)

	// GetRelationUnitChanges retrieves changes to relation unit states and
	// application settings for the provided UUIDs.
	//
	// It takes a list of unit UUIDs and application UUIDs, returning the
	// current setting version for each one, or departed if any unit is not
	// found
	GetRelationUnitChanges(ctx context.Context, relationUUID string, unitUUIDs []unit.UUID, appUUIDs []application.UUID) (relation.RelationUnitsChange, error)

	// GetRelationUnitUUID retrieves the UUID of a relation unit based on the
	// given relation UUID and unit name.
	GetRelationUnitUUID(
		ctx context.Context,
		relationUUID corerelation.UUID,
		unitName unit.Name,
	) (corerelation.UnitUUID, error)

	// GetRelationUnitsChanges returns RelationUnitChange for the given relation
	// application pair.
	GetRelationUnitsChanges(
		ctx context.Context,
		relationUUID corerelation.UUID,
		applicationUUID application.UUID,
	) (relation.RelationUnitChange, error)

	// GetRelationUnitSettings returns the relation unit settings for the given
	// relation unit.
	GetRelationUnitSettings(ctx context.Context, relationUnitUUID corerelation.UnitUUID) (map[string]string, error)

	// GetRelationUnitSettingsArchive retrieves the archived relation settings
	// for the input relation UUID and unit name.
	// This is a fallback for accessing relation settings for units that are no
	// longer in the relation scope, which gauarantee the ability to do.
	GetRelationUnitSettingsArchive(ctx context.Context, relationUUID, unitName string) (map[string]string, error)

	// GetRelationUnitUUIDsByEndpointUUID returns all unit relation uuids for the
	// provided relation endpoint uuid.
	GetRelationUnitUUIDsByEndpointUUID(ctx context.Context, relationEndpointUUID string) ([]string, error)

	// GetRelationUUIDsByUnitName retrieves the UUIDs of all in scope relations
	// for the specified unit.
	GetRelationUUIDsByUnitName(ctx context.Context, unitName string) ([]string, error)

	// InferRelationUUIDByEndpoints infers the relation based on two endpoints.
	InferRelationUUIDByEndpoints(
		ctx context.Context,
		epIdentifier1, epIdentifier2 relation.CandidateEndpointIdentifier,
	) (corerelation.UUID, error)

	// IsPeerRelation returns a boolean to indicate if the given
	// relation UUID is for a peer relation.
	IsPeerRelation(ctx context.Context, relationUUID string) (bool, error)

	// SetRelationUnitSettings records settings for a specific relation unit.
	SetRelationUnitSettings(
		ctx context.Context,
		relationUnitUUID corerelation.UnitUUID,
		settings map[string]string,
		unset []string,
	) error
}

// LeadershipService provides the API for working with the statuses of
// applications and units, including the API handlers that require leadership
// checks.
type LeadershipService struct {
	*Service
	leaderEnsurer leadership.Ensurer
}

// NewLeadershipService returns a new LeadershipService for working with
// the underlying state.
func NewLeadershipService(
	st State,
	storagePoolProvider domainstorageprovisioning.StoragePoolProvider,
	leaderEnsurer leadership.Ensurer,
	statusHistory StatusHistory,
	logger logger.Logger,
) *LeadershipService {
	return &LeadershipService{
		Service:       NewService(st, storagePoolProvider, statusHistory, logger),
		leaderEnsurer: leaderEnsurer,
	}
}

// GetRelationApplicationSettingsWithLeader returns the application settings
// for the given application and relation identifier combination.
//
// Only the leader unit may read the settings of the application in the local
// side of the relation.
//
// The following error types can be expected to be returned:
//   - [corelease.ErrNotHeld] if the unit is not the leader.
//   - [relationerrors.ApplicationNotFoundForRelation] is returned if the
//     application is not part of the relation.
//   - [relationerrors.RelationNotFound] is returned if the relation UUID
//     is not found.
func (s *LeadershipService) GetRelationApplicationSettingsWithLeader(
	ctx context.Context,
	unitName unit.Name,
	relationUUID corerelation.UUID,
	applicationID application.UUID,
) (map[string]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := unitName.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	if err := relationUUID.Validate(); err != nil {
		return nil, errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}
	if err := applicationID.Validate(); err != nil {
		return nil, errors.Errorf(
			"%w:%w", applicationerrors.ApplicationUUIDNotValid, err)
	}
	settings := make(map[string]string)
	if err := s.leaderEnsurer.WithLeader(ctx, unitName.Application(), unitName.String(),
		func(ctx context.Context) error {
			var err error
			settings, err = s.st.GetRelationApplicationSettings(ctx, relationUUID, applicationID)
			if err != nil {
				return errors.Capture(err)
			}
			return nil
		},
	); err != nil {
		return nil, errors.Capture(err)
	}

	return settings, nil
}

// SetRelationUnitSettings records settings for a unit in a relation. If a
// setting with the same key already exists, it is updated. If a key with
// no value is provided, the setting is removed from the database.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationUnitNotFound] is returned if the
//     relation unit is not found.
func (s *LeadershipService) SetRelationUnitSettings(
	ctx context.Context,
	unitName unit.Name,
	relationUUID corerelation.UUID,
	unitSettings map[string]string,
) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if len(unitSettings) == 0 {
		return nil
	}

	if err := unitName.Validate(); err != nil {
		return errors.Capture(err)
	}
	if err := relationUUID.Validate(); err != nil {
		return errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}

	relationUnitUUID, err := s.st.GetRelationUnitUUID(ctx, relationUUID, unitName)
	if err != nil {
		return errors.Capture(fmt.Errorf("getting relation unit: %w", err))
	}

	settings, unset := parseForSetAndUnsetSettings(unitSettings)

	return errors.Capture(s.st.SetRelationUnitSettings(ctx, relationUnitUUID, settings, unset))
}

func parseForSetAndUnsetSettings(in unitstate.Settings) (unitstate.Settings, []string) {
	if len(in) == 0 {
		return nil, nil
	}

	// Determine the keys to set and unset.
	out := make(unitstate.Settings, 0)
	var unset []string
	for k, v := range in {
		if v == "" {
			unset = append(unset, k)
		} else {
			out[k] = v
		}
	}

	return out, unset
}

// Service provides the API for working with relations.
type Service struct {
	st     State
	logger logger.Logger

	statusHistory       StatusHistory
	storagePoolProvider domainstorageprovisioning.StoragePoolProvider
}

// NewService returns a new service reference wrapping the input state.
func NewService(
	st State,
	storagePoolProvider domainstorageprovisioning.StoragePoolProvider,
	statusHistory StatusHistory,
	logger logger.Logger,
) *Service {
	return &Service{
		st:                  st,
		logger:              logger,
		statusHistory:       statusHistory,
		storagePoolProvider: storagePoolProvider,
	}
}

// ReconcileSettingsSequences prepares an imported model's settings sequences
// before migration releases its workers. It preserves higher counters and is
// safe to repeat while the model remains gated for import.
func (s *Service) ReconcileSettingsSequences(ctx context.Context) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return errors.Capture(s.st.SetSettingsSequences(ctx))
}

// AddRelation takes two endpoints identifiers of the form
// <application>[:<endpoint>]. The identifiers will be used to infer two
// endpoint between applications on the model. A new relation will be created
// between these endpoints and the details of the endpoint returned.
// Egress relation network CIDRs can be provided.
func (s *Service) AddRelation(ctx context.Context, ep1, ep2 string, cidrs ...string) (relation.Endpoint, relation.Endpoint, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	var none relation.Endpoint
	idep1, err := relation.NewCandidateEndpointIdentifier(ep1)
	if err != nil {
		return none, none, errors.Errorf("parsing endpoint identifier %q: %w", ep1, err)
	}
	idep2, err := relation.NewCandidateEndpointIdentifier(ep2)
	if err != nil {
		return none, none, errors.Errorf("parsing endpoint identifier %q: %w", ep2, err)
	}

	if len(cidrs) > 0 {
		// Validate CIDRs are not empty and are valid
		for _, cidr := range cidrs {
			if cidr == "" {
				return none, none, errors.Errorf("CIDR cannot be empty").Add(coreerrors.NotValid)
			}
			if _, _, err := net.ParseCIDR(cidr); err != nil {
				return none, none, errors.Errorf("CIDR %q is not valid: %w", cidr, err).Add(coreerrors.NotValid)
			}
		}
	}

	return s.st.AddRelation(ctx, idep1, idep2, cidrs...)
}

// ApplicationRelationsInfo returns all EndpointRelationData for an application.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationUUIDNotValid] if the application UUID is not valid.
//   - [relationerrors.ApplicationNotFound] is returned if the application is
//     not found.
func (s *Service) ApplicationRelationsInfo(
	ctx context.Context,
	applicationID application.UUID,
) ([]relation.EndpointRelationData, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := applicationID.Validate(); err != nil {
		return nil, applicationerrors.ApplicationUUIDNotValid
	}
	return s.st.ApplicationRelationsInfo(ctx, applicationID)
}

// EnterScope indicates that the provided unit has joined the relation.
// The unit's settings are created in the relation according to the supplied
// map. When the unit has already entered its relation scope, EnterScope will
// report success but make no changes to state, nor trigger a subordinate unit.
//
// If there is a subordinate application related to the unit entering scope that
// needs a subordinate unit created, then the subordinate unit will be created,
// with its storage provisioned using the application's storage directives.
//
// The following error types can be expected to be returned:
//   - [relationerrors.PotentialRelationUnitNotValid] if the unit entering
//     scope is a subordinate and the endpoint scope is charm.ScopeContainer
//     where the other application is a principal, but not in the current
//     relation.
//   - [relationerrors.CannotEnterScopeNotAlive] if the unit or relation is not
//     alive.
//   - [relationerrors.CannotEnterScopeSubordinateNotAlive] if a subordinate
//     unit is needed but already exists and is not alive.
func (s *Service) EnterScope(
	ctx context.Context,
	relationUUID corerelation.UUID,
	unitName unit.Name,
	settings map[string]string,
) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}
	if err := unitName.Validate(); err != nil {
		return errors.Capture(err)
	}

	// If entering scope of the relation creates a subordinate unit, make the
	// storage arguments for it before entering scope. The checks to create a
	// subordinate unit are repeated when entering scope, so the storage
	// arguments are only used if a subordinate unit is actually created.
	subordinateStorageArgs, err := s.makeSubordinateStorageArgs(ctx, relationUUID, unitName)
	if err != nil {
		return errors.Capture(err)
	}

	// Enter the unit into the relation scope.
	warning := func(key string) {
		s.logger.Warningf(ctx, "dropping empty value for key %q in unit %q settings of relation %q",
			key, unitName, relationUUID)
	}
	subordinateUnitStatusHistoryData, err := s.st.EnterScope(
		ctx,
		relationUUID,
		unitName,
		ensureNoEmptySettingsValues(warning, settings),
		subordinateStorageArgs,
	)
	if errors.Is(err, relationerrors.RelationUnitAlreadyExists) {
		return nil
	} else if err != nil {
		return errors.Capture(err)
	}

	// If the subordinate unit was not created, exit here.
	if !subordinateUnitStatusHistoryData.SubordinateCreated() {
		return nil
	}

	if err := s.recordUnitStatusHistory(ctx, unitName, subordinateUnitStatusHistoryData.UnitStatus); err != nil {
		return errors.Errorf("recording status history: %w", err)
	}

	return nil
}

// makeSubordinateStorageArgs returns the storage arguments to use when
// entering scope of the given relation with the given unit creates a
// subordinate unit. If no subordinate unit will be created, zero storage
// arguments are returned.
//
// The subordinate unit's storage arguments are made with the storage
// provisioning package, from the storage directives of the subordinate
// application read by the state, using the machine net node of the principal
// unit that will host the subordinate unit. The pool provider is optional:
// services wired without one, such as the migration import service, may enter
// scope of relations that do not create subordinate units, but return an
// error if entering scope would create one.
//
// The pre-read races with state changes in the reverse direction too: if
// it returns false but the authoritative in-transaction checks create a
// subordinate unit anyway, that unit is created with zero-value storage
// arguments and no storage is provisioned — the behaviour before
// subordinate storage was supported. This direction is accepted; guarding
// it would require making the storage arguments inside the relation
// transaction, nesting transactions.
func (s *Service) makeSubordinateStorageArgs(
	ctx context.Context,
	relationUUID corerelation.UUID,
	unitName unit.Name,
) (internal.SubordinateUnitStorageArgs, error) {
	creationInfo, createSubordinate, err := s.st.GetSubordinateUnitCreationInfo(ctx, relationUUID, unitName)
	if err != nil {
		return internal.SubordinateUnitStorageArgs{}, errors.Errorf(
			"getting subordinate unit creation info: %w", err)
	}
	if !createSubordinate {
		return internal.SubordinateUnitStorageArgs{}, nil
	}
	if s.storagePoolProvider == nil {
		return internal.SubordinateUnitStorageArgs{}, errors.New(
			"storage pool provider not configured")
	}

	unitStorageArgs, iaasUnitStorageArgs, err := domainstorageprovisioning.MakeNewUnitStorageArgs(
		ctx,
		s.storagePoolProvider,
		creationInfo.MachineNetNodeUUID,
		creationInfo.StorageDirectives,
	)
	if err != nil {
		return internal.SubordinateUnitStorageArgs{}, errors.Errorf(
			"making storage arguments for subordinate unit of application %q: %w",
			creationInfo.SubordinateApplicationUUID, err)
	}

	return internal.SubordinateUnitStorageArgs{
		UnitStorageArgs:     unitStorageArgs,
		IAASUnitStorageArgs: iaasUnitStorageArgs,
	}, nil
}

// recordUnitStatusHistory records the initial status history for the unit
// being added to the application.
func (s *Service) recordUnitStatusHistory(
	ctx context.Context,
	unitName unit.Name,
	statusArg domainapplication.UnitStatusArg,
) error {
	// The agent and workload status are required to be provided when adding
	// a unit.
	if statusArg.AgentStatus == nil || statusArg.WorkloadStatus == nil {
		return errors.Errorf("unit %q status not provided", unitName)
	}

	// Force the presence to be recorded as true, as the unit has just been
	// added.
	if agentStatus, err := decodeUnitAgentStatus(&status.UnitStatusInfo[status.UnitAgentStatusType]{
		StatusInfo: *statusArg.AgentStatus,
		Present:    true,
	}); err == nil && agentStatus != nil {
		if err := s.statusHistory.RecordStatus(ctx, status.UnitAgentNamespace.WithID(unitName.String()), *agentStatus); err != nil {
			s.logger.Warningf(ctx, "recording agent status for unit %q: %v", unitName, err)
		}
	}

	if workloadStatus, err := decodeUnitWorkloadStatus(&status.UnitStatusInfo[status.WorkloadStatusType]{
		StatusInfo: *statusArg.WorkloadStatus,
		Present:    true,
	}); err == nil && workloadStatus != nil {
		if err := s.statusHistory.RecordStatus(ctx, status.UnitWorkloadNamespace.WithID(unitName.String()), *workloadStatus); err != nil {
			s.logger.Warningf(ctx, "recording workload status for unit %q: %v", unitName, err)
		}
	}

	return nil
}

// SetRelationRemoteApplicationAndUnitSettings will set the application and
// unit settings for a remote relation. If the unit has not yet entered
// scope, it will force the unit to enter scope. All settings will be
// replaced with the provided settings.
// Nil application settings leave existing settings unchanged; a non-nil
// empty map clears them.
// This will ensure that the application, relation and units exist and that
// they are alive.
//
// Additionally, it will prevent a unit from entering scope if:
// - the relation is a peer relation
// - the unit's application is a subordinate
func (s *Service) SetRelationRemoteApplicationAndUnitSettings(
	ctx context.Context,
	applicationUUID application.UUID,
	relationUUID corerelation.UUID,
	applicationSettings map[string]string,
	unitSettings map[unit.Name]map[string]string,
) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := applicationUUID.Validate(); err != nil {
		return errors.Errorf(
			"%w:%w", applicationerrors.ApplicationUUIDNotValid, err)
	}

	if err := relationUUID.Validate(); err != nil {
		return errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}

	uSettings := make(map[string]map[string]string)
	for unitName, settings := range unitSettings {
		if err := unitName.Validate(); err != nil {
			return errors.Capture(err)
		}
		warningUnit := func(key string) {
			s.logger.Warningf(ctx, "dropping empty value for key %q in unit %s settings of relation %q",
				key, unitName, relationUUID)
		}
		uSettings[unitName.String()] = ensureNoEmptySettingsValues(warningUnit, settings)
	}

	warningApp := func(key string) {
		s.logger.Warningf(ctx, "dropping empty value for key %q in application %q settings of relation %q",
			key, applicationUUID, relationUUID)
	}

	// Enter the units into the relation scope.
	if err := s.st.SetRelationRemoteApplicationAndUnitSettings(
		ctx,
		applicationUUID.String(),
		relationUUID.String(),
		ensureNoEmptySettingsValues(warningApp, applicationSettings),
		uSettings,
	); err != nil {
		return errors.Capture(err)
	}

	return nil
}

func ensureNoEmptySettingsValues(
	warning func(string),
	settings map[string]string,
) map[string]string {
	if settings == nil {
		return nil
	}
	out := make(map[string]string)
	for k, v := range settings {
		if v == "" {
			warning(k)
			continue
		}
		out[k] = v
	}
	return out
}

// SetRemoteRelationSuspendedState sets the suspended state of the specified
// remote relation in the local model. The relation must be a cross-model
// relation.
func (s *Service) SetRemoteRelationSuspendedState(ctx context.Context, relationUUID corerelation.UUID, suspended bool, reason string) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return errors.Errorf(
			"setting remote relation suspended state:%w", err).Add(relationerrors.RelationUUIDNotValid)
	}

	if !suspended {
		// TODO (stickupkid): Ensure that we can consume the relation if we're
		// unsuspending it.
	}

	return s.st.SetRemoteRelationSuspendedState(ctx, relationUUID.String(), suspended, reason)
}

// SetRelationErrorStatus sets the relation status to Error. This method only
// allows updating to error the status of cross-model relations.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if the relation UUID is not
//     found.
func (s *Service) SetRelationErrorStatus(ctx context.Context, relationUUID corerelation.UUID, message string) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return errors.Errorf(
			"setting relation error status:%w", err).Add(relationerrors.RelationUUIDNotValid)
	}

	return s.st.SetRelationErrorStatus(ctx, relationUUID.String(), message)
}

// GetAllRelationDetails return RelationDetailResults of all relation for the
// current model. This includes relations with synthetic applications (i.e.
// CMRs)
func (s *Service) GetAllRelationDetails(ctx context.Context) ([]relation.RelationDetailsResult, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.st.GetAllRelationDetails(ctx)
}

// GetGoalStateRelationDataForApplication returns GoalStateRelationData for all
// relations the given application is in, modulo peer relations. No error is
// if the application is not in any relations.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationUUIDNotValid] is returned if the application
//     UUID is not valid.
func (s *Service) GetGoalStateRelationDataForApplication(
	ctx context.Context,
	applicationID application.UUID,
) ([]relation.GoalStateRelationData, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	if err := applicationID.Validate(); err != nil {
		return nil, errors.Errorf(
			"%w: %w", applicationerrors.ApplicationUUIDNotValid, err)
	}
	return s.st.GetGoalStateRelationDataForApplication(ctx, applicationID)
}

// GetRelationDetails returns RelationDetails for the given relation UUID.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if the relation UUID
//     is not found.
//   - [relationerrors.RelationUUIDNotValid] is returned if the relation UUID
//     is not valid.
func (s *Service) GetRelationDetails(
	ctx context.Context,
	relationUUID corerelation.UUID,
) (relation.RelationDetails, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return relation.RelationDetails{}, errors.Errorf(
			"%w: %w", relationerrors.RelationUUIDNotValid, err)
	}
	relationDetails, err := s.st.GetRelationDetails(ctx, relationUUID)
	if err != nil {
		return relation.RelationDetails{}, errors.Capture(err)
	}

	identifiers := make(corerelation.Key, len(relationDetails.Endpoints))
	for i, e := range relationDetails.Endpoints {
		identifiers[i] = e.EndpointIdentifier()
	}

	return relation.RelationDetails{
		Life:         relationDetails.Life,
		UUID:         relationDetails.UUID,
		ID:           relationDetails.ID,
		Key:          identifiers,
		Endpoints:    relationDetails.Endpoints,
		Suspended:    relationDetails.Suspended,
		InScopeUnits: relationDetails.InScopeUnits,
	}, nil
}

// GetRelationsStatusForUnit returns RelationUnitStatus for all relations the
// unit is part of.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationUUIDNotValid] is returned if the relation UUID
//     is not valid.
func (s *Service) GetRelationsStatusForUnit(
	ctx context.Context,
	unitUUID unit.UUID,
) ([]relation.RelationUnitStatus, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := unitUUID.Validate(); err != nil {
		return nil, errors.Errorf(
			"watching relation life suspended status: %w", err).Add(applicationerrors.UnitUUIDNotValid)
	}

	results, err := s.st.GetRelationsStatusForUnit(ctx, unitUUID)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var statuses []relation.RelationUnitStatus
	for _, result := range results {
		key := make(corerelation.Key, len(result.Endpoints))
		for i, e := range result.Endpoints {
			key[i] = e.EndpointIdentifier()
		}
		statuses = append(statuses, relation.RelationUnitStatus{
			Key:       key,
			InScope:   result.InScope,
			Suspended: result.Suspended,
		})
	}

	return statuses, nil
}

// GetRelationUnitUUID returns the relation unit UUID for the given unit for the
// given relation.
func (s *Service) GetRelationUnitUUID(
	ctx context.Context,
	relationUUID corerelation.UUID,
	unitName unit.Name,
) (corerelation.UnitUUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return "", errors.Errorf(
			"%w: %w", relationerrors.RelationUUIDNotValid, err)
	}
	if err := unitName.Validate(); err != nil {
		return "", errors.Capture(err)
	}
	return s.st.GetRelationUnitUUID(ctx, relationUUID, unitName)
}

// getRelationUnitByID returns the relation unit UUID for the given unit for the
// given relation.
func (s *Service) getRelationUnitByID(
	ctx context.Context,
	relationID int,
	unitName unit.Name,
) (corerelation.UnitUUID, error) {
	if err := unitName.Validate(); err != nil {
		return "", errors.Capture(err)
	}
	uuid, err := s.st.GetRelationUUIDByID(ctx, relationID)
	if err != nil {
		return "", errors.Capture(err)
	}
	return s.st.GetRelationUnitUUID(ctx, uuid, unitName)
}

// GetRelationUnitChanges validates the given unit and application UUIDs,
// and retrieves related unit changes.
// If any UUID is invalid, an appropriate error is returned.
func (s *Service) GetRelationUnitChanges(ctx context.Context, relUUID corerelation.UUID, unitUUIDs []unit.UUID, appUUIDs []application.UUID) (relation.RelationUnitsChange, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relUUID.Validate(); err != nil {
		return relation.RelationUnitsChange{}, errors.Errorf(
			"%w: %w", relationerrors.RelationUUIDNotValid, err)
	}

	for _, uuid := range unitUUIDs {
		if err := uuid.Validate(); err != nil {
			return relation.RelationUnitsChange{}, applicationerrors.UnitUUIDNotValid
		}
	}
	for _, uuid := range appUUIDs {
		if err := uuid.Validate(); err != nil {
			return relation.RelationUnitsChange{}, applicationerrors.ApplicationUUIDNotValid
		}
	}

	return s.st.GetRelationUnitChanges(ctx, relUUID.String(), unitUUIDs, appUUIDs)
}

// GetRelationUnitSettings returns the relation settings for the input unit in
// the input relation. If there is no relation unit entry associated with the
// input, check for archived settings in case we're dealing with a former
// relation participant.
func (s *Service) GetRelationUnitSettings(
	ctx context.Context,
	relationUUID corerelation.UUID,
	unitName unit.Name,
) (map[string]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return nil, errors.Errorf(
			"%w: %w", relationerrors.RelationUUIDNotValid, err)
	}

	if err := unitName.Validate(); err != nil {
		return nil, errors.Capture(err)
	}

	ruUUID, err := s.st.GetRelationUnitUUID(ctx, relationUUID, unitName)
	if err != nil && !errors.Is(err, relationerrors.RelationUnitNotFound) {
		return nil, errors.Capture(err)
	}

	// There is a relation-unit for this combination.
	// Try to retrieve the settings.
	// It is possible (however unlikely) that the unit left scope between
	// getting the relation unit and attempting to access the settings.
	var settings map[string]string
	if err == nil {
		settings, err = s.st.GetRelationUnitSettings(ctx, ruUUID)
	}
	if !errors.Is(err, relationerrors.RelationUnitNotFound) {
		return settings, errors.Capture(err)
	}

	// If we got here, we got a not-found error either from getting the
	// relation-unit or the settings. Check the archive.
	settings, err = s.st.GetRelationUnitSettingsArchive(ctx, relationUUID.String(), unitName.String())
	if err != nil {
		return nil, errors.Capture(err)
	}
	if len(settings) == 0 {
		return nil, relationerrors.RelationUnitNotFound
	}
	return settings, nil
}

// GetRelationLifeSuspendedStatus returns a life/suspended status
// struct for a specified relation uuid.
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if the relation is not found.
//   - [relationerrors.RelationUUIDNotValid] is returned if the relation uuid is
//     not valid.
func (s *Service) GetRelationLifeSuspendedStatus(
	ctx context.Context,
	relationUUID corerelation.UUID,
) (relation.RelationLifeSuspendedStatus, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return relation.RelationLifeSuspendedStatus{}, errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}

	change, err := s.st.GetRelationLifeSuspendedStatus(ctx, relationUUID.String())
	if err != nil {
		return relation.RelationLifeSuspendedStatus{}, errors.Capture(err)
	}

	key := corerelation.Key(transform.Slice(change.Endpoints, func(in relation.Endpoint) corerelation.EndpointIdentifier {
		return in.EndpointIdentifier()
	}))

	return relation.RelationLifeSuspendedStatus{
		Key:             key.String(),
		Life:            change.Life,
		Suspended:       change.Suspended,
		SuspendedReason: change.SuspendedReason,
	}, nil
}

// GetRelationUUIDByID returns the relation UUID based on the relation ID.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if the relation UUID
//     relating to the relation ID cannot be found.
func (s *Service) GetRelationUUIDByID(ctx context.Context, relationID int) (corerelation.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return s.st.GetRelationUUIDByID(ctx, relationID)
}

// GetRelationUUIDByKey returns a relation UUID for the given Key.
//
// The following error types can be expected:
//   - [relationerrors.RelationNotFound]: when no relation exists for the given
//     key.
//   - [relationerrors.RelationKeyNotValid]: when the relation key is not valid.
func (s *Service) GetRelationUUIDByKey(ctx context.Context, relationKey corerelation.Key) (corerelation.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationKey.Validate(); err != nil {
		return "", relationerrors.RelationKeyNotValid
	}

	eids := relationKey.EndpointIdentifiers()
	var uuid corerelation.UUID
	var err error
	switch len(eids) {
	case 1:
		uuid, err = s.st.GetPeerRelationUUIDByEndpointIdentifiers(
			ctx,
			eids[0],
		)
		if err != nil {
			return "", errors.Errorf("getting peer relation by key: %w", err)
		}
		return uuid, nil
	case 2:
		uuid, err = s.st.GetRegularRelationUUIDByEndpointIdentifiers(
			ctx,
			eids[0],
			eids[1],
		)
		if err != nil {
			return "", errors.Errorf("getting regular relation by key: %w", err)
		}
		return uuid, nil
	default:
		return "", errors.Errorf("internal error: unexpected number of endpoints %d", len(eids))
	}
}

// GetRelationUUIDForRemoval returns the relation UUID, of the relation
// represented in GetRelationUUIDForRemovalArgs, with the understanding
// this relation will be removed by an end user. Peer relations cannot be
// removed by an end user.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if endpoints cannot be
//     found.
//   - [relationerrors.AmbiguousRelation] is returned if multiple existing
//     relations are found between the two applications.
func (s *Service) GetRelationUUIDForRemoval(
	ctx context.Context,
	args relation.GetRelationUUIDForRemovalArgs,
) (corerelation.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := args.Validate(); err != nil {
		return "", errors.Capture(err)
	}

	if len(args.Endpoints) == 2 {
		return s.inferRelationUUIDByEndpoints(ctx, args.Endpoints[0], args.Endpoints[1])
	}

	// If we're not finding the relation by endpoints, use the relation ID.
	// 0 is a valid relation ID. Resolve the relation ID into a relationUUID,
	// verifying it is not a peer relation.
	relUUID, err := s.st.GetRelationUUIDByID(ctx, args.RelationID)
	if err != nil {
		return relUUID, errors.Errorf("finding relation uuid for id %d: %w", args.RelationID, err)
	}
	isPeer, err := s.st.IsPeerRelation(ctx, relUUID.String())
	if err != nil {
		return relUUID, errors.Errorf("checking if peer relation %q: %w", relUUID, err)
	}
	if isPeer {
		return relUUID, errors.Errorf("cannot remove a peer relation")
	}
	return relUUID, nil
}

// inferRelationUUIDByEndpoints infers the relation based on two endpoint
// strings. Unlike with GetRelationUUIDByKey, the endpoints may not be
// fully qualified and come from a user.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if endpoints cannot be
//     found.
//   - [relationerrors.AmbiguousRelation] is returned if multiple existing
//     relations are found between the two applications.
func (s *Service) inferRelationUUIDByEndpoints(ctx context.Context, ep1, ep2 string) (corerelation.UUID, error) {
	idep1, err := relation.NewCandidateEndpointIdentifier(ep1)
	if err != nil {
		return "", errors.Errorf("parsing endpoint identifier %q: %w", ep1, err)
	}
	idep2, err := relation.NewCandidateEndpointIdentifier(ep2)
	if err != nil {
		return "", errors.Errorf("parsing endpoint identifier %q: %w", ep2, err)
	}
	return s.st.InferRelationUUIDByEndpoints(ctx, idep1, idep2)
}

// GetRelationApplicationSettings returns the application settings
// for the given application and relation identifier combination.
//
// This function does not check leadership, so should only be used to check
// the settings of applications on the other end of the relation to the caller.
// To get the application settings with a leadership check, use
// [LeadershipService.GetRelationApplicationSettingsWithLeader].
//
// Returns NotFound if the application or relation is not found.
func (s *Service) GetRelationApplicationSettings(
	ctx context.Context,
	relationUUID corerelation.UUID,
	applicationID application.UUID,
) (map[string]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return nil, errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}
	if err := applicationID.Validate(); err != nil {
		return nil, errors.Errorf(
			"%w:%w", applicationerrors.ApplicationUUIDNotValid, err)
	}

	settings, err := s.st.GetRelationApplicationSettings(ctx, relationUUID, applicationID)
	if err != nil {
		return nil, errors.Capture(err)
	}

	return settings, nil
}

// RelationUnitInScopeByID returns a boolean to indicate whether the given
// unit is in scope of a given relation.
func (s *Service) RelationUnitInScopeByID(ctx context.Context, relationID int, unitName unit.Name) (bool, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if _, err := s.getRelationUnitByID(ctx, relationID, unitName); errors.Is(err, relationerrors.RelationUnitNotFound) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}
	return true, nil
}

// GetRelationUnits returns the current state of the relation units, including
// a non-nil application settings map even when there are no settings.
func (s *Service) GetRelationUnits(
	ctx context.Context,
	relationUUID corerelation.UUID,
	applicationUUID application.UUID,
) (relation.RelationUnitChange, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return relation.RelationUnitChange{}, errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}
	if err := applicationUUID.Validate(); err != nil {
		return relation.RelationUnitChange{}, errors.Errorf(
			"%w:%w", applicationerrors.ApplicationUUIDNotValid, err)
	}

	return s.st.GetRelationUnitsChanges(ctx, relationUUID, applicationUUID)
}

// GetFullRelationUnitChange returns the current state of the relation units,
// including a non-nil application settings map even when there are no settings.
func (s *Service) GetFullRelationUnitChange(
	ctx context.Context,
	relationUUID corerelation.UUID,
	applicationUUID application.UUID,
) (relation.FullRelationUnitChange, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return relation.FullRelationUnitChange{}, errors.Errorf(
			"validating relation uuid: %w", err).Add(relationerrors.RelationUUIDNotValid)
	}

	if err := applicationUUID.Validate(); err != nil {
		return relation.FullRelationUnitChange{}, errors.Errorf(
			"validating application uuid: %w", err).Add(applicationerrors.ApplicationUUIDNotValid)
	}

	return s.st.GetFullRelationUnitsChange(ctx, relationUUID, applicationUUID)
}

// GetInScopeUnits returns the units of an application that are in scope for the
// given relation.
func (s *Service) GetInScopeUnits(
	ctx context.Context,
	applicationUUID application.UUID,
	relationUUID corerelation.UUID,
) ([]unit.Name, error) {
	_, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return nil, errors.Errorf(
			"validating relation uuid: %w", err).Add(relationerrors.RelationUUIDNotValid)
	}

	if err := applicationUUID.Validate(); err != nil {
		return nil, errors.Errorf(
			"validating application uuid: %w", err).Add(applicationerrors.ApplicationUUIDNotValid)
	}

	unitNames, err := s.st.GetInScopeUnits(ctx, applicationUUID.String(), relationUUID.String())
	if err != nil {
		return nil, errors.Capture(err)
	}

	return transform.SliceOrErr(unitNames, unit.NewName)
}

// GetUnitSettingsForUnits returns the settings for the given units, indexed by
// the unit name
func (s *Service) GetUnitSettingsForUnits(ctx context.Context, relationUUID corerelation.UUID, unitNames []unit.Name) ([]relation.UnitSettings, error) {
	_, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	for _, unitName := range unitNames {
		if err := unitName.Validate(); err != nil {
			return nil, err
		}
	}

	settings, err := s.st.GetUnitSettingsForUnits(ctx, relationUUID.String(), transform.Slice(unitNames,
		func(in unit.Name) string { return in.String() }))
	if err != nil {
		return nil, err
	}

	return settings, nil
}

// GetConsumerRelationUnitsChange returns the versions of the relation units
// settings and any departed units.
func (s *Service) GetConsumerRelationUnitsChange(
	ctx context.Context,
	relationUUID corerelation.UUID,
	applicationUUID application.UUID,
) (relation.ConsumerRelationUnitsChange, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return relation.ConsumerRelationUnitsChange{}, errors.Errorf(
			"%w:%w", relationerrors.RelationUUIDNotValid, err)
	}
	if err := applicationUUID.Validate(); err != nil {
		return relation.ConsumerRelationUnitsChange{}, errors.Errorf(
			"%w:%w", applicationerrors.ApplicationUUIDNotValid, err)
	}

	return s.st.GetConsumerRelationUnitsChange(ctx, relationUUID.String(), applicationUUID.String())
}

// GetRelationKeyByUUID returns the relation Key for the given UUID.
func (s *Service) GetRelationKeyByUUID(ctx context.Context, relationUUID corerelation.UUID) (corerelation.Key, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := relationUUID.Validate(); err != nil {
		return corerelation.Key{}, errors.Errorf(
			"getting relation key:%w", err).Add(relationerrors.RelationUUIDNotValid)
	}

	relationEndpoints, err := s.st.GetRelationEndpoints(ctx, relationUUID.String())
	if err != nil {
		return corerelation.Key{}, errors.Capture(err)
	}

	key := corerelation.Key(transform.Slice(relationEndpoints, func(in relation.Endpoint) corerelation.EndpointIdentifier {
		return in.EndpointIdentifier()
	}))

	return key, nil
}

// GetRelationUUIDsByUnitName returns a slice of relation UUIDs for relations
// the given unit is part of and in scope.
func (s *Service) GetRelationUUIDsByUnitName(ctx context.Context, unitName unit.Name) ([]corerelation.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := unitName.Validate(); err != nil {
		return nil, errors.Capture(err)
	}

	results, err := s.st.GetRelationUUIDsByUnitName(ctx, unitName.String())
	if err != nil {
		return nil, errors.Capture(err)
	}

	return transform.Slice(results, func(in string) corerelation.UUID {
		return corerelation.UUID(in)
	}), nil
}
