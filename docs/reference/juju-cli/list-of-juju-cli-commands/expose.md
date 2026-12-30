(command-juju-expose)=
# `juju expose`
> See also: [unexpose](#command-juju-unexpose)

## Summary
Sets exposure rules for an application.

## Usage
```text
juju expose [options] <application name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--endpoints` |  | Set rules for this comma-delimited list of endpoints |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--to-cidrs` |  | Allow these comma-delimited CIDRs on machine clouds |
| `--to-spaces` |  | Allow sources in these comma-delimited spaces on machine clouds |

## Examples

To expose an application:

    juju expose apache2

To expose an application to one or multiple spaces:

    juju expose apache2 --to-spaces public

To expose an application to one or multiple endpoints:

    juju expose apache2 --endpoints logs

To expose an application to one or multiple CIDRs:

    juju expose apache2 --to-cidrs 10.0.0.0/24


## Details

On machine clouds, Juju applies exposure rules to ports opened by the charm.
Without options, this sets a default rule with `0.0.0.0/0` and `::/0`.
The provider determines whether IPv6 rules are applied. On Kubernetes, the
Service's open ports are managed separately from these source restrictions.

To set the default rule for apache2:

    juju expose apache2

Use `--endpoints` to set rules for a comma-delimited list of endpoints.
For example, to set a rule for the `www` endpoint:

    juju expose apache2 --endpoints www

To make the selected set of ports accessible by specific CIDRs, the `--to-cidrs`
option may be used with a comma-delimited list of CIDR values. For example:

    juju expose apache2 --to-cidrs 10.0.0.0/24,192.168.1.0/24

To make the selected set of ports accessible by specific spaces, the `--to-spaces`
option may be used with a comma-delimited list of space names. For example:

    juju expose apache2 --to-spaces public

Combine the options to set different rules for different endpoints.
For example, set the default rule and a CIDR rule for the `logs` endpoint:

    juju expose apache2
    juju expose apache2 --endpoints logs --to-cidrs 10.0.0.0/24

Each invocation replaces the rule for the same endpoint name. If the
`apache2` application has a `logs` endpoint, the second successful command
replaces its rule with one for `192.168.0.0/24`. If another rule covers the
same port, it may still allow access from other sources.

    juju expose apache2 --endpoints logs --to-cidrs 10.0.0.0/24
    juju expose apache2 --endpoints logs --to-cidrs 192.168.0.0/24

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/