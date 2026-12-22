'use strict';
(() => {
  const $ = id => document.getElementById(id);
  const api = '/data/adb/box_bll/scripts/webui_api.sh';
  const operations = new Set(['status','validate','ts_get','ts_set64','ts_apply64','start',
    'stop','restart','toggle_gate','logs','login','open_login','open_dashboard','rollback']);
  const manager = window.ksu;
  const connected = !!manager && typeof manager.exec === 'function';
  const options = ['enable','magic-dns','accept-routes','exit-node-allow-lan-access'];
  const strings = ['hostname','control-url','exit-node','dialer-proxy'];
  const settings = [...options,...strings];
  let generation = 0, live = null, initial = null, busy = false, refreshing = false;
  let lastPoll = 0, noticeTimer, page = 'overview', loginPoll = 0;
  let ports = { tcp: [], udp: [] };
  const states = {starting:'正在连接',needsLogin:'等待登录',needsApproval:'等待管理员批准',
    stopped:'已停止',disabled:'未启用',failed:'连接失败',unknown:'状态未知',running:'运行中'};

  // All artwork and scripts are local. Never navigate the root-enabled WebView.
  const ns = 'http://www.w3.org/2000/svg';
  for (let i = 0; i < 33; i++) {
    const path = document.createElementNS(ns, 'path');
    path.setAttribute('d', 'M' + (158 + 3*i) + ' ' + (183 + 2.6*i) +
      ' C' + (345 + 2*i) + ' ' + (117 - 2.4*i) + ' ' + (336 + 2*i) + ' ' + (213 - 5*i) +
      ' 417 ' + (109 - 2.6*i) + ' S545 ' + (58 - 1.8*i) + ' 592 ' + (93 - i));
    path.setAttribute('opacity', String(.08 + i * .013));
    $('crests').appendChild(path);
  }

  function encode(patch) {
    const bytes = new TextEncoder().encode(JSON.stringify(patch));
    if (bytes.length > 65536) throw Error('设置过长，请减少端口数量。');
    let text = '';
    for (const b of bytes) text += String.fromCharCode(b);
    return btoa(text);
  }

  function exec(op, payload) {
    if (!connected) throw Error('请从 Root 管理器打开模块。');
    if (!operations.has(op)) throw Error('操作不可用');
    let command = api + ' ' + op;
    if (op === 'ts_set64' || op === 'ts_apply64') {
      command = "printf '%s' '" + encode(payload) + "' | " + command;
    } else if (op === 'logs') {
      if (!['40','120','300'].includes(payload)) throw Error('日志行数无效');
      command += ' ' + payload;
    } else if (op === 'toggle_gate') {
      command += payload ? ' arm' : ' disarm';
    }
    return new Promise((resolve, reject) => {
      const cb = 'sc_result_' + Date.now() + '_' + (++generation);
      const done = () => { clearTimeout(timer); delete window[cb]; };
      const timer = setTimeout(() => {
        done();
        reject(Error('管理器响应超时。请刷新状态确认操作结果。'));
      }, ['status','logs','ts_get'].includes(op) ? 18000 : 210000);
      window[cb] = (errno, stdout) => {
        done();
        let result;
        try { result = JSON.parse(String(stdout).trim()); } catch (_) {
          return reject(Error('未收到有效响应，请检查模块安装和 Root 权限。'));
        }
        if (Number(errno) !== 0 || result.ok !== true) {
          const err = Error(result.error || '操作失败，请查看诊断日志');
          err.details = result.data;
          return reject(err);
        }
        resolve(result.data);
      };
      try { manager.exec(command, '{}', cb); }
      catch (_) { done(); reject(Error('无法调用 Root 桥接服务，请检查管理器权限。')); }
    });
  }

  function notice(text, error = false, sticky = false) {
    clearTimeout(noticeTimer);
    $('notice').textContent = String(text || '').slice(0, 2400);
    $('notice').classList.toggle('error', error);
    $('notice').hidden = !text;
    if (text && !sticky) noticeTimer = setTimeout(() => { $('notice').hidden = true; }, error ? 14000 : 4600);
  }
  function show(view) {
    if (!['overview','tailscale','diagnostics'].includes(view)) return;
    page = view;
    for (const p of document.querySelectorAll('main>section')) p.hidden = p.id !== view;
    for (const btn of document.querySelectorAll('nav button')) {
      if (btn.dataset.view === view) btn.setAttribute('aria-current','page');
      else btn.removeAttribute('aria-current');
    }
    window.scrollTo(0, 0);
    if (!busy) notice('');
    if (view === 'tailscale' && !initial && connected && !refreshing) refresh(true);
  }

  function buttons() {
    for (const id of ['refresh','validate','rollback','logs','login','open-login']) $(id).disabled = busy || !connected;
    $('refresh').classList.toggle('busy', refreshing || busy);
    $('refresh').disabled = $('refresh').disabled || refreshing;
    $('fields').disabled = busy || !initial;
    $('gate-switch').disabled = busy || !live || !live.running || (!live.verified && live.gate !== 'arm');
    $('dashboard').disabled = busy || !live || !live.running || !live.controller;
    $('power').disabled = busy || !live || (!live.running && !live.verified);
    $('restart').disabled = busy || !live || !live.running || !live.verified;
  }
  function render(status) {
    live = status;
    const run = status.running, armed = status.gate === 'arm' && !status.wifiBypassed;
    const state = !run ? 'off' : armed ? 'on' : 'paused';
    document.querySelector('.hero').dataset.state = state;
    $('core-state').textContent = !run ? '服务已停止' : armed ? '代理运行中' : '代理已暂停';
    $('core-description').textContent = !status.verified ? '组件校验失败，请重新安装配套文件' :
      !run ? '当前流量由系统直接处理' : status.wifiBypassed ? '当前 Wi-Fi 已设置为绕过' :
      !armed ? '内核运行中，流量未接管' : status.method.startsWith('REDIRECT') ?
      '透明转发 TCP 流量' : '透明转发 TCP 与 UDP 流量';
    $('method').textContent = status.method === 'REDIRECT_FALLBACK' ? 'REDIRECT' : (status.method || '—');
    $('pid').textContent = status.pid || '—';
    $('gate').textContent = armed && run ? '已接管' : '未接管';
    $('gate-switch').checked = status.gate === 'arm';
    $('gate-detail').textContent = status.wifiBypassed ? '当前 Wi-Fi 的绕过规则优先' :
      status.method === 'REDIRECT_FALLBACK' ? 'TPROXY 不可用，已切换至 REDIRECT' :
      status.redirect6 === 'filter' ? '内核缺少 IPv6 代理支持，已启用防泄漏过滤' :
      '暂停时保留内核和 Tailnet 连接';
    $('power-text').textContent = run ? '停止' : '启动';
    $('controller').textContent = status.controller || '在浏览器中打开 Zashboard';
    $('integrity').textContent = status.verified ? '核心与 tsnet 动态库均已通过' : '校验失败，请检查组件';
    $('hashes').textContent = '';
    for (const [name, info] of Object.entries(status.files || {})) {
      const title = document.createElement('p'), hash = document.createElement('code');
      title.textContent = name + (info.verified ? ' · 正常' : ' · 异常');
      hash.textContent = info.sha256 || '未能读取文件';
      $('hashes').append(title, hash);
    }
    const t = status.tailscale || {}, login = t.login || {};
    const active = t.online && t.state === 'running';
    $('ts-state').textContent = !run ? '内核已停止' : active ? '已连接 Tailnet' :
      initial && !initial.enable && t.state === 'stopped' ? '未启用' :
      t.state === 'running' ? '等待网络' : states[t.state] || '未连接';
    $('ts-error').textContent = [t.error,login.error].filter(Boolean).join('\n');
    $('ts-error').hidden = !$('ts-error').textContent;
    $('addresses').hidden = !t.ips || !t.ips.length;
    $('ips').textContent = (t.ips || []).join('\n');
    $('exit').hidden = !t.exitNode;
    $('exit-value').textContent = t.exitNode && initial && initial['exit-node'] || t.exitNode || '';
    const urlReady = login.state === 'ready' && !!login.url;
    $('auth').hidden = !run || active || !(urlReady || t.state === 'needsLogin' || login.state === 'fetching' || login.state === 'failed');
    $('login').hidden = urlReady;
    $('login').textContent = login.state === 'fetching' ? '正在获取链接…' : '获取授权链接';
    $('login-link').hidden = !urlReady || active;
    $('auth-url').value = urlReady && !active ? login.url : '';
    buttons();
    if (login.state === 'fetching') {
      if (!loginPoll) loginPoll = Date.now() + 60000;
      $('login').disabled = true;
    } else loginPoll = 0;
  }

  function chips(proto) {
    const area = $(proto + '-ports');
    area.textContent = '';
    for (const n of ports[proto]) {
      const chip = document.createElement('button'), svg = document.createElementNS(ns,'svg');
      const icon = document.createElementNS(ns,'use');
      chip.type = 'button';
      chip.setAttribute('aria-label','移除 ' + proto.toUpperCase() + ' 端口 ' + n);
      chip.textContent = n;
      icon.setAttribute('href','#i-close');
      svg.appendChild(icon);
      chip.appendChild(svg);
      chip.addEventListener('click', () => {
        ports[proto] = ports[proto].filter(port => port !== n);
        chips(proto);
        dirty();
      });
      area.appendChild(chip);
    }
    if (!ports[proto].length) {
      const empty = document.createElement('small');
      empty.textContent = '未开放端口';
      area.appendChild(empty);
    }
  }
  function addPort(proto) {
    const field = $(proto);
    const n = Number(field.value.trim());
    if (!/^\d{1,5}$/.test(field.value.trim()) || n < 1 || n > 65535 || ports[proto].includes(n)) {
      field.focus();
      notice(ports[proto].includes(n) ? '该协议下已添加这个端口。' : '请输入 1 到 65535 之间的整数端口。', true);
      return false;
    }
    ports[proto].push(n);
    field.value = '';
    chips(proto);
    notice('');
    dirty();
    return true;
  }
  function fill(profile) {
    initial = profile;
    for (const key of options) $(key).checked = !!profile[key];
    for (const key of strings) $(key).value = profile[key] || '';
    $('auth-key').value = '';
    $('auth-key').disabled = false;
    $('auth-key').placeholder = profile['auth-key'] ? '••••••••  已保存，留空不修改' : '留空可在概览页授权';
    $('clear-key').checked = false;
    $('clear-row').hidden = !profile['auth-key'];
    for (const proto of ['tcp','udp']) {
      ports[proto] = [...profile.inbound[proto]];
      $(proto).value = '';
      chips(proto);
    }
    dirty();
    buttons();
  }
  function patch() {
    const result = {};
    for (const k of settings) {
      const value = options.includes(k) ? $(k).checked : $(k).value.trim();
      if (value !== initial[k]) result[k] = value;
    }
    if ($('clear-key').checked) result['auth-key'] = '';
    else if ($('auth-key').value.trim()) result['auth-key'] = $('auth-key').value.trim();
    for (const proto of ['tcp','udp']) {
      if (JSON.stringify(ports[proto]) !== JSON.stringify(initial.inbound[proto])) {
        if (!result.inbound) result.inbound = {};
        result.inbound[proto] = ports[proto];
      }
    }
    return result;
  }
  function dirty() {
    const changed = initial && (Object.keys(patch()).length || $('tcp').value || $('udp').value);
    $('unsaved').hidden = !changed;
    $('dirty').textContent = changed ? '有未保存的修改' : '保存前自动备份并校验配置';
    return !!changed;
  }
  async function refresh(reload = false) {
    if (busy || refreshing || !connected) return;
    refreshing = true;
    lastPoll = Date.now();
    buttons();
    try {
      const result = await exec('status');
      render(result);
      if (reload && !dirty()) {
        const profile = await exec('ts_get');
        if (!dirty()) fill(profile);
        render(result);
      }
    } catch (err) { notice(err.message, true); }
    finally { refreshing = false; buttons(); }
  }

  async function perform(message, handler) {
    if (!connected || busy) return;
    busy = true;
    buttons();
    notice(message, false, true);
    try { await handler(); }
    catch (err) {
      notice(err.message, true);
      try { render(await exec('status')); } catch (_) { /* keep original message */ }
    } finally { busy = false; buttons(); }
  }
  function confirmAction(title, info) {
    const focus = document.activeElement;
    $('confirm-title').textContent = title;
    $('confirm-info').textContent = info;
    $('modal').hidden = false;
    $('cancel').focus();
    return new Promise(resolve => {
      const close = v => {
        $('modal').hidden = true;
        $('cancel').onclick = $('confirm').onclick = null;
        document.removeEventListener('keydown', escape);
        focus.focus();
        resolve(v);
      };
      function escape(e) { if (e.key === 'Escape') close(false); }
      document.addEventListener('keydown', escape);
      $('confirm').onclick = () => close(true);
      $('cancel').onclick = () => close(false);
    });
  }
  async function save(apply) {
    if (!initial) return;
    for (const proto of ['tcp','udp']) if ($(proto).value && !addPort(proto)) return;
    const value = patch();
    const changed = !!Object.keys(value).length;
    if (!changed && !apply) return notice('当前设置没有变化。');
    if (value['control-url'] !== undefined && initial['auth-key'] && !('auth-key' in value)) {
      return notice('更换控制服务器前，请勾选清除旧密钥或填写新密钥。', true);
    }
    if (apply && !await confirmAction('保存并重启服务？', '校验通过后会重启内核，现有连接会短暂中断。')) return;
    perform(apply ? '正在校验配置并重启服务…' : '正在校验并保存…', async () => {
      const result = await exec(apply ? (changed ? 'ts_apply64' : 'restart') : 'ts_set64', value);
      $('auth-key').value = '';
      fill(await exec('ts_get'));
      if (apply) { render(result); show('overview'); }
      notice(apply ? '已应用配置并重启服务。' : '校验通过，配置已保存。重启后生效。');
      if (apply) setTimeout(() => refresh(), 2800);
    });
  }
  function mutate(op, payload) {
    perform('正在更新本机服务…', async () => {
      const result = await exec(op, payload);
      if (op === 'rollback') fill(await exec('ts_get'));
      render(result);
      notice(op === 'rollback' ? '已从备份恢复并重启。' : '服务状态已更新。');
      if (['start','restart','rollback'].includes(op)) setTimeout(() => refresh(), 2400);
    });
  }
  for (const button of document.querySelectorAll('[data-view]')) button.onclick = () => show(button.dataset.view);
  $('refresh').onclick = () => refresh(true);
  $('gate-switch').onchange = () => mutate('toggle_gate', $('gate-switch').checked);
  $('power').onclick = async () => {
    if (!live.running) return mutate('start');
    if (await confirmAction('停止 Concord？', '将解除流量接管，断开 Tailnet 并停止内核。')) mutate('stop');
  };
  $('restart').onclick = async () => {
    if (await confirmAction('重启服务？','将加载磁盘上的配置。现有连接会短暂中断。')) mutate('restart');
  };
  $('rollback').onclick = async () => {
    if (await confirmAction('使用备份覆盖当前配置？','当前配置和未保存的编辑将被替换，校验通过后服务会重启。')) mutate('rollback');
  };
  $('login').onclick = () => perform('正在获取授权链接…', async () => {
    const login = await exec('login');
    render({...live, tailscale:login});
    notice('请在浏览器完成登录，再返回此页刷新。');
    setTimeout(() => refresh(), 1800);
  });
  for (const id of ['dashboard','open-login']) $(id).onclick = () => perform('正在打开浏览器…', async () => {
    await exec(id === 'dashboard' ? 'open_dashboard' : 'open_login');
    notice('');
  });
  $('auth-url').onclick = () => $('auth-url').select();
  $('settings').oninput = () => dirty();
  $('clear-key').onchange = () => {
    $('auth-key').disabled = $('clear-key').checked;
    if ($('clear-key').checked) $('auth-key').value = '';
    dirty();
  };
  for (const btn of document.querySelectorAll('[data-add]')) {
    const proto = btn.dataset.add;
    btn.onclick = () => addPort(proto);
    $(proto).onkeydown = e => { if (e.key === 'Enter') {e.preventDefault(); addPort(proto);} };
  }
  $('settings').onsubmit = e => { e.preventDefault(); save(true); };
  $('save-only').onclick = () => save(false);
  $('validate').onclick = () => perform('正在校验 config.yaml…', async () => {
    const output = $('validation');
    output.hidden = false;
    try {
      const v = await exec('validate');
      output.textContent = '校验通过 · 退出码 ' + v.exitCode + '\n' +
        (v.warnings && v.warnings.length ? JSON.stringify(v.warnings, null, 2) : '没有警告');
      notice('');
    } catch (err) {
      output.textContent = err.message + (err.details ? '\n' + JSON.stringify(err.details, null, 2) : '');
      throw err;
    }
  });
  $('logs').onclick = () => perform('正在读取日志…', async () => {
    const result = await exec('logs', $('count').value);
    $('output').textContent = result.lines.join('\n') || '暂无记录';
    $('output').scrollTop = $('output').scrollHeight;
    notice('');
  });
  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && Date.now() - lastPoll > 3000) refresh();
  });
  setInterval(() => {
    if (document.hidden || page !== 'overview' || !connected) return;
    if (Date.now() - lastPoll > (loginPoll > Date.now() ? 2500 : 30000)) refresh();
  }, 1500);
  $('offline').hidden = connected;
  if (!connected) {
    $('core-state').textContent = '未连接';
    $('core-description').textContent = '等待 Root 管理器授权';
    $('ts-state').textContent = '暂无状态';
  }
  buttons();
  refresh(true);
})();
