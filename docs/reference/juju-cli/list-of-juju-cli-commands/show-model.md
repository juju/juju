(command-juju-show-model)=
# `juju show-model`
> See also: [add-model](#command-juju-add-model)

## Summary
Shows information about the current or specified model.

## Usage
```text
juju show-model [options] [<model name or UUID>]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |

## Details

Shows details for the current model or the model you specify by name or UUID.
To inspect a model on another controller, include the controller name:

    juju show-model my-controller:alice/my-model

If you can access a model only through a shared grant, you may need a
direct grant to see its details.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/