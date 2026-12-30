(hook-command-relation-get)=
# `relation-get`
## Summary
Get relation settings.

## Usage
```text
relation-get [options] <key> <unit-or-application>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--app` | false | Read the application's relation settings instead of a unit's |
| `--format` | smart | Specify output format (json&#x7c;smart&#x7c;yaml) |
| `-o`, `--output` |  | Specify an output file |
| `-r`, `--relation` |  | Specify a relation by id |

## Examples

Read a key using the hook's default target:

    relation-get username

Read a key from the named application on a selected relation:

    relation-get -r database:7 --app host mysql


## Details

Read one key from the named unit's or application's relation settings.
With no key, or with `-` as the key, read all those settings.

Use `--app` to read application settings. In unit mode, give a unit name; in
application mode, give an application name or the name of one of its units.
Without an explicit target, use the hook's remote application with `--app`.
Otherwise Juju defaults to the hook's remote unit, then its remote application.
Outside a relation hook, supply `-r`, a key (or `-`), and a target.
Supply a target in a hook if it has no remote default.

Handle missing keys and check again on a later changed event.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/