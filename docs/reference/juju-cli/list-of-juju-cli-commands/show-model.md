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

Omit the argument to inspect the current model, or supply a model name,
qualified name or UUID as a positional argument. For example, to inspect
a model on a different controller:

    juju show-model production:alice/payments

The CLI looks up the model in its local registry and refreshes the registry
on a miss. Knowing the name or UUID does not guarantee discovery of a
model accessible only through a shared grant.

The result includes the model's qualified name and UUID. If it uses a
credential, the credential owner appears separately under `credential`.
Use `juju users <model>` to request the model's grant roster rather
than treating the users in the details as that roster.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/