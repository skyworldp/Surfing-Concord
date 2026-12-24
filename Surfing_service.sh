#!/system/bin/sh

if [ "${SURFING_SERVICE_SHELL:-}" != "mksh" ]; then
    export SURFING_SERVICE_SHELL=mksh
    exec /system/bin/sh "$0" "$@"
fi

umask 077
# service.d and service.sh can start concurrently. Noclobber claims the boot
# marker atomically, without an interval between checking and creating it.
if [ "${1:-}" != "--now" ]; then
    (set -C; : > /dev/.surf_svc_boot) 2>/dev/null || exit 0
else
    : > /dev/.surf_svc_boot
fi

export PATH="/data/adb/box_bll/bin:$PATH"

BASE_MODULES_DIR="/data/adb/modules"

SURFING_DIR="${BASE_MODULES_DIR}/Surfing"
SCRIPTS_DIR="/data/adb/box_bll/scripts"

[ -f "${SCRIPTS_DIR}/box.config" ] && . "${SCRIPTS_DIR}/box.config"
state_dir="${state_dir:-/dev/.surfing}"

(
until [ "$(getprop sys.boot_completed)" = "1" ]; do
  sleep 3
done
SURFING_BOOT=1 "${SCRIPTS_DIR}/start"
) &

HOSTS_PATH="/data/adb/box_bll/clash/etc"
HOSTS_FILE="${HOSTS_PATH}/hosts"
SYSTEM_HOSTS="/system/etc/hosts"

/system/bin/mkdir -p "$HOSTS_PATH" "$state_dir"
chmod 700 "$state_dir" 2>/dev/null
[ -w "$state_dir" ] || echo "状态目录不可写: $state_dir" >&2

if [ -f "$HOSTS_FILE" ] && [ ! -f "$box_path/no-hosts" ]; then
    mount -o bind "$HOSTS_FILE" "$SYSTEM_HOSTS" 2>/dev/null
fi

sleep 1
"$SCRIPTS_DIR/watchers" start >/dev/null
if [ ! -f /data/misc/net/rt_tables ]; then
    (
        while [ ! -f /data/misc/net/rt_tables ]; do
            [ -d "$SURFING_DIR" ] && [ ! -e "$SURFING_DIR/remove" ] || exit 0
            sleep 3
        done
        "$SCRIPTS_DIR/watchers" start >/dev/null
    ) &
fi
