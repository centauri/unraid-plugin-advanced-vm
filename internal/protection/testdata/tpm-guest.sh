#!/bin/bash
# SPDX-License-Identifier: GPL-2.0-only
# Build a UEFI Linux guest in a private tmpfs and an exclusive fixture directory.
set -euo pipefail
test "$(stat -f -c %T .)" = tmpfs
pool=$1
mkdir -p initrd/{dev,proc,sys,run,data,tmp,modules}
copy_file() { mkdir -p "initrd$(dirname "$1")"; cp -L "$1" "initrd$1"; }
for tool in /bin/sh /sbin/mount /sbin/insmod /bin/sleep /bin/cat /bin/rm /usr/bin/qemu-ga /bin/sync /sbin/poweroff /usr/bin/cmp /usr/bin/sha256sum /usr/bin/tpm2 /usr/lib64/libtss2-tcti-device.so.0; do
 copy_file "$tool"
 while read -r lib; do copy_file "$lib"; done < <(ldd "$tool" | awk '{for(i=1;i<=NF;i++) if($i ~ /^\//) print $i}' | sort -u)
done
i=0
for module in $(for name in tpm_crb vfat nls_cp437 nls_iso8859-1 efivarfs virtio_blk virtio_console; do modprobe --show-depends "$name"; done | awk '$1=="insmod" && !seen[$2]++ {print $2}'); do
 xz -dc "$module" > "initrd/modules/$(printf '%03d' "$i").ko"; i=$((i+1))
done
mkdir -p initrd/var/run
cat > initrd/sbin/shutdown <<'SHUTDOWN'
#!/bin/sh
if test -f /data/refuse-once; then
 rm -f /data/refuse-once
 sync
 exit 0
fi
rm -f /data/wait-agent
sync
exec /sbin/poweroff -f
SHUTDOWN
chmod 0755 initrd/sbin/shutdown
cat > initrd/init <<'INIT'
#!/bin/sh
export PATH=/bin:/usr/bin:/sbin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sys /sys
for m in /modules/*.ko; do insmod "$m"; done
mount -t efivarfs efivarfs /sys/firmware/efi/efivars
for ((i=0;i<60;i++)); do test -b /dev/vda1 && test -c /dev/tpmrm0 && break; sleep .1; done
mount -t vfat /dev/vda1 /data || echo o >/proc/sysrq-trigger
exec > /data/result.txt 2>&1
finish() { rc=$?; echo "exit=$rc"; sync; /sbin/poweroff -f; while :; do sleep 1; done; }; trap finish EXIT
set -ex
export TPM2TOOLS_TCTI=device:/dev/tpmrm0
var=/sys/firmware/efi/efivars/AdvancedVMTest-76443510-b0df-4e0d-9729-56d469df84e0
cd /data
if test ! -e sealed.priv; then
 tpm2 getrandom 32 -o /tmp/secret
 sha256sum /tmp/secret > expected.sum
 tpm2 createprimary -C o -G ecc -g sha256 -a "fixedtpm|fixedparent|sensitivedataorigin|userwithauth|restricted|decrypt|noda" -c /tmp/parent.ctx
 tpm2 create -C /tmp/parent.ctx -a "fixedtpm|fixedparent|userwithauth|noda" -i /tmp/secret -u sealed.pub -r sealed.priv
 printf '\007\000\000\000avm-recovery' > efi.bin
 cat efi.bin > "$var"
 echo ENROLLED
else
 cmp efi.bin "$var"
 tpm2 createprimary -C o -G ecc -g sha256 -a "fixedtpm|fixedparent|sensitivedataorigin|userwithauth|restricted|decrypt|noda" -c /tmp/parent.ctx
 tpm2 load -C /tmp/parent.ctx -u sealed.pub -r sealed.priv -c /tmp/object.ctx
 tpm2 unseal -c /tmp/object.ctx -o /tmp/secret
 sha256sum -c expected.sum
 echo RECOVERED
fi
if test -f /data/wait-agent; then
 for port in /sys/class/virtio-ports/*; do
  if test "$(cat "$port/name")" = org.qemu.guest_agent.0; then
   exec /usr/bin/qemu-ga -p "/dev/${port##*/}" -t /run -f /run/ga.pid
  fi
 done
 exit 1
fi
INIT
chmod 0755 initrd/init
(cd initrd && find . -print0 | cpio --null -o -H newc 2>/dev/null | gzip -1) > initrd.gz
cat > grub.cfg <<'GRUB'
serial --unit=0 --speed=115200
terminal_output serial
set root=(memdisk)
linux /avmkern console=ttyS0,115200 panic=0
initrd /initrd.gz
boot
GRUB
grub-mkstandalone -O x86_64-efi --locales='' --fonts='' --modules='part_gpt part_msdos fat linux memdisk tar' -o BOOTX64.EFI 'boot/grub/grub.cfg=grub.cfg' 'avmkern=/boot/bzimage' 'initrd.gz=initrd.gz'
truncate -s 112M "$pool/efi.raw"
sgdisk -n 1:2048:0 -t 1:ef00 "$pool/efi.raw" >/dev/null
truncate -s 106M esp.img
mkfs.fat -F32 esp.img >/dev/null
mmd -i esp.img ::/EFI ::/EFI/BOOT
mcopy -i esp.img BOOTX64.EFI ::/EFI/BOOT/BOOTX64.EFI

dd if=esp.img of="$pool/efi.raw" bs=1M seek=1 conv=notrunc,sparse status=none
