#!/system/bin/sh
# Local root bridge. All stdout is exactly one JSON document.
umask 077
export PATH="/data/adb/box_bll/bin:/system/bin:/system/xbin:$PATH"
dir=/data/adb/box_bll/scripts
state_dir=/dev/.surfing
. "$dir/box.config"
. "$dir/service.lock"
ctl="$box_path/bin/scctl"
service="$dir/box.service"
fw="$dir/box.iptables"
export SC_METHOD="$proxy_method" SC_MODE="$proxy_mode" TMPDIR="$run_path/tmp"
unset CONCORD_TSNET_LIB LD_PRELOAD LD_LIBRARY_PATH
if [ "$(id -u)" != 0 ] || [ ! -x "$ctl" ]; then
    echo '{"ok":false,"data":null,"error":"需要 Root 和已安装的 scctl"}'
    exit 1
fi
/system/bin/mkdir -p "$state_dir" "$run_path" "$TMPDIR" || exit 1
chmod 700 "$state_dir" "$run_path" "$TMPDIR"
err() { "$ctl" error "$1"; exit 1; }
run() { "$@" >>"$run_path/run.log" 2>>"$run_path/run_error.log"; }
case "$1" in
    status|ts_get|validate|logs|open_login|open_dashboard) exec "$ctl" "$1" "$2" ;;
    restart|start|stop|toggle_gate|ts_set|ts_set64|ts_apply64|rollback|login) ;;
    *) err "不支持的操作" ;;
esac
service_lock 60 || err "服务操作繁忙，请稍后重试"
trap 'service_unlock' EXIT
trap 'exit 1' HUP INT TERM
write_profile() {
    if [ "$#" -gt 1 ]; then
        printf '%s' "$2" | "$ctl" "$1"
    else
        "$ctl" "$1"
    fi
}
case "$1" in
    ts_set|ts_set64) write_profile "$@"; exit $? ;;
    ts_apply64)
        [ ! -e /data/adb/modules/Surfing/disable ] || err "请先启用模块"
        was_running=0
        [ -s "$run_path/concord.pid" ] && was_running=1
        shift
        if ! write_profile ts_set64 "$@" > "$run_path/apply.json"; then
            cat "$run_path/apply.json"
            exit 1
        fi
        if ! run "$service" restart; then
            run "$ctl" rollback || err "启动失败，自动恢复也未成功，请检查 config.yaml.bak"
            if [ "$was_running" = 1 ]; then
                run "$service" restart || err "已恢复配置，旧服务启动失败，请检查日志"
            fi
            err "新配置未通过启动检查，已恢复旧配置"
        fi
        ;;
    rollback)
        run "$ctl" rollback || err "没有可用的有效备份"
        run "$service" restart || err "恢复后启动失败"
        ;;
    login) "$ctl" login; exit $? ;;
    start|stop|restart)
        run "$service" "$1" || err "服务操作失败，请查看日志"
        ;;
    toggle_gate)
        [ ! -e /data/adb/modules/Surfing/disable ] || err "模块已禁用"
        action="$2"
        if [ -z "$action" ]; then
            if [ "$(cat "$state_dir/iptables.phase" 2>/dev/null)" = ready ] &&
                [ "$(cat "$state_dir/iptables.gate" 2>/dev/null)" != disarm ]; then
                action=disarm
            else
                action=arm
            fi
        fi
        case "$action" in
            arm)
                run "$ctl" verify && run "$ctl" ready || err "内核未就绪，拒绝接管流量"
                run "$fw" arm || err "无法启用规则"
                rm -f "$state_dir/user_disarmed"
                # The Wi-Fi handler may need to acquire its own service lock.
                service_unlock
                run "$dir/ctr.inotify" w force
                ;;
            disarm) run "$fw" disarm || err "无法暂停规则"; : > "$state_dir/user_disarmed" ;;
            *) err "需要 arm 或 disarm" ;;
        esac
        ;;
esac
"$ctl" status
