// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package macaroon_test

import (
	"testing"
	"time"

	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery/checkers"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery/dbrootkeystore"
	"github.com/juju/tc"
	"gopkg.in/macaroon.v2"

	apimacaroon "github.com/juju/juju/api/macaroon"
	domainmacaroon "github.com/juju/juju/domain/macaroon"
	macaroonservice "github.com/juju/juju/domain/macaroon/service"
	macaroonstate "github.com/juju/juju/domain/macaroon/state"
	domaintesting "github.com/juju/juju/internal/changestream/testing"
)

type storeSuite struct {
	domaintesting.ControllerSuite

	macaroonService *macaroonservice.Service
	clock           domainmacaroon.Clock
	now             time.Time
}

func TestStoreSuite(t *testing.T) {
	tc.Run(t, &storeSuite{})
}

var moment = time.Now()

func (s *storeSuite) SetUpTest(c *tc.C) {
	s.ControllerSuite.SetUpTest(c)
	s.now = moment
	s.clock = clockVal(&s.now)
	s.macaroonService = macaroonservice.NewService(
		rootKeyState{State: macaroonstate.NewState(s.TxnRunnerFactory())},
		s.clock,
	)
}

var policyMinute = dbrootkeystore.Policy{
	ExpiryDuration:   time.Minute,
	GenerateInterval: time.Minute,
}

func (s *storeSuite) TestNewRootKeyStore(c *tc.C) {
	expireableStorage := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), policyMinute, s.clock)

	key1, id, err := expireableStorage.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	key2, err := expireableStorage.Get(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(key1, tc.DeepEquals, key2)
}

func (s *storeSuite) TestExpiredRootKeyRemovedGet(c *tc.C) {
	err := s.macaroonService.GetUserRootKeyBacking().InsertKeyContext(c.Context(), dbrootkeystore.RootKey{
		Id:      []byte("id"),
		Created: s.now,
		Expires: s.now.Add(-time.Second),
		RootKey: []byte("key"),
	})
	c.Assert(err, tc.ErrorIsNil)

	expireableStorage := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), policyMinute, s.clock)
	_, err = expireableStorage.Get(c.Context(), []byte("id"))
	c.Assert(err, tc.ErrorIs, bakery.ErrNotFound)

	_, err = s.macaroonService.GetUserRootKeyBacking().GetKeyContext(c.Context(), []byte("id"))
	c.Assert(err, tc.ErrorIs, bakery.ErrNotFound)
}

func (s *storeSuite) TestExpiredRootKeyRemovedRootKey(c *tc.C) {
	err := s.macaroonService.GetUserRootKeyBacking().InsertKeyContext(c.Context(), dbrootkeystore.RootKey{
		Id:      []byte("id"),
		Created: s.now,
		Expires: s.now.Add(-time.Second),
		RootKey: []byte("key"),
	})
	c.Assert(err, tc.ErrorIsNil)

	expireableStorage := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), policyMinute, s.clock)
	_, _, err = expireableStorage.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.macaroonService.GetUserRootKeyBacking().GetKeyContext(c.Context(), []byte("id"))
	c.Assert(err, tc.ErrorIs, bakery.ErrNotFound)
}

func (s *storeSuite) TestCheckNewMacaroon(c *tc.C) {
	expireableStorage := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), policyMinute, s.clock)

	b := bakery.New(bakery.BakeryParams{
		RootKeyStore: expireableStorage,
	})

	cav := []checkers.Caveat{{Condition: "something"}}
	mac, err := b.Oven.NewMacaroon(c.Context(), bakery.LatestVersion, cav, bakery.NoOp)
	c.Assert(err, tc.ErrorIsNil)

	op, conditions, err := b.Oven.VerifyMacaroon(c.Context(), macaroon.Slice{mac.M()})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(op, tc.DeepEquals, []bakery.Op{bakery.NoOp})
	c.Assert(conditions, tc.DeepEquals, []string{"something"})
}

func (s *storeSuite) TestExpiryTime(c *tc.C) {
	expireableStorage := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), dbrootkeystore.Policy{
		ExpiryDuration: 5 * time.Millisecond,
	}, s.clock)

	b := bakery.New(bakery.BakeryParams{
		RootKeyStore: expireableStorage,
	})

	mac, err := b.Oven.NewMacaroon(c.Context(), bakery.LatestVersion, nil, bakery.NoOp)
	c.Assert(err, tc.ErrorIsNil)

	for range 15 {
		_, _, err = b.Oven.VerifyMacaroon(c.Context(), macaroon.Slice{mac.M()})
		if err == nil {
			s.now = s.now.Add(500 * time.Millisecond)
			continue
		}
		c.Assert(err, tc.ErrorMatches, "verification failed: macaroon not found in storage")
		return
	}
	c.Fatal("timed out waiting for storage expiry")
}

var isValidWithPolicyTests = []struct {
	about  string
	policy dbrootkeystore.Policy
	now    time.Time
	key    dbrootkeystore.RootKey
	expect bool
}{{
	about: "success",
	policy: dbrootkeystore.Policy{
		GenerateInterval: 3 * time.Minute,
		ExpiryDuration:   3 * time.Minute,
	},
	now: moment.Add(20 * time.Minute),
	key: dbrootkeystore.RootKey{
		Created: moment.Add(19 * time.Minute),
		Expires: moment.Add(25 * time.Minute),
		Id:      []byte("id"),
		RootKey: []byte("key"),
	},
	expect: true,
}, {
	about: "empty root key",
	policy: dbrootkeystore.Policy{
		GenerateInterval: 3 * time.Minute,
		ExpiryDuration:   3 * time.Minute,
	},
	now:    moment.Add(20 * time.Minute),
	key:    dbrootkeystore.RootKey{},
	expect: false,
}, {
	about: "created too early",
	policy: dbrootkeystore.Policy{
		GenerateInterval: 3 * time.Minute,
		ExpiryDuration:   3 * time.Minute,
	},
	now: moment.Add(20 * time.Minute),
	key: dbrootkeystore.RootKey{
		Created: moment.Add(17*time.Minute - time.Millisecond),
		Expires: moment.Add(24 * time.Minute),
		Id:      []byte("id"),
		RootKey: []byte("key"),
	},
	expect: false,
}, {
	about: "expires too early",
	policy: dbrootkeystore.Policy{
		GenerateInterval: 3 * time.Minute,
		ExpiryDuration:   3 * time.Minute,
	},
	now: moment.Add(20 * time.Minute),
	key: dbrootkeystore.RootKey{
		Created: moment.Add(19 * time.Minute),
		Expires: moment.Add(21 * time.Minute),
		Id:      []byte("id"),
		RootKey: []byte("key"),
	},
	expect: false,
}, {
	about: "expires too late",
	policy: dbrootkeystore.Policy{
		GenerateInterval: 3 * time.Minute,
		ExpiryDuration:   3 * time.Minute,
	},
	now: moment.Add(20 * time.Minute),
	key: dbrootkeystore.RootKey{
		Created: moment.Add(19 * time.Minute),
		Expires: moment.Add(26*time.Minute + time.Millisecond),
		Id:      []byte("id"),
		RootKey: []byte("key"),
	},
	expect: false,
}}

func (s *storeSuite) TestIsValidWithPolicy(c *tc.C) {
	for i, test := range isValidWithPolicyTests {
		c.Logf("test %d: %v", i, test.about)
		c.Check(test.key.IsValidWithPolicy(test.policy, test.now), tc.Equals, test.expect)
	}
}

func (s *storeSuite) TestRootKeyUsesKeysValidWithPolicy0(c *tc.C) {
	s.testRootKeyUsesKeysValidWithPolicy(c, 0)
}

func (s *storeSuite) TestRootKeyUsesKeysValidWithPolicy1(c *tc.C) {
	s.testRootKeyUsesKeysValidWithPolicy(c, 1)
}

func (s *storeSuite) TestRootKeyUsesKeysValidWithPolicy2(c *tc.C) {
	s.testRootKeyUsesKeysValidWithPolicy(c, 2)
}

func (s *storeSuite) TestRootKeyUsesKeysValidWithPolicy3(c *tc.C) {
	s.testRootKeyUsesKeysValidWithPolicy(c, 3)
}

func (s *storeSuite) TestRootKeyUsesKeysValidWithPolicy4(c *tc.C) {
	s.testRootKeyUsesKeysValidWithPolicy(c, 4)
}

func (s *storeSuite) testRootKeyUsesKeysValidWithPolicy(c *tc.C, i int) {
	// We re-use the TestIsValidWithPolicy tests so that we
	// know that the mongo logic uses the same behaviour.
	test := isValidWithPolicyTests[i]

	if test.key.RootKey == nil {
		// We don't store empty root keys in the database.
		c.Skip("skipping test with empty root key")
	}

	s.now = test.now
	// Prime the collection with the root key document.
	err := s.macaroonService.GetUserRootKeyBacking().InsertKeyContext(c.Context(), test.key)
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(test.about))

	store := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), test.policy, s.clock)
	key, id, err := store.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(test.about))
	if test.expect {
		c.Assert(string(id), tc.Equals, "id", tc.Commentf(test.about))
		c.Assert(string(key), tc.Equals, "key", tc.Commentf(test.about))
	} else {
		// If it didn't match then RootKey will have
		// generated a new key.
		c.Assert(key, tc.HasLen, 24, tc.Commentf(test.about))
		c.Assert(id, tc.HasLen, 32, tc.Commentf(test.about))
	}
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(test.about))
}

func (s *storeSuite) TestRootKey(c *tc.C) {
	policy := dbrootkeystore.Policy{
		ExpiryDuration: 5 * time.Minute,
	}
	store := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), policy, s.clock)
	key, id, err := store.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(key, tc.HasLen, 24)
	c.Assert(id, tc.HasLen, 32)

	// If we get a key within the generate interval, we should
	// get the same one.
	s.now = moment.Add(time.Minute)
	key1, id1, err := store.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(key1, tc.DeepEquals, key)
	c.Assert(id1, tc.DeepEquals, id)

	// A different store instance should get the same root key.
	store1 := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), policy, s.clock)
	key1, id1, err = store1.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(key1, tc.DeepEquals, key)
	c.Assert(id1, tc.DeepEquals, id)

	// After the generation interval has passed, we should generate a new key.
	s.now = moment.Add(5*time.Minute + time.Second)
	key1, id1, err = store.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(key, tc.HasLen, 24)
	c.Assert(id, tc.HasLen, 32)
	c.Assert(key1, tc.Not(tc.DeepEquals), key)
	c.Assert(id1, tc.Not(tc.DeepEquals), id)

	// The other store should pick it up too.
	key2, id2, err := store1.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(key2, tc.DeepEquals, key1)
	c.Assert(id2, tc.DeepEquals, id1)
}

func (s *storeSuite) TestPreferredRootKeyFromDatabaseLatest(c *tc.C) {
	keys := []dbrootkeystore.RootKey{{
		Created: moment.Add(4 * time.Minute),
		Expires: moment.Add(15 * time.Minute),
		Id:      []byte("id0"),
		RootKey: []byte("key0"),
	}, {
		Created: moment.Add(5*time.Minute + 30*time.Second),
		Expires: moment.Add(16 * time.Minute),
		Id:      []byte("id1"),
		RootKey: []byte("key1"),
	}, {
		Created: moment.Add(5 * time.Minute),
		Expires: moment.Add(16 * time.Minute),
		Id:      []byte("id2"),
		RootKey: []byte("key2"),
	}}

	for _, key := range keys {
		err := s.macaroonService.GetUserRootKeyBacking().InsertKeyContext(c.Context(), key)
		c.Assert(err, tc.ErrorIsNil)
	}

	store := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), dbrootkeystore.Policy{
		ExpiryDuration: 7 * time.Minute,
	}, s.clock)
	s.now = moment.Add(5 * time.Minute)
	_, id, err := store.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(id, tc.DeepEquals, []byte("id1"))
}

func (s *storeSuite) TestPreferredRootKeyFromDatabaseExclude(c *tc.C) {
	keys := []dbrootkeystore.RootKey{{
		Created: moment.Add(4 * time.Minute),
		Expires: moment.Add(15 * time.Minute),
		Id:      []byte("id0"),
		RootKey: []byte("key0"),
	}, {
		Created: moment.Add(5 * time.Minute),
		Expires: moment.Add(16*time.Minute + 30*time.Second),
		Id:      []byte("id1"),
		RootKey: []byte("key1"),
	}, {
		Created: moment.Add(6 * time.Minute),
		Expires: moment.Add(time.Hour),
		Id:      []byte("id2"),
		RootKey: []byte("key2"),
	}}

	for _, key := range keys {
		err := s.macaroonService.GetUserRootKeyBacking().InsertKeyContext(c.Context(), key)
		c.Assert(err, tc.ErrorIsNil)
	}

	store := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), dbrootkeystore.Policy{
		ExpiryDuration: 7 * time.Minute,
	}, s.clock)
	s.now = moment.Add(5 * time.Minute)
	_, id, err := store.RootKey(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(id, tc.DeepEquals, []byte("id1"))
}

func (s *storeSuite) TestGet(c *tc.C) {
	store := apimacaroon.NewRootKeyStore(s.macaroonService.GetUserRootKeyBacking(), dbrootkeystore.Policy{
		ExpiryDuration: 30 * time.Minute,
	}, s.clock)
	type idKey struct {
		id  string
		key []byte
	}
	var keys []idKey
	keyIds := make(map[string]bool)
	for range 20 {
		key, id, err := store.RootKey(c.Context())
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(keyIds[string(id)], tc.Equals, false)
		keys = append(keys, idKey{string(id), key})
		s.now = s.now.Add(time.Minute + time.Second)
	}
	for i, k := range keys {
		key, err := store.Get(c.Context(), []byte(k.id))
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("key %d (%s)", i, k.id))
		c.Assert(key, tc.DeepEquals, k.key, tc.Commentf("key %d (%s)", i, k.id))
	}
}

func clockVal(t *time.Time) dbrootkeystore.Clock {
	return clockFunc(func() time.Time {
		return *t
	})
}

type clockFunc func() time.Time

func (f clockFunc) Now() time.Time {
	return f()
}

type rootKeyState struct {
	*macaroonstate.State
}

func (s rootKeyState) GetCMRRootKeyState() macaroonservice.RootKeyState {
	return s.State.GetCMRRootKeyState()
}

func (s rootKeyState) GetUserRootKeyState() macaroonservice.RootKeyState {
	return s.State.GetUserRootKeyState()
}
