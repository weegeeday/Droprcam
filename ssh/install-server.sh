#!/bin/sh
# Run as root on the camera. The installer verifies the payload before invoking this.
set -eu
umask 077
server=/usr/local/bin/dropbearmulti
hostkey=/mnt/dropcam/dropbear_ed25519_host_key
auth=/root/.ssh/authorized_keys

case "$1" in
stage)
    # Work only in the private download directory. The caller holds the lock.
    chmod 755 ./dropbearmulti
    ./dropbearmulti dropbear -V
    if [ -e "$hostkey" ]; then
        cp "$hostkey" ./hostkey
        cmp "$hostkey" ./hostkey
    else
        ./dropbearmulti dropbearkey -t ed25519 -f ./hostkey >/dev/null
    fi
    ./dropbearmulti dropbearkey -y -f ./hostkey | grep '^ssh-ed25519 '
    if [ -e "$auth" ]; then
        cp "$auth" ./authorized_keys
        cmp "$auth" ./authorized_keys
    else
        : > ./authorized_keys
    fi
    # Preserve restrictions on keys already present, and ignore differences in comments.
    read -r kind blob _ < ./operator.pub
    case "$kind" in ssh-ed25519|ssh-rsa) ;; *) exit 1 ;; esac
    test -n "$blob"
    if ! awk -v kind="$kind" -v blob="$blob" '
        /^[[:space:]]*#/ { next }
        { for (i=1; i<NF; i++) if ($i==kind && $(i+1)==blob) found=1 }
        END { exit !found }' ./authorized_keys; then
        printf '\n%s %s\n' "$kind" "$blob" >> ./authorized_keys
    fi
    ;;
retire)
    # Keep both firmware command names usable, with no copy of either old executable.
    for path in /sbin/dropbear /bin/dropbearkey; do
        if [ "$(readlink "$path" || :)" != "$server" ]; then
            links=$(mktemp -d "${path%/*}/.droprcam-link.XXXXXX")
            ln -s "$server" "$links/new"
            mv -f "$links/new" "$path"
            rmdir "$links"
        fi
    done
    ;;
*) exit 2 ;;
esac
