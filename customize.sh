#!/system/bin/sh
# Invoked by Magisk / KernelSU / APatch in BusyBox ash. Never source the mksh array files here.
SKIPUNZIP=1
umask 077
[ "$BOOTMODE" = true ] || abort "请通过 Root 管理器安装，请勿在 recovery 中刷入"
[ "$(getprop ro.build.version.sdk)" -ge 29 ] || abort "需要 Android 10 或更高版本"
unzip -oq "$ZIPFILE" -x 'META-INF/*' -d "$MODPATH" || abort "解压失败"
expected=$(cat "$MODPATH/abi.txt")
actual=$(getprop ro.product.cpu.abi)
[ "$expected" = "$actual" ] || abort "ABI 不匹配，设备 $actual，刷机包 $expected"
ui_print "- Surfing · Concord | $expected | API $(getprop ro.build.version.sdk)"
ROOT=/data/adb/box_bll
NEW=/data/adb/.surfing-concord.new.$$
PREV=/data/adb/.surfing-concord.prev.$$
SVC=/data/adb/service.d
if [ "$KSU" = true ] && [ "${KSU_VER_CODE:-99999}" -lt 10683 ]; then SVC=/data/adb/ksu/service.d; fi
[ ! -L "$ROOT" ] && [ ! -L "$ROOT/clash" ] && [ ! -L "$ROOT/clash/tailscale" ] &&
    [ ! -L "$ROOT/clash/config.yaml" ] && [ ! -L "$ROOT/scripts" ] || abort "拒绝通过符号链接覆盖运行目录"
if [ -d "$ROOT" ] && [ ! -f "$ROOT/scripts/box.config" ]; then abort "检测到非 Surfing 数据目录，未覆盖"; fi
mkdir -p "$SVC" || abort "无法创建 service.d"
mkdir "$NEW" || abort "无法建立临时目录"
RESTORE_SERVICE=0
bail() {
    rm -rf "$NEW"
    if [ "$RESTORE_SERVICE" = 1 ] && [ -x "$ROOT/scripts/box.service" ]; then
        export TMPDIR="$ROOT/run/tmp"
        "$ROOT/scripts/box.service" start >> "$ROOT/run/restore-after-install.log" 2>&1 ||
            ui_print "- 旧服务未能自动恢复，请检查 run/restore-after-install.log"
    fi
    abort "$1"
}
cp -af "$MODPATH/box_bll/." "$NEW/" || bail "无法暂存模块"
if [ "$expected" = x86_64 ]; then
    # WSA userspace is x86_64. Its root manager supplies a matching static BusyBox.
    for bb in /data/adb/ksu/bin/busybox /data/adb/ap/bin/busybox /data/adb/magisk/busybox; do
        if [ -x "$bb" ]; then cp "$bb" "$NEW/bin/busybox" && break; fi
    done
fi
chmod 0755 "$NEW/bin/"* "$NEW/scripts/"* || bail "权限设置失败"
chmod 0600 "$NEW/bin/concord.sha256" "$NEW/scripts/box.config"
[ -x "$NEW/bin/busybox" ] || bail "找不到对应 ABI 的 BusyBox"
( cd "$NEW/bin" && ./busybox sha256sum -c payload.sha256 ) || bail "构建文件不完整"
( cd "$NEW/bin" && ./busybox --install -s "$NEW/bin" && rm -f "$NEW/bin/mkdir" ) || bail "BusyBox 初始化失败"
mkdir -p "$NEW/run/tmp" "$NEW/clash/tailscale" || bail "数据目录创建失败"
export TMPDIR="$NEW/run/tmp"
"$NEW/bin/scctl" verify >/dev/null || bail "动态库和核心不配对"
"$NEW/bin/concord" -t -c "$NEW/clash/config.yaml" > "$NEW/run/default-check.log" 2>&1 || bail "默认配置未通过内核预检"
cp -p "$NEW/clash/config.yaml" "$NEW/clash/config.example.yaml" || bail "无法保存配置模板"
if [ -d "$ROOT" ]; then
    ui_print "- 升级，保留用户配置、规则、订阅和整个 Tailscale 状态目录"
    # Read only the documented, single-line preferences. Never import old paths/core names.
    if [ -f "$ROOT/scripts/box.config" ]; then
        awk 'NR==FNR {
            sub(/^mihomo_dns_forward=/,"dns_forward=")
            if ($0 ~ /^dns_forward="(true|false)"$/) old["dns_forward"]=$0
            if ($0 ~ /^(redir_port|tproxy_port|clash_dns_port|bypass_ike_natt|bypass_ike_natt_ports|fake_ip_range_v4|tun_device|netfilt_logs|ipv6|ipv6_disable_exclude|proxy_method|proxy_mode|user_packages_list|gid_list|ap_list|enable_ap_proxy|ap_bypass_dns|ignore_out_list|enable_network_service_control|bypass_via_iptables|enable_cellular_proxy|enable_wifi_proxy|enable_ssid_filter|enable_mac_filter|use_wifi_list_mode|blacklist_wifi_macs|whitelist_wifi_macs|blacklist_wifi_ssids|whitelist_wifi_ssids)=/) {
              split($0,f,"="); if ($0 !~ /=\(/ || $0 ~ /\)[[:space:]]*(#.*)?$/) old[f[1]]=$0
            }
            next
          }
          {split($0,f,"="); if(f[1] in old) print old[f[1]]; else print $0}
        ' "$ROOT/scripts/box.config" "$NEW/scripts/box.config" > "$NEW/scripts/box.config.next" || bail "选项迁移失败"
        /system/bin/sh -n "$NEW/scripts/box.config.next" || bail "旧选项无法迁移"
        mv "$NEW/scripts/box.config.next" "$NEW/scripts/box.config" || bail "无法应用迁移选项"
        cp -p "$ROOT/scripts/box.config" "$NEW/scripts/box.config.previous" || bail "无法备份用户选项"
    fi
    for name in block.list manual no-hosts .tile-installed; do
        if [ -f "$ROOT/$name" ]; then cp -p "$ROOT/$name" "$NEW/$name" || bail "复制用户选项失败"; fi
    done
    if [ -f "$ROOT/clash/config.yaml" ]; then
        # Test a private copy with the exact port, TUN, controller and mesh
        # constraints used at boot. The running service still owns its profile.
        cp -p "$ROOT/clash/config.yaml" "$NEW/run/upgrade-input.yaml" || bail "无法暂存原配置"
        if [ ! -f "$ROOT/.surfing-concord" ] &&
           (cd "$NEW/run" && echo 'a7ee06d11667b75afc5535dd21d2bc9c973f7f8d88376c35b7368965180e4b31  upgrade-input.yaml' | ../bin/busybox sha256sum -c - >/dev/null 2>&1); then
            ui_print "- 检测到未修改的 Surfing 默认配置，保留原件并切换到 Concord 模板"
            stock=1
        else
            stock=0
            cp -p "$NEW/run/upgrade-input.yaml" "$NEW/clash/config.yaml" || bail "无法暂存用户配置"
        fi
        /system/bin/sh -c '
            . "$1/scripts/box.config" || exit 1
            export SC_METHOD="$proxy_method" SC_MODE="$proxy_mode" SC_TUN="$tun_device"
            export SC_DNS="$clash_dns_port" SC_REDIR="$redir_port" SC_TPROXY="$tproxy_port"
            unset CONCORD_TSNET_LIB LD_PRELOAD LD_LIBRARY_PATH
            exec "$1/bin/scctl" prepare
        ' upgrade "$NEW" > "$NEW/run/upgrade-check.log" 2>&1 ||
            bail "原配置不兼容，升级中止，现有服务和用户配置未改变"
        "$NEW/bin/busybox" cmp -s "$NEW/run/upgrade-input.yaml" "$ROOT/clash/config.yaml" || bail "配置在升级中被修改，请重试"
    fi
    if [ -x "$ROOT/scripts/box.service" ]; then
        for pidfile in "$ROOT/run/concord.pid" "$ROOT/run/clash.pid"; do
            [ -s "$pidfile" ] || continue
            pid=$(cat "$pidfile")
            case "$pid" in ''|*[!0-9]*) continue ;; esac
            case "$(readlink "/proc/$pid/exe")" in "$ROOT/bin/concord"|"$ROOT/bin/clash") RESTORE_SERVICE=1 ;; esac
        done
        "$ROOT/scripts/box.service" stop > "$NEW/run/previous-stop.log" 2>&1 || bail "旧服务未能安全停止"
        "$ROOT/scripts/box.iptables" disable >> "$NEW/run/previous-stop.log" 2>&1 || bail "旧规则未能清理"
    fi
    if [ -d "$ROOT/clash" ]; then
        # Stop before copying database files. Keep bundled dashboard current.
        for item in "$ROOT"/clash/* "$ROOT"/clash/.[!.]*; do
            [ -e "$item" ] || continue
            case "${item##*/}" in webroot|config.example.yaml|config.yaml|log) continue;; esac
            cp -af "$item" "$NEW/clash/" || bail "复制用户数据失败"
        done
        if [ -f "$NEW/run/upgrade-input.yaml" ]; then
            "$NEW/bin/busybox" cmp -s "$NEW/run/upgrade-input.yaml" "$ROOT/clash/config.yaml" || bail "原服务退出时配置变动，请重试"
            if [ "${stock:-0}" = 1 ] || ! "$NEW/bin/busybox" cmp -s "$NEW/run/upgrade-input.yaml" "$NEW/clash/config.yaml"; then
                mv -f "$NEW/run/upgrade-input.yaml" "$NEW/clash/config.yaml.pre-concord" || bail "无法保存迁移前的配置"
            else
                rm -f "$NEW/run/upgrade-input.yaml"
            fi
        fi
        if [ -d "$ROOT/clash/webroot" ]; then
            for item in "$ROOT"/clash/webroot/*; do
                [ -e "$item" ] || continue
                [ "${item##*/}" = Zash ] || cp -af "$item" "$NEW/clash/webroot/" || bail "复制用户面板失败"
            done
        fi
    fi
fi
chmod 700 "$NEW" "$NEW/run" "$NEW/run/tmp" "$NEW/clash" "$NEW/clash/tailscale"
find "$NEW/clash" -maxdepth 1 -type f -name 'config*.yaml*' -exec chmod 600 {} \;
chmod 600 "$NEW/scripts/box.config"
find "$NEW/clash/tailscale" -type d -exec chmod 700 {} \;
find "$NEW/clash/tailscale" -type f -exec chmod 600 {} \;
: > "$NEW/.surfing-concord"
# --install creates absolute symlinks. Regenerate links using the final location.
find "$NEW/bin" -type l -delete
if [ -d "$ROOT" ]; then mv "$ROOT" "$PREV" || bail "原目录无法归档"; fi
if ! mv "$NEW" "$ROOT" || ! (cd "$ROOT/bin" && ./busybox --install -s "$ROOT/bin" && rm -f "$ROOT/bin/mkdir"); then
    [ ! -e "$ROOT/.surfing-concord" ] || mv "$ROOT" "$NEW"
    [ ! -d "$PREV" ] || mv "$PREV" "$ROOT"
    bail "无法切换运行目录，已还原"
fi
export TMPDIR="$ROOT/run/tmp"
chmod 0755 "$ROOT/bin/concord" "$ROOT/bin/libconcord_tsnet.so" "$ROOT/bin/scctl" "$ROOT/scripts/webui_api.sh"
rm -rf "$MODPATH/box_bll"
set_perm_recursive "$MODPATH/webroot" 0 0 0755 0644
set_perm "$MODPATH/service.sh" 0 0 0755
set_perm "$MODPATH/Surfing_service.sh" 0 0 0755
set_perm "$MODPATH/uninstall.sh" 0 0 0755
# service.d keeps the disable-file listener alive even if a manager skips service.sh.
cat > "$SVC/Surfing_service.sh" <<'BOOT'
#!/system/bin/sh
mod=/data/adb/modules/Surfing
[ -x "$mod/Surfing_service.sh" ] && [ ! -f "$mod/remove" ] && exec /system/bin/sh "$mod/Surfing_service.sh"
BOOT
chmod 0700 "$SVC/Surfing_service.sh"
if [ -f "$MODPATH/SurfingTile.apk" ]; then
    if ! pm path com.github.surfing 2>/dev/null | grep -q '^package:'; then
        size=$(wc -c < "$MODPATH/SurfingTile.apk")
        cat "$MODPATH/SurfingTile.apk" | pm install -r -S "$size" 2>&1 | cat > "$ROOT/run/tile-install.log"
        if grep -q '^Success' "$ROOT/run/tile-install.log"; then
            : > "$ROOT/.tile-installed"
            ui_print "- 已安装上游原版 SurfingTile 7.3.0"
        else
            ui_print "- 磁贴安装未成功，可单独安装包内 SurfingTile.apk"
        fi
    else
        ui_print "- 保留已安装的 SurfingTile"
    fi
fi
[ ! -d "$PREV" ] || rm -rf "$PREV"
ui_print "- 安装完成，重启后生效。设置请打开模块 WebUI"
