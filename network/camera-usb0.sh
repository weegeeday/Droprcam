#!/bin/sh
# BusyBox boot fragment for cameras with a built-in or modular Ethernet gadget.
configure_dropcam_usb() {
    if [ ! -e /sys/class/net/usb0 ]; then
        module=$(find "/lib/modules/$(uname -r)" -name g_ether.ko 2>/dev/null | head -n 1)
        if [ -n "$module" ]; then
            rmmod g_file_storage 2>/dev/null || :
            rmmod g_mass_storage 2>/dev/null || :
            insmod "$module" || modprobe g_ether || return 1
        else
            modprobe g_ether || return 1
        fi
    fi
    ifconfig usb0 192.168.75.2 netmask 255.255.255.0 up
}

# Stock bootstrap can select mass storage again after ie_auto.sh returns.
(
    for attempt in 0 1 2 3 4 5 6 7 8 9 10 11 12; do
        if [ "$attempt" -gt 0 ]; then sleep 5; fi
        if ! ip -4 addr show dev usb0 up 2>/dev/null | grep -q 'inet 192\.168\.75\.2/24 '; then
            configure_dropcam_usb
        fi
    done
) >>/tmp/usb-ether.log 2>&1 &
