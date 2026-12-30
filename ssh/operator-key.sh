#!/bin/bash
# Emit only a validated public key (without its optional comment).
set -euo pipefail
key=${DROPRCAM_SSH_PUBKEY:-}
if [[ -z $key ]]; then
    key=$HOME/.ssh/id_ed25519.pub
    [[ -f $key ]] || key=$HOME/.ssh/id_rsa.pub
fi
[[ -f $key ]] || { echo "Set DROPRCAM_SSH_PUBKEY to an OpenSSH public key file" >&2; exit 1; }
canonical=$(awk 'NF && ($1=="ssh-ed25519" || $1=="ssh-rsa") && NF>=2 {n++; print $1, $2; next}
                 NF {bad=1} END {exit (bad || n!=1)}' "$key") || { echo "Expected one Ed25519 or RSA public key" >&2; exit 1; }
info=$(ssh-keygen -lf - <<< "$canonical")
case "$info" in
    *" (ED25519)") [[ $canonical == ssh-ed25519\ * ]] ;;
    *" (RSA)") [[ $canonical == ssh-rsa\ * && ${info%% *} -ge 2048 ]] || { echo "Use an RSA operator key of at least 2048 bits" >&2; exit 1; } ;;
    *) exit 1 ;;
esac
printf '%s\n' "$canonical"
