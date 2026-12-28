#!/bin/sh
# Entware service adapter for the disposable platform smoke container.
# Sourced by test/netns/micro.sh after Entware has been provisioned.

service_prepare() {
    [ -x /opt/bin/sh ] || { echo 'missing /opt/bin/sh' >&2; return 1; }
    [ -x /binaries/poxui ] || { echo 'missing /binaries/poxui' >&2; return 1; }
    [ -r /platform-controller ] || { echo 'missing /platform-controller' >&2; return 1; }

    mkdir -p /opt/bin /opt/etc/init.d /opt/etc/poxui /opt/var/lib/poxui/rule-sets \
        /opt/var/run/poxui /var/run/poxui
    cp /binaries/poxui /opt/bin/poxui
    cp /platform-controller /opt/etc/init.d/S99poxui
    chmod 0755 /opt/bin/poxui /opt/etc/init.d/S99poxui
}

service_cmd() {
    case "${1:-}" in
        start|restart|stop) ;;
        *) echo 'Usage: service_cmd start|restart|stop' >&2; return 2 ;;
    esac
    /opt/bin/sh /opt/etc/init.d/S99poxui "$1"
}

service_cleanup() {
    # The caller stops PoxUI before cleanup. Entware has no separate
    # service-manager daemon; rc.unslung dispatches init scripts on demand.
    :
}
