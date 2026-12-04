(command-juju-scale-application)=
# `juju scale-application`
> See also: [remove-application](#command-juju-remove-application), [add-unit](#command-juju-add-unit), [remove-unit](#command-juju-remove-unit)

## Summary
Set the desired number of k8s application units.

## Usage
```text
juju scale-application [options] <application> <scale>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

Set the desired total for mariadb on Kubernetes to two units:

    juju scale-application mariadb 2


## Details

Set the desired total for a Kubernetes application, not the number to add or
remove. Zero is valid except for the controller application. Before reducing
scale, check the units and back up data that must survive; you cannot name
the units to remove. The reported total is the target, not a readiness check.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/unit/