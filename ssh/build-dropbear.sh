#!/bin/bash
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
out=$repo/build/ssh
cross=${CROSS_COMPILE:-arm-linux-gnueabi-}
jobs=${JOBS:-4}
for tool in "${cross}gcc" "${cross}ar" "${cross}ranlib" "${cross}strip" make curl sha256sum tar; do
    command -v "$tool" >/dev/null || { echo "Missing SSH build tool: $tool" >&2; exit 1; }
done
mkdir -p "$out"
work=$(mktemp -d)
binary=$(mktemp "$out/.dropbearmulti.XXXXXX")
usb_binary=$(mktemp "$repo/build/.usb-telnet.XXXXXX")
trap 'rm -rf "$work"; rm -f "$binary" "$usb_binary"' EXIT
cd "$work"
fetch() {
    curl -fsSL --retry 3 "$1" -o "$2"
    echo "$3  $2" | sha256sum -c -
    tar xf "$2"
}
fetch https://sources.buildroot.net/musl/musl-1.2.6.tar.gz musl.tar.gz d585fd3b613c66151fc3249e8ed44f77020cb5e6c1e635a616d3f9f82460512a
fetch https://dropbear.nl/mirror/releases/dropbear-2026.94.tar.bz2 dropbear.tar.bz2 e098034a843699200c8c977a991fff73159735bf795d5f72ef672c41a6b1ae81
flags=(-Os -march=armv5te -mfloat-abi=soft)
cd musl-1.2.6
CC="${cross}gcc" AR="${cross}ar" RANLIB="${cross}ranlib" CFLAGS="${flags[*]}" \
    ./configure --target=arm-linux-musleabi --prefix="$work/musl" --disable-shared --enable-wrapper=gcc
make -j"$jobs"
make install
# Share this static libc with the small USB recovery listener on the 2.6.38 kernel.
"$work/musl/bin/musl-gcc" "${flags[@]}" -Wall -Wextra -Werror -static -s \
    "$repo/network/usb-telnet.c" -o "$usb_binary"
chmod 755 "$usb_binary"
mv -f "$usb_binary" "$repo/build/usb-telnet"
cd "$work/dropbear-2026.94"
echo '#define DROPBEAR_SVR_PASSWORD_AUTH 0' > localoptions.h
# Pull raise() from static libc for the libgcc division helpers used by openpty().
CC="$work/musl/bin/musl-gcc" AR="${cross}ar" RANLIB="${cross}ranlib" \
    CFLAGS="${flags[*]} -ffunction-sections -fdata-sections" LDFLAGS='-Wl,--gc-sections,-u,raise' \
    ./configure --host=arm-linux-musleabi --enable-static --disable-zlib \
    --disable-utmp --disable-utmpx --disable-wtmp --disable-wtmpx --disable-lastlog
grep -Eq '^#define HAVE_OPENPTY([[:space:]]|$)' config.h || { echo "Interactive SSH requires openpty" >&2; exit 1; }
make -j"$jobs" PROGRAMS='dropbear dropbearkey' MULTI=1
"${cross}strip" -o "$binary" dropbearmulti
chmod 755 "$binary"
mv -f "$binary" "$out/dropbearmulti"
