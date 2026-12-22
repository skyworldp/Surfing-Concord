package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const mask = "********"
const captureMark = 0x01000000

type obj = map[string]any

var tsDefaults = obj{
	"enable": false, "auth-key": "", "hostname": "", "exit-node": "", "exit-node-allow-lan-access": false,
	"control-url": "", "accept-routes": false, "dialer-proxy": "", "magic-dns": true, "state-dir": "tailscale",
	"ephemeral": false, "interface-name": "", "routing-mark": 0,
}

func (d *document) text(path ...string) string {
	n := d.get(path...)
	if isNull(n) {
		return ""
	}
	return n.Value
}

func (d *document) tsGet() (obj, error) {
	out := obj{}
	mesh := d.get("mesh")
	if !isNull(mesh) && mesh.Kind != yaml.MappingNode {
		return nil, errors.New("mesh must be a mapping")
	}
	ts := field(mesh, "tailscale")
	if !isNull(ts) && ts.Kind != yaml.MappingNode {
		return nil, errors.New("mesh.tailscale must be a mapping")
	}
	for k, def := range tsDefaults {
		val := def
		if n := field(ts, k); !isNull(n) {
			switch def.(type) {
			case bool:
				var b bool
				if n.Decode(&b) != nil {
					return nil, fmt.Errorf("expected boolean for %s", k)
				}
				val = b
			case int:
				m, err := strconv.ParseUint(n.Value, 0, 32)
				if err != nil {
					return nil, fmt.Errorf("invalid %s", k)
				}
				val = int(m)
			default:
				val = n.Value
			}
		}
		if k == "auth-key" && val != "" {
			val = mask
		}
		out[k] = val
	}
	ports := map[string][]int{"tcp": {}, "udp": {}}
	inbound := field(ts, "inbound")
	if !isNull(inbound) {
		if inbound.Kind != yaml.MappingNode {
			return nil, errors.New("inbound must be a map")
		}
		for i := 0; i < len(inbound.Content); i += 2 {
			k, n := inbound.Content[i].Value, inbound.Content[i+1]
			if k != "tcp" && k != "udp" {
				return nil, errors.New("only tcp and udp port lists are supported")
			}
			if isNull(n) {
				continue
			}
			if n.Kind != yaml.SequenceNode {
				return nil, fmt.Errorf("expected inbound.%s array", k)
			}
			for _, v := range n.Content {
				var p int
				if v.ShortTag() != "!!int" || v.Decode(&p) != nil {
					return nil, fmt.Errorf("inbound.%s requires integers", k)
				}
				ports[k] = append(ports[k], p)
			}
		}
	}
	out["inbound"] = ports
	return out, nil
}

// Accept a partial object. Unspecified fields, including the key, are left byte-for-byte intact.
func (d *document) tsSet(data []byte) error {
	if len(data) > 65536 {
		return errors.New("request too large")
	}
	var patch map[string]json.RawMessage
	if json.Unmarshal(data, &patch) != nil || patch == nil {
		return errors.New("ts_set expects one JSON object")
	}
	if raw, changed := patch["control-url"]; changed && d.text("mesh", "tailscale", "auth-key") != "" {
		var next, key string
		if json.Unmarshal(raw, &next) == nil && next != d.text("mesh", "tailscale", "control-url") &&
			(json.Unmarshal(patch["auth-key"], &key) != nil || key == mask) {
			return errors.New("clear or replace the saved Auth Key when changing control servers")
		}
	}
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		raw := patch[k]
		if bytes.Equal(raw, []byte("null")) {
			return errors.New("null is not a valid setting")
		}
		if k == "inbound" {
			var table map[string][]int
			if json.Unmarshal(raw, &table) != nil || table == nil {
				return errors.New("expected inbound.tcp and inbound.udp arrays of integers")
			}
			for proto, ports := range table {
				if (proto != "tcp" && proto != "udp") || ports == nil {
					return errors.New("only tcp and udp integer arrays are supported")
				}
			}
			for _, proto := range []string{"tcp", "udp"} {
				if ports, ok := table[proto]; ok {
					if len(ports) == 0 && isNull(d.get("mesh", "tailscale", "inbound", proto)) {
						continue
					}
					if err := d.set(ports, "mesh", "tailscale", "inbound", proto); err != nil {
						return err
					}
				}
			}
			continue
		}
		def, known := tsDefaults[k]
		if !known {
			return errors.New("unknown Tailscale setting")
		}
		var val any
		switch def.(type) {
		case string:
			var s string
			if json.Unmarshal(raw, &s) != nil || len(s) > 4096 || strings.ContainsAny(s, "\r\n\x00") {
				return fmt.Errorf("invalid string for %s", k)
			}
			if k == "auth-key" && s == mask {
				continue
			}
			if k == "state-dir" && s != "tailscale" {
				return errors.New("state-dir is fixed to tailscale")
			}
			if k == "control-url" && s != "" {
				u, err := url.Parse(s)
				if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
					return errors.New("use an HTTPS control URL")
				}
			}
			val = s
		case bool:
			var b bool
			if json.Unmarshal(raw, &b) != nil {
				return fmt.Errorf("%s must be boolean", k)
			}
			if k == "ephemeral" && b {
				return errors.New("ephemeral nodes cannot keep a login across restarts")
			}
			val = b
		case int:
			var m uint32
			if json.Unmarshal(raw, &m) != nil || m&captureMark != 0 {
				return errors.New("routing-mark conflicts with the capture bit")
			}
			val = int(m)
		}
		if val == def && isNull(d.get("mesh", "tailscale", k)) {
			continue
		}
		if err := d.set(val, "mesh", "tailscale", k); err != nil {
			return err
		}
	}
	return d.syncExitOption()
}

// Keep an optional TAILSCALE choice only in the stock, explicitly marked group.
// A custom profile remains in full control of its own selection and rules.
func (d *document) syncExitOption() error {
	const marked = "      - TAILSCALE # SC_EXIT_OPTION"
	const hidden = "      # - TAILSCALE # SC_EXIT_OPTION"
	from, to := marked, hidden
	if d.text("mesh", "tailscale", "enable") == "true" {
		from, to = hidden, marked
	}
	for _, at := range d.starts {
		if len(d.raw)-at >= len(from) && string(d.raw[at:at+len(from)]) == from &&
			(len(d.raw) == at+len(from) || d.raw[at+len(from)] == '\n' || d.raw[at+len(from)] == '\r') {
			return d.splice(at, at+len(from), to)
		}
	}
	return nil
}

// The stock Surfing subscription section includes literal URL placeholders.
// Keep them editable by SurfingTile but never send a request for a placeholder.
func (d *document) syncProviders() error {
	providers := d.get("proxy-providers")
	if providers == nil || providers.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(providers.Content); i += 2 {
		key := providers.Content[i].Value
		n := d.get("proxy-providers", key, "type")
		link := strings.TrimSpace(d.text("proxy-providers", key, "url"))
		// Old Surfing profiles inherit HTTP from *p even for empty slots.
		// Only override a known, unused slot. Do not re-encode the merge,
		// subscription, override block, or an arbitrary custom provider.
		if n == nil && link == "此处引入您的Clash订阅链接地址" &&
			slices.Contains([]string{"1.主要地址", "2.备用地址", "3.额外地址"}, key) {
			p := d.get("proxy-providers", key)
			inherited := field(p, "<<")
			if p != nil && p.Style == 0 && p.Anchor == "" && inherited != nil && inherited.Kind == yaml.AliasNode && inherited.Value == "p" {
				pos := d.starts[p.Content[0].Line-1]
				indent := strings.Repeat(" ", p.Content[0].Column-1)
				eol := "\n"
				if bytes.Contains(d.raw, []byte("\r\n")) {
					eol = "\r\n"
				}
				if err := d.splice(pos, pos, indent+"type: inline # SC_PROVIDER"+eol); err != nil {
					return err
				}
			}
			continue
		}
		if n == nil || n.Style != 0 || n.Anchor != "" || n.LineComment != "# SC_PROVIDER" ||
			(n.Value != "inline" && n.Value != "http") {
			continue
		}
		kind := "inline"
		if link != "" && link != "此处引入您的Clash订阅链接地址" {
			u, err := url.Parse(link)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
				return fmt.Errorf("invalid provider URL at line %d", n.Line)
			}
			kind = "http"
		}
		if n.Value != kind {
			start := d.offset(n)
			if err := d.splice(start, start+len(n.Value), kind); err != nil {
				return err
			}
		}
	}
	return nil
}

func port(s string) int {
	if _, p, e := net.SplitHostPort(s); e == nil {
		s = p
	}
	n, _ := strconv.ParseUint(s, 10, 16)
	return int(n)
}

func (d *document) policy() error {
	ts, err := d.tsGet()
	if err != nil {
		return err
	}
	if ts["ephemeral"] == true || (ts["state-dir"] != "tailscale" && ts["state-dir"] != "") {
		return errors.New("persistent state must use state-dir: tailscale and ephemeral: false")
	}
	if ts["dialer-proxy"] == "TAILSCALE" {
		return errors.New("dialer-proxy cannot use TAILSCALE itself")
	}
	mark := d.text("routing-mark")
	if mark != "" {
		n, err := strconv.ParseUint(mark, 0, 32)
		if err != nil || n&captureMark != 0 {
			return errors.New("routing-mark must leave 0x01000000 clear")
		}
	}
	if ts["routing-mark"].(int)&captureMark != 0 {
		return errors.New("mesh routing-mark overlaps the capture bit")
	}
	for proto, ports := range ts["inbound"].(map[string][]int) {
		// Concord's redir listener opens both a TCP and a UDP socket.
		reserved := []int{port(d.text("mixed-port")), port(d.text("tproxy-port")), port(d.text("redir-port")), port(d.text("socks-port")), port(d.text("dns", "listen"))}
		if proto == "tcp" {
			reserved = append(reserved, 1, port(d.text("port")), port(d.text("external-controller")), port(d.text("external-controller-tls")))
		}
		seen := make(map[int]bool)
		for _, p := range ports {
			if p < 1 || p > 65535 || seen[p] || slices.Contains(reserved, p) {
				return fmt.Errorf("invalid, duplicate or reserved inbound.%s port %d", proto, p)
			}
			seen[p] = true
		}
	}
	ctrl := d.text("external-controller")
	host, p, e := net.SplitHostPort(ctrl)
	ip := net.ParseIP(host)
	if e != nil || port(p) == 0 || ip == nil || !ip.IsLoopback() {
		return errors.New("external-controller must be a loopback IP and port, e.g. 127.0.0.1:9090")
	}
	return nil
}

// The shell owns Android policy routing. Read port values from the profile at startup.
// shell never sources YAML or command output as code.
func (d *document) prepare() error {
	if d.text("mesh", "tailscale", "enable") == "true" && d.text("mesh", "tailscale", "state-dir") == "" {
		if err := d.set("tailscale", "mesh", "tailscale", "state-dir"); err != nil {
			return err
		}
	}
	if err := d.syncProviders(); err != nil {
		return err
	}
	if err := d.syncExitOption(); err != nil {
		return err
	}
	method, mode := os.Getenv("SC_METHOD"), os.Getenv("SC_MODE")
	if !slices.Contains([]string{"TPROXY", "REDIRECT", "MIXED", "TUN"}, method) || !slices.Contains([]string{"blacklist", "whitelist", "core"}, mode) {
		return errors.New("unsupported proxy_method or proxy_mode")
	}
	tun := method == "MIXED" || method == "TUN" || mode == "core"
	dev := os.Getenv("SC_TUN")
	if len(dev) == 0 || len(dev) > 15 || strings.Trim(dev, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") != "" {
		return errors.New("invalid TUN device")
	}
	for _, v := range []struct {
		key string
		val any
	}{{"enable", tun}, {"device", dev}, {"auto-route", false}, {"auto-redirect", false}, {"auto-detect-interface", false}} {
		if err := d.set(v.val, "tun", v.key); err != nil {
			return err
		}
	}
	for _, v := range []struct{ key, env string }{{"redir-port", "SC_REDIR"}, {"tproxy-port", "SC_TPROXY"}} {
		p := port(os.Getenv(v.env))
		if p == 0 {
			return errors.New("invalid proxy port in box.config")
		}
		if err := d.set(p, v.key); err != nil {
			return err
		}
	}
	if p := port(os.Getenv("SC_DNS")); p == 0 {
		return errors.New("invalid DNS port")
	} else {
		if err := d.set(true, "dns", "enable"); err != nil {
			return err
		}
		if port(d.text("dns", "listen")) != p {
			if err := d.set(fmt.Sprintf("0.0.0.0:%d", p), "dns", "listen"); err != nil {
				return err
			}
		}
	}
	mtu := port(d.text("tun", "mtu"))
	if mtu == 0 {
		mtu = 1500
	}
	if mtu < 1280 || mtu > 9000 {
		return errors.New("tun.mtu must be 1280..9000")
	}
	if err := d.set(mtu, "tun", "mtu"); err != nil {
		return err
	}
	ctrl := d.text("external-controller")
	host, ctrlPort, err := net.SplitHostPort(ctrl)
	if ctrl == "" || (err == nil && (host == "0.0.0.0" || host == "::" || host == "" || host == "localhost")) {
		if ctrl == "" {
			ctrlPort = "9090"
		}
		if err := d.set(net.JoinHostPort("127.0.0.1", ctrlPort), "external-controller"); err != nil {
			return err
		}
	}
	return nil
}
