#!/bin/sh
# Registers basilisk's two self-hosted runners for naorlov/pitwall, each under a user of its own:
#   sh ci/register-linux-runners.sh
# Run it as yourself, not with sudo: the GitHub calls use your gh login, which needs admin on the repo,
# and only the steps that need root run under sudo, which asks for your password once.
# pitwall-ci-trusted takes main and tags; pitwall-ci-untrusted takes pull requests. Each runs as a system
# service, with rootless podman and the CI image built for its user. Run again, it skips what is there.
set -eu

repo=naorlov/pitwall
host=$(hostname -s)

[ "$(id -u)" != 0 ] || { echo "Run it as yourself, without sudo: sh $0" >&2; exit 1; }
gh auth status >/dev/null 2>&1 || { echo "gh has no login; run gh auth login first." >&2; exit 1; }
sudo -v

# The arm64 job runs arm64 containers under qemu.
if ! [ -e /proc/sys/fs/binfmt_misc/qemu-aarch64 ]; then
    echo "Installing qemu for the arm64 job"
    sudo dnf -y -q install qemu-user-static-aarch64
    sudo systemctl restart systemd-binfmt
fi

runner_version=$(gh api repos/actions/runner/releases/latest --jq .tag_name)
runner_version=${runner_version#v}
tarball=actions-runner-linux-x64-$runner_version.tar.gz
sha=$(gh api repos/actions/runner/releases/latest --jq .body | sed -n 's/.*BEGIN SHA linux-x64 -->\([0-9a-f]*\)<.*/\1/p')
[ -n "$sha" ] || { echo "The runner's release notes give no checksum for $tarball." >&2; exit 1; }
download_dir=$(mktemp -d)
trap 'rm -rf "$download_dir"' EXIT
echo "Downloading the actions runner $runner_version"
curl -fsSL -o "$download_dir/$tarball" "https://github.com/actions/runner/releases/download/v$runner_version/$tarball"
echo "$sha  $download_dir/$tarball" | sha256sum -c --quiet
# The runners' users unpack it from here.
chmod -R a+rX "$download_dir"

subid_start=1100000000
for trust in trusted untrusted; do
    user=pitwall-ci-$trust
    subid_start=$((subid_start + 100000000))
    runner_name=$host-$trust
    echo "== $user"
    id "$user" >/dev/null 2>&1 || sudo useradd --create-home --shell /bin/bash "$user"
    home=$(getent passwd "$user" | cut -d: -f6)
    uid=$(id -u "$user")
    # Rootless podman needs subordinate ids and a runtime dir that outlives logins.
    grep -q "^$user:" /etc/subuid ||
        sudo usermod --add-subuids "$subid_start-$((subid_start + 65535))" --add-subgids "$subid_start-$((subid_start + 65535))" "$user"
    sudo loginctl enable-linger "$user"
    for _ in 1 2 3 4 5 6 7 8 9 10; do [ -d "/run/user/$uid" ] && break; sleep 1; done

    # The runner's home is closed to other users, so everything in it runs as the runner's user.
    as_runner_user() { sudo -u "$user" -H env XDG_RUNTIME_DIR="/run/user/$uid" "$@"; }
    runner_dir=$home/actions-runner
    if ! as_runner_user test -e "$runner_dir/.runner"; then
        as_runner_user mkdir -p "$runner_dir"
        as_runner_user tar -xzf "$download_dir/$tarball" -C "$runner_dir"
        token=$(gh api -X POST "repos/$repo/actions/runners/registration-token" --jq .token)
        as_runner_user sh -c 'cd "$1" && shift && exec ./config.sh "$@"' sh "$runner_dir" \
            --unattended --replace --url "https://github.com/$repo" --token "$token" \
            --name "$runner_name" --labels "$trust" --work _work
        # The service has no login session, so podman is told where the user's runtime dir is.
        echo "XDG_RUNTIME_DIR=/run/user/$uid" | as_runner_user tee -a "$runner_dir/.env" >/dev/null
    else
        echo "$runner_name is registered already"
    fi
    # svc.sh install writes runsvc.sh, the script the service runs, and the unit, named in .service.
    if ! as_runner_user test -e "$runner_dir/.service"; then
        sudo sh -c 'cd "$1" && ./svc.sh install "$2"' sh "$runner_dir" "$user"
    fi
    # SELinux won't let systemd run a script labelled as a home folder's file.
    if command -v semanage >/dev/null && [ "$(getenforce 2>/dev/null)" != Disabled ]; then
        sudo semanage fcontext -a -t bin_t "$runner_dir/runsvc.sh" 2>/dev/null || true
        sudo restorecon "$runner_dir/runsvc.sh"
    fi
    sudo sh -c 'cd "$1" && ./svc.sh start' sh "$runner_dir"

    echo "Building the CI image for $user"
    as_runner_user sh -c '
        set -e
        src=$(mktemp -d)
        trap "rm -rf \"$src\"" EXIT
        git clone -q --depth 1 "https://github.com/$1" "$src/pitwall"
        cd "$src/pitwall" && podman build -q -t localhost/pitwall-ci -f ci/Containerfile . >/dev/null' sh "$repo"
done

# A pull request from anyone outside the repo waits for the maintainer's approval before it runs here.
gh api -X PUT "repos/$repo/actions/permissions/fork-pr-contributor-approval" \
    -f approval_policy=all_external_contributors >/dev/null

echo
gh api "repos/$repo/actions/runners" --jq '.runners[] | "\(.name)  \(.status)  \([.labels[].name] | join(","))"'
