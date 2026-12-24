"""Offline invariants for the shipped root module. Run from any checkout path."""
import ipaddress
import re
import subprocess
from html.parser import HTMLParser
from pathlib import Path

root = Path(__file__).resolve().parents[1]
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
