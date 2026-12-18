#!/bin/bash
# Two virtual cables between disposable camera and client network namespaces.
set -eu
repo=$(cd "$(dirname "$0")/.." && pwd)
[[ $EUID == 0 ]] || { echo "Run this test with sudo" >&2; exit 1; }
exec unshare --net --mount --propagation private bash -seu -- "$repo" <<'NETWORK'
work=$(mktemp -d)
pids=()
cleanup() {
    for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done
    wait || true
    rm -rf "$work"
}
trap cleanup EXIT
cc -std=gnu11 -Wall -Wextra -Werror "$1/network/usb-telnet.c" -o "$work/usb-telnet"
unshare --net sleep infinity &
peer=$!
pids+=("$peer")
for i in {1..50}; do
    [[ $(readlink "/proc/$peer/ns/net") != "$(readlink /proc/self/ns/net)" ]] && break
    sleep .05
done
[[ $(readlink "/proc/$peer/ns/net") != "$(readlink /proc/self/ns/net)" ]]
client=(nsenter -t "$peer" -n)
ip link set lo up
"${client[@]}" ip link set lo up
for iface in wlan0 usb0; do
    if [[ $iface == wlan0 ]]; then subnet=1; else subnet=75; fi
    ip link add "$iface" type veth peer name "peer-$iface"
    ip link set "peer-$iface" netns "$peer"
    ip addr add "192.168.$subnet.2/24" dev "$iface"
    ip link set "$iface" up
    "${client[@]}" ip addr add "192.168.$subnet.1/24" dev "peer-$iface"
    "${client[@]}" ip link set "peer-$iface" up
done

# Private home and key material for an actual SSH login. This mount and all
# routes disappear with the namespace. Never use the host's root credentials.
mount -t tmpfs -o mode=0700 tmpfs /root
mkdir -m 700 /root/.ssh
printf 'root:x:1:0:99999:7:::\n' > "$work/shadow"
mount --bind "$work/shadow" /etc/shadow
ssh-keygen -q -t ed25519 -N '' -f "$work/operator"
install -m 600 "$work/operator.pub" /root/.ssh/authorized_keys
dropbearkey -t ed25519 -f "$work/host" > /dev/null
dropbearkey -y -f "$work/host" | awk '/^ssh-ed25519 / {print "camera", $1, $2}' > "$work/known_hosts"
dropbear -F -E -s -j -k -p 22 -P "$work/ssh.pid" -r "$work/host" > "$work/ssh.log" 2>&1 &
pids+=("$!")

# Substitute only the Telnet session child; the production listener performs
# all socket operations. A marker confirms it accepted and dispatched the peer.
unshare --mount --propagation private sh -eu -c '
    mount -t tmpfs tmpfs /usr/sbin
    cat > /usr/sbin/telnetd <<APPLET
#!/bin/sh
test "\$*" = "-i -l /bin/sh" && echo USB-session
APPLET
    chmod 755 /usr/sbin/telnetd
    exec "$1/usb-telnet"
' test "$work" &
pids+=("$!")
for i in {1..50}; do
    [[ $(ss -Hltn 'sport = :22 or sport = :23' | wc -l) -ge 2 ]] &&
        ss -Hltn 'sport = :23' | grep -q '192.168.75.2' && break
    sleep .1
done

cat > "$work/probe.py" <<'PY'
import socket
import sys
address, expectation = sys.argv[1:]
try:
    with socket.create_connection((address, 23), timeout=3) as sock:
        assert expectation == "accept", f"unexpected Telnet at {address}"
        assert sock.makefile("rb").readline() == b"USB-session\n"
except ConnectionRefusedError:
    if expectation != "refuse":
        raise
PY
ssh_client=(ssh -n -F /dev/null -o HostKeyAlias=camera -o StrictHostKeyChecking=yes
    -o "UserKnownHostsFile=$work/known_hosts" -o GlobalKnownHostsFile=/dev/null
    -o BatchMode=yes -o IdentitiesOnly=yes -o ConnectTimeout=3 -i "$work/operator")
"${client[@]}" python3 "$work/probe.py" 192.168.75.2 accept
"${client[@]}" python3 "$work/probe.py" 192.168.1.2 refuse
[[ $("${client[@]}" "${ssh_client[@]}" root@192.168.1.2 'id -u') == 0 ]]
"${client[@]}" ip route add 192.168.75.2/32 via 192.168.1.2 dev peer-wlan0
# A working SSH control on the same detour distinguishes refusal from a bad route.
[[ $("${client[@]}" "${ssh_client[@]}" root@192.168.75.2 'id -u') == 0 ]]
"${client[@]}" python3 "$work/probe.py" 192.168.75.2 refuse
echo "USB recovery, Wi-Fi refusal, and both SSH controls passed"
NETWORK
