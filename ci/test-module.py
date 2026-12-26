"""Offline invariants for the shipped root module. Run from any checkout path."""
import ipaddress
import re
import struct
import subprocess
import tempfile
from html.parser import HTMLParser
from pathlib import Path

root = Path(__file__).resolve().parents[1]
# The installer invokes this static executable before the core even runs.
# Check both alignment and congruence of each PT_LOAD for native 16 KiB pages.
busybox = (root/"box_bll/bin/busybox").read_bytes()
assert busybox[:6] == b"\x7fELF\x02\x01" and struct.unpack_from("<HH",busybox,16) == (2,183)
phoff, = struct.unpack_from("<Q",busybox,32)
entsize, count = struct.unpack_from("<HH",busybox,54)
assert entsize == 56 and phoff+count*entsize <= len(busybox)
loads = 0
for i in range(count):
    kind, _, offset, va, _, filesz, memsz, align = struct.unpack_from("<II6Q",busybox,phoff+i*entsize)
    assert kind != 3, "Unexpected PT_INTERP in the static BusyBox"
    if kind == 1:
        loads += 1
        assert filesz <= memsz and offset+filesz <= len(busybox)
        assert align >= 16384 and (va-offset) % 16384 == 0, "BusyBox is incompatible with 16 KiB pages"
assert loads
print("PASS static ARM64 BusyBox 16 KiB PT_LOAD alignment and offsets")
scripts = root/"box_bll/scripts"
config = (scripts/"box.config").read_text()
profile = (root/"box_bll/clash/config.yaml").read_text()
assert "external-controller: 127.0.0.1:9090" in profile
assert 'lan-allowed-ips: [127.0.0.0/8, "::1/128"]' in profile
assert "routing-mark: 0 " in profile
assert "    state-dir: tailscale" in profile
assert re.search(r"(?m)^    auth-key: \"\"$",profile)
assert re.search(r"(?m)^    inbound:\n      tcp: \[\]\n      udp: \[\]",profile)
for shell,yaml in (("tproxy_port","tproxy-port"),("redir_port","redir-port"),("clash_dns_port","listen")):
    port = re.search(rf'(?m)^{shell}="(\d+)"',config)[1]
    assert re.search(rf'(?m)^\s*{yaml}: (?:0\.0\.0\.0:)?{port}$',profile)
for var, excluded in [
    ("intranet",["100.64.0.0/10","198.18.0.0/16"]),
    ("intranet6",["fd7a:115c:a1e0::/48","fdfe:dcba:9876::/64"]),
]:
    nets = re.search(rf"(?ms)^{var}=\((.*?)\)",config)[1].replace("\\\n"," ").split()
    ranges = [ipaddress.ip_network(n) for n in nets]
    for cidr in excluded:
        assert all(not ipaddress.ip_network(cidr).overlaps(net) for net in ranges), cidr
    if var=="intranet":
        for addr in ["100.63.255.255","100.128.0.0","192.168.42.1","172.31.0.1"]:
            assert any(ipaddress.ip_address(addr) in net for net in ranges)
    else:
        rest = [ipaddress.ip_network("fc00::/7")]
        for hole in map(ipaddress.ip_network,excluded):
            parent = next(n for n in rest if hole.subnet_of(n))
            rest.remove(parent)
            rest.extend(parent.address_exclude(hole))
        assert set(rest).issubset(set(ranges))
for script in [*root.glob("*.sh"),*scripts.glob("*")]:
    raw = script.read_bytes()
    assert b"\r" not in raw and (script.name=="box.config" or raw.startswith(b"#!/system/bin/sh")), script
    assert not re.search(rb"\b(mihomo|/(?:restart|upgrade)(?!-))\b",raw), script

# Run only the upstream BSSID parser, using synthetic Android dumpsys output.
# No network, real Wi-Fi identifiers or elevated permissions are involved.
handler = (scripts/"ctr.inotify").read_text()
extract = handler[handler.index("get_current_bssid() {"):handler.index("get_current_ssid() {")]
candidate = "Candidate { current connected bssid AA:BB:CC:DD:EE:FF freq 2412 }"
other = "Candidate { current connected bssid AA:BB:00:11:EE:FF freq 2412 }"
for mask, lines, expected in [
    ("AA:BB:CC:DD:EE:FF", [], "aa:bb:cc:dd:ee:ff"),
    ("02:00:00:00:00:00", [candidate], "unknown"),
    ("A*:BB:**:**:EE:FF", [candidate], "aa:bb:cc:dd:ee:ff"),
    ("B*:BB:**:**:EE:FF", [candidate], "unknown"),
    ("AA:BB:**:**:EE:FF", [candidate, other], "unknown"),
    ("AA:BB:**:**:EE:FF", [other.replace("2412", "5180"), candidate], "aa:bb:cc:dd:ee:ff"),
]:
    data = "\n".join([f"mWifiInfo BSSID: {mask}, Frequency: 2412", *lines, ""])
    got = subprocess.check_output(["mksh", "-c", "dumpsys() { cat; }\n" + extract + "\nget_current_bssid"],
                                  text=True, input=data, timeout=5).strip()
    assert got == expected, (mask, got, expected)
print("PASS Wi-Fi BSSID, masked, ambiguous and frequency-matched candidates")

# PM must not inherit the protected list as its input, even from an inotifyd
# handler. Android's cmd passes that descriptor to system_server via Binder.
block = (scripts/"box.block").read_text()
resolver = block[block.index("all_targets() {"):block.index("cleanup_rules() {")]
with tempfile.TemporaryDirectory() as temp:
    listing = Path(temp)/"block.list"
    listing.write_bytes(b"# ignored\r\n\napp.missing\r\napp.test\r\napp.sameuid\napp.test\napp.last")
    mock = '''pm() {
        if read -r anything; then return 1; fi
        printf '%s\n' 'package:app.test uid:10101' 'package:app.test2 uid:10202' \
            'package:app.sameuid uid:10101' 'package:app.last uid:20102'
    }
    '''
    got = subprocess.check_output(["mksh", "-c", mock + resolver + '\nBLOCK_LIST="$1"; all_targets',
                                   "test", str(listing)], text=True, input="private input\n", timeout=5)
    assert got.splitlines() == ["app.test 10101", "app.last 20102"], got
print("PASS PM descriptor isolation, exact package match and unique UID rules")

iptables = (scripts/"box.iptables").read_text()
# Exercise the real recovery decisions with a private state directory. Only the
# kernel-facing checks are stubbed. No iptables or network privileges are used.
def shell_function(text, name):
    start = text.index(name + "() {")
    return text[start:text.index("\n}", start)+2] + "\n"

recovery = "".join(shell_function(iptables, name) for name in (
    "phase_value", "iptables_phase", "write_method", "effective_method",
    "gate_lists_ready", "reset_repair_state", "finish_enable", "repair_needed", "check_fast"))
with tempfile.TemporaryDirectory() as tmp:
    setup = r'''
state_dir=$1
iptables_gate_file=$1/iptables.gate
repair_limit=1
ipv6=enable
gate=arm
good=1
routes=1
log() { echo "$2"; }
audit() { echo "$*" >> "$state_dir/audit"; }
gate_check() { [ "$1" = "$gate" ]; }
can_repair() { [ "$gate" = arm ]; }
sc_reply_enable() { return 0; }
sc_ula_enable() { return 0; }
sc_ula_check() { [ "$routes" = 1 ]; }
check_rules() { [ "$good" = 1 ] && [ "$1" = TPROXY ]; }
cleanup_failed_enable() { return 0; }
date() { echo 1700000000; }
'''
    checks = r'''
echo test > "$state_dir/iptables.gates.4"
echo test > "$state_dir/iptables.gates.6"
if check_fast; then exit 10; fi
finish_enable TPROXY && check_fast || exit 11
echo invalid > "$iptables_gate_file"
if check_fast; then exit 12; fi
echo arm > "$iptables_gate_file"
gate=disarm
if check_fast; then exit 13; fi
echo disarm > "$iptables_gate_file"
good=0; routes=0
check_fast || exit 14
if repair_needed; then exit 15; fi
gate=arm; echo arm > "$iptables_gate_file"
if check_fast; then exit 16; fi
routes=1
for attempt in 1 2; do
    good=0
    if check_fast; then exit 17; fi
    repair_needed || exit 18
    [ "$(cat "$state_dir/iptables.repair_cnt")" = 1 ] || exit 19
    good=1
    finish_enable TPROXY && check_fast || exit 20
    [ "$(cat "$state_dir/iptables.repair_ts")" = 0 ] || exit 21
done
good=0
repair_needed || exit 22
if finish_enable TPROXY || repair_needed; then exit 23; fi
grep -q repair-cooldown "$state_dir/audit" || exit 24
good=1
if repair_needed; then exit 25; fi
[ "$(cat "$state_dir/iptables.repair_ts")" = 0 ] || exit 26
[ "$(cat "$state_dir/iptables.repair_cnt")" = 0 ] || exit 27
check_fast || exit 28
'''
    diagnostics = subprocess.check_output(["mksh", "-c", setup+recovery+checks, "check", tmp],
                                          text=True, timeout=8)
    for note in ["phase=unknown", "gate 状态文件缺失或无效", "expected=arm", "IPv6 虚拟网段"]:
        assert note in diagnostics, diagnostics
print("PASS active and paused checks, consecutive successful repairs, retained failure cooldown")
# Test the DNS rule builders without privileges. A DNS redirect is useful only
# if the reply matches the tuple expected by Android's connected UDP socket.
reply = iptables[iptables.index("dns_reply_hook() {"):iptables.index("start_redirect() {")]
fixture = '''
SYS_IPTABLES=mock
mock() {
    case "$5" in -C|-D) return 1 ;; esac
    echo "$*"
    [ "$5" != -A ] || [ "$broken" != yes ]
}
log() { :; }
check_chain() { return 0; }
clash_dns_port=11053
dns_forward=false
dns_reply_enable REDIRECT || exit 1
dns_forward=true
dns_reply_enable TUN || exit 2
dns_reply_enable TPROXY || exit 3
clash_dns_port=11153
dns_reply_disable || exit 4
broken=yes
if dns_reply_enable MIXED; then exit 5; fi
'''
got = subprocess.check_output(["mksh", "-c", reply + fixture], text=True, timeout=5).splitlines()
assert got == ["-w 10 -t nat " + line for line in [
    "-N CLASH_DNS_REPLY",
    "-A CLASH_DNS_REPLY -p udp --dport 11053 -m conntrack --ctdir ORIGINAL --ctorigdstport 53 -j SNAT --to-source 127.0.0.1",
    "-I POSTROUTING 1 -o lo -d 127.0.0.1 -p udp -j CLASH_DNS_REPLY",
    "-F CLASH_DNS_REPLY", "-X CLASH_DNS_REPLY",
    "-N CLASH_DNS_REPLY",
    "-A CLASH_DNS_REPLY -p udp --dport 11153 -m conntrack --ctdir ORIGINAL --ctorigdstport 53 -j SNAT --to-source 127.0.0.1",
]], got
print("PASS DNS reply scope, port changes, TUN exemption and SNAT failure handling")

# Exercise the actual mksh state journal against private fixture files only.
# The real IPv6 hooks and packets are covered separately on Android.
journal = iptables[iptables.index("disable_ipv6() {"):iptables.index("wait_tun_device() {")]
assert "/conf/all/" not in journal and "/conf/default/" not in journal
journal = journal.replace("/proc/sys/net/ipv6/conf/", '"$root"/conf/').replace("/sys/class/net/", '"$root"/if/')
assert "/proc/" not in journal and "/sys/" not in journal
with tempfile.TemporaryDirectory() as temp:
    base = Path(temp)
    for idx, name in enumerate(["eth0", "eth1", "eth2", "all", "default", "lo", "rmnet_ims"], start=11):
        conf = base/"conf"/name
        conf.mkdir(parents=True)
        (conf/"accept_ra").write_text("1\n" if name != "eth2" else "0\n")
        (conf/"disable_ipv6").write_text("0\n" if name != "eth2" else "1\n")
        (base/"if"/name).mkdir(parents=True)
        (base/"if"/name/"ifindex").write_text(f"{idx}\n")
    stub = '''root="$1"
ipv6_disabled_flag="$root/disabled"
ipv6_disabled_ifaces="$root/changes"
ipv6_filter_enable() { return 0; }
ipv6_filter_disable() { return 0; }
ipv6_iface_excluded() { [ "$1" = rmnet_ims ]; }
ipv6_iface_pattern() { echo '^(eth|rmnet)'; }
mock_ip() { echo 'inet6 2001:db8::5/64 scope global'; }
SYS_IP=mock_ip
'''
    fixture = '''disable_ipv6 && disable_ipv6 || exit 1
[ "$(wc -l < "$ipv6_disabled_ifaces")" = 2 ] || exit 2
[ "$(cat "$root/conf/eth0/disable_ipv6")" = 1 ] || exit 3
[ "$(cat "$root/conf/rmnet_ims/disable_ipv6")" = 0 ] || exit 4
echo 98 > "$root/if/eth1/ifindex"
echo 2 > "$root/conf/eth1/accept_ra"
echo 0 > "$root/conf/eth1/disable_ipv6"
restore_ipv6_ra && restore_ipv6_ra || exit 5
'''
    subprocess.run(["mksh", "-c", stub+journal+fixture, "test", temp], check=True, timeout=8)
    for conf in (base/"conf").iterdir():
        assert (conf/"accept_ra").read_text().strip() == {"eth1":"2", "eth2":"0"}.get(conf.name, "1")
        assert (conf/"disable_ipv6").read_text().strip() == ("1" if conf.name == "eth2" else "0")
    assert not (base/"changes").exists()
print("PASS IPv6 interface restoration, excluded IMS, replaced interface, repeated disable/restore")

class UI(HTMLParser):
    ids = set()
    def handle_starttag(self,tag,attributes):
        props = dict(attributes)
        if "id" in props:
            assert props["id"] not in self.ids
            self.ids.add(props["id"])
        if tag in ("link","script","img","iframe"):
            link = props.get("src") or props.get("href")
            assert link in ("style.css","app.js"),link
            assert (root/"webroot"/link).is_file()
ui = UI()
ui.feed((root/"webroot/index.html").read_text())
js = (root/"webroot/app.js").read_text()
for name in re.findall(r"\$\('([\w-]+)'\)",js):
    assert name in ui.ids, name
assert "innerHTML" not in js and "window.location" not in js
print("PASS profile, ports, LAN exclusions, scripts, local UI and DOM bindings")
