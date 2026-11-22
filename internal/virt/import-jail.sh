# SPDX-License-Identifier: GPL-2.0-only
# Invoked inside private mount, PID and network namespaces. All source bytes
# enter through inherited fd 3. Only fd 4 can identify a writable output.
set -euo pipefail
umask 077
mount -t tmpfs -o size=8m,nosuid,nodev tmpfs /tmp
root=/tmp/image-root
mkdir -p "$root"
attach() {
    local source=$1 target=$2 opts=$3
    mkdir -p "$root${target%/*}"
    touch "$root$target"
    mount --bind "$(readlink -e -- "$source")" "$root$target"
    [[ $(stat -Lc "%d:%i" -- "$source") == $(stat -Lc "%d:%i" -- "$root$target") ]]
    mount -o "remount,bind,$opts,nosuid,nodev" "$root$target"
}
for tool in /usr/bin/qemu-img /usr/bin/setpriv; do
    attach "$tool" "$tool" ro
    # ldd is run only on trusted host binaries before the image is opened.
    while read -r lib; do
        [[ -f "$root$lib" ]] || attach "$lib" "$lib" ro
    done < <(ldd "$tool" | awk '{for(i=1;i<=NF;i++) if ($i ~ /^\//) print $i}' | sort -u)
done
attach /proc/$$/fd/3 /input ro,noexec
case "$1" in convert|vhdx-export) attach /proc/$$/fd/4 /output rw,noexec;; compare|vhdx-compare) attach /proc/$$/fd/4 /output ro,noexec;; esac
# Make all other directory entries immutable; file submounts retain their flags.
mount -o remount,ro,nosuid,nodev /tmp
mode=$1; format=$2; bytes=$3
case "$mode" in
 info) set -- info --output=json -f "$format" /input ;;
 convert) set -- convert -q -n --target-is-zero -f "$format" -O raw /input /output ;;
 vhdx-export) set -- convert -q -f "$format" -O vhdx -o block_size=1048576 /input /output ;;
 vhdx-compare) set -- compare -q -f "$format" -F vhdx /input /output ;;
 compare) set -- compare -q -f "$format" -F raw /input /output ;;
 *) exit 2 ;;
esac
exec 3<&-
if [[ $mode != info ]]; then exec 4>&-; fi
exec /usr/bin/prlimit --as=1073741824 --core=0 --nofile=64 --fsize="$bytes" -- \
    /usr/bin/chroot "$root" /usr/bin/setpriv --no-new-privs --bounding-set=-all \
    --inh-caps=-all --ambient-caps=-all /usr/bin/qemu-img "$@"
