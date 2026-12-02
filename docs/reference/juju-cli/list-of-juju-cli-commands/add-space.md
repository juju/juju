(command-juju-add-space)=
# `juju add-space`
> See also: [spaces](#command-juju-spaces), [remove-space](#command-juju-remove-space)

## Summary
Add a new network space.

## Usage
```text
juju add-space [options] <name> [<CIDR1> <CIDR2> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples


Add space `beta` with subnet `172.31.0.0/20`:

    juju add-space beta 172.31.0.0/20


## Details
Give the new space a name and, optionally, the CIDRs of existing subnets in
the machine model. On MAAS, this creates a Juju space local to the model.
Define spaces and their subnets in MAAS, then run `juju reload-spaces`
to have Juju discover them.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/