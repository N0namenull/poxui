#!/bin/sh
# All network writes happen inside fresh, uniquely owned network namespaces.
set -eu
[ "${POXUI_ISOLATED_NETNS:-}" = 1 ] || { echo 'requires disposable Linux test environment' >&2; exit 1; }
exec python3 -B "${0%/*}/geneva.py" "$@"
