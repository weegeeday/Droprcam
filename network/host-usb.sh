#!/bin/bash
# Host-side checks only. Linux can rename a USB gadget to e.g. enx... .
usb_gadget() {
    local dev=/sys/class/net/$1/device bus driver
    [[ $1 =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$ ]] || return 1
    bus=$(readlink -f "$dev/subsystem") || return 1
    driver=$(readlink -f "$dev/driver") || return 1
    [[ ${bus##*/} == usb ]] || return 1
    case ${driver##*/} in
        cdc_ether|cdc_subset|cdc_ncm|rndis_host) return 0 ;;
        *) return 1 ;;
    esac
}

usb_isolated() {
    local family routes
    for family in -4 -6; do
        routes=$(ip "$family" route show default dev "$1") || return 1
        [[ -z $routes ]] || return 1
    done
}

# Require a direct route and exactly one owner of the expected host address.
# A default route through an ordinary LAN adapter cannot qualify.
verified_usb_route() {
    local camera=$1 host=$2 route iface addresses
    route=$(ip -4 -o route get to "$camera") || return 1
    iface=$(awk -v dst="$camera" -v src="$host" '
        NR == 1 && $1 == dst && $2 == "dev" {
            for (i=4;i<NF;i++) if ($i=="src" && $(i+1)==src) print $3
        }' <<<"$route") || return 1
    [[ -n $iface && ${DROPCAM_USB_IFACE:-$iface} == "$iface" ]] || return 1
    usb_gadget "$iface" && usb_isolated "$iface" || return 1
    addresses=$(ip -4 -o addr show) || return 1
    awk -v dev="$iface" -v addr="$host" '
        $3 == "inet" {
            split($4, ip, "/")
            if (ip[1] == addr) owners++
            if ($2 == dev && $4 == addr "/24") exact++
            if ($2 == dev && $4 != addr "/24" && /scope global/) other++
        }
        END {exit !(owners == 1 && exact == 1 && !other)}' <<<"$addresses" || return 1
    printf '%s\n' "$iface"
}
