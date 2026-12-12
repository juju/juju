(command-juju-login)=
# `juju login`
> See also: [disable-user](#command-juju-disable-user), [enable-user](#command-juju-enable-user), [logout](#command-juju-logout), [register](#command-juju-register), [unregister](#command-juju-unregister)

## Summary
Logs a user in to a controller.

## Usage
```text
juju login [options] [controller host name or alias]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--no-prompt` | false | Skip interactive prompts and read a local password from standard input when needed |
| `--trust` | false | Trust an unverified public controller CA in non-interactive mode only |
| `-u`, `--user` |  | Log in as this local user |

## Examples

    juju login somepubliccontroller
    juju login jimm.jujucharms.com
    juju login -u bob


## Details

By default, the `juju login` command logs the user into a controller.
The argument to the command can be a public controller
host name or alias (see Aliases below).

If no argument is provided, the controller specified with
the `-c` argument will be used, or the current controller
if that's not provided.

On success, the current controller is switched to the logged-in
controller.

If the user is already logged in with valid credentials, `juju login`
verifies that login.

- Sign in as a local user: use `--user` (`-u`) to name the user. To
  switch users on the same controller, run `juju logout` first. On a
  saved OpenID Connect controller, omit `--user`.
- Sign in without prompts: use `--no-prompt`. For a local user, if Juju
  can't use a saved password, pass `--user` and supply the password on
  standard input.
- Trust an unverified CA for a public controller: `--trust` applies
  only with `--no-prompt`.

For a local password login, the controller issues a macaroon valid for
24 hours (OpenID Connect and external logins use identity-provider tokens
instead). After expiry, commands that read only the local client store
still run, while controller requests prompt to re-authenticate or require
logging in again.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/

### Aliases

Public controller aliases are provided by a directory service
that is queried to find the host name for a given alias.
The URL for the directory service may be configured
by setting the environment variable `JUJU_DIRECTORY`.