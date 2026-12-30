#!/bin/sh
# Run from a verified, private RAM staging directory on the camera.
set -eu
umask 077
exec 8>/tmp/.droprcam-install.lock
flock -n 8
hook=/mnt/dropcam/ie_auto.sh
bootstrap=/usr/bin/bootstrap.sh
hw=$(cat /mnt/dropcam/hwver)
test "$(printf '%s' "$hw" | tr -d '[:space:]')" = 3
for file in "$hook" "$bootstrap" ie_auto.sh S99dropcam-time; do
    test -s "$file"
    sh -n "$file"
done
cp -p "$bootstrap" ./bootstrap.sh
cmp "$bootstrap" ./bootstrap.sh
sh ./configure-camera-syslog.sh ./bootstrap.sh
sh ./install-server.sh stage

# Prepare all replacements on their destination filesystems before the
# first rename. Keep hard links to the old inodes until sync succeeds.
prepared=''
committed=no
finish() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    # Restore backwards. Even a failed cleanup must never interrupt rollback.
    reverse=''
    for item in $prepared; do reverse="$item $reverse"; done
    cleanup=''
    for item in $reverse; do
        dir=${item%:*}
        path=${item#*:}
        if [ "$committed" = no ] && [ -f "$dir/ready" ] && [ ! -e "$dir/new" ]; then
            if [ -e "$dir/old" ]; then
                mv -f "$dir/old" "$path" || {
                    echo "Incomplete rollback. Restore $path from $dir/old" >&2
                    continue
                }
            else
                rm -f "$path" || {
                    echo "Incomplete rollback. Inspect $path and $dir" >&2
                    continue
                }
            fi
        fi
        cleanup="$cleanup $dir"
    done
    for dir in $cleanup; do
        rm -rf "$dir" || echo "Cleanup failed. Inspect $dir" >&2
    done
    if [ "$committed" = no ]; then
        echo "Install failed. Check rollback messages before rebooting." >&2
        sync || echo 'Failed to sync rollback' >&2
    fi
    exit "$status"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

prepare() {
    src=$1
    dst=$2
    mode=$3
    test -s "$src"
    test ! -L "$dst"
    if [ -e "$dst" ]; then
        test -f "$dst"
        # Preserve running executable inodes on an unchanged reinstall.
        if cmp -s "$src" "$dst" && [ "$(stat -c '%u:%g:%a' "$dst")" = "0:0:$mode" ]; then
            return
        fi
    fi
    dir=$(mktemp -d "${dst%/*}/.droprcam.XXXXXX")
    prepared="$prepared $dir:$dst"
    if [ -e "$dst" ]; then ln "$dst" "$dir/old"; fi
    cp "$src" "$dir/new"
    cmp "$src" "$dir/new"
    chmod "$mode" "$dir/new"
    touch "$dir/ready"
}

backup() {
    if [ -e "$2" ]; then
        test -s "$2"
        sh -n "$2"
    else
        prepare "$1" "$2" 700
    fi
}

mkdir -p /usr/local/bin /root/.ssh
chown 0:0 /root/.ssh
chmod 700 /root/.ssh
backup "$hook" "$hook.pre-droprcam"
backup "$bootstrap" "$bootstrap.pre-droprcam-syslog"
prepare dropbearmulti /usr/local/bin/dropbearmulti 755
prepare hostkey /mnt/dropcam/dropbear_ed25519_host_key 600
prepare authorized_keys /root/.ssh/authorized_keys 600
prepare usb-telnet /usr/local/bin/usb-telnet 755
prepare droprcam-servers.conf /etc/droprcam-servers.conf 644
prepare bootstrap.sh "$bootstrap" 755
prepare S99dropcam-time /etc/init.d/S99dropcam-time 755
prepare droprcam /root/droprcam 755
prepare ie_auto.sh "$hook" 755

for item in $prepared; do
    mv -f "${item%:*}/new" "${item#*:}"
done
sync
committed=yes
