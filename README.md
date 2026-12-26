# Surfing · Concord

面向 Android 10 及以上、已取得 Root 的 ARM64 设备。保留 Surfing 的模块 ID `Surfing`、目录、磁贴与防火墙，把独立运行的 Concord、同批构建的 tsnet 动态库和管理页装进一个刷机包。此项目是独立移植，未获上游官方背书。

## 安装

1. 下载 Actions 中 `Surfing-Concord-arm64` 的构建产物，先解开 GitHub 的外层压缩包。管理器只刷里面的 **`Surfing-Concord-arm64.zip`**。`x86_64-wsa` 仅供 x86_64 Android 验证，不能给手机刷。不要刷源码压缩包。
2. 比对 `SHA256SUMS`。保留可用的 ADB 连接。已装 Surfing 时先离线备份 `/data/adb/box_bll`，尤其是 `clash/config.yaml`、订阅、规则与 `clash/tailscale/`。数据含密钥，备份请放到受保护的位置。
3. 关闭其他接管相同端口、TUN 或 iptables 的模块。通过 Magisk、KernelSU 或 APatch 的模块管理器本地安装，完成后重启。安装器按 Android API 和主 ABI 拒绝错误的包。安装中会停止旧的 Surfing 服务。
4. 打开模块 WebUI。KernelSU 与 APatch 可用管理器入口，Magisk 可用提供 `window.ksu.exec` 的 WebUI X。概览中的“节点与规则”由系统浏览器打开本地面板。新模板默认使用直连，未填订阅地址时不会请求占位符。通过 SurfingTile 或修改 `proxy-providers` 的 `url` 配置订阅后，重启服务并选择分流节点。
5. 在“诊断”页校验。正常状态为“内核与 tsnet 动态库均已通过”、服务在运行、透明代理已接管。需要临时直连时关闭“接管流量”，可保留核心和 Tailnet。完整测试、断网恢复与卸载见 [真机验证手册](docs/TESTING.md)。

### 运行约定

| 位置 | 用途 |
| --- | --- |
| `/data/adb/box_bll/bin/` | `concord`、`libconcord_tsnet.so`、`scctl` 与 BusyBox。前三者权限 0755 |
| `/data/adb/box_bll/clash/config.yaml` | 主配置。新模板另存于 `config.example.yaml` |
| `/data/adb/box_bll/clash/tailscale/` | 节点身份、登录态等私有数据。升级时在停服后完整复制，卸载时清除 |
| `/data/adb/box_bll/scripts/box.config` | 代理模式、接口、应用、Wi-Fi 策略及端口。文件是受信任的 mksh 脚本 |
| `/data/adb/box_bll/scripts/webui_api.sh` | 仅 Root 使用的本地 JSON 接口 |
| `/data/adb/box_bll/run/` | 日志、启动诊断和受权限保护的 `mesh.sock` |
| `/data/adb/modules/Surfing/webroot/` | 本地管理页。上游入口原来跳转到 9090，现保留独立的面板按钮 |
| `/dev/.surfing/` | 本次开机的文件锁、防火墙状态、规则与门控记录 |

原版 SurfingTile 7.3.0 随包提供，已安装时不覆盖。原 APK 的启停仍由模块的 `disable` 事件控制，节点切换通过 Clash REST API 完成。模板控制端为 `127.0.0.1:9090`，初始 `secret` 为空。本机其他普通应用也可能访问回环端口，建议设置强密码，同步更新磁贴与面板。默认 `lan-allowed-ips` 将显式 HTTP/SOCKS 入口限定在回环地址，热点通过透明转发工作。旧的自定义配置请自行检查访问范围。

首次使用磁贴启停时，请在 Root 管理器中核对并授权原版 SurfingTile（`com.github.surfing`）。管理器可能对未授权的应用隐藏 `su`。若只使用模块 WebUI，可以不授予磁贴 Root 权限。

## 流量接管

通过 `scripts/box.config` 设置 `proxy_method` 并重启服务。系统需要对应的 netfilter 模块、策略路由、Root 权限与 SELinux 许可。核心通过 Root 套接字或内核 TUN 接管流量，无需申请 Android VpnService。

| 模式 | IPv4 | IPv6 开启时 |
| --- | --- | --- |
| `TPROXY`，默认 | TCP、UDP | TCP、UDP |
| `REDIRECT` | TCP 和 DNS | 优先 TCP REDIRECT。缺少 IPv6 NAT 时，TCP 与 DNS 用 TPROXY，再缺 TPROXY 时启用 IPv6 过滤。普通 UDP 不属于此模式的代理范围 |
| `TUN` | TCP、UDP 经 `Meta` | TCP、UDP 经 `Meta` |
| `MIXED` | TCP REDIRECT，UDP 经 TUN | TCP 和 UDP 均经 TUN |

- `proxy_mode="blacklist"` 时名单绕过，`"whitelist"` 时仅代理名单。示例为 `user_packages_list=("0:com.android.shell" "10:org.example.app")`。兼容旧的 `proxy_mode="core"` 纯 TUN 设置。要按应用控制 TUN，请使用 `proxy_method="TUN"` 加黑白名单。
- 热点与 USB 共享由 `enable_ap_proxy` 和 `ap_list` 控制。开启 Wi-Fi 自动策略需将 `enable_network_service_control` 设为 `"true"`，选择 SSID 或 BSSID 过滤及黑白名单。推荐 `bypass_via_iptables="true"`，切网时保留核心与登录态。
- 脚本管理 `tproxy-port` 1536、`redir-port` 7891、DNS 1053 及 TUN 设备。勿让 `routing-mark` 复用 `0x01000000` 位。Android netd 保持原有策略表。模块使用表 2024、2025、2028，以及优先级 2021 至 2027、31999 的条件规则。检测到表或优先级冲突应先停用冲突模块。
- 内网豁免保留 `100.64.0.0/10`、`fd7a:115c:a1e0::/48` 和模板 fake-IP 网段给核心。动态地址只添加主机路由例外。IPv4-only 网络下，仅为本机启用的虚拟 IPv6 前缀补充备用查找，不安装全局 IPv6 默认路由。
- 如果设备缺少 IPv4 TPROXY，Surfing 会尝试切到 REDIRECT。请看实际 `status.method` 与链计数确认模式，需要一般 UDP 时可选 TUN。
- TPROXY、REDIRECT 和 MIXED 的 IPv4 DNS 转发需要 conntrack 与 SNAT。模块只对本机从 UDP 53 重定向至回环 DNS 端口的请求修正回程，避免系统解析器因回复来源不符而超时。缺少所需能力时撤销接管。纯 TUN 使用设备内的 DNS 劫持。
- `ipv6="disable"` 时，过滤普通应用、ADB shell 和共享客户端的 IPv6 外发。保留回环和 Android 系统服务例外。对有全局 IPv6 地址的 `rmnet` 和 `ap_list` 接口，按名称与接口索引记录并恢复原设置，跳过 `ipv6_disable_exclude` 中的接口。纯 IPv6 网络请先保留 IPv6，避免影响 IMS 和上网。暂停时需撤销整套规则以恢复接口，核心继续运行。

## Tailscale

在 WebUI 的 Tailscale 页启用，填写设备名称，使用一次性 Auth Key 或启用服务后取得授权链接。官方控制服务请保留 `control-url` 为空。自管服务器需有可信 HTTPS 证书。密钥输入仅用于本机配置，已保存的密钥不会回显。首次上线后可勾选清除 Auth Key，已登录设备使用状态目录继续认证。请勿将授权链接、配置、备份、状态目录或原始日志对外分享。

下面打开 TCP 8080、22022 和 UDP 51820，使用前请按实际服务和 Tailnet 访问策略缩减端口。

```yaml
mesh:
  tailscale:
    enable: true
    hostname: "android-root"
    auth-key: ""
    control-url: ""
    state-dir: tailscale
    ephemeral: false
    accept-routes: false
    exit-node: ""
    exit-node-allow-lan-access: false
    dialer-proxy: ""
    magic-dns: true
    inbound:
      tcp: [8080, 22022]
      udp: [51820]
```

- `inbound` 是 TCP、UDP 各自的**整型端口列表**。对端访问手机 Tailnet IP 的端口 N，Concord 转到本机回环的端口 N。两侧端口号相同，不能写 `from/to` 或地址对象。配置不启动应用服务，也不替代 Tailnet 的访问控制。TCP 1 及核心占用的同协议端口不可使用。
- `dialer-proxy` 留空或填已有的代理/代理组，避免将底层连接送回 `TAILSCALE`。要使用 Exit Node，先在控制面批准出口，填入出口设备并重启，再按需在模板“总模式”选择 `TAILSCALE`。仅填写出口不会改写原有分流规则。自定义模板可自行将该出站加入策略组。
- `magic-dns` 是本移植的启动选项。关闭时，模块拒绝由 mesh 接管的私有名称查询，仍可使用 Tailnet IP。它不会修改管理控制台的全网设置。
- 用户的 Tailscale Auth Key、REST 密码在 YAML 和历史备份中可能以明文保存。配置文件权限 0600，状态目录 0700。不要将已配置的运行目录用于重新打包。

## 构建与来源

[GitHub Actions 工作流](.github/workflows/build-surfing-concord.yml) 在 main 推送、版本标签或手动触发时执行。固定源码提交与工具链，防止未审计的上游版本混入同一构建。

| 组件 | 来源 |
| --- | --- |
| Concord | [7305c410](https://github.com/concord-net/concord/commit/7305c410cbba7d09e75aef7f9e74c8cf85f375c3)，`concord-desktop` 的 `concord` 目标 |
| Surfing | [457046ea](https://github.com/GitMetaio/Surfing/commit/457046ea639204af80dc1b9b5db26f87727c4ffb)，含 #340 的规则自检及修复冷却重置、#337 的 Wi-Fi 重试和 #333 的 BSSID 识别、监听器与防火墙恢复 |
| Tailscale | 上游锁定的 `github.com/sagernet/tailscale v1.106.3-sing-box-1.15-mod.1` |
| 工具链 | Ubuntu、NDK r28c 28.2.13676358、API 29、Rust 1.100.0、Go 1.27.5、CGO |
| 本地面板 | [Zashboard v3.30.0](https://github.com/Zephyruso/zashboard/releases/tag/v3.30.0)，打包前固定校验摘要 |

[Android Root 补丁](patches/concord/0001-android-root.patch) 用 `CONCORD_ANDROID_ROOT=1` 选择独立程序路径。保留 `aarch64-linux-android`、Bionic 和原有 TPROXY 实现。Root TUN 优先打开 `/dev/tun`，仅在路径不存在时回退到 `/dev/net/tun`，通过 `TUNSETIFF` 创建独占的非持久设备。地址、MTU、转发和路由由模块脚本设置。补丁还提供仅本地的状态/登录通道与独立动态库校验，不更改代理协议、分流规则引擎或 tsnet 的入站转发算法。

`crates/tsnet/build.rs` 用 NDK 交叉编译 Go 共享库，将 SHA-256 固化进同批 Rust 可执行文件。构建脚本从 Cargo JSON 获取二者，拒绝摘要不匹配的产物。不要单独替换或再处理 `.so`。`scctl` 负责 YAML 局部编辑、权限检查、原子写入和状态汇总，不需要设备安装额外运行库。

可在准备好相同工具链、Android NDK、CMake、Ninja、libclang、Python 3、Node.js、mksh 的 Linux 主机中复现。仓库根目录执行以下命令，每次构建使用全新或干净的 Concord 检出目录。

```bash
git clone https://github.com/concord-net/concord.git concord
git -C concord checkout 7305c410cbba7d09e75aef7f9e74c8cf85f375c3
export TARGET=aarch64-linux-android RUSTUP_TOOLCHAIN=1.100.0 CGO_ENABLED=1
export ANDROID_NDK_HOME="$ANDROID_SDK_ROOT/ndk/28.2.13676358"
rustup target add "$TARGET" --toolchain "$RUSTUP_TOOLCHAIN"
python3 ci/test-module.py
node --check webroot/app.js
bash ci/build-core.sh
bash ci/build-bridge.sh
python3 ci/package.py
(cd dist && sha256sum -c SHA256SUMS)
```

GLIBC、musl、`libc++_shared.so` 依赖或不正确的架构、解释器和 ELF 对齐会导致构建失败。产物包含刷机包、配对的二进制、`SHA256SUMS`、编译和 ELF 检查日志。使用和再分发请阅读 [GPL-3.0](LICENSE) 及刷机包中的 `Concord-NOTICES.md`，保留上游署名和第三方许可。

ARM64 安装器和服务使用 [BusyBox 1.36.1.1](docs/BusyBox-NOTICE.md)，取自 Magisk 官方构建依赖，适用于 4 KiB 和 16 KiB 页内核。此工具独立运行，遵循 [GPL-2.0-only](docs/BusyBox-LICENSE.txt)。CI 还会检查其每个 ELF 加载段的地址、偏移和对齐。x86_64 测试包使用 Root 管理器自带的 BusyBox。
