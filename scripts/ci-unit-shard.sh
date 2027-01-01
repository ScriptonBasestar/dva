#!/bin/sh
# Print the packages of one hosted unit-test shard, one import path per line.
# Each name in `heavy` is a shard holding only internal/<name>; `rest` is every
# other package of `go list ./...`, so a new package is never left out.
set -eu
heavy="cirun cli config"
shard=${1:?usage: ci-unit-shard.sh <shard>}
module=$(go list -m)
packages=$(go list ./...)
rest=$packages
selected=
for name in $heavy; do
    package="$module/internal/$name"
    if ! printf '%s\n' "$packages" | grep -qxF "$package"; then
        echo "ERROR: unit shard package is missing: $package" >&2
        exit 1
    fi
    rest=$(printf '%s\n' "$rest" | grep -vxF "$package")
    if [ "$name" = "$shard" ]; then selected=$package; fi
done
if [ "$shard" = rest ]; then selected=$rest; fi
if [ -z "$selected" ]; then
    echo "ERROR: unknown or empty unit shard: $shard" >&2
    exit 1
fi
printf '%s\n' "$selected"
