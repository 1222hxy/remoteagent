#!/bin/sh
# Keep all actions inside one function so a truncated download cannot start it.
install_remoteagent_host() {
    set -eu
    case "$(uname -s):$(uname -m)" in
        Linux:x86_64|Linux:amd64) ;;
        *) echo 'This installer requires Linux x86_64.' >&2; return 1 ;;
    esac
    if [ -e ./ra-bin ] || [ -L ./ra-bin ]; then
        echo 'ra-bin already exists. Open an empty folder or start your existing installation with ./ra-bin/ra-host serve' >&2
        return 1
    fi

    stage=$(mktemp -d './.ra-install.XXXXXXXX')
    trap 'rm -rf -- "$stage"' EXIT
    trap 'exit 1' HUP INT TERM
    archive="$stage/host.tgz"
    echo "Downloading RemoteAgent for Linux x86_64 to $PWD/ra-bin"
    fetch_remoteagent_host() {
        if command -v curl >/dev/null 2>&1 && curl -fSL --connect-timeout 15 -o "$archive" "$1"; then
            return 0
        fi
        command -v wget >/dev/null 2>&1 && wget -O "$archive" "$1"
    }
    if ! fetch_remoteagent_host 'https://ra.cocoseek.xyz/dl/linux'; then
        echo 'Download failed. Retrying from GitHub Releases.' >&2
        fetch_remoteagent_host 'https://github.com/1222hxy/remoteagent/releases/latest/download/ra-host-linux-amd64.tgz' || return 1
    fi
    tar -xzf "$archive" -C "$stage"
    if [ ! -f "$stage/ra-bin/ra-host" ] || [ ! -x "$stage/ra-bin/ra-host" ]; then
        echo 'The package does not contain an executable ra-host.' >&2
        return 1
    fi
    mv -T "$stage/ra-bin" ./ra-bin
    rm -f "$archive"
    rmdir "$stage"
    trap - EXIT HUP INT TERM
    echo 'Starting ra-host on 127.0.0.1:8942. Press Ctrl+C to stop.'
    exec ./ra-bin/ra-host serve --listen 127.0.0.1:8942 --advertise=false
}

install_remoteagent_host
