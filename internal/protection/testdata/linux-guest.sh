#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-only
# Called only by the opt-in integration test in its private tmpfs directory.
set -euo pipefail
test "$(stat -f -c %T .)" = tmpfs
mkdir -p initrd/{dev,proc,sys,run,data,tmp,modules}
copy_binary() {
  local tool="$1" file
  mkdir -p "initrd$(dirname "$tool")"
  cp -L "$tool" "initrd$tool"
  while read -r file; do
    mkdir -p "initrd$(dirname "$file")"
    cp -L "$file" "initrd$file"
  done < <(ldd "$tool" | awk '{for(i=1;i<=NF;i++) if($i ~ /^\//) print $i}' | sort -u)
}
for bin in /bin/sh /bin/sleep /sbin/mount /sbin/insmod /usr/bin/qemu-ga /bin/sync; do copy_binary "$bin"; done
i=0
while read -r op file _; do
  if [[ "$op" == insmod ]]; then
    xz -dc "$file" > "initrd/modules/$i.ko"
    i=$((i+1))
  fi
done < <(modprobe --show-depends virtio_console; modprobe --show-depends ext4)
cat > initrd/init <<'INIT'
#!/bin/sh
set -ex
/sbin/mount -t devtmpfs devtmpfs /dev
/sbin/mount -t proc proc /proc
/sbin/mount -t sysfs sys /sys
for module in /modules/*.ko; do /sbin/insmod "$module"; done
for ((attempt=0;attempt<50;attempt++)); do
  if test -b /dev/vda && test -e /dev/vport0p1; then break; fi
  /bin/sleep 0.1
done
echo /dev/v* /sys/bus/virtio/devices/*
/sbin/mount -t ext4 /dev/vda /data
test -f /data/marker || echo BEFORE_BOUNDARY > /data/marker
/bin/sync
exec /usr/bin/qemu-ga -m virtio-serial -p /dev/vport0p1 -t /run -f /run/ga.pid
INIT
chmod 0755 initrd/init
cp /boot/bzimage kernel
(cd initrd && find . -print0 | cpio --null -o -H newc 2>/dev/null | gzip -1) > initrd.gz
