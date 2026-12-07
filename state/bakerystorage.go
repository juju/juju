// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"time"

	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/juju/errors"

	"github.com/juju/juju/mongo"
	"github.com/juju/juju/state/bakerystorage"
)

// NewCMRBakeryStorage returns storage for cross-model relation macaroons.
// It retains the existing collection so previously issued CMR macaroons
// remain valid. ExpireAfter can be used to derive a store with a TTL.
func (st *State) NewCMRBakeryStorage() (bakerystorage.ExpirableStorage, error) {
	return st.newBakeryStorage(bakeryStorageItemsC)
}

// NewUserBakeryStorage returns storage for local and external login macaroons.
// Login keys are kept separate from cross-model relation root keys.
func (st *State) NewUserBakeryStorage() (bakerystorage.ExpirableStorage, error) {
	return st.newBakeryStorage(userBakeryStorageItemsC)
}

func (st *State) newBakeryStorage(collection string) (bakerystorage.ExpirableStorage, error) {
	return bakerystorage.New(bakerystorage.Config{
		GetCollection: func() (mongo.Collection, func(), error) {
			coll, closer, err := st.db().GetCollection(collection)
			if err != nil {
				return nil, nil, errors.Annotate(err, "getting bakery storage collection")
			}
			return coll, closer, nil
		},
		GetStorage: func(rootKeys *bakerystorage.RootKeys, coll mongo.Collection, expireAfter time.Duration) bakery.RootKeyStore {
			return rootKeys.NewStore(coll.Writeable().Underlying(), bakerystorage.Policy{
				ExpiryDuration: expireAfter,
			})
		},
	})
}

// NewBakeryConfig returns a new bakerystorage.BakeryConfig instance.
func (st *State) NewBakeryConfig() bakerystorage.BakeryConfig {
	collectionGetter := func(collection string) (mongo.Collection, func(), error) {
		coll, closer, err := st.db().GetCollection(collection)
		if err != nil {
			return nil, nil, errors.Annotatef(err, "getting bakery config collection %q", collection)
		}
		return coll, closer, nil
	}
	return bakerystorage.NewBakeryConfig(controllersC, collectionGetter)
}
