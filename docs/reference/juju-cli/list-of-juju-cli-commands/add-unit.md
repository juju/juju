(command-juju-add-unit)=
# `juju add-unit`
> See also: [remove-unit](#command-juju-remove-unit)

## Summary
Adds one or more units to a deployed application.

## Usage
```text
juju add-unit [options] <application name>
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `--attach-storage` |  | Specify comma-separated compatible storage IDs for a single new machine unit. |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `-n`, `--num-units` | 1 | Specify the number of units to add. |
| `--to` |  | (Machine models only) Specify a comma-separated list of placement directives. If the length of this list is less than `-n`, the remaining units will be added in the default way (i.e., to new machines). |

## Examples

Add five units of mysql on five new machines:

    juju add-unit mysql -n 5

Add a unit of mysql to machine 23 (which already exists):

    juju add-unit mysql --to 23

Add two units of mysql to existing machines 3 and 4:

    juju add-unit mysql -n 2 --to 3,4

Add three units of mysql, one to machine 3 and the others to new
machines:

    juju add-unit mysql -n 3 --to 3

Add a unit of mysql into a new LXD container on machine 7:

    juju add-unit mysql --to lxd:7

Add two units of mysql into two new LXD containers on machine 7:

    juju add-unit mysql -n 2 --to lxd:7,lxd:7

Add three units of mysql, one to a new LXD container on machine 7,
and the others to new machines:

    juju add-unit mysql -n 3 --to lxd:7

Add a unit of mysql to LXD container number 3 on machine 24:

    juju add-unit mysql --to 24/lxd/3

Add a unit of mysql to LXD container on a new machine:

    juju add-unit mysql --to lxd


## Details

Add one unit by default. `-n` specifies how many to add, not the final count.
Use `--to` for placements on machines and `--attach-storage` to reuse storage with
a single new machine unit.

On Kubernetes this command increases the desired count. It cannot choose a
placement or attach existing storage. Use `juju scale-application` to set a total.
Check that the charm supports the intended scale. Use `juju status` to see the
assigned names and check progress; `add-unit` does not print them.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/unit/