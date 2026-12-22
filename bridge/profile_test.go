package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = "external-controller: 127.0.0.1:9090\nmixed-port: 7890\ntproxy-port: 1536\nredir-port: 7891\ndns: {listen: '0.0.0.0:1053'}\n"

func decode(t *testing.T, yaml string) *document {
	t.Helper()
	d, err := parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestStockTemplate(t *testing.T) {
	raw, err := os.ReadFile("../box_bll/clash/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := decode(t, string(raw))
	if err = d.policy(); err != nil {
		t.Fatal(err)
	}
	if err = d.tsSet([]byte(`{"enable":true,"auth-key":"example-only","inbound":{"tcp":[22,8080],"udp":[8080]}}`)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(d.raw, []byte("\n      - TAILSCALE # SC_EXIT_OPTION")) {
		t.Fatal("exit choice missing")
	}
	got, err := d.tsGet()
	if err != nil || got["auth-key"] != mask {
		t.Fatal("unmasked Auth Key")
	}
	unchanged := string(d.raw)
	encoded, _ := json.Marshal(got)
	if err = d.tsSet(encoded); err != nil {
		t.Fatal(err)
	}
	if unchanged != string(d.raw) {
		t.Fatal("ts_get followed by ts_set must not change the stock file")
	}
	if err = d.tsSet([]byte(`{"enable":false,"auth-key":"","inbound":{"tcp":[],"udp":[]}}`)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, d.raw) {
		t.Fatal("unrelated bytes changed on edit and restore")
	}
	d = decode(t, strings.Replace(string(raw), "此处引入您的Clash订阅链接地址", "https://example.invalid/path?a=b", 1))
	if err := d.syncProviders(); err != nil {
		t.Fatal(err)
	}
	if d.text("proxy-providers", "1.主要地址", "type") != "http" || d.text("proxy-providers", "2.备用地址", "type") != "inline" {
		t.Fatal("changed an unconfigured provider")
	}
}

func TestLosslessEdits(t *testing.T) {
	for _, layout := range []string{
		"mesh: {tailscale: {hostname: '旧名', auth-key: 'keep#me', inbound: {tcp: [22, 80], udp: [53]}}}\n",
		"mesh:\n  tailscale:\n    hostname: 旧名 # retain\n    auth-key: keep#me\n    inbound:\n      tcp:\n        - 22 # description\n        - 80\n      udp: [53]\n",
		"mesh: {tailscale: {auth-key: keep#me, hostname: 旧名, inbound: {tcp: [22, 80],udp: [53],},},}\n",
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			raw := "\ufeff# 原样保留🧭\nbase: &old {tag: ':: #url'}\n" + sample + layout + "other:\n  <<: *old\n  text: '  🐳  '   # 末尾\n"
			raw = strings.ReplaceAll(raw, "\n", eol)
			d := decode(t, raw)
			if e := d.tsSet([]byte(`{"inbound":{"tcp":[22,80]},"auth-key":"********"}`)); e != nil || string(d.raw) != raw {
				t.Fatalf("noop edit changed YAML: %v", e)
			}
			if e := d.tsSet([]byte(`{"hostname":"设备 'a': {x} #1","inbound":{"tcp":[32010,32011]},"accept-routes":true}`)); e != nil {
				t.Fatal(e)
			}
			got := string(d.raw)
			if strings.Split(raw, "mesh:")[0] != strings.Split(got, "mesh:")[0] || strings.Split(raw, "other:")[1] != strings.Split(got, "other:")[1] ||
				!strings.Contains(got, "keep#me") || !strings.Contains(got, "udp: [53]") ||
				(strings.Contains(raw, "# description") && !strings.Contains(got, "# description")) {
				t.Fatalf("unrelated content lost\n%s", got)
			}
			if eol == "\r\n" && strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
				t.Fatal("line ending changed")
			}
			if d.text("mesh", "tailscale", "hostname") != "设备 'a': {x} #1" {
				t.Fatal("unsafe escaping")
			}
			first := string(d.raw)
			if e := d.tsSet([]byte(`{"inbound":{"tcp":[32010,32011]}}`)); e != nil || string(d.raw) != first {
				t.Fatal("write was not idempotent")
			}
		}
	}
}

func TestAbsentAndUnsafeMappings(t *testing.T) {
	for _, s := range []string{"", "mesh:\n", "mesh: {}\n", "mesh: {tailscale: null}\n", "mesh:\n  tailscale:\n    inbound: {}\n"} {
		d := decode(t, sample+s)
		if err := d.tsSet([]byte(`{"enable":true,"inbound":{"udp":[123]}}`)); err != nil {
			t.Fatal(err)
		}
		if err := d.policy(); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []string{"mesh: {}\nmesh: {}\n", "mesh: [\n", "---\nmesh: {}\n---\nmesh: {}\n"} {
		if _, err := parse([]byte(s)); err == nil {
			t.Fatalf("bad YAML accepted: %q", s)
		}
	}
	for _, s := range []string{"base: &b {enable: false}\nmesh: {tailscale: *b}\n", "mesh: {tailscale: &b {enable: false}}\n", "mesh: {tailscale: {enable: &f false}}\n"} {
		d := decode(t, sample+s)
		if e := d.tsSet([]byte(`{"enable":true}`)); e == nil {
			t.Fatalf("modified a shared anchor: %q", s)
		}
	}
}

func TestRejectedPatches(t *testing.T) {
	for _, input := range []string{`{"control-url":"https://another.invalid"}`, `{"control-url":"https://another.invalid","auth-key":"********"}`} {
		d := decode(t, sample+"mesh: {tailscale: {auth-key: old}}\n")
		if err := d.tsSet([]byte(input)); err == nil {
			t.Fatal("forwarding a stored key to a new service")
		}
	}
	for _, bad := range []string{`null`, `[]`, `{`, `{"auth-key":null}`, `{"enable":"true"}`, `{"enable":null}`, `{"crash":true}`,
		`{"ephemeral":true}`, `{"state-dir":"../outside"}`, `{"dialer-proxy":"TAILSCALE"}`, `{"hostname":"x\ny"}`, `{"routing-mark":16777216}`,
		`{"inbound":{"tcp":null}}`, `{"inbound":{"tcp":["22"]}}`, `{"inbound":{"tcp":[0]}}`, `{"inbound":{"udp":[65536]}}`,
		`{"inbound":{"udp":[53,53]}}`, `{"inbound":{"http":[8080]}}`, `{"inbound":{"tcp":[9090]}}`, `{"inbound":{"udp":[1536]}}`,
		`{"inbound":{"udp":[1053]}}`, `{"inbound":{"tcp":[7891]}}`, `{"inbound":{"tcp":[7890]}}`, `{"inbound":{"udp":[7891]}}`,
		`{"control-url":"http://example.invalid/"}`, `{"control-url":"https://user@example.invalid/"}`} {
		d := decode(t, sample)
		if d.tsSet([]byte(bad)) == nil && d.policy() == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestLegacyUpgrade(t *testing.T) {
	t.Setenv("SC_METHOD", "TPROXY")
	t.Setenv("SC_MODE", "blacklist")
	t.Setenv("SC_TUN", "Meta")
	t.Setenv("SC_TPROXY", "1536")
	t.Setenv("SC_REDIR", "7891")
	t.Setenv("SC_DNS", "1053")
	original := strings.Replace(sample, "127.0.0.1:9090", "0.0.0.0:19245", 1) +
		"p: &p\n  type: http\nproxy-providers:\n" +
		"  \"1.主要地址\":\n    <<: *p\n    url: https://example.invalid/keep # abc\n" +
		"  \"2.备用地址\":\n    <<: *p\n    url: 此处引入您的Clash订阅链接地址\n" +
		"  \"3.额外地址\":\n    <<: *p\n    url: 此处引入您的Clash订阅链接地址\n"
	d := decode(t, original)
	if err := d.prepare(); err != nil {
		t.Fatal(err)
	}
	if d.text("external-controller") != "127.0.0.1:19245" || bytes.Count(d.raw, []byte("type: inline # SC_PROVIDER")) != 2 ||
		!bytes.Contains(d.raw, []byte("    <<: *p\n    url: https://example.invalid/keep # abc\n")) {
		t.Fatal("failed to migrate old controller and provider slots")
	}
	second := decode(t, strings.Replace(string(d.raw), "此处引入您的Clash订阅链接地址", "https://example.invalid/new", 1))
	if err := second.prepare(); err != nil || second.text("proxy-providers", "2.备用地址", "type") != "http" {
		t.Fatal("failed to enable a newly populated provider")
	}
}

func TestPrepare(t *testing.T) {
	for _, mode := range []string{"TPROXY", "REDIRECT", "MIXED", "TUN"} {
		t.Setenv("SC_METHOD", mode)
		t.Setenv("SC_MODE", "blacklist")
		t.Setenv("SC_TUN", "Meta")
		t.Setenv("SC_TPROXY", "1636")
		t.Setenv("SC_REDIR", "7991")
		t.Setenv("SC_DNS", "1153")
		d := decode(t, sample+"tun: {device: old, enable: false, auto-route: true}\n")
		if e := d.prepare(); e != nil {
			t.Fatal(e)
		}
		if (d.text("tun", "enable") == "true") != (mode == "TUN" || mode == "MIXED") || d.text("tun", "auto-route") != "false" ||
			d.text("tun", "device") != "Meta" || d.text("tproxy-port") != "1636" || d.text("redir-port") != "7991" || d.text("dns", "listen") != "0.0.0.0:1153" {
			t.Fatal("inconsistent policy", mode)
		}
		if e := d.policy(); e != nil {
			t.Fatal(e)
		}
		raw := string(d.raw)
		if e := d.prepare(); e != nil || raw != string(d.raw) {
			t.Fatal("prepare not idempotent")
		}
	}
}

func TestTransactionAndRedaction(t *testing.T) {
	m := at(t.TempDir())
	for _, dir := range []string{m.home, filepath.Dir(m.core), m.run} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	stub := `#!/bin/sh
[ "$1" = "-t" ] && [ "$2" = "-c" ] || exit 19
if grep -q fail-host "$3"; then
  echo '{"warnings":["test-only-key","https://example.invalid/a/token"],"message":"bad test-only-key"}' >&2
  exit 2
fi
echo '{"warnings":[]}'
`
	if err := os.WriteFile(m.core, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	if err := atom(m.conf, []byte(sample)); err != nil {
		t.Fatal(err)
	}
	result, err := m.change("ts_set", []byte(`{"hostname":"fail-host","auth-key":"test-only-key"}`))
	if err == nil || result["exitCode"] != 2 || strings.Contains(fmt.Sprint(result, err), "test-only-key") || strings.Contains(fmt.Sprint(result, err), "example.invalid") {
		t.Fatalf("validation result %v %v", result, err)
	}
	read := func(path string) string {
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		st, e := os.Stat(path)
		if e != nil || st.Mode().Perm() != 0600 {
			t.Fatal("unsafe file mode")
		}
		return string(b)
	}
	if read(m.conf) != sample || read(m.conf+".bak") != sample {
		t.Fatal("failed update did not roll back")
	}
	if _, err := m.change("ts_set", []byte(`{"enable":true}`)); err != nil {
		t.Fatal(err)
	}
	if read(m.conf) == sample || read(m.conf+".bak") != sample {
		t.Fatal("missing backup")
	}
	if err := atom(m.conf, []byte("mesh: [")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.change("rollback", nil); err != nil || read(m.conf) != sample {
		t.Fatal("could not restore over invalid YAML")
	}
	if files, _ := filepath.Glob(filepath.Join(m.home, ".sc-*")); len(files) > 0 {
		t.Fatal("leaked temp files")
	}
	if _, err := m.runCommand([]string{"logs", "-1"}); err == nil {
		t.Fatal("logs limit")
	}
	if err := os.WriteFile(filepath.Join(m.run, "concord.log"), []byte("tskey-rejected\nhskey-example\nhttps://example.invalid/register/login\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := fmt.Sprint(m.logs(40)); strings.Contains(out, "key-") || strings.Contains(out, "login") {
		t.Fatal("credentials in logs")
	}
}
