// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package internal

// SecretRole identifies a role in the secret_role lookup table.
type SecretRole int

const (
	SecretRoleNone   SecretRole = 0
	SecretRoleView   SecretRole = 1
	SecretRoleManage SecretRole = 2
)

// SecretSubjectType identifies a type in the secret_grant_subject_type
// lookup table.
type SecretSubjectType int

const (
	SecretSubjectUnit        SecretSubjectType = 0
	SecretSubjectApplication SecretSubjectType = 1
	SecretSubjectModel       SecretSubjectType = 2
)

// SecretAccessor identifies an entity granted access to a secret.
type SecretAccessor struct {
	SubjectType SecretSubjectType
	SubjectID   string
}
