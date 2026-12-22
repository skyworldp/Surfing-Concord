package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func readFlag(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func (m module) pid() int {
	pid, e := strconv.Atoi(readFlag(filepath.Join(m.run, "concord.pid")))
	if e != nil || pid < 2 {
		return 0
	}
	path, e := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if e != nil || path != m.core {
		return 0
	}
	return pid
}

func (m module) mesh(kind byte) (obj, error) {
	if m.pid() == 0 {
		return nil, errors.New("Concord is stopped")
	}
	c, e := net.DialTimeout("unix", filepath.Join(m.run, "mesh.sock"), time.Second)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	if _, e = c.Write([]byte{kind}); e != nil {
		return nil, e
	}
	var result obj
	if e = json.NewDecoder(io.LimitReader(c, 1<<17)).Decode(&result); e != nil {
		return nil, e
	}
	if why, ok := result["requestError"].(string); ok {
		return nil, errors.New(why)
	}
	if why, ok := result["error"].(string); ok && why != "" {
		result["error"] = m.clean(why)
	}
	if login, ok := result["login"].(obj); ok {
		if why, ok := login["error"].(string); ok {
			login["error"] = m.clean(why)
		}
	}
	return result, nil
}

// Keep remote content out of the privileged manager WebView. Both destinations
// come from the running service, never a URL submitted by the JavaScript caller.
func (m module) open(kind string) (obj, error) {
	var link string
	if kind == "open_login" {
		info, err := m.mesh('S')
		if err != nil {
			return nil, err
		}
		login, _ := info["login"].(obj)
		link, _ = login["url"].(string)
	} else {
		status, err := m.status()
		if err != nil {
			return nil, err
		}
		link, _ = status["controller"].(string)
	}
	u, err := url.Parse(link)
	if err != nil || u.User != nil || u.Hostname() == "" || len(link) > 8192 ||
		(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, errors.New("no safe URL available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/system/bin/am", "start", "--user", "current",
		"-a", "android.intent.action.VIEW", "-c", "android.intent.category.BROWSABLE", "-d", link).CombinedOutput()
	if err != nil || strings.Contains(string(output), "Error:") {
		return nil, errors.New("系统未能打开浏览器，请手动复制地址")
	}
	return obj{"opened": true}, nil
}

func (m module) api(d *document, method, path string) (obj, error) {
	endpoint := d.text("external-controller")
	host, p, err := net.SplitHostPort(endpoint)
	if err != nil || !net.ParseIP(host).IsLoopback() || port(p) == 0 {
		return nil, errors.New("controller must use a loopback IP")
	}
	req, err := http.NewRequest(method, "http://"+endpoint+path, nil)
	if err != nil {
		return nil, err
	}
	if key := d.text("secret"); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("controller returned %d", resp.StatusCode)
	}
	if method != "GET" {
		return obj{}, nil
	}
	var result obj
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}

// Only count socket inodes held by this exact executable. A port already in use
// by another app must never make the service arm its forwarding rules.
func sockets(pid int) map[string]bool {
	held := map[string]bool{}
	base := fmt.Sprintf("/proc/%d", pid)
	fds, _ := os.ReadDir(base + "/fd")
	for _, fd := range fds {
		name, e := os.Readlink(base + "/fd/" + fd.Name())
		if e == nil && strings.HasPrefix(name, "socket:[") {
			held[strings.TrimSuffix(strings.TrimPrefix(name, "socket:["), "]")] = true
		}
	}
	out := map[string]bool{}
	for _, table := range []string{"tcp", "tcp6", "udp", "udp6"} {
		f, e := os.Open(base + "/net/" + table)
		if e != nil {
			continue
		}
		proto := strings.TrimSuffix(table, "6")
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			fields := strings.Fields(scan.Text())
			if len(fields) < 10 || !held[fields[9]] || (proto == "tcp" && fields[3] != "0A") || (proto == "udp" && fields[3] != "07") {
				continue
			}
			_, p, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			n, e := strconv.ParseUint(p, 16, 16)
			if e == nil {
				out[fmt.Sprintf("%s:%d", proto, n)] = true
			}
		}
		_ = f.Close()
	}
	return out
}

func (m module) ready() (obj, error) {
	pid := m.pid()
	if pid == 0 {
		return nil, errors.New("core exited before becoming ready")
	}
	d, e := m.profile()
	if e != nil {
		return nil, e
	}
	require := []string{}
	add := func(proto string, p int) { require = append(require, fmt.Sprintf("%s:%d", proto, p)) }
	add("tcp", port(d.text("external-controller")))
	if p := port(d.text("mixed-port")); p != 0 {
		add("tcp", p)
	}
	if p := port(d.text("dns", "listen")); p != 0 {
		add("udp", p)
		add("tcp", p)
	}
	if os.Getenv("SC_MODE") != "core" {
		switch os.Getenv("SC_METHOD") {
		case "TPROXY":
			p := port(d.text("tproxy-port"))
			add("tcp", p)
			add("udp", p)
			add("tcp", port(d.text("redir-port")))
		case "REDIRECT", "MIXED":
			add("tcp", port(d.text("redir-port")))
			if os.Getenv("SC_METHOD") == "REDIRECT" {
				add("tcp", port(d.text("tproxy-port")))
				add("udp", port(d.text("tproxy-port")))
			}
		}
	}
	held := sockets(pid)
	for _, k := range require {
		if !held[k] {
			return nil, fmt.Errorf("missing Concord listener %s", k)
		}
	}
	if d.text("tun", "enable") == "true" {
		if _, e = os.Stat("/sys/class/net/" + d.text("tun", "device")); e != nil {
			return nil, errors.New("TUN was not created")
		}
	}
	version, e := m.api(d, "GET", "/version")
	if e != nil {
		return nil, e
	}
	if _, e = m.api(d, "GET", "/configs"); e != nil {
		return nil, e
	}
	ts, e := m.mesh('S')
	if e != nil {
		return nil, e
	}
	if d.text("mesh", "tailscale", "enable") == "true" && ts["state"] == "failed" {
		return nil, errors.New("Tailscale failed to initialize")
	}
	return obj{"listeners": require, "pid": pid, "version": version}, nil
}

func (m module) status() (obj, error) {
	pid := m.pid()
	hashes, hashErr := m.hashes()
	phase := readFlag(m.state + "/iptables.phase")
	gate := "disarm"
	if phase == "ready" && readFlag(m.state+"/iptables.gate") != "disarm" && pid > 0 {
		gate = "arm"
	}
	if _, e := os.Stat(m.state + "/iptables_disabled"); e == nil {
		gate = "disarm"
	}
	ts := obj{"state": "stopped", "online": false, "ips": []string{}, "login": obj{"state": "idle"}}
	if pid != 0 {
		live, e := m.mesh('S')
		if e == nil {
			ts = live
		} else {
			ts["state"] = "unknown"
			ts["error"] = m.clean(e.Error())
		}
	}
	controller := ""
	if d, e := m.profile(); e == nil {
		host, p, err := net.SplitHostPort(d.text("external-controller"))
		if err == nil && net.ParseIP(host).IsLoopback() && port(p) > 0 {
			controller = "http://" + net.JoinHostPort(host, p) + "/ui/"
		}
	}
	method := readFlag(m.state + "/iptables.method")
	if method == "" {
		method = os.Getenv("SC_METHOD")
	}
	out := obj{"pid": pid, "running": pid != 0, "gate": gate, "phase": phase, "method": method, "tailscale": ts, "controller": controller,
		"verified": hashErr == nil, "files": hashes}
	if hashErr != nil {
		out["integrityError"] = hashErr.Error()
	}
	if _, e := os.Stat(m.state + "/wifi_bypassed"); e == nil {
		out["wifiBypassed"] = true
	}
	if gate == "arm" {
		out["redirect6"] = readFlag(m.state + "/redirect6")
	}
	return out, nil
}

func tail(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	start := max(st.Size()-262144, 0)
	if _, err = f.Seek(start, 0); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, 262144))
	if start > 0 {
		_, b, _ = bytes.Cut(b, []byte{'\n'})
	}
	if len(b) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	return lines[max(0, len(lines)-n):]
}
func (m module) logs(n int) obj {
	all := []string{}
	for _, file := range []string{"run.log", "iptables.log", "concord.log", "run_error.log"} {
		lines := tail(filepath.Join(m.run, file), max(1, n/4))
		for _, line := range lines {
			all = append(all, file+"  "+line)
		}
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	if len(all) > 0 {
		all = strings.Split(m.clean(strings.Join(all, "\n")), "\n")
	}
	return obj{"lines": all}
}
