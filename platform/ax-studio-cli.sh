#!/bin/sh
# AX Studio only knows a cluster named ax-local, and would create it. This shows
# it ours instead, and keeps it from changing clusters.
ax=$HOME/.ax/bin/ax
case " $* " in
  *" --help "*) ;;
  *" local status "*) exec "$ax" "$@" --name "${CLUSTER:-lab}" ;;
  *" local start "* | *" local stop "* | *" local delete "*)
    echo "This cluster belongs to the platform: use make in its folder" >&2
    exit 1 ;;
esac
exec "$ax" "$@"
