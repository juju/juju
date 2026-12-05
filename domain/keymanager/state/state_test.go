// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	accesserrors "github.com/juju/juju/domain/access/errors"
	accessstate "github.com/juju/juju/domain/access/state"
	"github.com/juju/juju/domain/keymanager"
	keyerrors "github.com/juju/juju/domain/keymanager/errors"
	modelerrors "github.com/juju/juju/domain/model/errors"
	statemodeltesting "github.com/juju/juju/domain/model/state/testing"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/dqlite"
	"github.com/juju/juju/internal/ssh"
)

type stateSuite struct {
	schematesting.ControllerSuite

	userId   user.UUID
	userName user.Name
	modelId  model.UUID
}

func TestStateSuite(t *testing.T) {
	tc.Run(t, &stateSuite{})
}

var (
	testingPublicKeys = []string{
		// ecdsa testing public key
		"ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBG00bYFLb/sxPcmVRMg8NXZK/ldefElAkC9wD41vABdHZiSRvp+2y9BMNVYzE/FnzKObHtSvGRX65YQgRn7k5p0= juju1@example.com",

		// ed25519 testing public key
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIN8h8XBpjS9aBUG5cdoSWubs7wT2Lc/BEZIUQCqoaOZR juju2@example.com",

		// rsa testing public key
		"ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQDvplNOK3UBpULZKvZf/I5JHci/DufpSxj8yR4yKE2grescJxu6754jPT3xztSeLGD31/oJApJZGkMUAMRenvDqIaq+taRfOUo/l19AlGZc+Edv4bTlJzZ1Lzwex1vvL1doaLb/f76IIUHClGUgIXRceQH1ovHiIWj6nGltuLanG8YTWxlzzK33yhitmZt142DmpX1VUVF5c/Hct6Rav5lKmwej1TDed1KmHzXVoTHEsmWhKsOK27ue5yTuq0GX6LrAYDucF+2MqZCsuddXsPAW1tj5GNZSR7RrKW5q1CI0G7k9gSomuCsRMlCJ3BqID/vUSs/0qOWg4he0HUsYKQSrXIhckuZu+jYP8B80MoXT50ftRidoG/zh/PugBdXTk46FloVClQopG5A2fbqrphADcUUbRUxZ2lWQN+OVHKfEsfV2b8L2aSqZUGlryfW1cirB5JCTDvtv7rUy9/ny9iKA+8tAyKSDF0I901RDDqKc9dSkrHCg2bLnJZDoiRoWczE= juju3@example.com",
	}
)

func generatePublicKeys(c *tc.C, publicKeys []string) []keymanager.PublicKey {
	rval := make([]keymanager.PublicKey, 0, len(publicKeys))
	for _, pk := range publicKeys {
		parsedKey, err := ssh.ParsePublicKey(pk)
		c.Assert(err, tc.ErrorIsNil)

		rval = append(rval, keymanager.PublicKey{
			Comment:         parsedKey.Comment,
			FingerprintHash: keymanager.FingerprintHashAlgorithmSHA256,
			Fingerprint:     parsedKey.Fingerprint(),
			Key:             pk,
		})
	}

	return rval
}

func (s *stateSuite) SetUpTest(c *tc.C) {
	s.ControllerSuite.SetUpTest(c)
	s.SeedControllerUUID(c)

	s.modelId = statemodeltesting.CreateTestModel(c, s.TxnRunnerFactory(), "keys")

	var userUUID user.UUID
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context,
		tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT uuid FROM user where name = $1", "test-userkeys").Scan(&userUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(userUUID, tc.NotNil)
	s.userId = userUUID
	s.userName = usertesting.GenNewName(c, "test-userkeys")
}

// TestAddPublicKeyForUser is asserting the happy path of adding a public key
// for a user. Specifically we want to see that inserting the same key across
// multiple models doesn't result in constraint violations for the users public
// ssh keys.
func (s *stateSuite) TestAddPublicKeyForUser(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)

	// Create a second model to add keys onto
	modelId := statemodeltesting.CreateTestModel(c, s.TxnRunnerFactory(), "second-model")

	// Confirm that the users public ssh keys don't show up on the second model
	// yet
	keys, err = state.GetPublicKeysDataForUser(c.Context(), modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(keys), tc.Equals, 0)

	// Add the users keys onto the second model. We want to see here that this
	// is a successful operation with no errors.
	err = state.AddPublicKeysForUser(c.Context(), modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Confirm the keys exists on the second model
	keys, err = state.GetPublicKeysDataForUser(c.Context(), modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)
}

func (s *stateSuite) TestEnsureUserPublicKeyConcurrentWrite(c *tc.C) {
	if !dqlite.Enabled {
		_, err := s.DB().ExecContext(c.Context(), "PRAGMA journal_mode=WAL")
		c.Assert(err, tc.ErrorIsNil)
		var journalMode string
		err = s.DB().QueryRowContext(c.Context(), "PRAGMA journal_mode").Scan(&journalMode)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(journalMode, tc.Equals, "wal")
	}

	state := NewState(s.TxnRunnerFactory())
	keys := generatePublicKeys(c, testingPublicKeys[:2])
	tx, err := sqlair.NewDB(s.DB()).Begin(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() {
		if err := tx.Rollback(); err != sql.ErrTxDone {
			c.Check(err, tc.ErrorIsNil)
		}
	})

	err = state.checkUserExists(c.Context(), s.userId, tx)
	c.Assert(err, tc.ErrorIsNil)

	// Commit another writer after establishing the first transaction's snapshot.
	err = state.EnsurePublicKeysForUser(c.Context(), s.modelId, s.userId, keys[:1])
	c.Assert(err, tc.ErrorIsNil)

	key := keys[1]
	_, err = state.ensureUserPublicKey(c.Context(), userPublicKeyInsert{
		Comment:                  key.Comment,
		FingerprintHashAlgorithm: key.FingerprintHash.String(),
		Fingerprint:              key.Fingerprint,
		PublicKey:                key.Key,
		UserId:                   s.userId.String(),
	}, tx)
	c.Check(database.IsErrRetryable(err), tc.IsTrue, tc.Commentf("%v", err))
	err = tx.Rollback()
	c.Assert(err, tc.ErrorIsNil)

	err = state.EnsurePublicKeysForUser(c.Context(), s.modelId, s.userId, keys[1:])
	c.Assert(err, tc.ErrorIsNil)
	data, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.SameContents, []string{keys[0].Key, keys[1].Key})
}

// TestAddPublicKeysForUserAlreadyExists is asserting that if we try and add the
// same public key for a user more then once to a model we get back an error
// that satisfies [keyerrors.PublicKeyAlreadyExists].
func (s *stateSuite) TestAddPublicKeyForUserAlreadyExists(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)

	// Add the users keys onto the second model. We want to see here that this
	// is a successful operation with no errors.
	err = state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIs, keyerrors.PublicKeyAlreadyExists)

	// Confirm the key still exists on the model
	keys, err = state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)
}

// TestAddPublicKeyForUserNotFound is asserting that if we attempt to add a
// public key to a model for a user that doesn't exist we get back a
// [accesserrors.UserNotFound] error.
func (s *stateSuite) TestAddPublicKeyForUserNotFound(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	badUserId := usertesting.GenUserUUID(c)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, badUserId, keysToAdd)
	c.Check(err, tc.ErrorIs, accesserrors.UserNotFound)
}

// TestAddPublicKeyForUserOnNotFoundModel is asserting that if we attempt to add
// a public key for a user on a model that does not exist we get back a
// [modelerrors.NotFound] error.
func (s *stateSuite) TestAddPublicKeyForUserOnNotFoundModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	badModelId := tc.Must0(c, model.NewUUID)

	err := state.AddPublicKeysForUser(c.Context(), badModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestEnsurePublicKeysForUser is asserting the happy path of
// [State.EnsurePublicKeysForUser].
func (s *stateSuite) TestEnsurePublicKeysForUser(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.EnsurePublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)

	// Run all of the operations again and confirm that there exists no errors.
	err = state.EnsurePublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	keys, err = state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)
}

// TestEnsurePublicKeysForUser is asserting the ensure user after keys have
// been stripped of the comments. This should ensure that we're checking against
// the fingerprint and not the public key.
// [State.EnsurePublicKeysForUser].
func (s *stateSuite) TestEnsurePublicKeysForUserForStrippedComments(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.EnsurePublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)

	// Run all of the operations again and confirm that there exists no errors.

	stripped := make([]keymanager.PublicKey, len(keysToAdd))
	for i, key := range keysToAdd {

		newKey := key.Key
		if parts := strings.Split(key.Key, " "); len(parts) > 2 {
			newKey = fmt.Sprintf("%s %s", parts[0], parts[1])
		}

		stripped[i] = keymanager.PublicKey{
			Comment:         key.Comment,
			FingerprintHash: key.FingerprintHash,
			Fingerprint:     key.Fingerprint,
			Key:             newKey,
		}
	}

	err = state.EnsurePublicKeysForUser(c.Context(), s.modelId, s.userId, stripped)
	c.Check(err, tc.ErrorIsNil)

	keys, err = state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)
}

// TestEnsurePublicKeysForUserUnknownAlgorithm asserts that a key with an
// unknown fingerprint hash algorithm processed after a successful insert is
// rejected, and is not linked to the previously inserted key.
func (s *stateSuite) TestEnsurePublicKeysForUserUnknownAlgorithm(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keys := generatePublicKeys(c, testingPublicKeys)

	bad := keys[1]
	bad.FingerprintHash = keymanager.FingerprintHashAlgorithm("unknown")

	err := state.EnsurePublicKeysForUser(
		c.Context(), s.modelId, s.userId, []keymanager.PublicKey{keys[0], bad},
	)
	c.Check(err, tc.ErrorIs, keyerrors.InvalidPublicKey)

	data, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.HasLen, 0)
}

// TestEnsurePublicKeysForUserUnknownAlgorithmKeepsExisting asserts that a
// failed ensure leaves existing associations unchanged.
func (s *stateSuite) TestEnsurePublicKeysForUserUnknownAlgorithmKeepsExisting(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keys := generatePublicKeys(c, testingPublicKeys)

	err := state.EnsurePublicKeysForUser(
		c.Context(), s.modelId, s.userId, keys[:1],
	)
	c.Assert(err, tc.ErrorIsNil)

	bad := keys[1]
	bad.FingerprintHash = keymanager.FingerprintHashAlgorithm("unknown")
	err = state.EnsurePublicKeysForUser(
		c.Context(), s.modelId, s.userId, []keymanager.PublicKey{keys[0], bad},
	)
	c.Check(err, tc.ErrorIs, keyerrors.InvalidPublicKey)

	data, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.DeepEquals, []string{testingPublicKeys[0]})
}

// TestAddPublicKeyForUserUnknownAlgorithm asserts that adding a new key with
// an unknown algorithm after a successful insert is rejected without linking
// an unrelated key.
func (s *stateSuite) TestAddPublicKeyForUserUnknownAlgorithm(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keys := generatePublicKeys(c, testingPublicKeys)

	bad := keys[1]
	bad.FingerprintHash = keymanager.FingerprintHashAlgorithm("unknown")

	err := state.AddPublicKeysForUser(
		c.Context(), s.modelId, s.userId, []keymanager.PublicKey{keys[0], bad},
	)
	c.Check(err, tc.ErrorIs, keyerrors.InvalidPublicKey)

	data, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.HasLen, 0)
}

// TestEnsurePublicKeyForUserNotFound is asserting that if we attempt to add a
// public key to a model for a user that doesn't exist we get back a
// [accesserrors.UserNotFound] error.
func (s *stateSuite) TestEnsurePublicKeyForUserNotFound(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	badUserId := usertesting.GenUserUUID(c)

	err := state.EnsurePublicKeysForUser(c.Context(), s.modelId, badUserId, keysToAdd)
	c.Check(err, tc.ErrorIs, accesserrors.UserNotFound)
}

// TestEnsurePublicKeyForUserOnNotFoundModel is asserting that if we attempt to
// add a public key for a user on a model that does not exist we get back a
// [modelerrors.NotFound] error.
func (s *stateSuite) TestEnsurePublicKeyForUserOnNotFoundModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	badModelId := tc.Must0(c, model.NewUUID)

	err := state.EnsurePublicKeysForUser(c.Context(), badModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestDeletePublicKeysForNonExistentUser is asserting that if we try and
// delete public keys for a user that doesn't exist we get an
// [accesserrors.UserNotFound] error
func (s *stateSuite) TestDeletePublicKeysForNonExistentUser(c *tc.C) {
	userId := usertesting.GenUserUUID(c)
	state := NewState(s.TxnRunnerFactory())
	err := state.DeletePublicKeysForUser(c.Context(), s.modelId, userId, []string{"comment"})
	c.Check(err, tc.ErrorIs, accesserrors.UserNotFound)
}

// TestDeletePublicKeysForComment is testing that we can remove a users public
// keys via the comment string.
func (s *stateSuite) TestDeletePublicKeysForComment(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForUser(c.Context(), s.modelId, s.userId, []string{
		keysToAdd[0].Comment,
	})
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(testingPublicKeys[1:], tc.DeepEquals, keys)
}

// TestDeletePublicKeysForComment is testing that we can remove a users public
// keys via the fingerprint.
func (s *stateSuite) TestDeletePublicKeysForFingerprint(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForUser(c.Context(), s.modelId, s.userId, []string{
		keysToAdd[0].Fingerprint,
	})
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(testingPublicKeys[1:], tc.DeepEquals, keys)
}

// TestDeletePublicKeysForComment is testing that we can remove a users public
// keys via the keys data.
func (s *stateSuite) TestDeletePublicKeysForKeyData(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForUser(c.Context(), s.modelId, s.userId, []string{
		keysToAdd[0].Key,
	})
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(testingPublicKeys[1:], tc.DeepEquals, keys)
}

// TestDeletePublicKeysForCombination is asserting that we can remove a users
// public keys via a combination of fingerprint and comment.
func (s *stateSuite) TestDeletePublicKeysForCombination(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForUser(c.Context(), s.modelId, s.userId, []string{
		keysToAdd[0].Comment,
		keysToAdd[1].Fingerprint,
	})
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(testingPublicKeys[2:], tc.DeepEquals, keys)
}

// TestDeleteSamePublicKeyByTwoMethods is here to assert that if we call one
// delete operation with both a fingerprint and a comment for the same key only
// that key is removed and no other keys are removed and no other errors happen.
func (s *stateSuite) TestDeleteSamePublicKeyByTwoMethods(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForUser(c.Context(), s.modelId, s.userId, []string{
		keysToAdd[0].Comment,
		keysToAdd[0].Fingerprint,
	})
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(testingPublicKeys[1:], tc.DeepEquals, keys)
}

// TestDeletePublicKeysForUserDeletesUnusedKeys asserts that deleting a user's
// public keys from a model also deletes the user's key records that no model
// uses any more, and keeps the records that a model still uses.
func (s *stateSuite) TestDeletePublicKeysForUserDeletesUnusedKeys(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// All of the keys are on the first model and only the first key is also
	// on a second model.
	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Assert(err, tc.ErrorIsNil)

	secondModelId := statemodeltesting.CreateTestModel(c, s.TxnRunnerFactory(), "second-model")
	err = state.AddPublicKeysForUser(c.Context(), secondModelId, s.userId, keysToAdd[:1])
	c.Assert(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForUser(c.Context(), s.modelId, s.userId, []string{
		keysToAdd[0].Fingerprint,
		keysToAdd[1].Fingerprint,
	})
	c.Assert(err, tc.ErrorIsNil)

	// The second key is no longer used by any model so it is deleted. The
	// first key is still used by the second model and the third key is still
	// used by the first model, so both remain.
	c.Check(s.getUserPublicKeyFingerprints(c), tc.SameContents, []string{
		keysToAdd[0].Fingerprint,
		keysToAdd[2].Fingerprint,
	})
	keys, err := state.GetPublicKeysDataForUser(c.Context(), secondModelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(keys, tc.DeepEquals, []string{keysToAdd[0].Key})
	keys, err = state.GetPublicKeysDataForUser(c.Context(), s.modelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(keys, tc.DeepEquals, []string{keysToAdd[2].Key})

	// Removing the first key from the last model that uses it deletes it too.
	err = state.DeletePublicKeysForUser(c.Context(), secondModelId, s.userId, []string{
		keysToAdd[0].Fingerprint,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.getUserPublicKeyFingerprints(c), tc.DeepEquals, []string{
		keysToAdd[2].Fingerprint,
	})
}

// getUserPublicKeyFingerprints returns the fingerprints of the test user's
// stored public keys, whether or not any model uses them.
func (s *stateSuite) getUserPublicKeyFingerprints(c *tc.C) []string {
	var fingerprints []string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		fingerprints = nil
		rows, err := tx.QueryContext(ctx, `
SELECT fingerprint
FROM   user_public_ssh_key
WHERE  user_uuid = $1
`, s.userId)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		for rows.Next() {
			var fingerprint string
			if err := rows.Scan(&fingerprint); err != nil {
				return err
			}
			fingerprints = append(fingerprints, fingerprint)
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	return fingerprints
}

// TestDeletePublicKeysForNonExistentModel is asserting the if we try and delete
// user keys off of a model that doesn't exist we get back a
// [modelerrors.NotFound] error.
func (s *stateSuite) TestDeletePublicKeysForNonExistentModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	badModelId := tc.Must0(c, model.NewUUID)

	err := state.DeletePublicKeysForUser(c.Context(), badModelId, s.userId, []string{
		keysToAdd[0].Comment,
		keysToAdd[0].Fingerprint,
	})
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *stateSuite) TestDeletePublicKeysForModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForModel(c.Context(), s.modelId)
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetAllUsersPublicKeys(c.Context(), s.modelId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(keys), tc.Equals, 0)
}

func (s *stateSuite) TestDeletePublicKeysForModelNonExistentModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())

	badModelId := tc.Must0(c, model.NewUUID)

	err := state.DeletePublicKeysForModel(c.Context(), badModelId)
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *stateSuite) TestDeletePublicKeysForModelNoKeys(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())

	err := state.DeletePublicKeysForModel(c.Context(), s.modelId)
	c.Check(err, tc.ErrorIsNil)
}

func (s *stateSuite) TestDeletePublicKeysForModelKeepsOtherModels(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(c.Context(), s.modelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Create a second model to add keys onto
	secondModelId := statemodeltesting.CreateTestModel(c, s.TxnRunnerFactory(), "second-model")

	err = state.AddPublicKeysForUser(c.Context(), secondModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	err = state.DeletePublicKeysForModel(c.Context(), s.modelId)
	c.Assert(err, tc.ErrorIsNil)

	keys, err := state.GetAllUsersPublicKeys(c.Context(), secondModelId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(keys), tc.Equals, 1)
	c.Check(keys[s.userName], tc.DeepEquals, testingPublicKeys)
}

// TestGetAllUsersPublicKeys is responsible for testing the happy path of
// getting all user keys in the model.
func (s *stateSuite) TestGetAllUsersPublicKeys(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	err := state.AddPublicKeysForUser(
		c.Context(),
		s.modelId,
		s.userId,
		keysToAdd,
	)
	c.Assert(err, tc.ErrorIsNil)

	secondUserId := usertesting.GenUserUUID(c)
	secondUserName := usertesting.GenNewName(c, "tlm")
	userSt := accessstate.NewUserState(s.TxnRunnerFactory(), clock.WallClock)
	err = userSt.AddUser(
		c.Context(),
		secondUserId,
		secondUserName,
		"tlm",
		false,
		s.userId,
	)
	c.Assert(err, tc.ErrorIsNil)

	err = state.AddPublicKeysForUser(
		c.Context(),
		s.modelId,
		secondUserId,
		keysToAdd,
	)
	c.Assert(err, tc.ErrorIsNil)

	allKeys, err := state.GetAllUsersPublicKeys(c.Context(), s.modelId)
	c.Check(err, tc.ErrorIsNil)

	for k := range allKeys {
		slices.Sort(allKeys[k])
	}
	expected := []string{
		"ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBG00bYFLb/sxPcmVRMg8NXZK/ldefElAkC9wD41vABdHZiSRvp+2y9BMNVYzE/FnzKObHtSvGRX65YQgRn7k5p0= juju1@example.com",
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIN8h8XBpjS9aBUG5cdoSWubs7wT2Lc/BEZIUQCqoaOZR juju2@example.com",
		"ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQDvplNOK3UBpULZKvZf/I5JHci/DufpSxj8yR4yKE2grescJxu6754jPT3xztSeLGD31/oJApJZGkMUAMRenvDqIaq+taRfOUo/l19AlGZc+Edv4bTlJzZ1Lzwex1vvL1doaLb/f76IIUHClGUgIXRceQH1ovHiIWj6nGltuLanG8YTWxlzzK33yhitmZt142DmpX1VUVF5c/Hct6Rav5lKmwej1TDed1KmHzXVoTHEsmWhKsOK27ue5yTuq0GX6LrAYDucF+2MqZCsuddXsPAW1tj5GNZSR7RrKW5q1CI0G7k9gSomuCsRMlCJ3BqID/vUSs/0qOWg4he0HUsYKQSrXIhckuZu+jYP8B80MoXT50ftRidoG/zh/PugBdXTk46FloVClQopG5A2fbqrphADcUUbRUxZ2lWQN+OVHKfEsfV2b8L2aSqZUGlryfW1cirB5JCTDvtv7rUy9/ny9iKA+8tAyKSDF0I901RDDqKc9dSkrHCg2bLnJZDoiRoWczE= juju3@example.com",
	}
	slices.Sort(expected)

	c.Check(allKeys, tc.DeepEquals, map[user.Name][]string{
		s.userName:     expected,
		secondUserName: expected,
	})
}

// TestGetAllUserPublicKeysEmpty is asserting that if there exists no public
// keys for any user in the model and we call [State.GetAllUsersPublicKeys] we
// get back an empty map and no errors.
func (s *stateSuite) TestGetAllUserPublicKeysEmpty(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	allKeys, err := state.GetAllUsersPublicKeys(c.Context(), s.modelId)
	c.Check(err, tc.ErrorIsNil)
	c.Check(len(allKeys), tc.Equals, 0)
}

// TestGetAllUserPublicKeysModelNotFound is asserting that is we ask for all the
// user public keys on a model that does not exist we get back a
// [modelerrors.NotFound] error.
func (s *stateSuite) TestGetAllUserPublicKeysModelNotFound(c *tc.C) {
	badModelUUID := tc.Must0(c, model.NewUUID)
	_, err := NewState(s.TxnRunnerFactory()).GetAllUsersPublicKeys(
		c.Context(),
		badModelUUID,
	)
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestAddPublicKeysForUserOnNonActivatedModel is asserting that we can add
// public keys for a user on a model that has not been activated yet. This is
// important for the model creation process where keys need to be added before
// the model is fully activated, this is the case in migrations.
func (s *stateSuite) TestAddPublicKeysForUserOnNonActivatedModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// Create a non-activated model using the testing helper
	nonActivatedModelId := statemodeltesting.CreateTestModelWithoutActivation(
		c, s.TxnRunnerFactory(), "non-activated-model",
	)

	// Should be able to add keys to a non-activated model
	err := state.AddPublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Verify the keys were added
	keys, err := state.GetPublicKeysDataForUser(c.Context(), nonActivatedModelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)
}

// TestEnsurePublicKeysForUserOnNonActivatedModel is asserting that we can
// ensure public keys for a user on a model that has not been activated yet.
func (s *stateSuite) TestEnsurePublicKeysForUserOnNonActivatedModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// Create a non-activated model using the testing helper
	nonActivatedModelId := statemodeltesting.CreateTestModelWithoutActivation(
		c, s.TxnRunnerFactory(), "non-activated-ensure-model",
	)

	// Should be able to ensure keys on a non-activated model
	err := state.EnsurePublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Verify the keys were added
	keys, err := state.GetPublicKeysDataForUser(c.Context(), nonActivatedModelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)

	// Run again to verify idempotency
	err = state.EnsurePublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)
}

// TestGetPublicKeysForUserOnNonActivatedModel is asserting that we can get
// public keys for a user on a model that has not been activated yet.
func (s *stateSuite) TestGetPublicKeysForUserOnNonActivatedModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// Create a non-activated model
	nonActivatedModelId := statemodeltesting.CreateTestModelWithoutActivation(
		c, s.TxnRunnerFactory(), "non-activated-get-model",
	)

	// Add keys
	err := state.AddPublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Should be able to get keys from a non-activated model
	keys, err := state.GetPublicKeysForUser(c.Context(), nonActivatedModelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(keys), tc.Equals, len(testingPublicKeys))
}

// TestGetPublicKeysDataForUserOnNonActivatedModel is asserting that we can get
// public keys data for a user on a model that has not been activated yet.
func (s *stateSuite) TestGetPublicKeysDataForUserOnNonActivatedModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// Create a non-activated model
	nonActivatedModelId := statemodeltesting.CreateTestModelWithoutActivation(
		c, s.TxnRunnerFactory(), "non-activated-getdata-model",
	)

	// Add keys
	err := state.AddPublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Should be able to get keys data from a non-activated model
	keys, err := state.GetPublicKeysDataForUser(c.Context(), nonActivatedModelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(keys, tc.DeepEquals, testingPublicKeys)
}

// TestDeletePublicKeysForUserOnNonActivatedModel is asserting that we can
// delete public keys for a user on a model that has not been activated yet.
func (s *stateSuite) TestDeletePublicKeysForUserOnNonActivatedModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// Create a non-activated model
	nonActivatedModelId := statemodeltesting.CreateTestModelWithoutActivation(
		c, s.TxnRunnerFactory(), "non-activated-delete-model",
	)

	// Add keys
	err := state.AddPublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Should be able to delete keys from a non-activated model
	err = state.DeletePublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, []string{
		keysToAdd[0].Comment,
	})
	c.Assert(err, tc.ErrorIsNil)

	// Verify the key was deleted
	keys, err := state.GetPublicKeysDataForUser(c.Context(), nonActivatedModelId, s.userId)
	c.Assert(err, tc.ErrorIsNil)
	slices.Sort(keys)
	slices.Sort(testingPublicKeys)
	c.Check(testingPublicKeys[1:], tc.DeepEquals, keys)
}

// TestGetAllUsersPublicKeysOnNonActivatedModel is asserting that we can get
// all users' public keys on a model that has not been activated yet.
func (s *stateSuite) TestGetAllUsersPublicKeysOnNonActivatedModel(c *tc.C) {
	state := NewState(s.TxnRunnerFactory())
	keysToAdd := generatePublicKeys(c, testingPublicKeys)

	// Create a non-activated model
	nonActivatedModelId := statemodeltesting.CreateTestModelWithoutActivation(
		c, s.TxnRunnerFactory(), "non-activated-getall-model",
	)

	// Add keys
	err := state.AddPublicKeysForUser(c.Context(), nonActivatedModelId, s.userId, keysToAdd)
	c.Check(err, tc.ErrorIsNil)

	// Should be able to get all keys from a non-activated model
	allKeys, err := state.GetAllUsersPublicKeys(c.Context(), nonActivatedModelId)
	c.Check(err, tc.ErrorIsNil)
	c.Check(len(allKeys), tc.Equals, 1)
	c.Check(allKeys[s.userName], tc.HasLen, len(testingPublicKeys))
}
