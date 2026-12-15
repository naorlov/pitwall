#!/bin/sh
# Runs a command in a fresh container of CI's image, on the checkout in the current folder:
#   ci/run.sh [--build-image] [--network=none] [-e NAME]... <command>...
# --build-image builds the image first; -e passes a variable of the job's environment in.
set -e
image=localhost/pitwall-ci
options=
while :; do
    case $1 in
    --build-image) podman build -q -t "$image" -f ci/Containerfile . >/dev/null ;;
    --network=*) options="$options $1" ;;
    -e) options="$options -e $2" && shift ;;
    *) break ;;
    esac
    shift
done
# shellcheck disable=SC2086 # the options are split on purpose
exec podman run --rm --init $options -v "$PWD:/src:Z" -w /src "$image" "$@"
