#!/bin/bash
set -eo pipefail

echo "=========================================="
echo "    Droprcam Network Installation Script  "
echo "=========================================="

if [ ! -f "droprcam" ]; then
    echo "[-] Error: 'droprcam' binary not found!"
    echo "    Please run ./setup.sh to build it first."
    exit 1
fi

ROOT_DIR=$(CDPATH='' cd -- "$(dirname "$0")" && pwd)
IE_SRC="$ROOT_DIR/../Dropcam-Rooter/ie_auto.sh"

check_pro_payloads() {
    if [[ ! -x build/ssh/dropbearmulti || ! -x build/usb-telnet ]]; then
        echo "[-] Missing Droprcam, Dropbear, or USB Telnet build output."
        echo "    Please run ./setup.sh to build it first."
        exit 1
    fi
    if [ ! -f "$IE_SRC" ]; then
        echo "[-] Error: Patched boot script not found at $IE_SRC"
        exit 1
    fi

    # Refuse to ship a boot script that lost the Pro Wi-Fi fixes or model detection.
    for needle in \
        "wpa_supplicant_wrapper" \
        "set power_save off" \
        "wpa_cli -i wlan0" \
        "sleep 3600" \
        "HWVER="
    do
        if ! grep -q "$needle" "$IE_SRC"; then
            echo "[-] Error: $IE_SRC is missing '$needle'."
            echo "    This camera needs Dropcam-Rooter 7814ca4 or a compatible hook. See README.md."
            exit 1
        fi
    done
}

read -r -p "Camera IP [192.168.75.2 over USB; Wi-Fi only for legacy first installs]: " CAM_IP
CAM_IP=${CAM_IP:-192.168.75.2}

# Get the host's IP address (used for the python HTTP server)
if [[ $CAM_IP == 192.168.75.2 ]]; then
    # shellcheck source=network/host-usb.sh
    source "$ROOT_DIR/network/host-usb.sh"
    "$ROOT_DIR/network/setup-host-usb0.sh" --auto
    HOST_IP=192.168.75.1
    if ! verified_usb_route "$CAM_IP" "$HOST_IP" >/dev/null; then
        echo "USB deployment needs a direct USB gadget route to $CAM_IP from $HOST_IP/24." >&2
        exit 1
    fi
else
    route=$(ip -4 -o route get to "$CAM_IP")
    HOST_IP=$(sed -n 's/.*src \([0-9.]\+\).*/\1/p' <<< "$route")
fi

if [ -z "$HOST_IP" ]; then
    echo "[-] Error: Could not determine host IP address."
    exit 1
fi

# Keep the session log, SSH pin and FIFO outside the HTTP document root.
work=$(mktemp -d)
SERVE_DIR="$work/files"
REMOTE_LOG="$work/session.log"
ssh_pin="$work/known_hosts"
FIFO="$work/input"
HTTP_PID=""
TELNET_PID=""

cleanup() {
    exec 3>&-
    if [ -n "$TELNET_PID" ]; then
        kill "$TELNET_PID" 2>/dev/null || true
        wait "$TELNET_PID" 2>/dev/null || true
    fi
    if [ -n "$HTTP_PID" ]; then
        kill "$HTTP_PID" 2>/dev/null || true
        wait "$HTTP_PID" 2>/dev/null || true
    fi
    rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP PIPE
mkdir "$SERVE_DIR"
mkfifo "$FIFO"
cp droprcam "$SERVE_DIR/"
binary_size=$(wc -c < "$SERVE_DIR/droprcam")
test "$binary_size" -gt 0

start_server() {
    echo "[+] Starting temporary HTTP server on $HOST_IP:8000..."
    python3 -m http.server 8000 --bind "$HOST_IP" --directory "$SERVE_DIR" 3>&- > /dev/null 2>&1 &
    HTTP_PID=$!
    for _ in {1..10}; do
        sleep 0.3
        if ! kill -0 "$HTTP_PID" 2>/dev/null; then break; fi
        if curl -sf -o /dev/null --max-time 3 "http://$HOST_IP:8000/droprcam"; then
            return
        fi
    done
    echo "[-] Could not serve the Droprcam binary on $HOST_IP:8000." >&2
    exit 1
}

echo "[+] Connecting to camera at $CAM_IP via telnet..."
# GNU telnet closes the session as soon as stdin hits EOF, and this camera's
# telnetd then tears the shell down before it runs the line. Hold the fifo
# open until the camera reboots.
stdbuf -o0 telnet "$CAM_IP" <"$FIFO" >"$REMOTE_LOG" &
TELNET_PID=$!
exec 3>"$FIFO"

prompt_ready=0
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
    # The shell prompt may have trailing spaces and no newline. Ignore banner text.
    if tail -n 1 "$REMOTE_LOG" 2>/dev/null | grep -Eq '#[[:space:]]*$'; then
        prompt_ready=1
        break
    fi
    if ! kill -0 "$TELNET_PID" 2>/dev/null; then
        break
    fi
    sleep 0.25
done

if [ "$prompt_ready" -ne 1 ]; then
    echo "[-] Camera Telnet prompt unavailable. On an updated camera, connect over usb0 at 192.168.75.2."
    exit 1
fi

# Marker must be the whole remote output line. The shell also echoes the
# command, and that longer line must not count as success. Carriage returns
# come from the telnet pty.
wait_for_exact() {
    local marker="$1" tries="$2" i=0
    while [ "$i" -lt "$tries" ]; do
        if tr -d '\r' < "$REMOTE_LOG" | grep -Fx "$marker" >/dev/null; then
            return 0
        fi
        if ! kill -0 "$TELNET_PID" 2>/dev/null; then
            return 1
        fi
        i=$((i + 1))
        sleep 1
    done
    return 1
}

run_remote() {
    local marker="$1" tries="$2" command="$3"
    printf '%s\n' "$command && echo $marker" >&3
    if ! wait_for_exact "$marker" "$tries"; then
        echo "[-] Error: Camera did not confirm '$marker'."
        if [[ $marker == DROPRCAM_INSTALL_OK ]]; then
            echo "    Install state unknown. Verify installed files and backups before rebooting."
        fi
        echo "    Last telnet output:"
        tr -d '\r' < "$REMOTE_LOG" | tail -n 40
        exit 1
    fi
}

# A confirmed empty file selects the legacy profile. A failed probe must
# never silently select the HD installer on a Pro camera.
# The single-quoted expressions in run_remote execute on the camera.
# shellcheck disable=SC2016
run_remote HWVER_OK 10 'hw=$(cat /mnt/dropcam/hwver) && boot=$(cat /proc/sys/kernel/random/boot_id) && printf "HWVER=[%s]\nBOOT_ID=%s\n" "$hw" "$boot"'
response=$(tr -d '\r' < "$REMOTE_LOG" | sed -n 's/^HWVER=\[[[:blank:]]*\([^][:space:]]*\)[[:blank:]]*\]$/HWVER=[\1]/p')
boot_id=$(tr -d '\r' < "$REMOTE_LOG" | sed -n 's/^BOOT_ID=//p')
uuid='[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}'
if [[ -z $response || $response == *$'\n'* || ! $boot_id =~ ^$uuid$ ]]; then
    echo "[-] Camera did not report a valid hardware version and boot ID." >&2
    exit 1
fi

wait_for_reboot() {
    local health
    echo "[+] Waiting for a new boot and the Droprcam health endpoint..."
    sleep 15
    for _ in {1..40}; do
        # A reboot may recreate the USB gadget. Recheck the new route before
        # trusting a response from the camera address.
        if [[ $CAM_IP == 192.168.75.2 ]] &&
           ! verified_usb_route "$CAM_IP" "$HOST_IP" >/dev/null 2>&1; then
            sleep 3
            continue
        fi
        if health=$(curl --noproxy '*' -fs --max-time 2 "http://$CAM_IP:8080/health") &&
           [[ $health =~ ^droprcam\ $uuid$ && $health != "droprcam $boot_id" ]]; then
            echo "[+] Verified Droprcam on a new boot."
            return
        fi
        sleep 3
    done
    echo "[-] Cannot confirm a new boot running Droprcam at $CAM_IP." >&2
    exit 1
}

if [[ $response != 'HWVER=[3]' ]]; then
    echo "[+] $response. Installing the daemon only, with the HD boot command and plain reboot."
    start_server
    run_remote HD_DOWNLOAD_OK 120 "wget -O /tmp/droprcam http://$HOST_IP:8000/droprcam && test -s /tmp/droprcam && test \"\$(wc -c < /tmp/droprcam)\" -eq $binary_size && chmod 755 /tmp/droprcam"
    # Older sibling hooks also mention /root/droprcam in a Pro-only block.
    # Recognize the upstream line and the earlier unconditional fork loop.
    # shellcheck disable=SC2016
    run_remote HD_INSTALL_OK 30 '(
        hook=/mnt/dropcam/ie_auto.sh
        loop="(while true; do /root/droprcam; sleep 5; done) &"
        test -s "$hook" && sh -n "$hook" || exit 1
        # Recognize the complete trailing blocks emitted by upstream and
        # earlier shared hooks. Never assume a nested command is active on HD.
        nl=$(printf "\nx")
        nl=${nl%x}
        body=$(sed -e "s/^[[:space:]]*//" -e "s/[[:space:]]*\$//" -e "/^#/d" -e "/^\$/d" "$hook") || exit 1
        body="$nl$body"
        block="(${nl}while true; do${nl}/root/droprcam${nl}sleep 5${nl}done${nl}) &${nl}fi"
        legacy="if [ -x /root/droprcam ]; then$nl$block"
        gated="if [ \"\$HWVER\" = \"3\" ] && [ -x /root/droprcam ]; then$nl$block"
        append=yes
        case "$body" in
            *"$nl$loop") body=${body%"$nl$loop"}; append=no ;;
            *"$nl$legacy") body=${body%"$nl$legacy"}; append=no ;;
        esac
        body=${body%"$nl$gated"}
        case "$body" in
            *droprcam*) echo "Ambiguous HD startup. Previous daemon retained." >&2; exit 1 ;;
        esac
        cp /tmp/droprcam /root/.droprcam.new &&
        chmod 755 /root/.droprcam.new &&
        mv -f /root/.droprcam.new /root/droprcam || exit 1
        killall droprcam 2>/dev/null || :
        sleep 1
        if [ "$append" = yes ]; then
            printf "\n%s\n" "$loop" >> "$hook" || exit 1
        fi
        sync
    )'
    printf '%s\n' "reboot" >&3
    wait_for_reboot
    exit 0
fi

echo "[+] Hardware version 3 (Dropcam Pro v3). Using the Pro v3 installer."
check_pro_payloads
pubkey=${DROPRCAM_SSH_PUBKEY:-"$HOME/.ssh/id_ed25519.pub"}
if [[ -z ${DROPRCAM_SSH_PUBKEY:-} && ! -f $pubkey ]]; then pubkey="$HOME/.ssh/id_rsa.pub"; fi
DROPRCAM_SSH_PUBKEY="$pubkey" "$ROOT_DIR/ssh/operator-key.sh" > "$SERVE_DIR/operator.pub"
identity=$pubkey
if [[ $pubkey == *.pub && -f ${pubkey%.pub} ]]; then identity=${pubkey%.pub}; fi
cp build/ssh/dropbearmulti build/usb-telnet ssh/install-server.sh "$SERVE_DIR/"
"$ROOT_DIR/network/prepare-boot-hook.sh" "$IE_SRC" > "$SERVE_DIR/ie_auto.sh"
sh -n "$SERVE_DIR/ie_auto.sh"
python3 "$ROOT_DIR/logging/configure-servers.py" --use-saved > "$SERVE_DIR/droprcam-servers.conf"
cp "$ROOT_DIR/logging/configure-camera-syslog.sh" "$SERVE_DIR/configure-camera-syslog.sh"
cat "$SERVE_DIR/droprcam-servers.conf"
cp "$ROOT_DIR/logging/S99dropcam-time" "$SERVE_DIR/S99dropcam-time"
sh -n "$SERVE_DIR/S99dropcam-time"

cp network/install-pro.sh "$SERVE_DIR/"
start_server

# The shell owns the temporary directory until commit or disconnect.
# shellcheck disable=SC2016
run_remote SSH_STAGE_OK 15 'stage=$(umask 077; mktemp -d /tmp/droprcam.XXXXXX) && trap "rm -rf $stage" EXIT && cd "$stage"'
for payload in dropbearmulti operator.pub install-server.sh usb-telnet droprcam ie_auto.sh \
               droprcam-servers.conf configure-camera-syslog.sh S99dropcam-time install-pro.sh; do
    digest=$(sha256sum "$SERVE_DIR/$payload" | cut -d ' ' -f1)
    run_remote "FILE_${payload//[^a-zA-Z]/_}_OK" 120 \
        "wget -O '$payload' 'http://$HOST_IP:8000/$payload' && echo '$digest  $payload' | sha256sum -c -"
done
run_remote DROPRCAM_INSTALL_OK 120 'sh install-pro.sh'
# Pin the key from the provisioning channel for the authenticated post-reboot check.
awk '{sub(/\r$/, "")} /^ssh-ed25519 [A-Za-z0-9+\/=]+ / {print $1, $2}' "$REMOTE_LOG" | tail -1 > "$ssh_pin"
ssh-keygen -lf "$ssh_pin"
sed -i "s/^/$CAM_IP /" "$ssh_pin"
camera_ssh=(ssh -T -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=8
    -o UserKnownHostsFile="$ssh_pin" -o GlobalKnownHostsFile=/dev/null -o IdentitiesOnly=yes
    -i "$identity" "root@$CAM_IP")

# Plain `reboot` is BusyBox and segfaults on this firmware, so the camera
# stays up and Droprcam never starts. `reboot -f` uses the reboot syscall.
printf '%s\n' "reboot -f" >&3

wait_for_reboot

# Only retire the legacy executables after a successful login on the new port 22.
# Check the UID on the camera.
# shellcheck disable=SC2016
"${camera_ssh[@]}" 'test "$(id -u)" = 0 && sh -s -- retire && sync && /sbin/dropbear -V' < "$ROOT_DIR/ssh/install-server.sh"
# The gadget can appear after Wi-Fi on a first installation.
"${camera_ssh[@]}" 'sh -s' <<'CAMERA'
for attempt in $(seq 1 30); do
    listeners=$(netstat -lntp | awk '$4 ~ /:23$/ {sub(/^[0-9]+\//, "", $7); print $4, $7}')
    case "$listeners" in
        "192.168.75.2:23 usb-telnet") exit 0 ;;
        "") sleep 2 ;;
        *) echo "Unexpected Telnet listener: $listeners" >&2; exit 1 ;;
    esac
done
echo "USB Telnet did not start at 192.168.75.2:23" >&2
exit 1
CAMERA
echo "[✓] Verified usb-telnet is the sole port 23 listener at 192.168.75.2."
echo "[✓] Verified public-key SSH on $CAM_IP:22 and replaced the legacy Dropbear executables."
echo "[✓] Installation script finished!"
echo "[✓] Droprcam is successfully running and the API is reachable!"
