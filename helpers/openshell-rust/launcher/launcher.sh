command -v mkfifo >/dev/null 2>&1 || exec sleep infinity
set -- "$( (
__yoloctl_mb_nl='
'
__yoloctl_mb_names() {
	tr '\n\000' '\001\n' < "/proc/$1/environ" | sed 's/=.*//' | while IFS= read -r __yoloctl_mb_n; do
		case $__yoloctl_mb_n in ''|*[[:cntrl:]]*) ;; *) printf '%s\n' "$__yoloctl_mb_n" ;; esac
	done
}
__yoloctl_mb_q() {
	__yoloctl_mb_s=$1
	printf "'"
	while :; do
		case $__yoloctl_mb_s in
		*"'"*)
			printf '%s' "${__yoloctl_mb_s%%"'"*}'\\''"
			__yoloctl_mb_s=${__yoloctl_mb_s#*"'"} ;;
		*)
			printf '%s' "$__yoloctl_mb_s"
			break ;;
		esac
	done
	printf "' "
}
__yoloctl_mb_d="$HOME/.yoloctl-launch"
__yoloctl_mb_f="$__yoloctl_mb_d/fifo"
umask 077
rm -f "$__yoloctl_mb_f" 2>/dev/null
rmdir "$__yoloctl_mb_d" 2>/dev/null
mkdir -m 700 "$__yoloctl_mb_d" || { echo 'exit 90'; exit; }
mkfifo -m 600 "$__yoloctl_mb_f" || { echo 'exit 91'; exit; }
__yoloctl_mb_r=$(cat "$__yoloctl_mb_f" && printf .) || { echo 'exit 92'; exit; }
__yoloctl_mb_r=${__yoloctl_mb_r%.}
rm -f "$__yoloctl_mb_f"
rmdir "$__yoloctl_mb_d"
case $__yoloctl_mb_r in TERM=*"$__yoloctl_mb_nl"*"$__yoloctl_mb_nl"*) ;; *) echo 'exit 93'; exit ;; esac
__yoloctl_mb_term=${__yoloctl_mb_r%%"$__yoloctl_mb_nl"*}
__yoloctl_mb_term=${__yoloctl_mb_term#TERM=}
__yoloctl_mb_r=${__yoloctl_mb_r#*"$__yoloctl_mb_nl"}
__yoloctl_mb_tok=${__yoloctl_mb_r%%"$__yoloctl_mb_nl"*}
__yoloctl_mb_r=${__yoloctl_mb_r#*"$__yoloctl_mb_nl"}
case $__yoloctl_mb_tok in ????????????????????????????????) ;; *) echo 'exit 93'; exit ;; esac
case $__yoloctl_mb_tok in *[!0-9a-f]*) echo 'exit 93'; exit ;; esac
case $__yoloctl_mb_r in *"$__yoloctl_mb_nl$__yoloctl_mb_tok$__yoloctl_mb_nl"*) ;; *) echo 'exit 93'; exit ;; esac
__yoloctl_mb_cmd=${__yoloctl_mb_r%%"$__yoloctl_mb_nl$__yoloctl_mb_tok$__yoloctl_mb_nl"*}
__yoloctl_mb_rest=${__yoloctl_mb_r#*"$__yoloctl_mb_nl$__yoloctl_mb_tok$__yoloctl_mb_nl"}
case $__yoloctl_mb_rest in "$__yoloctl_mb_tok$__yoloctl_mb_nl"|*"$__yoloctl_mb_nl$__yoloctl_mb_tok$__yoloctl_mb_nl") ;; *) echo 'exit 93'; exit ;; esac
__yoloctl_mb_list=${__yoloctl_mb_rest%"$__yoloctl_mb_tok$__yoloctl_mb_nl"}
case $__yoloctl_mb_cmd$__yoloctl_mb_list in *"$__yoloctl_mb_tok"*) echo 'exit 93'; exit ;; esac
__yoloctl_mb_have=$(__yoloctl_mb_names $$) || { echo 'exit 93'; exit; }
set -f
IFS=$__yoloctl_mb_nl
for __yoloctl_mb_n in $__yoloctl_mb_list; do
	case "$__yoloctl_mb_nl$__yoloctl_mb_have$__yoloctl_mb_nl" in *"$__yoloctl_mb_nl$__yoloctl_mb_n$__yoloctl_mb_nl"*) ;; *)
		printf 'yoloctl: this box lacks the session variable %s\n' "$__yoloctl_mb_n" >&2
		echo 'exit 94'
		exit ;;
	esac
done
__yoloctl_mb_unset=
set --
for __yoloctl_mb_n in $__yoloctl_mb_have; do
	case "$__yoloctl_mb_nl$__yoloctl_mb_list" in *"$__yoloctl_mb_nl$__yoloctl_mb_n$__yoloctl_mb_nl"*) continue ;; esac
	[ "$__yoloctl_mb_n" != TERM ] || continue
	case $__yoloctl_mb_n in
	[!A-Za-z_]*|*[!A-Za-z0-9_]*) set -- "$@" -u "$__yoloctl_mb_n" ;;
	*) __yoloctl_mb_unset="$__yoloctl_mb_unset $__yoloctl_mb_n" ;;
	esac
done
# An image whose env cannot remove by name keeps those variables (the
# documented limit); the session still starts.
if [ "$#" -gt 0 ] && ! env -u __yoloctl_mb_probe true >/dev/null 2>&1; then
	set --
fi
echo run
[ -z "$__yoloctl_mb_unset" ] || printf 'unset%s\n' "$__yoloctl_mb_unset"
printf 'TERM='; __yoloctl_mb_q "$__yoloctl_mb_term"; printf '\nexport TERM\nexec '
[ "$#" -eq 0 ] || __yoloctl_mb_q env
for __yoloctl_mb_a in "$@" "$0" -lc "$__yoloctl_mb_cmd"; do __yoloctl_mb_q "$__yoloctl_mb_a"; done
printf '\n'
) )"
case $1 in
'run
'*) eval "${1#run?}" ;;
'exit '9[0-4]) exit "${1#exit }" ;;
esac
exit 93
