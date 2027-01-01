#!/bin/sh
# A tracker CLI for tests: fake-tracker.sh <mode> <state-dir> <operation> <fingerprint> [id]
#
# <state-dir> holds one file per item, named by its id, whose content is the state. "calls" lists
# the operations in order, "stdin-<operation>" the last request and "env" the variables received.
# The fingerprint of every item is the one in argv.
set -eu
mode=$1 dir=$2 operation=$3 fingerprint=$4 id=${5-}

cat >"$dir/stdin-$operation"
echo "$operation" >>"$dir/calls"
env >"$dir/env"

reply() { printf '{"protocol":"dva.tracker/v1",%s}\n' "$1"; }
fail() {
	reply "\"error\":{\"kind\":\"$1\",\"message\":\"$2\"}"
	exit 1
}
item() {
	printf '{"id":"%s","url":"https://tracker.example/items/%s","state":"%s","fingerprint":"%s","created_at":"2026-12-0%sT00:00:00Z"%s}' \
		"$1" "$1" "$(cat "$dir/$1")" "$fingerprint" "$1" "${2-}"
}

case $mode in
auth) fail auth "token ${DVA_FAKE_TRACKER_TOKEN-none} refused" ;;
unknown-kind) fail teapot "no such kind" ;;
crash)
	echo "crashed with ${DVA_FAKE_TRACKER_TOKEN-none}" >&2
	exit 3
	;;
garbage) echo "not json" && exit 0 ;;
trailing) reply '"items":[]' && reply '"items":[]' && exit 0 ;;
wrong-protocol) echo '{"protocol":"dva.tracker/v9","items":[]}' && exit 0 ;;
no-items) reply '"check":null' && exit 0 ;;
flood) while :; do printf '%01024d' 0; done ;;
hang)
	sleep 300 &
	echo $! >"$dir/grandchild"
	wait
	;;
esac

case $operation in
check)
	consistency=immediate states=all principal=fake-user
	case $mode in
	lagged) consistency=lagged ;;
	open-only) states=open ;;
	leak-principal) principal="user-${DVA_FAKE_TRACKER_TOKEN-none}" ;;
	esac
	reply "\"check\":{\"principal\":\"$principal\",\"find_states\":\"$states\",\"find_consistency\":\"$consistency\"}"
	;;
find)
	items='{"id":"99","state":"odd","fingerprint":"v1-another"}'
	for n in 1 2 3 4 5; do
		[ -f "$dir/$n" ] || continue
		[ "$mode" = unlabelled ] && continue
		[ "$mode" = hide-closed ] && [ "$(cat "$dir/$n")" = closed ] && continue
		items="$items,$(item "$n")"
	done
	reply "\"items\":[$items]"
	;;
create)
	if [ "$mode" = hide-closed ] && [ -f "$dir/1" ] && ! [ -f "$dir/seen" ]; then
		: >"$dir/seen"
		reply "\"items\":[$(item 1 ',"existing":true')]"
		exit 0
	fi
	n=1
	while [ -f "$dir/$n" ]; do n=$((n + 1)); done
	echo open >"$dir/$n"
	[ "$mode" = create-fails ] && fail unavailable "gateway timeout"
	reply "\"items\":[$(item "$n")]"
	;;
reopen)
	echo open >"$dir/$id"
	reply "\"items\":[$(item "$id")]"
	;;
comment | status)
	[ -f "$dir/$id" ] || fail not_found "no item $id"
	reply "\"items\":[$(item "$id")]"
	;;
esac
