#!/system/bin/sh
# A manager may run this at boot. Always detach this module's rules before its files.
root=/data/adb/box_bll
[ -f "$root/.surfing-concord" ] || exit 0
export PATH="$root/bin:$PATH"
rm -f /data/adb/service.d/Surfing_service.sh /data/adb/ksu/service.d/Surfing_service.sh
touch "$root/manual"
for proc in /proc/[0-9]*/cmdline; do
    [ -r "$proc" ] || continue
    cmd=$(tr '\000' ' ' < "$proc" 2>/dev/null)
    case "$cmd" in
        *"inotifyd $root/scripts/"*|*"$root/scripts/box.service guard "*|*"$root/scripts/net.inotify "*|*"$root/scripts/ctr.inotify "*)
            pid=${proc%/*}; pid=${pid##*/}; [ "$pid" = "$$" ] || kill "$pid" 2>/dev/null ;;
    esac
done
"$root/scripts/box.service" stop >"$root/run/uninstall.log" 2>&1 ||
    "$root/scripts/box.service" stop >>"$root/run/uninstall.log" 2>&1 || exit 1
"$root/scripts/box.iptables" check-clean >>"$root/run/uninstall.log" 2>&1 ||
    "$root/scripts/box.iptables" disable >>"$root/run/uninstall.log" 2>&1
if [ -f "$root/clash/etc/hosts" ] && [ "$(stat -c '%d:%i' "$root/clash/etc/hosts")" = "$(stat -c '%d:%i' /system/etc/hosts)" ]; then
    umount -l /system/etc/hosts 2>/dev/null
fi
rm -f /dev/.surf_svc_boot
if [ ! -e "$root/run/concord.pid" ] && "$root/scripts/box.iptables" check-clean >/dev/null 2>&1; then
    rm -rf /dev/.surfing /data/adb/box_bll
else
    echo "Surfing cleanup incomplete. See /data/adb/box_bll/run/uninstall.log" >&2
    exit 1
fi
# Keep the independently installed SurfingTile app and its user settings.
exit 0
