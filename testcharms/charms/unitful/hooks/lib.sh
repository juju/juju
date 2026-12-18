#!/bin/sh
# Shared helper for the unitful relation hooks.

# relation_event reports a relation hook firing. On the joined event it
# also writes relation data, so the counterpart receives a relation-changed
# event for the unit joining.
relation_event() {
    endpoint="$1"
    event="$2"
    unit=${JUJU_REMOTE_UNIT:-none}
    app=${JUJU_REMOTE_APP:-none}
    juju-log -l INFO "${endpoint}-relation-${event} fired: remote unit=${unit} app=${app}" || true
    if [ "$event" = "joined" ]; then
        relation-set "unitful-${endpoint}=joined" || true
    fi
    status-set active "${endpoint}-relation-${event}" || true
}
