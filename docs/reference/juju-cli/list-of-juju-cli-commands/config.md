(command-juju-config)=
# `juju config`
> See also: [deploy](#command-juju-deploy), [status](#command-juju-status), [model-config](#command-juju-model-config), [controller-config](#command-juju-controller-config)

## Summary
Get, set, or reset configuration for a deployed application.

## Usage
```text
juju config [options] <application name> [--reset <key[,key]>] [<attribute-key>][=<value>] ...]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--color` | false | Use ANSI color codes in output |
| `--file` |  | Not supported for updating applications; use `key=value` or `key=@path` |
| `--format` | yaml | Specify output format (json&#x7c;yaml) |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--no-color` | false | Disable ANSI color codes in tabular output |
| `-o`, `--output` |  | Specify an output file |
| `--reset` |  | Reset the provided comma delimited keys |

## Examples

To view all configuration values for an application, run

    juju config mysql --format json

To set a configuration value for an application, run

    juju config mysql foo=bar

To set some keys and reset others:

    juju config mysql key1=val1 key2=val2 --reset key3,key4

If the deployed charm declares a foo option and the file contains a valid value
for it, set that one option from the file:

    juju config mysql foo=@path/to/value.txt


## Details

To view all configuration values for an application:

    juju config <app>

By default, the config will be printed in a `yaml` format. You can instead print it
in a `json` format using the `--format` flag:

    juju config <app> --format json

To view the value of a single config key, run

    juju config <app> key

To set config values, run

    juju config <app> key1=val1 key2=val2 ...

This sets "key1" to "val1", etc. Using the `@` directive, you can set a config
key's value to the contents of a file:

    juju config <app> key=@/tmp/configvalue

The maximum size of a config value read from a file this way is 5 MiB.

You can also reset config keys to their default values:

    juju config <app> --reset key1
    juju config <app> --reset key1,key2,key3

You may simultaneously set some keys and reset others:

    juju config <app> key1=val1 key2=val2 --reset key3,key4

Resetting and setting different keys in one invocation performs the reset
first. A later set failure does not undo a successful reset.

Updating an existing application from a YAML document with `--file` is not
supported. Pass key=value arguments instead; `key=@path` reads a single
value, not a document of settings.

For an application whose charm declares these settings, reset one key:

    juju config apache2 --reset servername

Or reset both keys:

    juju config apache2 --reset servername,lb_balancer_timeout

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/