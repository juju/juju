// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	internallogger "github.com/juju/juju/internal/logger"
)

// Logger for all commands in the application package
var logger = internallogger.GetLogger("juju.cmd.juju.application")

// applicationReference is the further-reading section shared by application command help.
const applicationReference = `Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/
`
