#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-only
# Run as root under unshare --net on an Unraid host with the test build installed.
set -euo pipefail
umask 077
bin=/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd
: "${AVM_FLEET_FIXTURE:?fresh private directory on the SSD test pool}"
[[ $(readlink /proc/self/ns/net) != "$(readlink /proc/1/ns/net)" ]]
[[ $(realpath "$AVM_FLEET_FIXTURE") == "$AVM_FLEET_FIXTURE" ]]
[[ $(findmnt -n -T "$AVM_FLEET_FIXTURE" -o TARGET) == /mnt/ssd-pool ]]
[[ "$AVM_FLEET_FIXTURE" =~ ^/mnt/ssd-pool/advanced-vm-test/fleet-[a-f0-9]{12}$ ]]
[[ $(stat -c '%a:%u' "$AVM_FLEET_FIXTURE") == 700:0 && -z $(ls -A "$AVM_FLEET_FIXTURE") ]]
state="$AVM_FLEET_FIXTURE/state"
mkdir -m 700 "$state"
ram=$(mktemp -d /run/avm-fleet-test-XXXXXXXX)
cleanup(){
 if [[ -n "${sshd_pid:-}" ]]; then kill "$sshd_pid" 2>/dev/null || true; wait "$sshd_pid" || true; fi
 if [[ -n "${avmd_pid:-}" ]]; then kill "$avmd_pid" 2>/dev/null || true; wait "$avmd_pid" || true; fi
 rm -r --one-file-system -- "$ram"
}
trap cleanup EXIT
ip link set lo up
mkdir -m 700 "$ram/service"
"$bin" --defaults | jq --arg path "$state" '.stateDirectory=$path | .monitoring=false | .logging=false' > "$ram/settings.json"
"$bin" --config "$ram/settings.json" --runtime "$ram/service" >"$ram/service.log" 2>&1 &
avmd_pid=$!
get(){ curl -fsS --max-time 25 --unix-socket "$ram/service/api.sock" "http://localhost/v1?resource=$1"; }
post(){ curl -fsS --max-time 25 --unix-socket "$ram/service/api.sock" --data-binary @- -H 'Content-Type: application/json' http://localhost/v1; }
for _ in {1..100}; do [[ -S "$ram/service/api.sock" ]] && break; sleep .1; done
echo "Verifying private pairing and SSH setup"
get host-pairing | jq -e 'has("authorizedKey")|not' >/dev/null
for i in server probe other; do ssh-keygen -q -t ed25519 -N '' -f "$ram/$i"; done
identity(){ printf '%s' '{"action":"hosts.identity"}' | post | jq -re '.authorizedKey'; }
identity > "$ram/authorized_keys"
identity | cmp - "$ram/authorized_keys"
[[ $(stat -c '%a:%u' "$state/overview-ed25519.seed") == 600:0 ]]
force='restrict,command="/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd --serve-inventory"'
printf '%s %s\n' "$force" "$(cat "$ram/probe.pub")" >> "$ram/authorized_keys"
cat > "$ram/sshd.conf" <<EOF
Port 24581
ListenAddress 127.0.0.1
HostKey $ram/server
PidFile $ram/sshd.pid
AuthorizedKeysFile $ram/authorized_keys
PubkeyAuthentication yes
PermitRootLogin forced-commands-only
PasswordAuthentication no
KbdInteractiveAuthentication no
AllowUsers root
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTTY no
EOF
/usr/sbin/sshd -t -f "$ram/sshd.conf"
/usr/sbin/sshd -D -e -f "$ram/sshd.conf" 2>"$ram/sshd.log" &
sshd_pid=$!
for _ in {1..50}; do [[ -s "$ram/sshd.pid" ]] && break; sleep .1; done
printf '[127.0.0.1]:24581 %s\n' "$(cat "$ram/server.pub")" > "$ram/known_hosts"
client=(ssh -n -F /dev/null -o "UserKnownHostsFile=$ram/known_hosts" -o GlobalKnownHostsFile=/dev/null -o StrictHostKeyChecking=yes -o BatchMode=yes -o IdentitiesOnly=yes -o IdentityAgent=none -o ConnectTimeout=3 -p 24581 -T)
"${client[@]}" -i "$ram/probe" root@127.0.0.1 avm-inventory-v1 > "$ram/report"
jq -e '.schema==1 and (.hostId|length)==64 and (.vms|length)>0 and (.vms[0]|has("source")|not)' "$ram/report" > /dev/null
if "${client[@]}" -i "$ram/probe" root@127.0.0.1 id 2>"$ram/denied"; then exit 11; fi
grep -q 'only the read-only inventory command' "$ram/denied"
if "${client[@]}" -i "$ram/other" root@127.0.0.1 avm-inventory-v1 2>"$ram/denied"; then exit 12; fi
change_pin(){
 get settings | jq --arg key "$(cat "$1")" '{action:"settings.apply",revision:.revision,settings:(del(.revision)|.hosts=[{label:"Loopback",address:"127.0.0.1",port:24581,hostKey:$key}])}' | post | jq -e 'has("changed")' >/dev/null
}
rows(){ get hosts | jq -ec '[.[].status]'; }
echo "Checking the pinned dashboard connection"
change_pin "$ram/server.pub"
[[ $(rows) == '["online","duplicate_host"]' ]]
# A distinct identity with the same VM UUIDs exercises the successful remote
# dashboard path. This second inventory is a fixture on the same physical host.
cp "$ram/authorized_keys" "$ram/real-keys"
jq '.hostId=("b"*64) | .name="Isolated inventory fixture"' "$ram/report" > "$ram/peer.json"
printf '%s\n' 'test "$SSH_ORIGINAL_COMMAND" = avm-inventory-v1 || exit 2' "exec cat '$ram/peer.json'" > "$ram/serve-fixture"
sed "s%/usr/local/emhttp/plugins/unraid-advanced-vm/bin/avmd --serve-inventory%/bin/bash $ram/serve-fixture%" "$ram/real-keys" > "$ram/authorized_keys"
get hosts | jq -e 'length==2 and all(.[];.status=="online") and .[1].inventory.name=="Isolated inventory fixture" and .[0].inventory.hostId!=.[1].inventory.hostId and .[0].inventory.vms[0].uuid==.[1].inventory.vms[0].uuid' >/dev/null
cp "$ram/real-keys" "$ram/authorized_keys"
echo "Verified two distinct inventory identities through the isolated SSH endpoint."
change_pin "$ram/other.pub"
[[ $(rows) == '["online","key_mismatch"]' ]]
change_pin "$ram/server.pub"
[[ $(rows) == '["online","duplicate_host"]' ]]
kill "$sshd_pid";wait "$sshd_pid" || true;sshd_pid=''
[[ $(rows) == '["online","unreachable"]' ]]
echo "Verified native inventory, restricted command, rejected foreign identity, pinned key rejection, duplicate host and disconnected peer."
