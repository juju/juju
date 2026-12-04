(hook-command)=
# Hook command

```{toctree}
:hidden:
hook-command/list-of-hook-commands/index
```

In Juju, a **hook command** is a Bash script located in `/var/lib/juju/tools/unit-<app name>-<unit ID>` that a charm uses to communicate with its Juju unit agent in response to a {ref}`hook <hook>`.

In the Juju ecosystem, in [Ops](https://ops.readthedocs.io/en/latest/), hook commands are accessed through Ops constructs, specifically, those constructs designed to be used in the definition of the event handlers associated with the Ops events that translate Juju {ref}`hooks <hook>`. For example, when your charm calls `ops.Unit.is_leader`, in the background this calls `~/hooks/unit-name/leader-get`; its output is wrapped and returned as a Python `True/False` value.

(selecting-a-relation-in-a-unit-context)=
## Selecting a relation in a unit context

```{ibnote}
See also: {ref}`Juju CLI | Inspect relation members <inspect-relation-members>`, {ref}`Juju CLI | Check relation communication <check-relation-communication>`
```

A tool that takes `-r` defaults to the current {ref}`relation hook <relation-hooks>`. Outside that hook, select a relation known to the unit by its numeric ID or `endpoint:number`. The number selects the instance within that context. Use {ref}`relation-ids <hook-command-relation-ids>` for the endpoint's IDs and {ref}`relation-list <hook-command-relation-list>` for the selected instance's members.

For troubleshooting, inspect from the receiving unit before changing settings. An operator's unit-info view and the unit's own membership list answer different questions.
