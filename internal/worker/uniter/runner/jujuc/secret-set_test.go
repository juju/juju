// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package jujuc_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/juju/tc"

	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/worker/uniter/runner/jujuc"
)

type SecretUpdateSuite struct {
	ContextSuite
}

func TestSecretUpdateSuite(t *testing.T) {
	tc.Run(t, &SecretUpdateSuite{})
}

func (s *SecretUpdateSuite) TestOwnerFlagHelp(c *tc.C) {
	hctx, _ := s.ContextSuite.NewHookContext()
	for _, test := range []struct {
		command string
		want    string
	}{
		{command: "secret-add", want: "Selects the secret owner"},
		{command: "secret-set", want: "Ignored"},
	} {
		c.Logf("checking %s", test.command)
		com, err := jujuc.NewCommand(hctx, test.command)
		c.Assert(err, tc.ErrorIsNil)
		ctx := cmdtesting.Context(c)
		code := cmd.Main(jujuc.NewJujucCommandWrappedForTest(com), ctx, []string{"--help"})
		c.Assert(code, tc.Equals, 0)
		c.Check(bufferString(ctx.Stdout), tc.Matches, `(?s).*\n[ \t]*--owner[^\n]*\n[ \t]+`+test.want+`.*`)
	}
}

func (s *SecretUpdateSuite) TestUpdateSecretInvalidArgs(c *tc.C) {
	hctx, _ := s.ContextSuite.NewHookContext()

	for _, t := range []struct {
		args []string
		err  string
	}{
		{
			args: []string{},
			err:  "ERROR missing secret URI",
		}, {
			args: []string{"foo"},
			err:  `ERROR secret URI "foo" not valid`,
		}, {
			args: []string{"secret:9m4e2mr0ui3e8a215n4g", "s3cret"},
			err:  `ERROR key value "s3cret" not valid`,
		}, {
			args: []string{"secret:9m4e2mr0ui3e8a215n4g", "foo=bar", "--rotate", "foo"},
			err:  `ERROR rotate policy "foo" not valid`,
		}, {
			args: []string{"secret:9m4e2mr0ui3e8a215n4g", "foo=bar", "--owner", "foo"},
			err:  `ERROR secret owner "foo" not valid`,
		}, {
			args: []string{"secret:9m4e2mr0ui3e8a215n4g", "foo=bar", "--expire", "-1h"},
			err:  `ERROR negative expire duration "-1h" not valid`,
		}, {
			args: []string{"secret:9m4e2mr0ui3e8a215n4g", "foo=bar", "--expire", "2022-01-01"},
			err:  `ERROR expire time or duration "2022-01-01" not valid`,
		},
	} {
		com, err := jujuc.NewCommand(hctx, "secret-set")
		c.Assert(err, tc.ErrorIsNil)
		ctx := cmdtesting.Context(c)
		code := cmd.Main(jujuc.NewJujucCommandWrappedForTest(com), ctx, t.args)

		c.Assert(code, tc.Equals, 2)
		c.Assert(bufferString(ctx.Stderr), tc.Equals, t.err+"\n")
	}
}

func (s *SecretUpdateSuite) TestUpdateSecret(c *tc.C) {
	hctx, _ := s.ContextSuite.NewHookContext()

	expectedExpiry := time.Now().Add(time.Hour)
	com, err := jujuc.NewCommand(hctx, "secret-set")
	c.Assert(err, tc.ErrorIsNil)
	ctx := cmdtesting.Context(c)
	code := cmd.Main(jujuc.NewJujucCommandWrappedForTest(com), ctx, []string{
		"secret:9m4e2mr0ui3e8a215n4g", "data=secret",
		"--owner", "unit",
		"--rotate", "daily", "--expire", "1h",
		"--description", "sssshhhh",
		"--label", "foobar",
	})

	c.Assert(code, tc.Equals, 0)
	val := coresecrets.NewSecretValue(map[string]string{"data": "c2VjcmV0"})
	expectedArgs := &jujuc.SecretUpdateArgs{
		Value:        val,
		RotatePolicy: new(coresecrets.RotateDaily),
		Description:  new("sssshhhh"),
		Label:        new("foobar"),
	}
	s.Stub.CheckCallNames(c, "UpdateSecret")
	call := s.Stub.Calls()[0]
	c.Assert(call.Args, tc.HasLen, 2)
	c.Assert(call.Args[0], tc.Equals, "secret:9m4e2mr0ui3e8a215n4g")
	args, ok := call.Args[1].(*jujuc.SecretUpdateArgs)
	c.Assert(ok, tc.IsTrue)
	c.Assert(args.ExpireTime, tc.NotNil)
	c.Assert(args.ExpireTime.After(expectedExpiry), tc.IsTrue)
	args.ExpireTime = nil
	c.Assert(args, tc.DeepEquals, expectedArgs)
}

func (s *SecretUpdateSuite) TestUpdateSecretBase64(c *tc.C) {
	hctx, _ := s.ContextSuite.NewHookContext()

	com, err := jujuc.NewCommand(hctx, "secret-set")
	c.Assert(err, tc.ErrorIsNil)
	ctx := cmdtesting.Context(c)
	code := cmd.Main(jujuc.NewJujucCommandWrappedForTest(com), ctx, []string{"secret:9m4e2mr0ui3e8a215n4g", "token#base64=key="})

	c.Assert(code, tc.Equals, 0)
	val := coresecrets.NewSecretValue(map[string]string{"token": "key="})
	args := &jujuc.SecretUpdateArgs{
		Value: val,
	}
	s.Stub.CheckCalls(c, []testhelpers.StubCall{{FuncName: "UpdateSecret", Args: []any{"secret:9m4e2mr0ui3e8a215n4g", args}}})
}

func (s *SecretUpdateSuite) TestUpdateSecretRotateInterval(c *tc.C) {
	hctx, _ := s.ContextSuite.NewHookContext()

	com, err := jujuc.NewCommand(hctx, "secret-set")
	c.Assert(err, tc.ErrorIsNil)
	ctx := cmdtesting.Context(c)
	code := cmd.Main(jujuc.NewJujucCommandWrappedForTest(com), ctx, []string{"--rotate", "daily", "secret:9m4e2mr0ui3e8a215n4g"})

	c.Assert(code, tc.Equals, 0)
	args := &jujuc.SecretUpdateArgs{
		Value:        coresecrets.NewSecretValue(nil),
		RotatePolicy: new(coresecrets.RotateDaily),
	}
	s.Stub.CheckCalls(c, []testhelpers.StubCall{{FuncName: "UpdateSecret", Args: []any{"secret:9m4e2mr0ui3e8a215n4g", args}}})
}

func (s *SecretUpdateSuite) TestUpdateSecretFromFile(c *tc.C) {
	data := `
    key: |-
      secret
    another-key: !!binary |
      R0lGODlhDAAMAIQAAP//9/X17unp5WZmZgAAAOfn515eXvPz7Y6OjuDg4J+fn5
      OTk6enp56enmlpaWNjY6Ojo4SEhP/++f/++f/++f/++f/++f/++f/++f/++f/+
      +f/++f/++f/++f/++f/++SH+Dk1hZGUgd2l0aCBHSU1QACwAAAAADAAMAAAFLC
      AgjoEwnuNAFOhpEMTRiggcz4BNJHrv/zCFcLiwMWYNG84BwwEeECcgggoBADs=`

	dir := c.MkDir()
	fileName := filepath.Join(dir, "secret.yaml")
	err := os.WriteFile(fileName, []byte(data), os.FileMode(0644))
	c.Assert(err, tc.ErrorIsNil)

	hctx, _ := s.ContextSuite.NewHookContext()
	com, err := jujuc.NewCommand(hctx, "secret-set")
	c.Assert(err, tc.ErrorIsNil)
	ctx := cmdtesting.Context(c)
	code := cmd.Main(jujuc.NewJujucCommandWrappedForTest(com), ctx, []string{"secret:9m4e2mr0ui3e8a215n4g", "token#base64=key=", "--file", fileName})

	c.Assert(code, tc.Equals, 0)
	val := coresecrets.NewSecretValue(map[string]string{
		"token":       "key=",
		"key":         "c2VjcmV0",
		"another-key": `R0lGODlhDAAMAIQAAP//9/X17unp5WZmZgAAAOfn515eXvPz7Y6OjuDg4J+fn5OTk6enp56enmlpaWNjY6Ojo4SEhP/++f/++f/++f/++f/++f/++f/++f/++f/++f/++f/++f/++f/++f/++SH+Dk1hZGUgd2l0aCBHSU1QACwAAAAADAAMAAAFLCAgjoEwnuNAFOhpEMTRiggcz4BNJHrv/zCFcLiwMWYNG84BwwEeECcgggoBADs=`,
	})
	args := &jujuc.SecretUpdateArgs{
		Value: val,
	}
	s.Stub.CheckCalls(c, []testhelpers.StubCall{{FuncName: "UpdateSecret", Args: []any{"secret:9m4e2mr0ui3e8a215n4g", args}}})
}
