#!/bin/bash
# Run as root so installer ownership checks use the same IDs as the camera.
set -eu
repo=$(cd "$(dirname "$0")/.." && pwd)
[[ $EUID == 0 ]] || { echo "Run this test with sudo" >&2; exit 1; }
libs=()
if [[ -d /lib64 ]]; then libs+=(--ro-bind /lib64 /lib64); fi
bwrap --unshare-all --die-with-parent --ro-bind /usr /usr \
    --ro-bind /lib /lib "${libs[@]}" --symlink usr/bin /bin --symlink usr/sbin /sbin \
    --ro-bind /etc/alternatives /etc/alternatives --dev /dev --proc /proc --tmpfs /tmp --tmpfs /root --tmpfs /usr/local/bin \
    --dir /mnt/dropcam --dir /etc/init.d --ro-bind-data 3 /install-server.sh \
    --ro-bind-data 4 /configure-camera-syslog.sh \
    --ro-bind-data 5 /install-pro.sh \
    /bin/sh -eu 3<"$repo/ssh/install-server.sh" 4<"$repo/logging/configure-camera-syslog.sh" 5<"$repo/network/install-pro.sh" <<'CAMERA'
mkdir /tmp/stage
cd /tmp/stage
cp /install-server.sh /configure-camera-syslog.sh .
# /usr is mounted read-only. Move just the firmware bootstrap into the sandbox.
sed 's|/usr/bin/bootstrap.sh|/tmp/firmware.sh|' /install-pro.sh > install-pro.sh
echo 3 > /mnt/dropcam/hwver
echo 'syslogd -S' > /tmp/firmware.sh
echo '# original boot' > /mnt/dropcam/ie_auto.sh
for file in ie_auto.sh droprcam usb-telnet droprcam-servers.conf S99dropcam-time; do
    echo "# replacement $file" > "$file"
done
mkdir /tmp/mock
cat > /tmp/mock/cp <<'STUB'
#!/bin/sh
if [ "$1" = droprcam ]; then
    echo cp > /tmp/fault
    echo "No space left on device" >&2
    exit 1
fi
exec /bin/cp "$@"
STUB
cat > /tmp/mock/mv <<'STUB'
#!/bin/sh
case "$2:$3" in
    */new:/mnt/dropcam/ie_auto.sh)
        test -f /root/droprcam && echo mv > /tmp/fault
        exit 1 ;;
esac
exec /bin/mv "$@"
STUB
cat > /tmp/mock/rm <<'STUB'
#!/bin/sh
if [ "$1" = -rf ] && [ "$(cat /tmp/fault 2>/dev/null)" = mv ] && [ ! -f /tmp/leftover ]; then
    echo "$2" > /tmp/leftover
    exit 1
fi
exec /bin/rm "$@"
STUB
chmod 755 /tmp/mock/*
# Debian splits the two native applets. Use its real key generator in the sandbox.
cat > dropbearmulti <<'APPLET'
#!/bin/sh
applet=$1
shift
case "$applet" in
    dropbear) exec /usr/sbin/dropbear "$@" ;;
    dropbearkey) exec /usr/bin/dropbearkey "$@" ;;
    *) exit 1 ;;
esac
APPLET
chmod 755 dropbearmulti
# dropbearkey can generate operator fixtures without a system user database.
make_key() {
    dropbearkey -t ed25519 -f "$1" >/dev/null
    dropbearkey -y -f "$1" | awk '/^ssh-ed25519 / { print $1, $2 }' > "$1.pub"
}
make_key first
make_key second
cp first.pub operator.pub
for fault in cp mv; do
    rm -f /tmp/fault hostkey hostkey.pub
    if PATH=/tmp/mock:$PATH sh install-pro.sh 2>/tmp/errors; then echo "Unexpected success"; exit 1; fi
    cat /tmp/errors
    if [ "$fault" = mv ]; then
        leftover=$(cat /tmp/leftover)
        test -d "$leftover"
        grep -F "Cleanup failed. Inspect $leftover" /tmp/errors
    fi
    grep -Fx "$fault" /tmp/fault
    grep -Fx '# original boot' /mnt/dropcam/ie_auto.sh
    grep -Fx 'syslogd -S' /tmp/firmware.sh
    for target in /root/droprcam /root/.ssh/authorized_keys /usr/local/bin/dropbearmulti \
                  /mnt/dropcam/ie_auto.sh.pre-droprcam /tmp/firmware.sh.pre-droprcam-syslog \
                  /mnt/dropcam/dropbear_ed25519_host_key /etc/droprcam-servers.conf \
                  /usr/local/bin/usb-telnet /etc/init.d/S99dropcam-time; do
        test ! -e "$target"
    done
    rm "/tmp/mock/$fault"
done
rm -f hostkey hostkey.pub
sh install-pro.sh
grep -Fx '# original boot' /mnt/dropcam/ie_auto.sh.pre-droprcam
grep -Fx 'syslogd -S' /tmp/firmware.sh.pre-droprcam-syslog
cmp ie_auto.sh /mnt/dropcam/ie_auto.sh
cmp droprcam /root/droprcam
auth=/root/.ssh/authorized_keys
host=/mnt/dropcam/dropbear_ed25519_host_key
grep -Fx "$(cat first.pub)" "$auth"
dropbearkey -y -f "$host" | grep '^ssh-ed25519 '
cp "$host" /tmp/original-host-key

# Reinstall with a new operator while preserving the original operator's options.
printf 'no-port-forwarding %s first operator\n' "$(cat first.pub)" > "$auth"
cp second.pub operator.pub
chmod 755 /root/.ssh
chmod 644 "$auth" "$host"
sh install-pro.sh
grep -Fx "no-port-forwarding $(cat first.pub) first operator" "$auth"
test "$(grep -Fxc "$(cat second.pub)" "$auth")" = 1
cp "$auth" /tmp/expected
cp first.pub operator.pub
sh install-pro.sh
cmp /tmp/expected "$auth"
cmp /tmp/original-host-key "$host"
test "$(stat -c '%u:%g %a' /root/.ssh)" = '0:0 700'
for f in "$auth" "$host"; do test "$(stat -c '%u:%g %a' "$f")" = '0:0 600'; done
echo "SSH provisioning and repeat installation passed"
CAMERA
