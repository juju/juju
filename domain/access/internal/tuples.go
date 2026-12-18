// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package internal

import "time"

// TupleSubject is the subject of an OpenFGA tuple, split into its components.
type TupleSubject struct {
	ObjectType string
	ObjectID   string
	Relation   string
}

// TupleKey identifies a relationship tuple independently of its condition.
type TupleKey struct {
	ObjectType string
	ObjectID   string
	Relation   string
	Subject    TupleSubject
}

// TupleFilter filters tuple keys and optionally their condition names.
type TupleFilter struct {
	Key        TupleKey
	Conditions []string
}

// TuplePage configures ULID-ordered pagination for tuple reads.
type TuplePage struct {
	// From is an inclusive continuation ULID.
	From string
	// Limit is the maximum number of rows to return.
	Limit int
}

// UsersetRestriction restricts userset and wildcard tuple reads to either a
// wildcard subject (Wildcard == true) or a subject relation.
type UsersetRestriction struct {
	ObjectType string
	Relation   string
	Wildcard   bool
}

// TuplesBySubjectsFilter filters reverse tuple lookups by object type,
// relation, subjects, and optional object IDs and condition names.
type TuplesBySubjectsFilter struct {
	ObjectType string
	Relation   string
	Subjects   []TupleSubject
	ObjectIDs  []string
	Conditions []string
}

// Tuple is a stored relationship tuple and its pagination and condition data.
type Tuple struct {
	Key              TupleKey
	ConditionName    string
	ConditionContext []byte
	ULID             string
	InsertedAt       time.Time
}
