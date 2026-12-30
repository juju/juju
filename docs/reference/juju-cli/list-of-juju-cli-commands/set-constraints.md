(command-juju-set-constraints)=
# `juju set-constraints`
> See also: [constraints](#command-juju-constraints), [model-constraints](#command-juju-model-constraints), [set-model-constraints](#command-juju-set-model-constraints)

## Summary
Sets machine constraints for an application.

## Usage
```text
juju set-constraints [options] <application> <constraint>=<value> ...
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju set-constraints mysql mem=8G cores=4
    juju set-constraints -m mymodel apache2 mem=8G arch=amd64


## Details

Replaces the saved application constraints with the complete set you supply.
Include constraints you want to keep. Use `juju constraints` to inspect
the saved set.

Use `juju model-constraints` to inspect the separate model constraints.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/