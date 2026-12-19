#!/bin/sh

# The Rust test passes its private fixture directory as --state-dir.
dir=$2
printf '%s\n' "$*" >> "$dir/calls"
if [ "$3" = status ]; then
    cat "$dir/status"
    exit "$(cat "$dir/status-exit")"
fi

case "$(cat "$dir/subscribe")" in
    hold)
        echo started > "$dir/started"
        exec /bin/sleep 600
        ;;
    registration-lost)
        echo '! another consumer owns this session' >&2
        exit 1
        ;;
    fail)
        exit 1
        ;;
    *)
        exit 2
        ;;
esac
