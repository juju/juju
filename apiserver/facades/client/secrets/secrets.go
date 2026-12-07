// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secrets

import (
	"context"

	"github.com/juju/errors"
	"github.com/juju/names/v6"

	commonmodel "github.com/juju/juju/apiserver/common/model"
	commonsecrets "github.com/juju/juju/apiserver/common/secrets"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	coresecrets "github.com/juju/juju/core/secrets"
	domainsecret "github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	secretservice "github.com/juju/juju/domain/secret/service"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	secretbackendservice "github.com/juju/juju/domain/secretbackend/service"
	"github.com/juju/juju/internal/secrets"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/secrets/provider/juju"
	"github.com/juju/juju/internal/secrets/provider/kubernetes"
	"github.com/juju/juju/rpc/params"
)

// SecretsAPI is the backend for the Secrets facade.
type SecretsAPI struct {
	authorizer     facade.Authorizer
	authTag        names.Tag
	controllerUUID string
	modelUUID      string
	modelName      string

	secretBackendService SecretBackendService
	secretService        SecretService
}

// SecretsAPIV1 is the backend for the Secrets facade v1.
type SecretsAPIV1 struct {
	*SecretsAPI
}

func (s *SecretsAPI) checkCanRead(ctx context.Context) error {
	return s.authorizer.HasPermission(ctx, permission.ReadAccess, names.NewModelTag(s.modelUUID))
}

func (s *SecretsAPI) checkCanWrite(ctx context.Context) error {
	return s.authorizer.HasPermission(ctx, permission.WriteAccess, names.NewModelTag(s.modelUUID))
}

func (s *SecretsAPI) checkCanAdmin(ctx context.Context) error {
	isAdmin, err := commonmodel.HasModelAdmin(ctx, s.authorizer, names.NewControllerTag(s.controllerUUID), names.NewModelTag(s.modelUUID))
	if err != nil {
		return errors.Trace(err)
	}
	if isAdmin {
		return nil
	}
	return apiservererrors.ErrPerm
}

// ListSecrets lists available secrets.
// If args specifies secret owners, then only charm secrets are queried because user secret don't have owners as such.
// If no owners are specified, we use the more generic list method when returns all types of secret.
func (s *SecretsAPI) ListSecrets(ctx context.Context, arg params.ListSecretsArgs) (params.ListSecretResults, error) {
	result := params.ListSecretResults{}
	if arg.ShowSecrets {
		if err := s.checkCanAdmin(ctx); err != nil {
			return result, errors.Trace(err)
		}
	} else {
		if err := s.checkCanRead(ctx); err != nil {
			return result, errors.Trace(err)
		}
	}
	var (
		err    error
		uri    *coresecrets.URI
		labels domainsecret.Labels
		owner  *domainsecret.CharmSecretOwner
	)
	if arg.Filter.URI != nil {
		uri, err = coresecrets.ParseURI(*arg.Filter.URI)
		if err != nil {
			return params.ListSecretResults{}, errors.Trace(err)
		}
	}
	if arg.Filter.Label != nil {
		labels = append(labels, *arg.Filter.Label)
	}
	if arg.Filter.OwnerTag != nil {
		tag, err := names.ParseTag(*arg.Filter.OwnerTag)
		if err != nil {
			return params.ListSecretResults{}, errors.Trace(err)
		}
		switch kind := tag.Kind(); kind {
		case names.ApplicationTagKind:
			owner = &domainsecret.CharmSecretOwner{
				Kind: domainsecret.ApplicationCharmSecretOwner,
				ID:   tag.Id(),
			}
		case names.UnitTagKind:
			owner = &domainsecret.CharmSecretOwner{
				Kind: domainsecret.UnitCharmSecretOwner,
				ID:   tag.Id(),
			}
		default:
			return result, errors.NotValidf("secret owner tag kind %q", kind)
		}
	}
	var (
		metadata         []*coresecrets.SecretMetadata
		revisionMetadata [][]*coresecrets.SecretRevisionMetadata
	)
	if owner == nil {
		metadata, revisionMetadata, err = s.secretService.ListSecrets(ctx, uri, arg.Filter.Revision, labels)
	} else {
		metadata, revisionMetadata, err = s.secretService.ListCharmSecrets(ctx, *owner)
	}
	if err != nil {
		return params.ListSecretResults{}, errors.Trace(err)
	}
	backendNames, err := s.secretBackendService.GetSecretBackendNames(ctx)
	if err != nil {
		return params.ListSecretResults{}, errors.Trace(err)
	}
	// Resolve the model's secret backends at most once for this request.
	backends := &requestBackends{
		backendService: s.secretBackendService,
		modelUUID:      coremodel.UUID(s.modelUUID),
	}
	result.Results = make([]params.ListSecretResult, len(metadata))
	for i, m := range metadata {
		ownerTag, err := commonsecrets.OwnerTagFromOwner(m.Owner)
		if err != nil {
			// This should never happen.
			return params.ListSecretResults{}, errors.Trace(err)
		}
		secretResult := params.ListSecretResult{
			URI:                    m.URI.String(),
			Version:                m.Version,
			OwnerTag:               ownerTag.String(),
			Description:            m.Description,
			Label:                  m.Label,
			RotatePolicy:           string(m.RotatePolicy),
			NextRotateTime:         m.NextRotateTime,
			LatestRevision:         m.LatestRevision,
			LatestRevisionChecksum: m.LatestRevisionChecksum,
			LatestExpireTime:       m.LatestExpireTime,
			CreateTime:             m.CreateTime,
			UpdateTime:             m.UpdateTime,
		}
		grants, err := s.secretService.GetSecretGrants(ctx, m.URI, coresecrets.RoleView)
		if err != nil {
			if errors.Is(err, secreterrors.SecretNotFound) {
				return result, apiservererrors.ParamsErrorf(
					params.CodeSecretNotFound,
					"secret %q not found", m.URI,
				)
			}
			return result, errors.Trace(err)
		}
		for _, g := range grants {
			accessorTag, err := tagFromSubject(g.Subject)
			if err != nil {
				return result, errors.Trace(err)
			}
			scopeTag, err := tagFromAccessScope(g.Scope)
			if err != nil {
				return result, errors.Trace(err)
			}
			secretResult.Access = append(secretResult.Access, params.AccessInfo{
				TargetTag: accessorTag.String(), ScopeTag: scopeTag.String(), Role: params.SecretRole(g.Role),
			})
		}
		for _, r := range revisionMetadata[i] {
			backendName := s.revisionBackendName(r.ValueRef, backendNames)
			secretResult.Revisions = append(secretResult.Revisions, params.SecretRevision{
				Revision:    r.Revision,
				CreateTime:  r.CreateTime,
				UpdateTime:  r.UpdateTime,
				ExpireTime:  r.ExpireTime,
				BackendName: &backendName,
			})
		}
		if arg.ShowSecrets {
			rev := m.LatestRevision
			if arg.Filter.Revision != nil {
				rev = *arg.Filter.Revision
			}
			val, err := s.secretService.GetSecretContentFromBackend(
				ctx, m.URI, rev, backends.get,
			)
			valueResult := &params.SecretValueResult{}
			// GetSecretContentFromBackend collapses a missing secret and a
			// missing revision into SecretRevisionNotFound, and reports an
			// unknown external backend as secretbackenderrors.NotFound.
			switch {
			case err == nil:
				valueResult.Data = val.EncodedValues()
			case errors.Is(err, secreterrors.SecretRevisionNotFound):
				valueResult.Error = apiservererrors.ParamsErrorf(
					params.CodeSecretRevisionNotFound,
					"getting content for secret %q: %s", m.URI, err.Error(),
				)
			case errors.Is(err, secretbackenderrors.NotFound):
				valueResult.Error = apiservererrors.ParamsErrorf(
					params.CodeSecretBackendNotFound,
					"getting content for secret %q: %s", m.URI, err.Error(),
				)
			default:
				valueResult.Error = apiservererrors.ServerError(err)
			}
			secretResult.Value = valueResult
		}
		result.Results[i] = secretResult
	}
	return result, nil
}

func tagFromSubject(access domainsecret.SecretAccessor) (names.Tag, error) {
	switch kind := access.Kind; kind {
	case domainsecret.UnitAccessor:
		return names.NewUnitTag(access.ID), nil
	case domainsecret.ApplicationAccessor:
		return names.NewApplicationTag(access.ID), nil
	case domainsecret.ModelAccessor:
		return names.NewModelTag(access.ID), nil
	default:
		return nil, errors.NotValidf("subject kind %q", kind)
	}
}

func tagFromAccessScope(access domainsecret.SecretAccessScope) (names.Tag, error) {
	switch kind := access.Kind; kind {
	case domainsecret.UnitAccessScope:
		return names.NewUnitTag(access.ID), nil
	case domainsecret.ApplicationAccessScope:
		return names.NewApplicationTag(access.ID), nil
	case domainsecret.ModelAccessScope:
		return names.NewModelTag(access.ID), nil
	case domainsecret.RelationAccessScope:
		return names.NewRelationTag(access.ID), nil
	default:
		return nil, errors.NotValidf("access scope kind %q", kind)
	}
}

// CreateSecrets isn't on the v1 API.
func (s *SecretsAPIV1) CreateSecrets(_ context.Context, _ struct{}) {}

// CreateSecrets creates new secrets.
func (s *SecretsAPI) CreateSecrets(ctx context.Context, args params.CreateSecretArgs) (params.StringResults, error) {
	result := params.StringResults{
		Results: make([]params.StringResult, len(args.Args)),
	}
	if err := s.checkCanWrite(ctx); err != nil {
		return result, errors.Trace(err)
	}
	for i, arg := range args.Args {
		id, err := s.createSecret(ctx, arg)
		result.Results[i].Result = id
		if errors.Is(err, secreterrors.SecretLabelAlreadyExists) {
			err = errors.AlreadyExistsf("secret with name %q", *arg.Label)
		}
		result.Results[i].Error = apiservererrors.ServerError(err)
	}
	return result, nil
}

func (s *SecretsAPI) createSecret(ctx context.Context, arg params.CreateSecretArg) (_ string, errOut error) {
	if arg.OwnerTag != "" && arg.OwnerTag != s.modelUUID {
		return "", errors.NotValidf("owner tag %q", arg.OwnerTag)
	}
	if len(arg.Content.Data) == 0 {
		return "", errors.NotValidf("empty secret value")
	}

	// TODO(secrets): The service must generate this, reserve it, set the content
	// then convert the reserved secret into a secret.
	uri := coresecrets.NewURI()

	v := coresecrets.NewSecretValue(arg.Content.Data)
	checksum, err := v.Checksum()
	if err != nil {
		return "", errors.Annotate(err, "calculating secret checksum")
	}
	arg.UpsertSecretArg.Content.Checksum = checksum
	upsertParams := fromUpsertParams(s.modelUUID, nil, arg.UpsertSecretArg)
	// The new secret is not yet in state, so it is named explicitly for the
	// restricted backend client to be permitted to create it.
	upsertParams.BackendGetter = s.userSecretBackendGetter(upsertParams.Accessor, uri.ID)
	err = s.secretService.CreateUserSecret(ctx, uri, secretservice.CreateUserSecretParams{
		Version:                secrets.Version,
		UpdateUserSecretParams: upsertParams,
	})
	if err != nil {
		return "", errors.Trace(err)
	}
	return uri.String(), nil
}

func fromUpsertParams(modelUUID string, autoPrune *bool, p params.UpsertSecretArg) secretservice.UpdateUserSecretParams {
	return secretservice.UpdateUserSecretParams{
		Accessor:    domainsecret.SecretAccessor{Kind: domainsecret.ModelAccessor, ID: modelUUID},
		AutoPrune:   autoPrune,
		Description: p.Description,
		Label:       p.Label,
		Data:        p.Content.Data,
		Checksum:    p.Content.Checksum,
	}
}

// UpdateSecrets isn't on the v1 API.
func (s *SecretsAPIV1) UpdateSecrets(ctx context.Context, _ struct{}) {}

// UpdateSecrets updates user secrets.
func (s *SecretsAPI) UpdateSecrets(ctx context.Context, args params.UpdateUserSecretArgs) (params.ErrorResults, error) {
	result := params.ErrorResults{
		Results: make([]params.ErrorResult, len(args.Args)),
	}
	if err := s.checkCanWrite(ctx); err != nil {
		return result, errors.Trace(err)
	}
	for i, arg := range args.Args {
		err := s.updateSecret(ctx, arg)
		if errors.Is(err, secreterrors.SecretLabelAlreadyExists) {
			err = errors.AlreadyExistsf("secret with name %q", *arg.Label)
		}
		result.Results[i].Error = apiservererrors.ServerError(err)
	}
	return result, nil
}

func (s *SecretsAPI) updateSecret(ctx context.Context, arg params.UpdateUserSecretArg) (errOut error) {
	if err := arg.Validate(); err != nil {
		return errors.Trace(err)
	}
	uri, err := s.secretURI(ctx, arg.URI, arg.ExistingLabel)
	if err != nil {
		return errors.Trace(err)
	}
	if len(arg.Content.Data) > 0 {
		v := coresecrets.NewSecretValue(arg.Content.Data)
		checksum, err := v.Checksum()
		if err != nil {
			return errors.Annotate(err, "calculating secret checksum")
		}
		arg.Content.Checksum = checksum
	}
	upsertParams := fromUpsertParams(s.modelUUID, arg.AutoPrune, arg.UpsertSecretArg)
	upsertParams.BackendGetter = s.userSecretBackendGetter(upsertParams.Accessor)
	err = s.secretService.UpdateUserSecret(ctx, uri, upsertParams)
	switch {
	case errors.Is(err, secreterrors.SecretNotFound):
		return apiservererrors.ParamsErrorf(
			params.CodeSecretNotFound,
			"secret %q not found", uri,
		)
	case errors.Is(err, secreterrors.PermissionDenied):
		return apiservererrors.ParamsErrorf(
			params.CodeUnauthorized,
			"cannot update secret %q: %s", uri, err.Error(),
		)
	}
	return errors.Trace(err)
}

// userSecretBackendGetter returns a getter for a backend client restricted
// to the user secrets the accessor may manage, plus any new secrets named.
func (s *SecretsAPI) userSecretBackendGetter(
	accessor domainsecret.SecretAccessor, newSecretIDs ...string,
) secretservice.UserSecretBackendGetter {
	return func(ctx context.Context) (provider.SecretsBackend, string, error) {
		return s.secretBackendService.GetBackendForUserSecrets(
			ctx, secretbackendservice.UserSecretBackendParams{
				GrantedSecretsGetter: s.secretService.ListGrantedSecretsForBackend,
				Accessor:             accessor,
				ModelUUID:            coremodel.UUID(s.modelUUID),
				NewSecretIDs:         newSecretIDs,
			},
		)
	}
}

// revisionBackendName returns the name of the backend holding the content
// referenced by ref, given backend names keyed by backend UUID. Content
// without a value reference is held in the internal backend, a backend that
// no longer exists is reported as unknown, and the model's built-in
// Kubernetes backend is reported by its model-specific name.
func (s *SecretsAPI) revisionBackendName(
	ref *coresecrets.ValueRef, backendNames map[string]string,
) string {
	if ref == nil {
		return juju.BackendName
	}
	name, ok := backendNames[ref.BackendID]
	switch {
	case !ok:
		return juju.UnknownBackendName
	case name == kubernetes.BackendName:
		return kubernetes.BuiltInName(s.modelName)
	}
	return name
}

// requestBackends shares the model's secret backends between the secret
// content reads of a single request, so that backend clients are not
// constructed for every secret. It is not safe for concurrent use.
type requestBackends struct {
	backendService  SecretBackendService
	modelUUID       coremodel.UUID
	resolved        bool
	activeBackendID string
	backends        map[string]provider.SecretsBackend
}

// get implements [secretservice.ModelBackendsGetter]. It reuses the backends
// already resolved for the request unless refresh is set.
func (r *requestBackends) get(
	ctx context.Context, refresh bool,
) (string, map[string]provider.SecretsBackend, error) {
	if r.resolved && !refresh {
		return r.activeBackendID, r.backends, nil
	}
	activeBackendID, backends, err := r.backendService.GetModelSecretBackends(
		ctx, r.modelUUID,
	)
	if err != nil {
		return "", nil, errors.Trace(err)
	}
	r.resolved = true
	r.activeBackendID, r.backends = activeBackendID, backends
	return activeBackendID, backends, nil
}

func (s *SecretsAPI) secretURI(ctx context.Context, uriStr, label string) (*coresecrets.URI, error) {
	if uriStr == "" && label == "" {
		return nil, errors.New("must specify either URI or label")
	}
	if uriStr != "" {
		return coresecrets.ParseURI(uriStr)
	}
	uri, err := s.secretService.GetUserSecretURIByLabel(ctx, label)
	if err != nil {
		if errors.Is(err, secreterrors.SecretNotFound) {
			return nil, apiservererrors.ParamsErrorf(
				params.CodeSecretNotFound,
				"getting user secret for label %q: %s", label, err.Error(),
			)
		}
		return nil, errors.Annotatef(err, "getting user secret for label %q", label)
	}
	return uri, nil
}

// RemoveSecrets isn't on the v1 API.
func (s *SecretsAPIV1) RemoveSecrets(ctx context.Context, _ struct{}) {}

// RemoveSecrets remove user secret.
func (s *SecretsAPI) RemoveSecrets(ctx context.Context, args params.DeleteSecretArgs) (params.ErrorResults, error) {
	result := params.ErrorResults{
		Results: make([]params.ErrorResult, len(args.Args)),
	}

	if len(args.Args) == 0 {
		return result, nil
	}

	if err := s.checkCanWrite(ctx); err != nil {
		return result, errors.Trace(err)
	}

	for i, arg := range args.Args {
		uri, err := s.secretURI(ctx, arg.URI, arg.Label)
		if err != nil {
			result.Results[i].Error = apiservererrors.ServerError(err)
			continue
		}
		err = s.secretService.DeleteSecret(ctx, uri, domainsecret.DeleteSecretParams{
			Accessor:  domainsecret.SecretAccessor{Kind: domainsecret.ModelAccessor, ID: s.modelUUID},
			Revisions: arg.Revisions,
		})
		switch {
		case errors.Is(err, secreterrors.SecretNotFound):
			result.Results[i].Error = apiservererrors.ParamsErrorf(
				params.CodeSecretNotFound,
				"secret %q not found", uri,
			)
		case errors.Is(err, secreterrors.PermissionDenied):
			result.Results[i].Error = apiservererrors.ParamsErrorf(
				params.CodeUnauthorized,
				"cannot remove secret %q: %s", uri, err.Error(),
			)
		case err != nil:
			result.Results[i].Error = apiservererrors.ServerError(err)
		}
	}
	return result, nil
}

// GrantSecret isn't on the v1 API.
func (s *SecretsAPIV1) GrantSecret(ctx context.Context, _ struct{}) {}

// GrantSecret grants access to a user secret.
func (s *SecretsAPI) GrantSecret(ctx context.Context, arg params.GrantRevokeUserSecretArg) (params.ErrorResults, error) {
	return s.secretsGrantRevoke(ctx, arg, s.secretService.GrantSecretAccess)
}

// RevokeSecret isn't on the v1 API.
func (s *SecretsAPIV1) RevokeSecret(ctx context.Context, _ struct{}) {}

// RevokeSecret revokes access to a user secret.
func (s *SecretsAPI) RevokeSecret(ctx context.Context, arg params.GrantRevokeUserSecretArg) (params.ErrorResults, error) {
	return s.secretsGrantRevoke(ctx, arg, s.secretService.RevokeSecretAccess)
}

type grantRevokeFunc func(context.Context, *coresecrets.URI, domainsecret.SecretAccessParams) error

func (s *SecretsAPI) secretsGrantRevoke(ctx context.Context, arg params.GrantRevokeUserSecretArg, op grantRevokeFunc) (params.ErrorResults, error) {
	results := params.ErrorResults{
		Results: make([]params.ErrorResult, len(arg.Applications)),
	}

	if arg.URI == "" && arg.Label == "" {
		return results, errors.New("must specify either URI or name")
	}

	if err := s.checkCanWrite(ctx); err != nil {
		return results, errors.Trace(err)
	}

	uri, err := s.secretURI(ctx, arg.URI, arg.Label)
	if err != nil {
		return results, errors.Trace(err)
	}

	one := func(appName string) error {
		err := op(ctx, uri, domainsecret.SecretAccessParams{
			Accessor: domainsecret.SecretAccessor{Kind: domainsecret.ModelAccessor, ID: s.modelUUID},
			Scope:    domainsecret.SecretAccessScope{Kind: domainsecret.ModelAccessScope, ID: s.modelUUID},
			Subject:  domainsecret.SecretAccessor{Kind: domainsecret.ApplicationAccessor, ID: appName},
			Role:     coresecrets.RoleView,
		})
		switch {
		case errors.Is(err, secreterrors.SecretNotFound):
			return apiservererrors.ParamsErrorf(
				params.CodeSecretNotFound,
				"secret %q not found", uri,
			)
		case errors.Is(err, secreterrors.PermissionDenied):
			return apiservererrors.ParamsErrorf(
				params.CodeUnauthorized,
				"cannot change access to %q for %q: %s", uri, appName, err.Error(),
			)
		case err != nil:
			return errors.Annotatef(err, "cannot change access to %q for %q", uri, appName)
		}
		return nil
	}
	for i, appName := range arg.Applications {
		results.Results[i].Error = apiservererrors.ServerError(one(appName))
	}
	return results, nil
}
