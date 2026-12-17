// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"

	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/errors"
)

// readTxnSuite is a white-box suite for asserting the read-only
// semantics of the transactions opened by ReadTxn.
type readTxnSuite struct {
	schematesting.ModelSuite
}

func TestReadTxnSuite(t *testing.T) {
	tc.Run(t, &readTxnSuite{})
}

// writeMustFail asserts that writes are rejected on the given
// read-only transaction.
func (s *readTxnSuite) writeMustFail(c *tc.C, tx *sqlair.TX) {
	stmt, err := sqlair.Prepare("CREATE TABLE should_not_exist (x)")
	c.Assert(err, tc.ErrorIsNil)
	err = tx.Query(c.Context(), stmt).Run()
	c.Check(err, tc.ErrorMatches, ".*readonly database.*")
}

// TestReadTxnPreventsWrites asserts that writes are rejected inside
// a transaction opened for scriptlet execution.
func (s *readTxnSuite) TestReadTxnPreventsWrites(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	err := st.ReadTxn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		s.writeMustFail(c, tx)
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

// TestReadTxnRestoresWritableConnectionAfterError asserts that the
// connection is writable again after a failed read transaction.
func (s *readTxnSuite) TestReadTxnRestoresWritableConnectionAfterError(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	err := st.ReadTxn(c.Context(), func(context.Context, *sqlair.TX) error {
		return errors.New("scriptlet failure")
	})
	c.Assert(err, tc.ErrorMatches, "scriptlet failure")

	_, err = s.DB().Exec("CREATE TABLE should_exist (x)")
	c.Assert(err, tc.ErrorIsNil)
}

// TestReadTxnRestoresWritableConnectionAfterCancellation asserts
// that cancellation does not leave the connection read-only.
func (s *readTxnSuite) TestReadTxnRestoresWritableConnectionAfterCancellation(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	ctx, cancel := context.WithCancel(c.Context())
	err := st.ReadTxn(ctx, func(context.Context, *sqlair.TX) error {
		cancel()
		return context.Canceled
	})
	c.Assert(err, tc.ErrorIs, context.Canceled)

	_, err = s.DB().Exec("CREATE TABLE should_exist (x)")
	c.Assert(err, tc.ErrorIsNil)
}
