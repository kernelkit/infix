# Greeting after the message of the day: active alarms and hint.
# The CLI has a banner of its own, with a leading blank line.

# Count active alarms, leaving out the shelved and the closed ones
n=0 c= s=
for f in /run/alarm/active/*/*; do
    [ -f "$f" ] || continue
    e="/run/alarm/entry/${f#/run/alarm/active/}"
    if [ -f "$e" ]; then
	IFS= read -r l < "$e"
	case $l in
	    *'"shelf"'*|*'"operator-state":"closed"'*) continue ;;
	esac
	# Same colors as 'show alarms', the worst one wins
	case $l in
	    *'"severity":"critical"'*) c=31 ;;
	    *'"severity":"major"'*|*'"severity":"minor"'*) [ -n "$c" ] || c=33 ;;
	esac
    fi
    n=$((n + 1))
done

[ -n "$CLISH" ] || echo
if [ $n -gt 0 ]; then
    [ $n -gt 1 ] && s=s
    printf "\033[1;${c:-39}m%d active alarm%s, see 'show alarms' for details.\033[0m\n" "$n" "$s"
    [ -n "$CLISH" ] || echo
fi
[ -n "$CLISH" ] || printf "Run the command 'cli' for interactive OAM\n\n"
unset n c s f e l
