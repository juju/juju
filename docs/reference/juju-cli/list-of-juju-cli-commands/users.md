(command-juju-users)=
# `juju users`
> See also: [add-user](#command-juju-add-user), [register](#command-juju-register), [show-user](#command-juju-show-user), [disable-user](#command-juju-disable-user), [enable-user](#command-juju-enable-user)

**Aliases:** list-users

## Summary
Lists Juju users allowed to connect to a controller or model.

## Usage
```text
juju users [options] [model-name]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--all` | false | Include disabled users (on controller only) |
| `-c`, `--controller` |  | Controller to operate in |
| `--exact-time` | false | Use full timestamps for local user records on the controller |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |

## Examples

Print the users relevant to the current controller:

    juju users
    
Print the users relevant to the controller "another":

    juju users -c another

Print the users relevant to the model "mymodel":

    juju users mymodel


## Details
When used without a model name argument, users on the selected controller
are printed.

When used with a model name, enabled users who hold direct grants on the
specified model are printed; callers without model `admin` or controller
`superuser` access who can read the model only through `everyone@external`
have no direct grant and receive `user not found on model`. With a model
name, `--all` and `--exact-time` have no effect (model listings omit
disabled users and use relative connection times).

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/user/