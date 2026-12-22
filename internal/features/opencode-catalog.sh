# Run under env -i, using only the installed executable and system tools.
set -euo pipefail
umask 077
command -v curl >/dev/null
state=$(mktemp -d /tmp/yoloctl-opencode-models.XXXXXXXXXX)
cleanup() {
    trap '' HUP INT TERM
    trap - EXIT
    set +e
    if [[ -n ${request:-} ]]; then
        kill "$request" 2>/dev/null || :
        wait "$request" 2>/dev/null || :
    fi
    if [[ -n ${server:-} ]]; then
        exec {input}>&-
        wait "$server" || result=1
        if [[ -n ${drain:-} ]]; then
            wait "$drain" || result=1
        fi
    fi
    rm -r -- "$state"
    exit "$result"
}
result=1
trap cleanup EXIT
trap 'result=1; cleanup' HUP INT TERM
cd "$state"
export HOME=$state TMPDIR=$state XDG_DATA_HOME=$state/data XDG_CONFIG_HOME=$state/config
export XDG_CACHE_HOME=$state/cache XDG_STATE_HOME=$state/state
export OPENCODE_DISABLE_AUTOUPDATE=1 OPENCODE_DISABLE_MODELS_FETCH=1 OPENCODE_DISABLE_PROJECT_CONFIG=1

# Only the stdio child receives the lease. Send it to curl over a pipe,
# never in a command argument or in the capture.
lease=$(od -An -v -N32 -tx1 /dev/urandom | tr -d '[:space:]')
[[ ${#lease} -eq 64 ]]
coproc OC { OPENCODE_PASSWORD=$lease exec "$1" serve --stdio --port 0; }
server=$OC_PID
input=${OC[1]}
IFS= read -r -u "${OC[0]}" ready
# A log line after the endpoint must never enter the response or block
# the server. Duplicate the coprocess FD before starting the reader.
exec {reader}<&"${OC[0]}"
cat <&"$reader" >/dev/null &
drain=$!
exec {reader}<&-
pattern='^\{"url":"http://127\.0\.0\.1:([0-9]+)/?"\}$'
[[ $ready =~ $pattern ]]
url=http://127.0.0.1:${BASH_REMATCH[1]}
fetch() {
    printf 'user = "opencode:%s"\n' "$lease" |
        curl -q --silent --fail --noproxy '*' --config - --get \
            --data-urlencode "location%5Bdirectory%5D=$state" "$url/api/$1" >"$state/$1" &
    request=$!
    wait "$request" && status=0 || status=$?
    request=
    return "$status"
}

# Match the native CLI's best-effort activation window. Read models once,
# even if the plugin API is unavailable or the list is still empty.
SECONDS=0
while fetch plugin && grep -Eq '"data"[[:space:]]*:[[:space:]]*\[[[:space:]]*\]' plugin && (( SECONDS < 5 )); do
    sleep 0.025
done
fetch model
cat -- "$2"
printf '\n"%s"\n' "$state"
cat model
result=0
