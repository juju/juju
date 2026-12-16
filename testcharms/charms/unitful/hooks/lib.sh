#!/bin/sh
# Shared helpers for the unitful hooks.

# log writes a line to the unit log, visible in juju debug-log.
log() {
    juju-log -l INFO "$1" || true
}

# set_status sets the unit status, visible in juju status.
set_status() {
    status-set "$1" "$2" || true
}

# relation_event reports a relation hook firing. On the joined event it
# also writes relation data, so the counterpart receives a relation-changed
# event for the unit joining.
relation_event() {
    endpoint="$1"
    event="$2"
    unit=${JUJU_REMOTE_UNIT:-none}
    app=${JUJU_REMOTE_APP:-none}
    log "${endpoint}-relation-${event} fired: remote unit=${unit} app=${app}"
    if [ "$event" = "joined" ]; then
        relation-set "unitful-${endpoint}=joined" || true
    fi
    set_status active "${endpoint}-relation-${event}"
}