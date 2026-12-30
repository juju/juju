(command-juju-resume-relation)=
# `juju resume-relation`
> See also: [integrate](#command-juju-integrate), [offers](#command-juju-offers), [remove-relation](#command-juju-remove-relation), [suspend-relation](#command-juju-suspend-relation)

## Summary
Resumes a suspended relation to an application offer.

## Usage
```text
juju resume-relation [options] <relation-id> [<relation-id> ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju resume-relation 123
    juju resume-relation 123 456


## Details

Request resumption of a suspended cross-model relation. If consume permission
was revoked, have the offering operator restore it first.

Give one numeric ID per argument, from the model you address. Use
`juju offers` in the offering model or `juju show-unit` in the
consuming model. Success does not wait for joined or changed hooks to finish.
If the command reports an error for a batch, check each connection before retrying.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/