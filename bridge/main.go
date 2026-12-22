// scctl is the non-shell half of webui_api.sh. The caller holds the service lock
// for every change. Neither credentials nor YAML fragments become shell commands.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type module struct{ base, home, conf, run, core, lib, state string }

func at(base string) module {
	home := filepath.Join(base, "clash")
	return module{base, home, filepath.Join(home, "config.yaml"), filepath.Join(base, "run"), filepath.Join(base, "bin", "concord"), filepath.Join(base, "bin", "libconcord_tsnet.so"), "/dev/.surfing"}
}

func readRegular(path string) ([]byte, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return nil, fmt.Errorf("expected a regular file under 16 MiB: %s", filepath.Base(path))
	}
	return os.ReadFile(path)
}

func atom(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".sc-write-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	if parent, err := os.Open(dir); err == nil {
		_ = parent.Sync()
		_ = parent.Close()
	}
	return nil
}

func (m module) profile() (*document, error) {
	data, e := readRegular(m.conf)
	if e != nil {
		return nil, e
	}
	return parse(data)
}

func digest(path string) string {
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (m module) hashes() (obj, error) {
	manifest, e := readRegular(filepath.Join(m.base, "bin", "concord.sha256"))
	if e != nil {
		return nil, e
	}
	wanted := map[string]string{}
	for line := range strings.SplitSeq(string(manifest), "\n") {
		parts := strings.Fields(line)
		if len(parts) == 2 && len(parts[0]) == 64 {
			wanted[parts[1]] = parts[0]
		}
	}
	out := obj{}
	ok := true
	for _, path := range []string{m.core, m.lib} {
		name := filepath.Base(path)
		info, e := os.Lstat(path)
		got := ""
		if e == nil && info.Mode().IsRegular() && info.Mode().Perm()&0022 == 0 {
			got = digest(path)
		}
		verified := got != "" && got == wanted[name]
		out[name] = obj{"verified": verified, "sha256": got}
		ok = ok && verified
	}
	if !ok {
		return out, errors.New("Concord or libconcord_tsnet.so does not match this module build")
	}
	return out, nil
}

var keyPattern = regexp.MustCompile("(?i)(?:tskey|hskey)-[a-z0-9_.-]+")
var urlPattern = regexp.MustCompile("(?i)https?://[^\\s\"'<>]+")
var secretLine = regexp.MustCompile("(?i)(auth-key|authorization|password|secret|access_token)([\"']?\\s*[:=]\\s*)[^\\r\\n,}]*")

func (m module) clean(s string) string {
	if d, e := m.profile(); e == nil {
		for _, v := range []string{d.text("mesh", "tailscale", "auth-key"), d.text("secret")} {
			if v != "" {
				s = strings.ReplaceAll(s, v, "[redacted]")
			}
		}
	}
	s = keyPattern.ReplaceAllString(s, "[redacted]")
	s = urlPattern.ReplaceAllString(s, "[URL]")
	return secretLine.ReplaceAllString(s, "${1}${2}[redacted]")
}

func scrubResult(value any, secrets []string) any {
	switch v := value.(type) {
	case string:
		for _, secret := range secrets {
			if secret != "" {
				v = strings.ReplaceAll(v, secret, "[redacted]")
			}
		}
		v = keyPattern.ReplaceAllString(v, "[redacted]")
		v = urlPattern.ReplaceAllString(v, "[URL]")
		return secretLine.ReplaceAllString(v, "${1}${2}[redacted]")
	case []any:
		for i := range v {
			v[i] = scrubResult(v[i], secrets)
		}
	case obj:
		for k := range v {
			switch strings.ToLower(k) {
			case "auth-key", "secret", "password", "authorization", "access_token":
				v[k] = "[redacted]"
			default:
				v[k] = scrubResult(v[k], secrets)
			}
		}
	}
	return value
}

func (m module) validate(path string) (obj, error) {
	var secrets []string
	if raw, e := readRegular(path); e == nil {
		if d, e := parse(raw); e == nil {
			secrets = []string{d.text("mesh", "tailscale", "auth-key"), d.text("secret")}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.core, "-t", "-c", path)
	cmd.Dir = m.home
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	e := cmd.Run()
	result := obj{"exitCode": -1, "warnings": []any{}}
	if cmd.ProcessState != nil {
		result["exitCode"] = cmd.ProcessState.ExitCode()
	}
	for _, data := range []string{stdout.String(), stderr.String()} {
		if data == "" {
			continue
		}
		var j obj
		if json.Unmarshal([]byte(data), &j) == nil && j != nil {
			for k, v := range j {
				result[k] = scrubResult(v, secrets)
			}
		} else {
			result["diagnostic"] = scrubResult(strings.TrimSpace(data), secrets)
		}
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if e != nil {
		why := strings.TrimSpace(stdout.String() + " " + stderr.String())
		if why == "" {
			why = e.Error()
		}
		return result, fmt.Errorf("concord -t: %s", scrubResult(why, secrets))
	}
	raw, err := readRegular(path)
	if err != nil {
		return result, err
	}
	d, err := parse(raw)
	if err != nil {
		return result, err
	}
	if err = d.policy(); err != nil {
		return result, err
	}
	return result, nil
}

// Validate a candidate beside the profile. Failed validation never replaces the live inode.
// Restore a known-good copy only when a candidate was already committed and failed to restart.
func (m module) change(action string, patch []byte) (obj, error) {
	current, err := readRegular(m.conf)
	if err != nil {
		return nil, err
	}
	var d *document
	if action != "rollback" {
		d, err = parse(current)
		if err != nil {
			// A manual edit can leave malformed YAML on disk. Report the
			// core's structured diagnostics even when staging cannot start.
			if action == "prepare" {
				return m.validate(m.conf)
			}
			return nil, err
		}
	}
	backup := m.conf + ".bak"
	switch action {
	case "ts_set":
		if err = d.tsSet(patch); err != nil {
			return nil, err
		}
	case "prepare":
		if err = d.prepare(); err != nil {
			return nil, err
		}
		backup = m.conf + ".pre-concord"
	case "rollback":
		saved, e := readRegular(backup)
		if e != nil {
			return nil, e
		}
		if d, e = parse(saved); e != nil {
			return nil, e
		}
	default:
		return nil, errors.New("invalid action")
	}
	same := bytes.Equal(current, d.raw)
	if action != "rollback" && (!same || action == "ts_set") {
		if err = atom(backup, current); err != nil {
			return nil, err
		}
	}
	path := m.conf
	if !same {
		f, e := os.CreateTemp(m.home, ".sc-*.yaml")
		if e != nil {
			return nil, e
		}
		path = f.Name()
		defer os.Remove(path)
		_, e = f.Write(d.raw)
		if e == nil {
			e = f.Sync()
		}
		if closeErr := f.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			return nil, e
		}
	}
	result, err := m.validate(path)
	if err != nil {
		return result, err
	}
	if !same {
		latest, e := readRegular(m.conf)
		if e != nil || !bytes.Equal(latest, current) {
			return nil, errors.New("config.yaml changed concurrently, please reload")
		}
		if err = atom(m.conf, d.raw); err != nil {
			return nil, err
		}
	}
	result["changed"] = !same
	return result, nil
}

func (m module) runCommand(args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("missing action")
	}
	switch args[0] {
	case "clear_connections":
		d, err := m.profile()
		if err != nil {
			return nil, err
		}
		return m.api(d, "DELETE", "/connections")
	case "verify":
		return m.hashes()
	case "validate":
		return m.validate(m.conf)
	case "prepare", "rollback":
		return m.change(args[0], nil)
	case "ts_get":
		d, e := m.profile()
		if e != nil {
			return nil, e
		}
		return d.tsGet()
	case "ts_set", "ts_set64":
		buf, e := io.ReadAll(io.LimitReader(os.Stdin, 90000))
		if e != nil {
			return nil, e
		}
		if len(buf) >= 90000 {
			return nil, errors.New("request too large")
		}
		if args[0] == "ts_set64" {
			buf, e = base64.StdEncoding.DecodeString(strings.TrimSpace(string(buf)))
			if e != nil {
				return nil, e
			}
		}
		return m.change("ts_set", buf)
	case "status":
		return m.status()
	case "login":
		return m.mesh('L')
	case "open_login", "open_dashboard":
		return m.open(args[0])
	case "ready":
		return m.ready()
	case "logs":
		n := 100
		if len(args) > 1 && args[1] != "" {
			var e error
			n, e = strconv.Atoi(args[1])
			if e != nil || n < 1 || n > 1000 {
				return nil, errors.New("logs accepts 1..1000")
			}
		}
		return m.logs(n), nil
	case "ok":
		return m.status()
	case "error":
		if len(args) > 1 {
			return nil, errors.New(args[1])
		}
	}
	return nil, errors.New("unknown action")
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	m := at(filepath.Dir(filepath.Dir(exe)))
	// Service-only metadata has a fixed token alphabet, never shell syntax.
	if len(os.Args) > 1 && os.Args[1] == "network" {
		d, e := m.profile()
		if e != nil {
			os.Exit(1)
		}
		dns := "on"
		if d.text("mesh", "tailscale", "magic-dns") == "false" {
			dns = "off"
		}
		mesh, fake := "off", "off"
		if d.text("mesh", "tailscale", "enable") == "true" {
			mesh = "on"
		}
		if d.text("dns", "enhanced-mode") == "fake-ip" && d.text("dns", "fake-ip-range6") == "fdfe:dcba:9876::/64" {
			fake = "on"
		}
		fmt.Println(port(d.text("tun", "mtu")), dns, mesh, fake)
		return
	}
	data, e := m.runCommand(os.Args[1:])
	out := obj{"ok": e == nil, "data": data, "error": nil}
	if e != nil {
		out["error"] = m.clean(e.Error())
	}
	if err = json.NewEncoder(os.Stdout).Encode(out); err != nil || e != nil {
		os.Exit(1)
	}
}
