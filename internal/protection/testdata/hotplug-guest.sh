#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-only
set -euo pipefail
test "$(stat -f -c %T .)" = tmpfs
mkdir -p initrd/{dev,proc,sys,run,tmp,modules,var/run,etc}
copy_file() { mkdir -p "initrd$(dirname "$1")"; cp -L "$1" "initrd$1"; }
for tool in /bin/sh /sbin/mount /sbin/insmod /bin/sleep /bin/cat /bin/sync /usr/bin/qemu-ga /sbin/poweroff /bin/dd; do
 copy_file "$tool"
 while read -r lib; do copy_file "$lib"; done < <(ldd "$tool" | awk '{for(i=1;i<=NF;i++) if($i ~ /^\//) print $i}' | sort -u)
done
i=0
for module in $(for name in virtio_console virtio_blk acpi_memhotplug; do modprobe --show-depends "$name" 2>/dev/null || true; done | awk '$1=="insmod" && !seen[$2]++ {print $2}'); do
 xz -dc "$module" > "initrd/modules/$(printf '%03d' "$i").ko"; i=$((i+1))
done
cat > initrd/init <<'INIT'
#!/bin/sh
export PATH=/bin:/usr/bin:/sbin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sys /sys
for m in /modules/*.ko; do insmod "$m"; done
echo online >/sys/devices/system/memory/auto_online_blocks
for ((i=0;i<100;i++)); do test -c /dev/vport0p1 && break; sleep .1; done
for p in /sys/class/virtio-ports/*; do
 if test "$(cat "$p/name")" = org.qemu.guest_agent.0; then qemu-ga -p "/dev/${p##*/}" -t /run & fi
done
# Exercise the assigned disposable disk continuously during the mirror and pivot.
i=0
while :; do
 for cpu in /sys/devices/system/cpu/cpu[1-9]*/online; do test -f "$cpu" && echo 1 >"$cpu"; done
 i=$((i+1))
 printf 'avm-guest-write-%016d\n' "$i" | dd of=/dev/vda bs=512 seek=128 conv=notrunc,fsync status=none
 sleep .2
done
INIT
chmod 0755 initrd/init
(cd initrd && find . -print0 | cpio --null -o -H newc 2>/dev/null | gzip -1) > initrd.gz
