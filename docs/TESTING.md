# 刷入、真机验收与断网恢复

以下命令在电脑端执行，适用于 PowerShell 或 Bash。请连接自己的测试手机，先用 `adb devices` 确认唯一目标。多设备时在每个 `adb` 后加 `-s 序列号`。保留 USB 调试与已授权的 Root 终端，避免仅靠即将测试的代理或 Tailnet 远程维护。

## 先收藏断网恢复命令

**解除本模块接管并阻止下次自启**。下面一条命令只操作 Surfing 的脚本与禁用标记。它保留配置和登录态，不清空系统其他防火墙链。

```sh
adb shell "su -c 'touch /data/adb/modules/Surfing/disable && cd /data/adb/box_bll/scripts || exit 1; ./box.service stop; ./box.iptables disable; ./box.iptables check-clean'"
```

预期最后显示规则清理通过。若文件缺失、进程无法停止或脚本报告残留，保持模块禁用并重启。在管理器中确认禁用标记有效。无法正常启动时按管理器的安全模式流程禁用模块。不要全局清空 iptables、路由表或连接跟踪表。

修复配置后再恢复。若保留了自己创建的 `/data/adb/box_bll/manual`，手动模式不会自动启动。

```sh
adb shell "su -c '/data/adb/box_bll/scripts/webui_api.sh validate'"
adb shell "su -c 'rm -f /data/adb/modules/Surfing/disable; /data/adb/box_bll/scripts/box.service start'"
adb shell "su -c '/data/adb/box_bll/scripts/webui_api.sh toggle_gate arm'"
```

## 1. 安装前

```sh
adb devices
adb shell getprop ro.build.version.sdk
adb shell getprop ro.product.cpu.abi
adb shell getconf PAGE_SIZE
adb shell su -c id
adb shell "su -c 'getenforce; /system/bin/ip rule; /system/bin/ip -6 rule'"
adb shell "su -c 'ls -l /dev/tun /dev/net/tun 2>/dev/null; /system/bin/iptables -V; /system/bin/ip6tables -V'"
```

手机应为 API 29 或更高、`arm64-v8a`、`uid=0`。确认未同时运行其他占用 1536、7890、7891、9090、1053、`Meta`、标记位 `0x01000000` 或路由表 2024、2025、2028 的模块。TUN 只需要其中一条设备路径。记录原有的 `ip rule`，卸载时比对。

页大小通常为 4096 或 16384 字节。部分旧系统没有 `getconf`，缺失时可查看 `adb shell cat /proc/self/smaps` 中的 `KernelPageSize`。安装后在两种页大小上都应能执行 `adb shell "su -c 'cd /data/adb/box_bll/bin && ./busybox sha256sum -c payload.sha256'"`。请保留整包配套的 BusyBox，旧版工具可能在 16 KiB 内核上启动失败。

已有 Surfing 时先备份。下面示例把数据归档到手机受限目录，使用专用的新文件名并确认存储足够。停服后备份能避免复制正在写入的状态数据库。需要时另行保存到可信离线存储。

```sh
adb shell "su -c 'cd /data/adb && test -d box_bll && test ! -e surfing-before-port.tar && umask 077 && box_bll/scripts/box.service stop && tar -cf surfing-before-port.tar box_bll && ls -l surfing-before-port.tar'"
```

Windows 可用 `Get-FileHash .\Surfing-Concord-arm64.zip -Algorithm SHA256`，Linux 可在包含全部组件的目录执行 `sha256sum -c SHA256SUMS`。比对刷机包文件对应行。不要误刷 Actions 外层归档或源码包。在 Root 管理器内安装并重启。

## 2. 核心、动态库与控制端

```sh
adb shell "su -c 'cd /data/adb/box_bll && ls -l bin/concord bin/libconcord_tsnet.so bin/scctl scripts/webui_api.sh && ls -ld clash/tailscale'"
adb shell "su -c 'cd /data/adb/box_bll/bin && ./busybox sha256sum -c payload.sha256 && ./scctl verify'"
adb shell "su -c 'cd /data/adb/box_bll/clash && ../bin/concord -t -c /data/adb/box_bll/clash/config.yaml'"
adb shell "su -c 'cd /data/adb/box_bll/scripts && ./webui_api.sh validate && ./webui_api.sh status && ./box.iptables check-fast'"
adb shell "su -c '/data/adb/box_bll/scripts/watchers status'"
adb shell "su -c 'cd /data/adb/box_bll && cat run/concord.pid && /system/bin/ss -lnut'"
```

- 单个核心 PID，四个指定程序/库为 0755，状态目录为 0700。动态库必须在可执行文件旁边。独立 `-t` 退出码为 0，默认模板应返回 `{"warnings":[]}`。WebUI 的 `verified`、`running` 为 true，`gate` 为 `arm`，`phase` 为 `ready`。若设置过手动暂停或 Wi-Fi 旁路，应先恢复接管。
- `status` 的 `tailscale.login.url` 可能是仅供本机使用的临时授权链接。不要把整个输出贴入公开工单。
- 未设置控制密码时，可临时转发到本机检查版本。端口 19090 如已被占用，请更换。设置了密码时优先用已授权面板验证，避免将密码写进命令历史。

```sh
adb forward tcp:19090 tcp:9090
curl.exe --fail http://127.0.0.1:19090/version
curl.exe --fail http://127.0.0.1:19090/configs
adb forward --remove tcp:19090
```

Linux 请将 `curl.exe` 写成 `curl`。通过“节点与规则”打开本地 Zashboard，验证节点列表。打开原版 SurfingTile，核对回环地址、端口、密码与“总模式”。从系统快捷设置添加磁贴，实际点按停止、开启，并在两个可用节点间切换。停止时检查 `disable`、进程和残留规则。开始时确认只有一个 PID，面板选择同步更新。重启使用 `box.service`，不要调用不存在的 REST 重启或升级接口。

正常开机后，`watchers status` 应显示模块目录、hosts 目录、网络目录与 `rt_tables` 对应的监听器。如果系统没有创建 `rt_tables`，脚本会等待它出现。需要手动恢复时可以运行 `adb shell "su -c '/data/adb/box_bll/scripts/watchers restart'"`，无需重启内核。手动暂停时，网络变化和 `box.iptables repair` 均应保持暂停。

首次使用 SurfingTile 的启停功能，请在 Root 管理器中核对原版应用后授权 `com.github.surfing`。重装 APK 后授权可能已经失效。若日志提示找不到 `su`，先检查授权状态，随后重新打开应用。

网络切换后若仍显示已接管但无法正常上网，请在脚本目录执行 `./box.iptables check-fast`。接管时会检查门控、虚拟 IPv6 路由、DNS 和当前模式的规则。暂停时只检查已暂停的门控，恢复接管时重新检查完整规则。自动修复前的失败原因会写入 `run/run.log`。成功修复会立即清除冷却计时，短时间内再次丢失规则也能触发修复。连续失败仍受次数和冷却限制。

### 验证系统 DNS 与网页访问

请用非 Root 的 Android 进程解析域名，并在普通浏览器中打开 `https://example.com/`。确认页面实际可读。纯 IP 测试、控制器的 `/dns/query` 或直接查询本机 1053 端口都无法覆盖系统解析器的完整路径。

```sh
adb shell ping -c 1 -W 2 example.com
adb shell "su -c '/system/bin/iptables -t nat -nvL CLASH_DNS_LOCAL'"
adb shell "su -c '/system/bin/iptables -t nat -nvL CLASH_DNS_REPLY'"
adb shell "su -c '/system/bin/dumpsys dnsresolver | head -25'"
```

关注第一条命令能否显示解析出的 IP。ICMP 回包受远端和 fake-IP 设置影响。配置系统严格私人 DNS 或浏览器安全 DNS 时，查询可能不经过 UDP 53。使用普通 IPv4 UDP DNS 测试时，TPROXY、REDIRECT 与 MIXED 应在 `CLASH_DNS_REPLY` 中出现原始目标端口 53 的 SNAT 命中。纯 TUN 不建这条链。暂停后检查该链已撤销，恢复后换一个未缓存域名复测。停服和卸载后检查 `iptables-save` 无 `CLASH_DNS_` 残留。

## 3. 透明转发、分应用与切网

先确保设备没有手动 HTTP/SOCKS 代理，关闭会干扰测试的其他 VPN。准备一个你控制的远端 TCP 和 UDP 回显服务，记录测试前后的计数。向服务发送随机文本，核对响应内容与远端看到的来源，单纯网络连通不能证明经过代理。

```sh
adb shell "su -c 'cd /data/adb/box_bll/scripts && ./box.iptables check; /system/bin/ip rule; /system/bin/ip -6 rule; /system/bin/ip route show table 2024; /system/bin/ip -6 route show table 2024'"
adb shell "su -c '/system/bin/iptables -t mangle -nvL BOX_LOCAL; /system/bin/iptables -t mangle -nvL BOX_EXTERNAL; /system/bin/ip6tables -t mangle -nvL BOX_EXTERNAL'"
adb shell "su -c 'dumpsys connectivity | grep -i VPN | head -20'"
```

每次只改 `/data/adb/box_bll/scripts/box.config` 中的一项，再运行以下命令。对照实际外发的目标与远端回显、计数器、控制面连接列表和 Android 的 VPN 状态。Root 透明代理不应创建系统 VPN 会话。

```sh
adb shell "su -c 'cd /data/adb/box_bll/scripts && ./webui_api.sh restart && ./box.iptables check'"
```

| 场景 | 预期与检查位置 |
| --- | --- |
| `TPROXY` | 双栈 TCP、UDP 回显通过，mangle 的 `BOX_LOCAL` 与 `BOX_EXTERNAL` 对应计数增长。表 2024 出现 `local default dev lo` |
| `REDIRECT` | IPv4 TCP 命中 nat 的 `BOX_LOCAL`，普通 UDP 不计入验收。IPv6 观察 `status.redirect6` 的 `nat`、`tproxy` 或 `filter` |
| `TUN` | `ip link show Meta` 为 UP，2025 表指向 Meta，mangle 的 `SC_TUN_OUT`、`SC_TUN_PRE` 随应用或共享请求计数 |
| `MIXED` | IPv4 TCP 命中 nat，UDP 命中 TUN。IPv6 TCP 和 UDP 均命中 TUN |
| 分应用 | 在 `user_packages_list` 写入测试应用的 Android 用户号和包名。黑名单中该 UID 直连，切换白名单后该 UID 代理，另一个测试应用结果相反。使用非 Root 进程生成流量 |
| 单独禁网 | `block.list` 是独立的联网阻止名单。用 `scripts/box.block list` 检查已经解析的 UID。名单里只有未安装的包时不应生成空的 `SURF_BLOCK` 链。检查 `dmesg`，系统包管理器不应收到读取这份文件的 SELinux 拒绝 |
| Wi-Fi | 启用 `enable_network_service_control` 和 `bypass_via_iptables`，依次单独开启 `enable_ssid_filter`、`enable_mac_filter`。在命中与未命中的接入点间切换，查看 `./box.iptables bypass-present`、实际出口和 PID。两项同时打开时 SSID 优先 |
| 热点、USB | 保持 `enable_ap_proxy="true"`，分别连接一个物理客户端。确认真实下行接口命中 `ap_list`，双向测试 TCP、UDP、DNS，再关闭共享代理复测直连。检查 IPv4 和运营商可用的 IPv6，注意系统硬件共享加速可能绕过计数器 |
| IPv6 防泄漏 | 在双栈网络用普通应用和非 Root ADB shell 分别访问自有 IPv6 目标。设置 `ipv6="disable"` 后两者的 IPv6 外发都应失败，IPv4 应保持可用。需要 IMS 的接口先配置 `ipv6_disable_exclude`。回环和系统服务保留例外，Root 命令不能代表普通应用 |
| 门控 | 概览暂停后，原 PID 不变，透明代理停用。恢复后再次运行 `check-fast`。WLAN 旁路与手动暂停应各自独立 |

切换到 TUN 或 MIXED 后，在设备上确认接口确实由本次启动创建。再切回 TPROXY，确认接口和对应路由消失。单独看到核心已启动、配置校验成功或控制端可访问，都不足以证明 TUN 正常。遇到 `TUN was not created` 时检查 `run/ready.json`、`run/concord.log`、TUN 设备路径、SELinux 拒绝及系统中同名接口。不要绕过就绪检查。

切换 IPv6 前后用同一接口比对 `disable_ipv6` 和 `accept_ra`。将 `wlan0` 换成测试接口。停服后应恢复原值，接口已被系统重建时应保留新接口的设置。网络重新分配地址可能需要一些时间。避免在仅有 IPv6 的上行网络中关闭 IPv6。

```sh
adb shell "su -c 'cd /proc/sys/net/ipv6/conf && cat all/accept_ra default/accept_ra wlan0/disable_ipv6 wlan0/accept_ra'"
adb shell "su -c '/system/bin/ip6tables -nvL IPV6_DISABLE; /system/bin/ip6tables -nvL IPV6_DISABLE_FWD'"
```

在仅有 IPv4 的上行网络中，开启 IPv6 代理和 Tailscale 后检查备用路由。对应地址应替换为自己的对端。旧内核可能把指向 `lo` 的普通 IPv6 路由标为 `unreachable`，此时请核实是否正在运行新版脚本。若表 2028 已由别的服务占用，模块不会覆盖它。

```sh
adb shell "su -c '/system/bin/ip -6 route show table 2028; /system/bin/ip -6 route get fd7a:115c:a1e0::1 uid 2000'"
```

应能看到 `local fd7a:115c:a1e0::/48 dev lo`。TUN 与混合模式的备用源地址是 TUN 的虚拟 IPv6 地址，TPROXY 使用 `::1`。同时从普通应用发出请求，检查计数和实际双向回包。

## 4. Tailnet、入站与升级

1. 在 WebUI 填写设备名称，使用一次性 Auth Key 或授权链接，设置 TCP 40131 和 UDP 40132 后选择“保存并重启”。真实登录过程中可先出现等待授权或等待批准。只在自己有权限的 Tailnet 中测试，限制入站访问主体。
2. 查看控制面上唯一的设备与 `status.tailscale.ips`。确认没有哈希错误，`online` 为 true。开启 MagicDNS 后用完整的对端名称访问，再关闭并用 IP 访问。手机直接访问对端 IPv4 和 IPv6 的 TCP/UDP 服务。不要只使用 ping 判断 userspace 模式是否有效。
3. 在手机上用可信的本地服务或 Termux 监听回环 40131、40132。另一台已获授权的 Tailnet 设备访问手机的 Tailnet IP。用两个终端在手机上运行下面的示例，要求安装了 `socat` 和 `cat`。若测试 IPv6，在另外两个终端使用相同端口和 `TCP6-LISTEN`、`UDP6-RECVFROM`，绑定 `[::1]`。结束后停止示例程序并删除测试端口。

```sh
socat TCP4-LISTEN:40131,bind=127.0.0.1,reuseaddr,fork EXEC:cat
socat UDP4-RECVFROM:40132,bind=127.0.0.1,reuseaddr,fork EXEC:cat
```

对端示例用实际 IP 替换 `100.64.0.2`。TCP 和 UDP 应分别原样返回测试行，建议每次更换文本。删除某个映射并重启后，仅对应端口应不可达。排查时先核对本机监听、Tailnet ACL、对端来源和控制面授权。

```sh
printf 'tcp-40131-check\n' | socat -T 5 - TCP4:100.64.0.2:40131
printf 'udp-40132-check\n' | socat -T 5 - UDP4-DATAGRAM:100.64.0.2:40132
```

4. 选用已批准的出口节点。在“总模式”选择 `TAILSCALE` 后，访问自管的公网服务，对照出口日志或出口节点的传输计数。验证后恢复原选择。确认 `dialer-proxy` 不形成回路。
5. 清除已用的 Auth Key，保存重启并确认仍在线。记录状态目录权限、IP、节点 ID 和主配置摘要。备份后重新刷同一个包，重启手机，无需再次登录即可通过同一节点完成两向通信。状态数据库正常运行中可能更新，不宜要求其字节摘要固定。迁移旧版本时，若模块调整了控制地址或 TUN 字段，比较 `config.yaml.pre-concord` 与主配置，核实用户订阅、规则和密钥未丢失。

```sh
adb shell "su -c 'cd /data/adb/box_bll && bin/busybox sha256sum clash/config.yaml && ls -ld clash/tailscale && scripts/webui_api.sh ts_get'"
adb shell "su -c 'cd /data/adb/box_bll && scripts/webui_api.sh status && scripts/box.iptables check'"
```

## 5. 配置事务与错误恢复

下列无密钥示例在手机上打开交互式 Root shell 执行。先复制现有 `.bak` 到安全位置，失败的候选写入也可能刷新这份快照。默认模板的 9090 为控制端口，40131 重复。预期两次 `ok=false`，前后配置摘要、PID 一致，规则自检通过。

```sh
adb shell
su
cd /data/adb/box_bll
bin/busybox sha256sum clash/config.yaml
cat run/concord.pid
scripts/webui_api.sh ts_set '{"inbound":{"tcp":[9090]}}'
scripts/webui_api.sh ts_set '{"inbound":{"tcp":[40131,40131]}}'
bin/busybox sha256sum clash/config.yaml
cat run/concord.pid
scripts/box.iptables check-fast
exit
exit
```

用单独的临时文件测试原生 YAML 解析器。下一条命令仅在 `concord -t` 拒绝错误语法时成功退出，不触碰主配置。

```sh
adb shell "su -c 'cd /data/adb/box_bll && test ! -e run/test-invalid.yaml && echo mesh: [ > run/test-invalid.yaml && ! bin/concord -t -c /data/adb/box_bll/run/test-invalid.yaml && rm -f run/test-invalid.yaml'"
```

后端以 `service.lock` 串行执行变更。写入时保存 `config.yaml.bak`，在同目录暂存并用 `concord -t` 预检，校验失败时原文件不替换，不停止旧服务。WebUI“保存并重启”还会在启动命令失败时还原备份，并在原服务运行时尝试恢复。手工直接覆盖配置不会触发写入事务，服务预检发现损坏时会拒绝重启。手工恢复前核对备份版本及路径。

```sh
adb shell "su -c 'cd /data/adb/box_bll && ls -l clash/config.yaml* && scripts/webui_api.sh logs 80'"
adb shell "su -c '/data/adb/box_bll/scripts/webui_api.sh rollback'"
```

## 6. 接口、卸载与异常排查

所有公开指令由 `/data/adb/box_bll/scripts/webui_api.sh` 调用。标准输出为一份 `{"ok":true,"data":{},"error":null}` 形式的 JSON，失败时 `ok=false` 并返回非零退出码。自行调用时不要把秘密放在命令行参数中，可向 `ts_set` 的标准输入传送 JSON。

| 操作 | 用途 |
| --- | --- |
| `status`、`validate`、`logs 80` | 查询 PID、门控、组件摘要、登录状态，执行主配置预检，读取最近 1 至 1000 行日志 |
| `ts_get`、`ts_set <json>` | 读取掩码设置或只更新指定字段。省略 Auth Key 或回传八个星号会保留原值，空串清除 |
| `ts_set64`、`ts_apply64` | WebUI 通过标准输入提交 Base64 编码 JSON。后者还会重启并在启动失败时恢复。Base64 不提供保密性 |
| `start`、`stop`、`restart`、`toggle_gate [arm或disarm]` | 调用服务脚本或切换门控 |
| `login`、`open_login`、`open_dashboard`、`rollback` | 请求授权、在系统浏览器打开授权页或面板、校验备份并恢复 |

无法启动时检查 `run/prepare.json`、`run/check.log`、`run/ready.json`、`run/iptables.log` 和 `run/concord.log`。先查看脱敏日志，原始文件仅限本机。若有 SELinux 拒绝，记录相关的域、路径和操作，避免关闭 SELinux。发现动态库不匹配时重新安装整包。缺少 TUN 时选择可用的 TPROXY 或 REDIRECT。

**卸载会清除模块管理的数据和登录态。** 完成备份后从管理器卸载并重启，检查模块路径、进程、策略路由和专有链。预期无模块数据目录、核心进程或专有规则。独立安装的 SurfingTile 应用保留，按需自行卸载。

```sh
adb shell "su -c 'test ! -e /data/adb/modules/Surfing && test ! -e /data/adb/box_bll && test ! -e /data/adb/service.d/Surfing_service.sh && echo removed'"
adb shell "su -c 'pidof concord; /system/bin/ip rule; /system/bin/ip -6 rule'"
adb shell "su -c '/system/bin/iptables-save | grep -e BOX_ -e SC_TUN -e SC_RED -e CLASH_DNS -e SURF_ -e NET_BYPASS'"
adb shell "su -c '/system/bin/ip6tables-save | grep -e BOX_ -e SC_TUN -e SC_RED -e CLASH_DNS -e SURF_ -e NET_BYPASS'"
```

最后两条命令在没有匹配时通常返回 1。请跟安装前记录对比，排除其他模块的同名项。
