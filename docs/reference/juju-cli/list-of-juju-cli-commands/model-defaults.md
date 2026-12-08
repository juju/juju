(command-juju-model-defaults)=
# `juju model-defaults`
> See also: [models](#command-juju-models), [model-config](#command-juju-model-config)

**Aliases:** model-default

## Summary
Displays or sets default configuration settings for new models.

## Usage
```text
juju model-defaults [options] [<model-key>[<=value>] ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `-c`, `--controller` |  | Controller to operate in |
| `--cloud` |  | The cloud to target |
| `--color` | false | Use ANSI color codes in output |
| `--file` |  | Path to yaml-formatted configuration file |
| `--format` | tabular | Specify output format (json&#x7c;tabular&#x7c;yaml) |
| `--ignore-read-only-fields` | false | Ignore read only fields that might cause errors to be emitted while processing yaml documents |
| `--no-color` | false | Disable ANSI color codes in tabular output |
| `-o`, `--output` |  | Specify an output file |
| `--region` |  | The region or cloud/region to target |
| `--reset` |  | Reset the provided comma delimited keys |

## Examples

Display all model config default values:

    juju model-defaults

Display the value of http-proxy model config default:

    juju model-defaults http-proxy

Display the value of http-proxy model config default for the aws cloud:

    juju model-defaults --cloud=aws http-proxy

Display the http-proxy override for us-east-1 on aws, if set:

    juju model-defaults --region=aws/us-east-1 http-proxy

Display the http-proxy override for us-east-1 when its cloud is the only one available:

    juju model-defaults --region=us-east-1 http-proxy

Set the value of ftp-proxy model config default to 10.0.0.1:8000:

    juju model-defaults ftp-proxy=10.0.0.1:8000

Set the ftp-proxy override for us-east-1 when its cloud is the only one available:

    juju model-defaults --region=us-east-1 ftp-proxy=10.0.0.1:8000

Set model default values for the aws cloud as defined in path/to/file.yaml:

    juju model-defaults --cloud=aws --file path/to/file.yaml

Remove two cloud-wide overrides when only one cloud is available:

    juju model-defaults --reset default-base,update-status-hook-interval

Remove the http-proxy override for us-east-1 when its cloud is the only one available:

    juju model-defaults --region us-east-1 --reset http-proxy


## Details

Select the cloud whose defaults you want to read or change. Use `-c`
to target a particular controller, for example:

    juju model-defaults -c my-controller --cloud aws

Without a cloud selector the CLI must be able to list exactly one cloud
available to you. If more than one is available, the command lists them in
an error; choose one with `--cloud`.

By default, the output will be printed in a tabular format. You can instead
print it in json or yaml format using the `--format` flag:

    juju model-defaults --format json
    juju model-defaults --format yaml

To view the value of a single model default:

    juju model-defaults key

To set default model config values:

    juju model-defaults key1=val1 key2=val2 ...

Use `--reset` to remove defaults from the selected cloud or region:

    juju model-defaults --reset key1
    juju model-defaults --reset key1,key2,key3

You may simultaneously set some keys and reset others:

    juju model-defaults key1=val1 key2=val2 --reset key3,key4

Default values can be imported from a yaml file using the `--file` flag:

    juju model-defaults --file=path/to/cfg.yaml

To copy defaults, export them to a file, review which entries to apply
to the destination, then import them for an explicit cloud and, if
needed, region.
For example:

    juju model-defaults -c east --cloud aws --format=yaml > cfg.yaml
    juju model-defaults -c west --cloud aws --file=cfg.yaml --ignore-read-only-fields

Use `--file=-` to read YAML from standard input. When copying defaults
across regions, put the values you want to apply in plain `key: value`
form so the destination region does not select different values from the
export. Inline values override those in the file. `agent-version`
cannot be reset; `--ignore-read-only-fields` skips it when setting defaults.

To select a region, give `--cloud <cloud> --region <region>`, or use
`--region <cloud>/<region>` without `--cloud`. For a region on the
only cloud available to you, you can give just `--region <region>`.
A region-filtered read returns explicit regional overrides. It reports
an error if there are no matches, not the values the region inherits.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/model/