// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/juju/tc"

	coresecrets "github.com/juju/juju/core/secrets"
	domainsecret "github.com/juju/juju/domain/secret"
	"github.com/juju/juju/internal/uuid"
)

// The tests in this file check that, for a secret with several revisions,
// every reported value comes from the latest revision. The revisions are
// stored out of order, so that the latest is neither the first nor the last
// row.

type latestRevisionFixture struct {
	appURI, unitURI *coresecrets.URI
	// expire holds the expiry of each revision, keyed by revision number.
	expire map[int]time.Time
}

// setupLatestRevision creates a secret owned by the mysql application and one
// owned by the mysql/0 unit. Both have revisions stored in the order 1, 3, 2.
// Revisions listed in withoutExpiry have no expire time.
func (s *stateSuite) setupLatestRevision(c *tc.C, withoutExpiry ...int) latestRevisionFixture {
	s.setupUnits(c, "mysql")

	now := time.Now().UTC().Truncate(time.Second)
	// Give the unit's secret the lower ID, so that ID order differs from
	// listing the application's secrets first.
	unitURI, appURI := coresecrets.NewURI(), coresecrets.NewURI()
	if unitURI.ID > appURI.ID {
		unitURI, appURI = appURI, unitURI
	}
	f := latestRevisionFixture{
		appURI:  appURI,
		unitURI: unitURI,
		expire:  make(map[int]time.Time),
	}
	// The expiry falls as the revision rises, so that the latest revision
	// does not also have the latest expiry.
	for rev := 1; rev <= 3; rev++ {
		if !slices.Contains(withoutExpiry, rev) {
			f.expire[rev] = now.Add(time.Duration(10-rev) * time.Hour)
		}
	}

	params := func(label string) domainsecret.UpsertSecretParams {
		return domainsecret.UpsertSecretParams{
			Label:          new(label),
			Data:           coresecrets.SecretData{"foo": "bar"},
			RotatePolicy:   new(domainsecret.RotateDaily),
			NextRotateTime: new(now.Add(time.Hour)),
			RevisionUUID:   new(uuid.MustNewUUID().String()),
		}
	}
	err := s.createCharmApplicationSecret(c, 1, f.appURI, "mysql", params("app label"))
	c.Assert(err, tc.ErrorIsNil)
	err = s.createCharmUnitSecret(c, 1, f.unitURI, "mysql/0", params("unit label"))
	c.Assert(err, tc.ErrorIsNil)

	for _, uri := range []*coresecrets.URI{f.appURI, f.unitURI} {
		s.addRevision(c, uri, 3)
		s.addRevision(c, uri, 2)
		for rev, expire := range f.expire {
			s.addRevisionExpiry(c, getRevUUID(c, s.DB(), uri, rev), expire)
		}
	}
	return f
}

func (s *stateSuite) addRevision(c *tc.C, uri *coresecrets.URI, rev int) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO secret_revision (uuid, secret_id, revision, create_time, update_time)
VALUES (?, ?, ?, DATETIME('now'), DATETIME('now'))
`, uuid.MustNewUUID().String(), uri.ID, rev)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) addRevisionExpiry(c *tc.C, revUUID string, expire time.Time) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO secret_revision_expire (revision_uuid, expire_time)
VALUES (?, ?)
`, revUUID, expire)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) TestGetRotationExpiryInfoLatestRevision(c *tc.C) {
	f := s.setupLatestRevision(c)

	for _, uri := range []*coresecrets.URI{f.appURI, f.unitURI} {
		result, err := s.state.GetRotationExpiryInfo(c.Context(), uri)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(result.LatestRevision, tc.Equals, 3)
		c.Check(result.RotatePolicy, tc.Equals, coresecrets.RotateDaily)
		c.Check(result.LatestExpireTime, tc.DeepEquals, new(f.expire[3]))
	}
}

// An expiry on an older revision must not be reported as the expiry of the
// latest revision.
func (s *stateSuite) TestGetRotationExpiryInfoLatestRevisionWithoutExpiry(c *tc.C) {
	f := s.setupLatestRevision(c, 3)

	result, err := s.state.GetRotationExpiryInfo(c.Context(), f.appURI)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result.LatestRevision, tc.Equals, 3)
	c.Check(result.LatestExpireTime, tc.IsNil)
}

// An update without new content changes the latest revision in place.
func (s *stateSuite) TestUpdateSecretExpiryLatestRevision(c *tc.C) {
	f := s.setupLatestRevision(c, 1, 2, 3)

	expire := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	for _, uri := range []*coresecrets.URI{f.appURI, f.unitURI} {
		err := s.state.UpdateSecret(c.Context(), uri, domainsecret.UpsertSecretParams{
			ExpireTime: &expire,
		})
		c.Assert(err, tc.ErrorIsNil)

		_, revisions, err := s.state.GetSecretByURI(c.Context(), *uri, nil)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(revisions, tc.HasLen, 3)
		c.Check(revisions[0].ExpireTime, tc.IsNil)
		c.Check(revisions[1].ExpireTime, tc.IsNil)
		c.Check(revisions[2].ExpireTime, tc.DeepEquals, &expire)
	}
}

func (s *stateSuite) TestSecretMetadataLatestRevision(c *tc.C) {
	f := s.setupLatestRevision(c)
	ctx := c.Context()

	type summary struct {
		id, label string
		owner     coresecrets.Owner
		policy    coresecrets.RotatePolicy
		revision  int
		expire    time.Time
	}
	summarise := func(md *coresecrets.SecretMetadata) summary {
		c.Assert(md.LatestExpireTime, tc.NotNil)
		return summary{
			id:       md.URI.ID,
			label:    md.Label,
			owner:    md.Owner,
			policy:   md.RotatePolicy,
			revision: md.LatestRevision,
			expire:   *md.LatestExpireTime,
		}
	}
	wantApp := summary{
		id:       f.appURI.ID,
		label:    "app label",
		owner:    coresecrets.Owner{Kind: coresecrets.ApplicationOwner, ID: "mysql"},
		policy:   coresecrets.RotateDaily,
		revision: 3,
		expire:   f.expire[3],
	}
	wantUnit := summary{
		id:       f.unitURI.ID,
		label:    "unit label",
		owner:    coresecrets.Owner{Kind: coresecrets.UnitOwner, ID: "mysql/0"},
		policy:   coresecrets.RotateDaily,
		revision: 3,
		expire:   f.expire[3],
	}
	// Secrets are listed by ID.
	wantBoth := []summary{wantApp, wantUnit}
	slices.SortFunc(wantBoth, func(a, b summary) int {
		return strings.Compare(a.id, b.id)
	})

	checkList := func(
		mds []*coresecrets.SecretMetadata,
		revs [][]*coresecrets.SecretRevisionMetadata,
		err error,
		want ...summary,
	) {
		c.Assert(err, tc.ErrorIsNil)
		var got []summary
		for _, md := range mds {
			got = append(got, summarise(md))
		}
		c.Check(got, tc.DeepEquals, want)
		// The revisions of each secret are listed in order.
		c.Assert(revs, tc.HasLen, len(want))
		for _, secretRevs := range revs {
			var numbers []int
			for _, rev := range secretRevs {
				numbers = append(numbers, rev.Revision)
			}
			c.Check(numbers, tc.DeepEquals, []int{1, 2, 3})
		}
	}

	md, err := s.state.GetSecret(ctx, f.appURI)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(summarise(md), tc.Equals, wantApp)
	md, err = s.state.GetSecret(ctx, f.unitURI)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(summarise(md), tc.Equals, wantUnit)

	mds, revs, err := s.state.ListSecretsByLabels(ctx, domainsecret.Labels{"app label"}, nil)
	checkList(mds, revs, err, wantApp)
	mds, revs, err = s.state.ListAllSecrets(ctx)
	checkList(mds, revs, err, wantBoth...)

	apps := domainsecret.ApplicationOwners{"mysql"}
	units := domainsecret.UnitOwners{"mysql/0"}
	mds, revs, err = s.state.ListCharmSecrets(ctx, apps, nil)
	checkList(mds, revs, err, wantApp)
	mds, revs, err = s.state.ListCharmSecrets(ctx, nil, units)
	checkList(mds, revs, err, wantUnit)
	mds, revs, err = s.state.ListCharmSecrets(ctx, apps, units)
	checkList(mds, revs, err, wantBoth...)
}

// The expiry watcher reports the latest revision that has an expiry, among the
// requested revisions if there are any.
func (s *stateSuite) TestGetSecretsRevisionExpiryChangesLatestRevision(c *tc.C) {
	f := s.setupLatestRevision(c, 3)
	ctx := c.Context()
	apps := domainsecret.ApplicationOwners{"mysql"}
	units := domainsecret.UnitOwners{"mysql/0"}

	revUUID := func(uri *coresecrets.URI, rev int) string {
		return getRevUUID(c, s.DB(), uri, rev)
	}
	info := func(uri *coresecrets.URI, rev int) domainsecret.ExpiryInfo {
		return domainsecret.ExpiryInfo{
			URI:             uri,
			Revision:        rev,
			RevisionUUID:    revUUID(uri, rev),
			NextTriggerTime: f.expire[rev],
		}
	}
	appRev1, appRev2, appRev3 := revUUID(f.appURI, 1), revUUID(f.appURI, 2), revUUID(f.appURI, 3)

	for _, t := range []struct {
		about     string
		apps      domainsecret.ApplicationOwners
		units     domainsecret.UnitOwners
		revisions []string
		want      []domainsecret.ExpiryInfo
	}{{
		about: "both owners, all revisions",
		apps:  apps,
		units: units,
		want:  []domainsecret.ExpiryInfo{info(f.appURI, 2), info(f.unitURI, 2)},
	}, {
		about: "unit owner, all revisions",
		units: units,
		want:  []domainsecret.ExpiryInfo{info(f.unitURI, 2)},
	}, {
		about:     "an older revision only",
		apps:      apps,
		revisions: []string{appRev1},
		want:      []domainsecret.ExpiryInfo{info(f.appURI, 1)},
	}, {
		about:     "several revisions",
		apps:      apps,
		revisions: []string{appRev1, appRev2},
		want:      []domainsecret.ExpiryInfo{info(f.appURI, 2)},
	}, {
		about:     "the later requested revision has no expiry",
		apps:      apps,
		revisions: []string{appRev1, appRev3},
		want:      []domainsecret.ExpiryInfo{info(f.appURI, 1)},
	}, {
		about:     "no requested revision has an expiry",
		apps:      apps,
		revisions: []string{appRev3},
	}, {
		about:     "both owners, several revisions",
		apps:      apps,
		units:     units,
		revisions: []string{appRev1, appRev2, revUUID(f.unitURI, 1)},
		want:      []domainsecret.ExpiryInfo{info(f.appURI, 2), info(f.unitURI, 1)},
	}, {
		about:     "requested revision without an owner",
		revisions: []string{appRev2},
	}, {
		about:     "requested revision of another owner",
		units:     units,
		revisions: []string{appRev2},
	}} {
		c.Logf("test: %s", t.about)
		result, err := s.state.GetSecretsRevisionExpiryChanges(ctx, t.apps, t.units, t.revisions...)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(result, tc.SameContents, t.want)
	}
}
