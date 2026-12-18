#!/bin/sh
# Run at installation on the camera. Preserve the rest of the firmware bootstrap.
set -eu
bootstrap=${1:-/usr/bin/bootstrap.sh}
target="\"\$(sed -n 's/^SYSLOG_SERVER=//p' /etc/droprcam-servers.conf)\""
tmp=$(mktemp "$bootstrap.XXXXXX")
trap 'rm -f "$tmp"' EXIT
cp -p "$bootstrap" "$tmp"
awk -v target="$target" '
    $1 ~ /^(\/usr)?(\/s?bin\/)?syslogd$/ {
        count++
        # Parse simple firmware commands and our own quoted receiver expression.
        comment = ""
        if (match($0, /[[:space:]]+#/)) {
            comment = substr($0, RSTART)
            $0 = substr($0, 1, RSTART-1)
        }
        pos = index($0, target)
        if (pos) $0 = substr($0, 1, pos-1) "MANAGED_RECEIVER" substr($0, pos+length(target))
        if ($0 ~ /[;&|`$<>\\"]/ || index($0, sprintf("%c", 39))) exit 1
        line = substr($0, 1, index($0, $1)-1) $1
        for (i=2; i<=NF; i++) {
            if ($i == "-R" || $i == "-l") {
                if (++i > NF || $i ~ /^-/) exit 1
            } else if ($i !~ /^(-C[0-9]*|-L|-l[0-9]+|-R.+)$/) {
                line = line " " $i
            }
        }
        # BusyBox forwards before applying its local severity threshold.
        $0 = line " -C4 -l 4 -L -R " target comment
    }
    {print}
    END {if (count != 1) exit 1}
' "$bootstrap" > "$tmp" || { echo "Unrecognized syslogd startup in $bootstrap" >&2; exit 1; }
sh -n "$tmp"
if ! cmp -s "$tmp" "$bootstrap"; then
    if [ ! -e "$bootstrap.pre-droprcam-syslog" ]; then
        backup=$(mktemp "$bootstrap.backup.XXXXXX")
        trap 'rm -f "$tmp" "$backup"' EXIT
        cp -p "$bootstrap" "$backup"
        cmp "$bootstrap" "$backup"
        mv "$backup" "$bootstrap.pre-droprcam-syslog"
    else
        test -s "$bootstrap.pre-droprcam-syslog"
        sh -n "$bootstrap.pre-droprcam-syslog"
    fi
    mv -f "$tmp" "$bootstrap"
fi
