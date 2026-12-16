#!/bin/sh
# curl -fsSL https://raw.githubusercontent.com/naorlov/pitwall/main/install.sh | sh
#
#   install.sh                install or update the latest release
#   install.sh --source       install from a clone of the repo instead, built with Go, following main
#   install.sh --uninstall    undo the install: runs `pitwall uninstall`, passing on the flags after it
#
# A folder that is already a clone is updated from source, so an install from a clone stays one.
# PITWALL_CLONE_DIR sets the install folder, and PITWALL_VERSION a release other than the latest.
set -e

releases=${PITWALL_RELEASES_URL:-https://github.com/naorlov/pitwall/releases}

say() { printf '%s\n' "$*"; }
fail() {
    say "$*" >&2
    exit 1
}

# Symlinks each file into the directory, unless what is there already resolves to that file, so a
# relative link, such as one a dotfiles repo tracks, isn't rewritten as absolute.
link_into() {
    destination=$1
    shift
    for file; do
        [ "$destination/${file##*/}" -ef "$file" ] || ln -sf "$file" "$destination/"
    done
}

fetch() {
    if command -v curl >/dev/null; then
        curl -fsSL -o "$2" "$1"
    elif command -v wget >/dev/null; then
        wget -q -O "$2" "$1"
    else
        fail "pitwall's install needs curl or wget to download the release."
    fi
}

sha256_of() {
    if command -v sha256sum >/dev/null; then
        sha256sum "$1" | cut -d' ' -f1
    elif command -v shasum >/dev/null; then
        shasum -a 256 "$1" | cut -d' ' -f1
    else
        fail "pitwall's install needs sha256sum or shasum to check the download."
    fi
}

platform() {
    case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) fail "pitwall runs on Linux and macOS, not $(uname -s). On Windows, install it in WSL." ;;
    esac
    case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "pitwall has no build for $(uname -m); install it from source with: sh install.sh --source" ;;
    esac
    # A shell under Rosetta reports x86_64 on an Apple silicon Mac, which runs the arm64 build natively.
    if [ "$os/$arch" = darwin/amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null)" = 1 ]; then
        arch=arm64
    fi
}

# Downloads the release's tarball for this machine into $work, checked against its checksums.txt, and
# unpacks it into $work/release.
download_release() {
    platform
    if [ -n "$PITWALL_VERSION" ]; then
        sums_url=$releases/download/v${PITWALL_VERSION#v}/checksums.txt
    else
        sums_url=$releases/latest/download/checksums.txt
    fi
    fetch "$sums_url" "$work/checksums.txt" || fail "Couldn't download $sums_url"
    # The latest release's checksums.txt names its tarballs, and so its version.
    line=$(grep "  pitwall_[^ ]*_${os}_${arch}\.tar\.gz\$" "$work/checksums.txt" || true)
    [ -n "$line" ] || fail "The release has no build for $os/$arch."
    sum=${line%%  *}
    tarball=${line#*  }
    version=${tarball#pitwall_}
    version=${version%_"${os}"_"${arch}".tar.gz}
    say "Downloading pitwall $version for $os/$arch."
    fetch "$releases/download/v$version/$tarball" "$work/$tarball" || fail "Couldn't download $tarball"
    [ "$(sha256_of "$work/$tarball")" = "$sum" ] || fail "$tarball doesn't match the release's checksums.txt; nothing was installed."
    mkdir "$work/release"
    tar -xzf "$work/$tarball" -C "$work/release"
}

# Whether the folder holds anything but a release, which installing a release would replace.
holds_other_files() {
    [ -e "$1/go.mod" ] && return 0
    [ -x "$1/build/pitwall" ] && return 1
    for file in "$1"/* "$1"/.[!.]*; do
        case ${file##*/} in '*' | '.[!.]*') ;; *) return 0 ;; esac
    done
    return 1
}

install_release() {
    if holds_other_files "$dir"; then
        fail "$dir has files that aren't a pitwall release's; move them, or set PITWALL_CLONE_DIR to another folder."
    fi
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    download_release
    # The new release takes the old one's place whole, as `pitwall update` does; a pane running the
    # old binary keeps running, and restarts onto the new one.
    mkdir -p "${dir%/*}"
    mv "$work/release" "$dir.new-$$"
    if [ -e "$dir" ]; then
        mv "$dir" "$dir.old-$$"
    fi
    mv "$dir.new-$$" "$dir"
    rm -rf "$dir.old-$$"
}

install_source() {
    if [ -e "$dir/.git" ]; then
        git -C "$dir" pull -q --ff-only
    elif holds_other_files "$dir" || [ -x "$dir/build/pitwall" ]; then
        fail "$dir holds files but no clone of pitwall, such as a release install; uninstall it first, or set PITWALL_CLONE_DIR to another folder for the clone."
    else
        git clone -q https://github.com/naorlov/pitwall "$dir"
    fi
    if ! command -v go >/dev/null; then
        fail "pitwall needs Go 1.26 or newer to build; install it from https://go.dev/dl, then run this again."
    fi
    (cd "$dir" && go build -o build/pitwall ./cmd/pitwall && go build -o build/garage ./cmd/garage)
}

link_binary() {
    mkdir -p ~/.claude/bin "${XDG_STATE_HOME:-$HOME/.local/state}/pitwall"
    # Link garage only if this install built it, as pitwall setup does.
    set -- "$dir/build/pitwall"
    if [ -e "$dir/build/garage" ]; then
        set -- "$@" "$dir/build/garage"
    fi
    set -- "$@" "$dir/bin/pitwall-inbox-wait"
    link_into ~/.claude/bin "$@"
    # Also on PATH, so `pitwall` runs from anywhere: the first of these that is on PATH and
    # writable, never with sudo.
    bin_dir=
    for candidate in /usr/local/bin "$HOME/.local/bin" "$HOME/bin"; do
        case ":$PATH:" in *":$candidate:"*) [ -w "$candidate" ] && bin_dir=$candidate && break ;; esac
    done
    if [ -n "$bin_dir" ]; then
        link_into "$bin_dir" "$@"
    else
        say "No writable directory on PATH among /usr/local/bin, ~/.local/bin and ~/bin; run pitwall as ~/.claude/bin/pitwall, or add ~/.claude/bin to PATH."
    fi
}

uninstall() {
    # Run as `curl … | sh`, stdin is the pipe, so uninstall asks its question on the terminal.
    if [ ! -t 0 ] && (exec </dev/tty) 2>/dev/null; then
        exec </dev/tty
    fi
    for candidate in "$dir/build/pitwall" "$(command -v pitwall || true)" ~/.claude/bin/pitwall; do
        if [ -n "$candidate" ] && [ -x "$candidate" ]; then
            exec "$candidate" uninstall "$@"
        fi
    done
    # No pitwall left to run its uninstall: run the latest release's.
    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT
    download_release
    "$work/release/build/pitwall" uninstall "$@"
}

main() {
    dir=${PITWALL_CLONE_DIR:-$HOME/.local/share/pitwall}
    from=release
    case $1 in
    --source) from=source ;;
    --uninstall)
        shift
        uninstall "$@"
        return
        ;;
    -h | --help)
        say "usage: install.sh [--source | --uninstall [pitwall uninstall's flags]]"
        return
        ;;
    "") ;;
    *) fail "install.sh takes --source, --uninstall or nothing, not $1" ;;
    esac
    [ -e "$dir/.git" ] && from=source

    "install_$from"
    link_binary
    "$dir/build/pitwall" setup

    # Sessions from before session folders keep their files side by side in the state dir, as <id>.md.
    if ls "${XDG_STATE_HOME:-$HOME/.local/state}"/pitwall/*.md >/dev/null 2>&1; then
        say "The state dir still has files laid out as before session folders: stop every pitwall pane and agent session, then run: pitwall migrate"
    fi
    say "pitwall installed. Ask the agent to watch the status, then run: pitwall"
}

# All of it is read before any of it runs, so `curl … | sh` never runs half a script, and nothing it
# starts can read the rest of the script from stdin.
main "$@"
