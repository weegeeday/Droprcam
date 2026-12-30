#!/bin/bash
set -euo pipefail
export LC_ALL=C

# shellcheck source=network/host-usb.sh
source "$(dirname "$0")/host-usb.sh"
address=192.168.75.1/24
camera=192.168.75.2
if iface=$(verified_usb_route "$camera" "${address%/*}"); then
    echo "Using existing USB route on $iface."
    exit 0
fi
# A CDC or RNDIS driver can also belong to a phone or another adapter.
# Never persist changes inferred from the number of attached USB devices.
iface=${DROPCAM_USB_IFACE:-}
if [[ -z $iface ]]; then
    echo "Set DROPCAM_USB_IFACE to select a gadget for NetworkManager setup." >&2
    if [[ ${1:-} == --auto ]]; then exit 0; fi
    exit 1
fi
if ! usb_gadget "$iface"; then
    echo "Selected interface is not a USB Ethernet gadget." >&2
    exit 1
fi
if [[ ${1:-} == --auto && $(nmcli -t -f RUNNING general status 2>/dev/null) != running ]]; then
    echo "Skipping the host USB profile because NetworkManager is unavailable."
    exit 0
fi
addresses=$(ip -4 -o addr show)
if ! usb_isolated "$iface" || ! awk -v dev="$iface" '
    $3 == "inet" && (($2 == dev && /scope global/) || $4 ~ /^192[.]168[.]75[.]/) {exit 1}
' <<<"$addresses"; then
    echo "Refusing to replace an existing address or route on $iface." >&2
    exit 1
fi
profile=dropcam-$iface

nm_write() {
    if (( EUID == 0 )); then
        nmcli "$@"
    else
        sudo nmcli "$@"
    fi
}

# On a repeat build, a correctly configured and active profile needs no privilege.
connections=$(nmcli -t -f NAME,UUID connection show)
uuid=$(awk -F: -v name="$profile" '$1 == name {print $2}' <<< "$connections")
settings=(connection.autoconnect yes connection.autoconnect-priority 50
          ipv4.method manual ipv4.addresses "$address" ipv4.gateway ""
          ipv4.never-default yes ipv6.method link-local ipv6.never-default yes)
changed=false
if [[ -z $uuid ]]; then
    nm_write connection add type ethernet ifname "$iface" con-name "$profile" "${settings[@]}"
    uuid=$(nmcli -g connection.uuid connection show id "$profile")
else
    if [[ $uuid == *$'\n'* || $(nmcli -g connection.type connection show uuid "$uuid") != 802-3-ethernet ]]; then
        echo "Expected a single Ethernet profile named $profile." >&2
        exit 1
    fi
    if [[ $(nmcli -g connection.interface-name connection show uuid "$uuid") != "$iface" ]]; then
        echo "Refusing to reassign $profile from another or unspecified interface." >&2
        exit 1
    fi
    fields=connection.interface-name,connection.autoconnect,connection.autoconnect-priority,ipv4.method,ipv4.addresses,ipv4.gateway,ipv4.never-default,ipv6.method,ipv6.never-default
    current=$(nmcli -g "$fields" connection show uuid "$uuid")
    expected=$(printf '%s\n' "$iface" yes 50 manual "$address" "" yes link-local yes)
    if [[ $current != "$expected" ]]; then
        nm_write connection modify uuid "$uuid" connection.interface-name "$iface" "${settings[@]}"
        changed=true
    fi
fi

if [[ $(nmcli -g WIRED-PROPERTIES.CARRIER device show "$iface") != on ]]; then
    echo "Saved $profile. NetworkManager will activate it when $iface has carrier."
    exit 0
fi

if [[ $changed == true || $(nmcli -g GENERAL.CON-UUID device show "$iface") != "$uuid" ]] || ! verified_usb_route "$camera" "${address%/*}" >/dev/null; then
    nm_write connection up uuid "$uuid" ifname "$iface"
fi
if ! verified_usb_route "$camera" "${address%/*}"; then
    echo "Expected a direct route to $camera on $iface from 192.168.75.1." >&2
    exit 1
fi
