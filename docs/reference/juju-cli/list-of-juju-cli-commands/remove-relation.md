(command-juju-remove-relation)=
# `juju remove-relation`
> See also: [integrate](#command-juju-integrate), [remove-application](#command-juju-remove-application)

## Summary
Removes an existing relation between two applications.

## Usage
```text
juju remove-relation [options] <application1>[:<endpoint1>] <application2>[:<endpoint2>] | <relation-id>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--force` | false | Force remove a relation |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |

## Examples

    juju remove-relation mysql wordpress
    juju remove-relation 4
    juju remove-relation 4 --force

Specify both endpoint names if that is needed to select one pair:

    juju remove-relation mediawiki:db mariadb:db


## Details

Request removal of one existing relation. Success does not mean the relation
has finished disappearing.

Give two application names, qualifying either or both with endpoint names
until they select exactly one existing pair. Alternatively give the numeric
ID from this model. For an offering model, get the connection ID from
`juju offers`; the consuming model assigns its own number.

`--force` can bypass unit cleanup.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/