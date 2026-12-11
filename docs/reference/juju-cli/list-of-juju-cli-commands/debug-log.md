(command-juju-debug-log)=
# `juju debug-log`
> See also: [status](#command-juju-status), [ssh](#command-juju-ssh)

## Summary
Displays log records for a model.

## Usage
```text
juju debug-log [options]
```

### Options
| Flag | Default | Usage |
| --- | --- | --- |
| `-B`, `--no-browser-login` | false | Do not use web browser for authentication |
| `--color` | false | Force use of ANSI color codes |
| `--date` | false | Show dates as well as times |
| `--exclude-labels` |  | Label exclusion selector (use an output filter instead) |
| `--exclude-module` |  | Do not show log messages for these logging modules |
| `--firehose` | false | Show logs from all models |
| `--format` | text | Specify output format (json&#x7c;text) |
| `-i`, `--include` |  | Only show log messages for these entities |
| `--include-labels` |  | Show messages matching these label key=value pairs |
| `--include-module` |  | Only show log messages for these logging modules |
| `-l`, `--level` |  | Log level to show, one of [TRACE, DEBUG, INFO, WARNING, ERROR] |
| `--limit` | 0 | Show this many of the most recent logs and then exit |
| `--location` | false | Show filename and line numbers |
| `-m`, `--model` |  | Model to operate in. Accepts [&lt;controller name&gt;:]&lt;model name&gt;&#x7c;&lt;model UUID&gt; |
| `--ms` | false | Show times to millisecond precision |
| `-n`, `--lines` | 0 | Show this many of the most recent lines and continue to append new ones |
| `--no-tail` | false | Show existing log messages and then exit |
| `-o`, `--output` |  | Specify an output file |
| `--replay` | false | Start at the beginning of the active log file |
| `--retry` | false | Reopen a closed log stream |
| `--retry-delay` | 1s | Delay before reopening a closed log stream |
| `--tail` | false | Show existing log messages and continue to append new ones |
| `--utc` | false | Show times in UTC |
| `-x`, `--exclude` |  | Do not show log messages for these entities |

## Examples


Read from the beginning of the active log file, then follow new records:

    juju debug-log --replay --tail

Begin with the last 500 lines, using grep as a text filter:

    juju debug-log -n 500 | grep amd64

Begin with the last 30 log messages:

    juju debug-log -n 30

Begin with the last 20 log messages for the 'lxd-pilot' model:

    juju debug-log -m lxd-pilot -n 20

Begin with the last 1000 lines and exclude messages from machine 3:

    juju debug-log -n 1000 --exclude machine-3

Replay messages from unit mysql/0 or machine 1, then exit:

    juju debug-log --replay --include unit-mysql-0 --include machine-1 --no-tail

Replay messages at WARNING or higher, then exit:

    juju debug-log --replay --level WARNING --no-tail

Replay messages at WARNING or higher, then follow new matching messages:

    juju debug-log --replay --level WARNING --tail

Show messages with the exact label `logger-tags=cmr`:

    juju debug-log --include-labels logger-tags=cmr

Progressively exclude more content from the entire log:

    juju debug-log --replay --exclude-module juju.state.apiserver
    juju debug-log --replay --exclude-module juju.state
    juju debug-log --replay --exclude-module juju

Start with up to 2000 messages from `juju.cmd` or `juju.worker` and follow:

    juju debug-log --lines 2000 \
        --include-module juju.cmd \
        --include-module juju.worker

Start with up to 100 messages excluding machine 0, then follow:

    juju debug-log --exclude machine-0 --lines 100

Include only messages from the `mysql/0` unit; show a maximum of 50 lines; and then
exit:

    juju debug-log --include mysql/0 --limit 50

Show all messages from the `apache/2` unit or machine 1 and then exit:

    juju debug-log --replay --include apache/2 --include machine-1 --no-tail

Show all `juju.worker.uniter` logging module messages that are also unit
`wordpress/0` messages, and then show any new log messages which match the
filter and append:

    juju debug-log --replay --tail \
        --include-module juju.worker.uniter \
        --include wordpress/0

Show all messages from the `juju.worker.uniter` module, except those sent from
`machine-3` or `machine-4`, and then stop:

    juju debug-log --replay --no-tail \
        --include-module juju.worker.uniter \
        --exclude machine-3 \
        --exclude machine-4


## Details


With no options, this command shows up to ten recent log records for the current model.
If standard output is connected to a terminal (TTY), it then follows new records.
Otherwise, for example when you pipe the output, it exits after the initial output.
Use `--tail` or `--no-tail` to choose explicitly.

If a new stream prints a notice that logs are being forwarded to Loki, read
the records in Loki. Without `--retry`, the command exits after the notice.

Text output shows the source, timestamp, severity, module, and message. Use
`--location` to include the filename and line number. Labels appear when present.

Use machine IDs such as `1` or unit names such as `mysql/0` with
`--include` and `--exclude`. An application name matches its units.
To use `*` in a source tag, quote the pattern, for example
`--include 'unit-mysql-*'`.

A logging module is a name Juju gives a logger to identify the part of Juju
that produced a record. Dots separate levels in the name: for example,
`--include-module juju.worker` matches `juju.worker` and
`juju.worker.uniter`. Repeat an include option to match alternatives of the
same kind. A record must satisfy each kind of include filter and must not match
an entity or module exclusion.
Supply label pairs as `key=value` with `--include-labels`.
If you repeat a key, the last given value wins. To discard records by label,
omit `--exclude-labels` and filter the `--format json` output.

`--lines N` starts with up to N recent matching records and then follows.
`--limit N` prints up to N recent matching records and then exits. Use at most
10,000 for a recent count. An explicit zero reads from the beginning of the
active log file, keeping the chosen follow or exit behavior.

`--replay` starts from the beginning of the active log file. Pair it with
`--limit N` to read up to N matches from the beginning, or with
`--no-tail` to exit after replay.

These pairs cannot be used together:

* `--tail` and `--no-tail`
* `--tail` and `--limit`
* `--no-tail` and `--lines` (or `-n`)
* `--limit` and `--lines` (or `-n`)
* `--replay` and `--lines` (or `-n`)
* `--no-tail` and `--retry`

`--retry` reopens a closed stream. Leave it off for a one-shot read.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/log/