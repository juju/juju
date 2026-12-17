(command-juju-reprovision-machine)=
# `juju reprovision-machine`
## Summary
Reprovision a machine whose cloud instance has been lost.

## Usage
```text
juju reprovision-machine [options] <machine-id>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju reprovision-machine 3


## Details

Specify the ID of one top-level machine whose backing cloud instance
you have confirmed is lost. The command reports acceptance of the
request, not completion of replacement provisioning.

The old instance's local data is not recovered and its units are replaced.
Check the Machine reference for eligibility and storage restrictions.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/machine/