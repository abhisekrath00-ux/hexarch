/* HexArch web UI. Vanilla JS, no build step, no CDN. Talks to /api/v1. */
'use strict';
const $ = (s, r = document) => r.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const fmtB = n => { n = +n || 0; const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']; let i = 0; while (n >= 1000 && i < 5) { n /= 1000; i++ } return (i ? n.toFixed(n < 10 ? 2 : 1) : n) + ' ' + u[i] };
const fmtT = t => t ? new Date(t * 1000).toLocaleString() : '-';
const ago = t => { if (!t) return '-'; const s = Date.now() / 1000 - t; if (s < 60) return 'just now'; if (s < 3600) return (s / 60 | 0) + ' min ago'; if (s < 86400) return (s / 3600 | 0) + ' h ago'; return (s / 86400 | 0) + ' d ago' };
const S = { me: null, page: 'dashboard', sum: null, timer: null };

async function api(method, path, body, opts = {}) {
  const o = { method, headers: { 'X-HexArch': '1' }, credentials: 'same-origin' };
  if (body !== undefined) { if (body instanceof Blob || body instanceof ArrayBuffer) o.body = body; else { o.body = JSON.stringify(body); o.headers['Content-Type'] = 'application/json' } }
  const r = await fetch('/api/v1' + path, o);
  if (r.status === 401 && !opts.quiet) { S.me = null; render(); throw new Error('Signed out') }
  if (!r.ok) { let m = r.statusText; try { m = (await r.json()).error || m } catch (e) { } throw new Error(m) }
  const ct = r.headers.get('content-type') || '';
  return ct.includes('json') ? r.json() : r;
}
const GET = (p, q) => api('GET', p + (q ? '?' + new URLSearchParams(Object.fromEntries(Object.entries(q).filter(([, v]) => v !== '' && v != null))) : ''));
const POST = (p, b) => api('POST', p, b ?? {}); const PUT = (p, b) => api('PUT', p, b); const DEL = p => api('DELETE', p);

function toast(msg, kind = 'ok') { const d = document.createElement('div'); d.className = 'toast ' + kind; d.textContent = msg; $('#toasts').append(d); setTimeout(() => d.remove(), kind === 'err' ? 8000 : 3500) }
const guard = fn => async (...a) => { try { return await fn(...a) } catch (e) { toast(e.message, 'err') } };
function modal(html, onmount) { const m = document.createElement('div'); m.className = 'modal'; m.innerHTML = '<div class="card">' + html + '</div>'; m.onclick = e => { if (e.target === m) m.remove() }; document.body.append(m); onmount && onmount(m); return m }
const IC = {
  dashboard: '<rect width="7" height="9" x="3" y="3" rx="1"/><rect width="7" height="5" x="14" y="3" rx="1"/><rect width="7" height="9" x="14" y="12" rx="1"/><rect width="7" height="5" x="3" y="16" rx="1"/>',
  enclosure: '<rect width="20" height="8" x="2" y="2" rx="2"/><rect width="20" height="8" x="2" y="14" rx="2"/><path d="M6 6h.01M6 18h.01"/>',
  sets: '<ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5v14a9 3 0 0 0 18 0V5"/><path d="M3 12a9 3 0 0 0 18 0"/>',
  folder: '<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>',
  search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
  alerts: '<path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>',
  jobs: '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
  policies: '<path d="M21 4h-7M10 4H3M21 12h-9M8 12H3M21 20h-5M12 20H3M14 2v4M8 10v4M16 18v4"/>',
  ingest: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>',
  users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/>',
  audit: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4M10 9H8M16 13H8M16 17H8"/>',
  ha: '<path d="m8 3-4 4 4 4"/><path d="M4 7h16"/><path d="m16 21 4-4-4-4"/><path d="M20 17H4"/>',
  keys: '<circle cx="7.5" cy="15.5" r="5.5"/><path d="m21 2-9.6 9.6"/><path d="m15.5 7.5 3 3L22 7l-3-3"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9 7 7M17 17l2.1 2.1M4.9 19.1 7 17M17 7l2.1-2.1"/>',
  file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>',
  lock: '<rect width="18" height="11" x="3" y="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
  unlock: '<rect width="18" height="11" x="3" y="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 9.9-1"/>',
  check: '<path d="M20 6 9 17l-5-5"/>', x: '<path d="M18 6 6 18M6 6l12 12"/>',
  theme: '<circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18Z" fill="currentColor"/>',
  heart: '<path d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.3 1.5 4.05 3 5.5l7 7Z"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9"/>',
};
const ic = (n, s = 16) => `<svg class="ic" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${IC[n] || ''}</svg>`;
const logo = '<svg viewBox="0 0 32 32"><path d="M16 2l12 7v14l-12 7L4 23V9z" fill="var(--pri)"/><path d="M11 11v10M21 11v10M11 16h10" stroke="#fff" stroke-width="2.4" stroke-linecap="round" fill="none"/></svg>';

/* ---------- charts ---------- */
function donut(parts, size = 150, label = '') {
  const tot = parts.reduce((a, p) => a + p.v, 0) || 1; let a0 = -Math.PI / 2, out = ''; const R = 56, C = 2 * Math.PI * R; let off = 0;
  parts.forEach(p => { const len = C * p.v / tot; out += `<circle r="${R}" cx="75" cy="75" fill="none" stroke="${p.c}" stroke-width="16" stroke-dasharray="${len} ${C - len}" stroke-dashoffset="${-off}" transform="rotate(-90 75 75)" style="transition:stroke-dasharray 1s"><title>${esc(p.n)}: ${fmtB(p.v)}</title></circle>`; off += len });
  return `<svg width="${size}" height="${size}" viewBox="0 0 150 150"><circle r="${R}" cx="75" cy="75" fill="none" stroke="color-mix(in srgb,var(--mut) 20%,transparent)" stroke-width="16"/>${out}<text x="75" y="80" text-anchor="middle" style="font-size:18px;font-weight:800;fill:var(--tx)">${esc(label)}</text></svg>`;
}
function bars(data, w = 520, h = 140) {
  if (!data.length) return '<div class="mut">No uploads in the last 30 days.</div>';
  const mx = Math.max(...data.map(d => d.bytes), 1), bw = Math.min(26, Math.max(4, (w - 20) / data.length - 3));
  return `<svg viewBox="0 0 ${w} ${h + 20}" width="100%">` + data.map((d, i) => { const bh = Math.max(2, d.bytes / mx * h); return `<rect x="${10 + i * (bw + 3)}" y="${h - bh}" width="${bw}" height="${bh}" rx="3" fill="var(--pri)"><title>${d.day}: ${d.files} files, ${fmtB(d.bytes)}</title></rect>`; }).join('') + `<defs><linearGradient id="bg" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#9b6aff"/><stop offset="1" stop-color="#6a8cff"/></linearGradient></defs><text x="10" y="${h + 15}">${esc(data[0].day)}</text><text x="${w - 10}" y="${h + 15}" text-anchor="end">${esc(data[data.length - 1].day)}</text></svg>`;
}

/* ---------- shell ---------- */
const PAGES = [
  ['dashboard', 'Dashboard', 'dashboard'], ['enclosure', 'Enclosure', 'enclosure'], ['sets', 'Storage sets', 'sets'], ['files', 'Files', 'folder'], ['search', 'Search', 'search'],
  ['alerts', 'Alerts', 'alerts'], ['jobs', 'Jobs', 'jobs'], ['policies', 'Policies', 'policies'], ['ingest', 'Ingest', 'ingest'], ['users', 'Users', 'users'], ['network', 'Network and time', 'ha'], ['logs', 'Logs and metrics', 'audit'], ['integrations', 'Integrations', 'ingest'], ['deletions', 'Deletions', 'policies'], ['audit', 'Audit log', 'audit'], ['ha', 'High availability', 'ha'], ['keys', 'Encryption', 'keys'], ['settings', 'Settings', 'settings']
];
function theme(t) { document.documentElement.dataset.theme = t; localStorage.setItem('hx-theme', t) }
theme(localStorage.getItem('hx-theme') || 'dark');
PAGES.unshift(['start', 'Getting started', 'jobs']); PAGES.push(['guides', 'Guides', 'policies']);

async function render() {
  clearInterval(S.timer);
  const app = $('#app');
  if (!S.me) {
    let st = {}; try { st = await api('GET', '/setup/status', undefined, { quiet: true }) } catch (e) { }
    if (!st.needs_setup) { try { const m = await api('GET', '/me', undefined, { quiet: true }); S.me = m; return render() } catch (e) { } }
    app.innerHTML = `<div class="login"><form class="card" id="lf"><div class="brand" style="padding:0 0 14px">${logo}<span>HexArch</span></div>
      <div class="mut" style="margin-bottom:6px">${st.needs_setup ? 'First run: create the administrator account.' : 'Sign in to the archive'}</div>
      ${st.needs_setup ? '<label>Organisation</label><input name="org" style="width:100%" placeholder="Your organisation">' : ''}
      <label>User name</label><input name="name" style="width:100%" autofocus value="${st.needs_setup ? 'admin' : ''}"><label>Password</label><input name="password" type="password" style="width:100%">
      <div class="mut" style="font-size:12px;margin-top:6px" id="pwh">${st.needs_setup ? 'At least 12 characters, mixed case, a digit and a symbol. There is no default password.' : ''}</div>${st.needs_setup ? '<div class="bar" style="margin-top:6px"><i id="pwb" style="width:0"></i></div>' : ''}
      <button class="btn pri" style="width:100%;margin-top:16px">${st.needs_setup ? 'Create administrator' : 'Sign in'}</button>
      <div style="text-align:center;margin-top:14px;font-size:12px" class="mut">${st.org ? esc(st.org) + ' · ' : ''}node ${esc(st.node || '')} · v${esc(st.version || '')}</div></form></div>`;
    if (st.needs_setup) { const pw = $('input[name=password]'); pw.oninput = () => { const v = pw.value; const sc = [v.length >= 12, /[a-z]/.test(v) && /[A-Z]/.test(v), /\d/.test(v), /[^A-Za-z0-9]/.test(v), v.length >= 16].filter(Boolean).length; const b = $('#pwb'); b.style.width = sc * 20 + '%'; b.parentNode.className = 'bar ' + (sc < 4 ? 'crit' : sc < 5 ? 'warn' : ''); $('#pwh').textContent = sc < 4 ? 'Not strong enough yet: 12+ characters, upper and lower case, a digit and a symbol.' : 'Strong enough.' } }
    $('#lf').onsubmit = guard(async e => {
      e.preventDefault(); const f = Object.fromEntries(new FormData(e.target));
      if (st.needs_setup) { await api('POST', '/setup', f, { quiet: true }); localStorage.setItem('hx-first', '1'); localStorage.setItem('hx-tour', '1'); S.page = 'start' }
      await api('POST', '/auth/login', { name: f.name, password: f.password }, { quiet: true });
      S.me = await api('GET', '/me'); render();
    });
    return;
  }
  if (S.me.user.must_change) {
    app.innerHTML = `<div class="login"><form class="card" id="pf"><h2>Choose a new password</h2><label>Current password</label><input name="old" type="password" style="width:100%"><label>New password</label><input name="new" type="password" style="width:100%"><button class="btn pri" style="width:100%;margin-top:16px">Change password</button></form></div>`;
    $('#pf').onsubmit = guard(async e => { e.preventDefault(); const f = Object.fromEntries(new FormData(e.target)); await POST('/me/password', f); await POST('/auth/logout'); S.me = null; toast('Password changed, please sign in again'); render() }); return;
  }
  const open = S.sum ? (S.sum.alert_levels.CRITICAL || 0) + (S.sum.alert_levels.WARNING || 0) : 0;
  app.innerHTML = `<div class="shell"><aside class="side"><div class="brand">${logo}<span>HexArch</span></div><nav class="nav">` +
    PAGES.map(([id, n, i]) => `<a data-p="${id}" class="${S.page === id ? 'on' : ''}">${ic(i)}<span>${n}</span>${id === 'alerts' && open ? `<span class="badge">${open}</span>` : ''}</a>`).join('') +
    `</nav><div class="foot"><div class="row"><button class="btn sm ghost" id="th" title="Switch theme">${ic('theme', 14)}Theme</button><button class="btn sm ghost" id="lo">${ic('logout', 14)}Sign out</button></div><div style="margin-top:8px">${esc(S.me.user.name)} (${esc(S.me.user.role)})<br>node ${esc(S.me.node)} · v${esc(S.me.version)}<br><a href="/api/docs" target="_blank">API docs</a></div><div style="margin-top:8px">Made with ${ic('heart', 12)} by Hexmon Technology</div></div></aside><main class="main" id="main"></main></div>`;
  document.querySelectorAll('.nav a').forEach(a => a.onclick = () => { S.page = a.dataset.p; location.hash = S.page; render() });
  $('#th').onclick = () => theme(document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark');
  $('#lo').onclick = guard(async () => { await POST('/auth/logout'); S.me = null; render() });
  await draw();
}
async function draw() {
  const m = $('#main'); const p = PAGES.find(x => x[0] === S.page);
  m.innerHTML = `<div class="top"><h1>${p[1]}</h1><span id="hl"></span></div><div id="pg"><div class="mut">Loading…</div></div>`;
  m.querySelector('.top').insertAdjacentHTML('beforeend', '<button class="btn sm ghost" id="hp" title="What this page does">? Help</button>'); $('#hp').onclick = () => helpPanel(S.page);
  try { S.sum = norm(await GET('/summary')); $('#hl').innerHTML = `<span class="pill ${S.sum.health}"><i class="dot"></i>${S.sum.health === 'OK' ? 'All healthy' : S.sum.health}</span> ${S.sum.ha.mode !== 'active' ? `<span class="pill WARNING">${esc(S.sum.ha.mode)}</span>` : ''}` } catch (e) { }
  try { await PAGE[S.page]($('#pg')) } catch (e) { $('#pg').innerHTML = `<div class="banner CRITICAL">${esc(e.message)}</div>` }
  if (['dashboard', 'enclosure', 'jobs', 'alerts'].includes(S.page)) S.timer = setInterval(async () => { const pg = $('#pg'); if (pg && !document.querySelector('.modal')) { try { S.sum = norm(await GET('/summary')); await PAGE[S.page](pg) } catch (e) { } } }, 5000);
}

/* ---------- pages ---------- */
const PAGE = {};
function norm(x) { ['disks', 'sets', 'capacity', 'alerts', 'jobs', 'per_day', 'types'].forEach(k => { if (!Array.isArray(x[k])) x[k] = [] }); x.alert_levels = x.alert_levels || {}; x.disk_states = x.disk_states || {}; x.sets.forEach(s => { if (!Array.isArray(s.members)) s.members = [] }); return x }
function bayMap(disks, cols, bays, click = true) {
  const byBay = {}; disks.forEach(d => { if (d.bay) byBay[d.bay] = d });
  let h = `<div class="bays" style="grid-template-columns:repeat(${cols},1fr)">`;
  for (let i = 1; i <= bays; i++) { const d = byBay[i]; h += d ? `<div class="bay ${d.state} ${d.role === 'spare' ? 'spare' : ''} ${d.locate_until * 1000 > Date.now() ? 'loc' : ''}" data-d="${esc(d.disk_id)}" title="${esc(d.disk_id)} · ${esc(d.state)} · ${esc(d.set_id || (d.role === 'spare' ? 'spare' : 'free'))}"><b>${i}</b><span>${esc((d.set_id || (d.role === 'spare' ? 'SP' : '--')).slice(-4))}</span></div>` : `<div class="bay"><b>${i}</b></div>` }
  return h + '</div>';
}
PAGE.dashboard = async el => {
  const s = S.sum, c = s.capacity.reduce((a, r) => (a.u += r.used_bytes, a.f += r.free_bytes, a.r += r.raw_bytes, a.us += r.usable_bytes, a), { u: 0, f: 0, r: 0, us: 0 });
  const jobs = s.jobs.filter(j => j.state === 'running' || j.state === 'queued');
  el.innerHTML = `${s.health !== 'OK' ? `<div class="banner ${s.health}">${s.health === 'CRITICAL' ? 'Action needed now: ' : 'Attention: '}${esc((s.alerts.find(a => a.state === 'open') || {}).message || 'A redundancy set is not fully healthy.')}</div>` : ''}
  <div class="grid g4">
   <div class="card"><h3>Files</h3><div class="kpi">${(s.files).toLocaleString()}<small>${fmtB(s.bytes)}</small></div><div class="mut">${s.trash} in trash</div></div>
   <div class="card"><h3>Usable capacity</h3><div class="kpi">${fmtB(c.us)}</div><div class="bar ${c.us && c.u / c.us > .9 ? 'crit' : c.us && c.u / c.us > .8 ? 'warn' : ''}" style="margin-top:8px"><i style="width:${c.us ? Math.min(100, c.u / c.us * 100) : 0}%"></i></div><div class="mut">${fmtB(c.f)} free</div></div>
   <div class="card"><h3>Disks</h3><div class="kpi">${s.disks.length}<small>${Object.entries(s.disk_states).map(([k, v]) => v + ' ' + k.toLowerCase()).join(' · ')}</small></div><div class="mut">${s.disks.filter(d => d.role === 'spare').length} hot spare(s)</div></div>
   <div class="card"><h3>Open alerts</h3><div class="kpi" style="color:${s.alert_levels.CRITICAL ? 'var(--crit)' : s.alert_levels.WARNING ? 'var(--warn)' : 'var(--ok)'}">${(s.alert_levels.CRITICAL || 0) + (s.alert_levels.WARNING || 0) + (s.alert_levels.INFO || 0)}</div><div class="mut">${s.alert_levels.CRITICAL || 0} critical · ${s.alert_levels.WARNING || 0} warning</div></div>
  </div>
  <div class="grid g2" style="margin-top:16px">
   <div class="card"><h3>Capacity by profile</h3><div class="row">${donut([{ n: 'Used', v: c.u, c: 'var(--pri)' }, { n: 'Free', v: c.f, c: 'color-mix(in srgb,var(--mut) 30%,transparent)' }], 150, c.us ? Math.round(c.u / c.us * 100) + '%' : '0%')}<div class="grow">${s.capacity.map(r => `<div style="margin:6px 0"><b>${esc(r.name || r.profile)}</b> <span class="mut">${r.sets} set(s)</span><div class="bar"><i style="width:${r.usable_bytes ? r.used_bytes / r.usable_bytes * 100 : 0}%"></i></div><span class="mut">${fmtB(r.used_bytes)} of ${fmtB(r.usable_bytes)}</span></div>`).join('') || '<span class="mut">No sets yet.</span>'}</div></div></div>
   <div class="card"><h3>Uploads, last 30 days</h3>${bars(s.per_day)}</div>
   <div class="card"><h3>By document type</h3>${s.types.length ? donut(s.types.map((t, i) => ({ n: t.doctype || 'other', v: t.bytes, c: `color-mix(in srgb,var(--pri) ${Math.max(22, 100 - i * 16)}%,var(--mut))` })), 150, s.types.length + ' types') : '<span class="mut">Nothing stored yet.</span>'}<div class="row" style="margin-top:8px">${s.types.map((t, i) => `<span class="pill" style="border-left:3px solid color-mix(in srgb,var(--pri) ${Math.max(22, 100 - i * 16)}%,var(--mut))">${esc(t.doctype || 'other')} ${t.files}</span>`).join('')}</div></div>
   <div class="card"><h3>Jobs</h3>${jobs.length ? jobs.map(j => `<div style="margin:8px 0"><b>${esc(j.kind)}</b> ${esc(j.set_id)} <span class="mut">${esc(j.message)}</span><div class="bar"><i style="width:${j.total_bytes ? j.bytes_done / j.total_bytes * 100 : (j.total_files ? j.files_done / j.total_files * 100 : 0)}%"></i></div></div>`).join('') : '<span class="mut">No rebuild or scrub running.</span>'}</div>
   <div class="card" style="grid-column:1/-1"><h3>Bay map</h3>${bayMap(s.disks, 14, 84)}<div class="row mut" style="margin-top:10px;font-size:12px"><span class="pill ONLINE"><i class="dot"></i>online</span><span class="pill WARNING"><i class="dot"></i>suspect</span><span class="pill CRITICAL"><i class="dot"></i>failed or missing</span><span class="pill" style="border-color:#6a8cff">spare</span></div></div>
   <div class="card" style="grid-column:1/-1"><h3>Latest alerts</h3>${alertTable(s.alerts, false)}</div>
  </div>`;
  el.querySelectorAll('.bay[data-d]').forEach(b => b.onclick = () => diskDialog(b.dataset.d));
};
function alertTable(list, act) {
  if (!list.length) return '<div class="empty">No alerts here. Alerts appear when a disk, set, job or the catalog needs attention.</div>';
  return `<table><tr><th>Level</th><th>When</th><th>Message</th><th>What to do</th><th></th></tr>${list.map(a => `<tr><td><span class="pill ${a.level}">${a.level}</span></td><td class="mut">${ago(a.ts)}</td><td>${esc(a.message)}</td><td class="mut">${esc(a.what_to_do)}</td><td>${act && a.state === 'open' ? `<button class="btn sm" data-ack="${a.id}">Acknowledge</button>` : `<span class="mut">${esc(a.state)}</span>`}</td></tr>`).join('')}</table>`;
}
PAGE.enclosure = async el => {
  const disks = S.sum.disks; el.innerHTML = `<div class="card">${bayMap(disks, 14, 84)}</div><div class="card" style="margin-top:16px"><h3>Disks</h3>${diskTable(disks)}</div>`;
  el.querySelectorAll('.bay[data-d]').forEach(b => b.onclick = () => diskDialog(b.dataset.d)); wireDisks(el);
};
function diskTable(disks) {
  return `<table><tr><th>Disk</th><th>Bay</th><th>State</th><th>Set</th><th>Serial</th><th>Size</th><th>Temp</th><th>SMART</th><th></th></tr>${disks.map(d => `<tr><td class="mono">${esc(d.disk_id)}</td><td>${d.bay || '-'}</td><td><span class="pill ${d.state}"><i class="dot"></i>${d.state}</span></td><td>${esc(d.set_id || (d.role === 'spare' ? 'spare' : 'free'))}</td><td class="mono">${esc(d.serial)}</td><td>${fmtB(d.size_bytes)}</td><td>${d.temp_c ? d.temp_c + ' °C' : '-'}</td><td>${esc(d.smart_status || '-')}</td><td><button class="btn sm" data-disk="${esc(d.disk_id)}">Manage</button></td></tr>`).join('')}</table>`;
}
function wireDisks(el) { el.querySelectorAll('[data-disk]').forEach(b => b.onclick = () => diskDialog(b.dataset.disk)) }
function diskDialog(id) {
  const d = S.sum.disks.find(x => x.disk_id === id); if (!d) return;
  modal(`<h2 style="margin-top:0">${esc(d.disk_id)}</h2><div class="row"><img src="/api/v1/disks/${encodeURIComponent(id)}/label.png" width="120" height="120" alt="QR label" style="border-radius:10px;background:#fff;padding:6px"><div class="grow mut">Serial <b class="mono">${esc(d.serial || '-')}</b><br>Model ${esc(d.model || '-')}<br>Size ${fmtB(d.size_bytes)}, free ${fmtB(d.free_bytes)}<br>Bay ${d.bay || '-'} · state <b>${d.state}</b> · set ${esc(d.set_id || '-')}<br>Path <span class="mono">${esc(d.mount_path)}</span></div></div>
   <div class="row" style="margin-top:14px"><button class="btn pri" id="lc">Locate (blink LED)</button><button class="btn" id="sp">${d.role === 'spare' ? 'Unmark spare' : 'Make hot spare'}</button><button class="btn" id="by">Set bay</button><button class="btn" id="pr">Print label</button></div>`, m => {
    $('#pr', m).onclick = () => window.open('/api/v1/disks/' + encodeURIComponent(id) + '/label.png');
    $('#lc', m).onclick = guard(async () => { const r = await POST('/disks/' + id + '/locate?seconds=60'); toast(r.result) });
    $('#sp', m).onclick = guard(async () => { await POST('/disks/' + id + '/spare', { spare: d.role !== 'spare' }); m.remove(); draw() });
    $('#by', m).onclick = guard(async () => { const b = prompt('Bay number (1-84):', d.bay || ''); if (b == null) return; await POST('/disks/' + id + '/bay', { enclosure: d.enclosure || 'E1', bay: +b }); m.remove(); draw() });
  });
}
PAGE.sets = async el => {
  const sets = S.sum.sets, free = S.sum.disks.filter(d => !d.set_id && d.role !== 'spare' && d.state === 'ONLINE');
  el.innerHTML = `<div class="row" style="margin-bottom:14px"><button class="btn pri" id="ns">+ New set</button><span class="mut">${free.length} free disk(s) available</span></div>` + (sets.map(s => `<div class="card" style="margin-bottom:14px"><div class="row"><h3 style="margin:0" class="grow">${esc(s.set_id)} <span class="mut">${esc(s.label || '')}</span></h3><span class="pill">${esc(s.profile_name || s.profile)}</span><span class="pill ${s.level}"><i class="dot"></i>${s.state}</span></div>
   <div class="row" style="margin:10px 0">${s.members.map(m => `<span class="pill ${m.state}" style="cursor:pointer" data-disk="${esc(m.disk_id)}"><i class="dot"></i>${esc(m.disk_id)} · bay ${m.bay || '-'}</span>`).join('')}</div>
   <div class="bar"><i style="width:${s.size_bytes ? (s.size_bytes - s.free_bytes) / s.size_bytes * 100 : 0}%"></i></div><div class="mut" style="margin:6px 0">${s.files.toLocaleString()} files · ${fmtB(s.bytes)} used · ${fmtB(s.free_bytes)} free · last scrub ${ago(s.last_scrub)}${s.pending_copies ? ` · <b style="color:var(--warn)">${s.pending_copies} copies pending</b>` : ''}</div>
   <div class="row"><button class="btn sm" data-scrub="${esc(s.set_id)}">Scrub now</button><button class="btn sm" data-svc="${esc(s.set_id)}" data-on="${!s.service_mode}">${s.service_mode ? 'Leave service mode' : 'Service mode'}</button><button class="btn sm" data-conv="${esc(s.set_id)}">Convert profile</button>${s.members.filter(m => m.state !== 'ONLINE').map(m => `<button class="btn sm bad" data-rep="${esc(s.set_id)}" data-failed="${esc(m.disk_id)}">Replace ${esc(m.disk_id)}</button>`).join('')}</div></div>`).join('') || '<div class="card mut">No sets yet. Create one from free disks.</div>');
  wireDisks(el);
  $('#ns').onclick = () => modal(`<h2 style="margin-top:0">New redundancy set</h2><label>Profile</label><select id="pf"><option value="P1">P1 · 1:1 mirror (2 copies)</option><option value="P2">P2 · 1:2 (3 copies)</option></select><label>Disks (${free.length} free)</label><div id="dl" style="max-height:220px;overflow:auto">${free.map(d => `<label style="display:flex;gap:8px;margin:2px 0;color:var(--tx)"><input type="checkbox" value="${esc(d.disk_id)}"> ${esc(d.disk_id)} · bay ${d.bay || '-'} · ${fmtB(d.size_bytes)}</label>`).join('')}</div><label>Label</label><input id="lb" style="width:100%"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Create</button></div>`, m => {
    $('#go', m).onclick = guard(async () => { await POST('/sets', { profile: $('#pf', m).value, disks: [...m.querySelectorAll('#dl input:checked')].map(i => i.value), label: $('#lb', m).value }); m.remove(); toast('Set created'); draw() })
  });
  el.querySelectorAll('[data-scrub]').forEach(b => b.onclick = guard(async () => { await POST('/sets/' + b.dataset.scrub + '/scrub'); toast('Scrub queued') }));
  el.querySelectorAll('[data-svc]').forEach(b => b.onclick = guard(async () => { await POST('/sets/' + b.dataset.svc + '/service', { on: b.dataset.on === 'true' }); draw() }));
  el.querySelectorAll('[data-rep]').forEach(b => b.onclick = guard(async () => { const n = prompt('New disk ID to rebuild onto (free or spare):\n' + S.sum.disks.filter(d => !d.set_id && d.state === 'ONLINE').map(d => d.disk_id).join(', ')); if (!n) return; await POST('/sets/' + b.dataset.rep + '/replace', { failed: b.dataset.failed, new: n }); toast('Rebuild started'); draw() }));
  el.querySelectorAll('[data-conv]').forEach(b => b.onclick = guard(async () => { const n = prompt('Disk ID to add for P1 to P2 conversion:'); if (!n) return; await POST('/sets/' + b.dataset.conv + '/convert', { profile: 'P2', disk: n }); toast('Conversion started'); draw() }));
  const sa = document.createElement('div'); sa.className = 'card'; sa.style.marginTop = '14px'; el.append(sa);
  const drawSA = async () => {
    const r = await GET('/standalone');
    sa.innerHTML = `<div class="row"><h3 class="grow" style="margin:0">Standalone readability</h3><button class="btn sm" id="sa1">Check now</button><button class="btn sm" id="sa2">Deep check (re-reads every file)</button></div><div class="mut" style="margin:6px 0">Could this one disk be pulled out, plugged into a Windows PC, and give back every file of its set as plain files? Also writes the Windows README and FILE-LIST.csv on the disk. Runs daily on its own.</div><table><tr><th>Disk</th><th>Set</th><th>Files</th><th>Result</th></tr>${S.sum.disks.filter(d => d.set_id).map(d => { const x = r[d.disk_id]; return `<tr><td class="mono">${esc(d.disk_id)}</td><td>${esc(d.set_id)}</td><td>${x ? x.present + ' of ' + x.expected_files : '-'}</td><td>${x ? `<span class="pill ${x.ok ? 'ONLINE' : 'FAILED'}"><i class="dot"></i>${esc(x.verdict)}</span>${(x.notes || []).map(n => `<div class="mut">${esc(n)}</div>`).join('')}${[...x.missing, ...x.damaged, ...x.windows_name_problems].slice(0, 3).map(i => `<div class="mut mono">${esc(i.path)}: ${esc(i.reason)}</div>`).join('')}` : '<span class="mut">not checked yet</span>'}</td></tr>` }).join('')}</table>`;
    $('#sa1', sa).onclick = guard(async () => { await POST('/standalone/check', {}); toast('Standalone check done'); drawSA() });
    $('#sa2', sa).onclick = guard(async () => { toast('Deep check running, this can take a while'); await POST('/standalone/check', { deep: true }); toast('Deep check done'); drawSA() });
  };
  drawSA();
};
PAGE.files = async el => {
  let path = S.path || '';
  async function load() {
    const items = (await GET('/browse', { path })) || []; const parts = path.split('/').filter(Boolean);
    el.innerHTML = `<div class="card"><div class="row" style="margin-bottom:12px"><a data-nav="">Archive</a>${parts.map((p, i) => `<span class="mut">/</span><a data-nav="${esc(parts.slice(0, i + 1).join('/'))}">${esc(p)}</a>`).join('')}<span class="grow"></span>${parts.length ? '<button class="btn sm" id="nf">+ Folder</button>' : ''}</div>
    ${parts.length ? `<div class="drop" id="dz">Drop files here to upload into <b>${esc(path)}</b> or <label style="display:inline;color:var(--pri);cursor:pointer">choose files<input type="file" id="fi" multiple hidden></label><div id="up"></div></div>` : '<div class="mut" style="margin-bottom:8px">Open a project, or type a name below to start a new one.</div><div class="row"><input id="np" placeholder="New project name"><button class="btn" id="mp">Create project</button></div>'}
    <table style="margin-top:12px"><tr><th>Name</th><th>Size</th><th>Uploaded</th><th>Tags</th><th></th></tr>${items.map(i => i.dir ? `<tr><td><a data-nav="${esc((path ? path + '/' : '') + i.name)}">${ic('folder', 15)}${esc(i.name)}</a></td><td class="mut">${i.bytes ? fmtB(i.bytes) : ''}</td><td class="mut">${i.files ? i.files + ' files' : ''}</td><td></td><td></td></tr>` : `<tr><td class="fname">${ic('file', 15)}<a data-fd="${esc(i.file.id)}">${esc(i.name)}</a>${i.file.encrypted ? ' ' + ic('lock', 13) : ''}${i.file.duplicate_of ? ' <span class="pill WARNING">duplicate</span>' : ''}</td><td>${fmtB(i.file.size)}</td><td class="mut">${ago(i.file.upload_ts)}</td><td class="tags">${(i.file.tags || []).map(t => `<span>${esc(t)}</span>`).join('')}</td><td style="white-space:nowrap"><button class="btn sm" data-view="${i.file.id}">View</button> <a class="btn sm" href="/api/v1/files/${i.file.id}/download">Download</a></td></tr>`).join('') || '<tr><td colspan="5" class="empty">This folder is empty. Drop files above or send them by SFTP or FTPS.</td></tr>'}</table></div>`;
    el.querySelectorAll('[data-nav]').forEach(a => a.onclick = () => { path = S.path = a.dataset.nav; load() });
    el.querySelectorAll('[data-fd]').forEach(a => a.onclick = () => fileDialog(a.dataset.fd, load));
    const mp = $('#mp', el); if (mp) mp.onclick = guard(async () => { const n = $('#np', el).value.trim(); if (n) { await POST('/folders', { path: n }); path = S.path = n; load() } });
    const nf = $('#nf', el); if (nf) nf.onclick = guard(async () => { const n = prompt('Folder name:'); if (n) { await POST('/folders', { path: path + '/' + n }); load() } });
    const dz = $('#dz', el); if (dz) {
      let noted = false;
      const addNote = (row, text) => { noted = true; let n = row.nextElementSibling; if (!n || !n.classList.contains('up-note')) { n = document.createElement('div'); n.className = 'up-note'; n.style.cssText = 'margin:2px 0 8px;padding:6px 10px;border-left:3px solid var(--warn,#c98a00);background:rgba(201,138,0,.12);border-radius:4px;font-size:13px'; row.after(n) } n.textContent = 'ℹ ' + text };
      const CHUNK = 32 * 1024 * 1024, BIG = 256 * 1024 * 1024;
      const sleep = ms => new Promise(r => setTimeout(r, ms));
      // Big files go in 32 MB pieces. A dropped connection or a server restart resumes from what the server already has.
      const bigUpload = async (f, project, folder, row) => {
        const h = { 'X-HexArch': '1', 'Content-Type': 'application/json' };
        const s = await fetch('/api/v1/uploads', { method: 'POST', headers: h, body: JSON.stringify({ project, name: f.name, folder, size: f.size }) });
        const sj = await s.json(); if (!s.ok) throw new Error(sj.error);
        const id = sj.upload_id; let off = 0, fails = 0; const t0 = Date.now(); const note = (sj.notices || []).join(' '); if (note) addNote(row, note);
        while (off < f.size) {
          const end = Math.min(off + CHUNK, f.size);
          try {
            const r = await fetch('/api/v1/uploads/' + id, { method: 'PUT', headers: { 'X-HexArch': '1', 'X-Offset': String(off) }, body: f.slice(off, end) });
            const j = await r.json().catch(() => ({}));
            if (r.status === 507 || r.status === 413) throw new Error(j.error || 'not enough space');
            if (r.ok) { off = end; fails = 0 } else if (r.status === 409 && j.received != null) { off = j.received } else throw new Error(j.error || 'HTTP ' + r.status);
          } catch (e) {
            if (/space|declared/.test(e.message) || ++fails > 30) throw e;
            row.textContent = f.name + ': connection problem, retrying (' + fails + ')…'; await sleep(Math.min(30000, 1000 * fails));
            try { const st = await (await fetch('/api/v1/uploads/' + id, { headers: { 'X-HexArch': '1' } })).json(); if (st.received != null) off = st.received } catch (_) { }
            continue;
          }
          const sec = (Date.now() - t0) / 1000;
          row.textContent = f.name + ': ' + Math.round(off * 100 / f.size) + '% (' + fmtB(off) + ' of ' + fmtB(f.size) + ', ' + fmtB(off / Math.max(sec, 1)) + '/s)';
        }
        row.textContent = f.name + ': archiving on all copies, hashing… (large files take a while)';
        const c = await fetch('/api/v1/uploads/' + id + '/complete', { method: 'POST', headers: { 'X-HexArch': '1' } });
        const cj = await c.json(); if (!c.ok) throw new Error(cj.error + ' (the staged data is kept, so you can retry complete from the API after freeing space)'); if (cj.notices && cj.notices.length) addNote(row, cj.notices.join(' '));
      };
      const up = async files => { const out = $('#up', el); const project = parts[0], folder = parts.slice(1).join('/'); for (const f of files) { const row = document.createElement('div'); row.textContent = f.name + ' …'; out.append(row); try { if (f.size > BIG) { await bigUpload(f, project, folder, row) } else { const q = new URLSearchParams({ project, name: f.name, folder }); const r = await fetch('/api/v1/files?' + q, { method: 'POST', headers: { 'X-HexArch': '1' }, body: f }); const j = await r.json(); if (!r.ok) throw new Error(j.error); if (j.notices && j.notices.length) addNote(row, j.notices.join(' ')) } row.textContent = 'Uploaded ' + f.name + ' (' + fmtB(f.size) + ')' } catch (e) { row.textContent = 'Failed: ' + f.name + ': ' + e.message; row.style.color = 'var(--crit)' } } setTimeout(load, noted ? 20000 : 800) };
      dz.ondragover = e => { e.preventDefault(); dz.classList.add('hot') }; dz.ondragleave = () => dz.classList.remove('hot'); dz.ondrop = e => { e.preventDefault(); dz.classList.remove('hot'); up([...e.dataTransfer.files]) }; $('#fi', el).onchange = e => up([...e.target.files]);
    }
  }
  await load();
};
// delegated click for View buttons anywhere in the app
document.addEventListener('click', e => { const b = e.target.closest && e.target.closest('[data-view]'); if (b) { e.preventDefault(); viewer(b.dataset.view) } });

/* ---------- viewer: look at a file before downloading it ---------- */
async function viewer(id) {
  let f; try { f = await GET('/files/' + id) } catch (e) { return toast(e.message, 'err') }
  const ext = (f.ext || '').toLowerCase(), dt = f.doctype;
  const base = '/api/v1/files/' + id;
  const m = modal(`<div class="row" style="justify-content:space-between;align-items:center"><h2 style="margin:0;word-break:break-all">${esc(f.name)}</h2><button class="btn sm" id="vx">Close</button></div>
  <div class="mut" style="margin:4px 0 10px">${esc(f.project)} · ${esc(dt)} · ${fmtB(f.size)} · ${esc(f.mime || '')}</div>
  <div id="vbody" class="viewer"><div class="mut">Loading preview…</div></div>
  <div class="row" style="margin-top:12px;gap:8px;flex-wrap:wrap"><a class="btn pri" href="${base}/download">Download original</a><button class="btn" id="vd">Details</button><span class="mut" id="vnote"></span></div>`, mm => {
    $('#vx', mm).onclick = () => mm.remove(); $('#vd', mm).onclick = () => { mm.remove(); fileDialog(id, () => { }) };
  });
  m.classList.add('wide');
  const box = $('#vbody', m), note = $('#vnote', m);
  const none = why => { box.innerHTML = `<div class="empty">${ic('file', 28)}<div style="margin-top:8px">No in-browser preview for this file type.</div><div class="mut">${esc(why || 'Use Download to open it on your PC.')}</div></div>` };
  const browserImg = /^(png|jpe?g|gif|webp|bmp|svg|avif|ico)$/i.test(ext);
  const textish = /^(txt|md|csv|tsv|json|xml|log|py|go|js|ts|c|h|cpp|java|sql|sh|yaml|yml|html|htm|css|ini|toml|cfg|conf|cs|rb|php|rs|srt|vtt|gpx|geojson|kml|eml|ndjson|tex|bat|ps1)$/i.test(ext);
  if (f.encrypted && (dt === 'Video' || dt === 'Audio')) { box.innerHTML = ''; }
  if (browserImg) { box.innerHTML = `<img src="${base}/download?inline=1" alt="" style="max-width:100%;max-height:68vh;display:block;margin:auto;border-radius:8px">`; box.querySelector('img').onerror = () => { box.innerHTML = `<img src="${base}/thumbnail" style="max-width:100%;display:block;margin:auto">` }; return }
  if (dt === 'Image') { box.innerHTML = `<img src="${base}/thumbnail" alt="" style="max-width:100%;max-height:68vh;display:block;margin:auto;border-radius:8px">`; box.querySelector('img').onerror = () => { box.innerHTML = '<div class="empty">This image format needs a viewer on your PC. Use Download.</div>'; note.textContent = '' }; note.textContent = 'Preview is a reduced copy. Download gives the original.'; return }
  if (ext === 'pdf') { box.innerHTML = `<iframe src="${base}/download?inline=1" style="width:100%;height:68vh;border:0;border-radius:8px;background:#fff"></iframe>`; return }
  if (textish) {
    try { const r = await fetch(base + '/download?inline=1', { headers: { Range: 'bytes=0-262143', 'X-HexArch': '1' }, credentials: 'same-origin' }); const t = await r.text(); box.innerHTML = `<pre class="mono" style="max-height:68vh;overflow:auto;white-space:pre-wrap;margin:0;padding:10px;background:var(--inp);border-radius:8px">${esc(t)}</pre>`; if (f.size > 262144) note.textContent = 'Showing the first 256 KB.' } catch (e) { none(e.message) } return
  }
  if (dt === 'Video' || dt === 'Audio') {
    const isV = dt === 'Video';
    const tryPlay = async attempt => {
      let info = {}; try { info = await GET('/files/' + id + '/proxy-info') } catch (e) { }
      if (info.ready) {
        box.innerHTML = isV ? `<video controls autoplay playsinline preload="metadata" poster="${base}/poster" src="${base}/proxy" style="width:100%;max-height:68vh;background:#000;border-radius:8px"></video>` : `<img src="${base}/poster" style="width:100%;max-height:120px;object-fit:contain;border-radius:8px;margin-bottom:8px"><audio controls autoplay preload="metadata" src="${base}/proxy" style="width:100%"></audio>`; const wi = box.querySelector('img'); if (wi) wi.onerror = () => wi.remove();
        note.textContent = 'Playing a small preview copy (seek works). Download gives the original.'; return
      }
      if (info.reason && !info.queued) {
        // no proxy possible: try the original in the browser (works for mp4, webm, mp3, wav, ogg)
        box.innerHTML = isV ? `<video controls playsinline preload="metadata" src="${base}/download?inline=1" style="width:100%;max-height:68vh;background:#000;border-radius:8px"></video>` : `<audio controls src="${base}/download?inline=1" style="width:100%"></audio>`;
        note.textContent = info.reason + '. Playing the original; formats a browser cannot play need Download.'; return
      }
      if (attempt === 0) { try { await POST('/files/' + id + '/proxy') } catch (e) { } }
      box.innerHTML = `<div class="empty">Preparing a preview copy… <span class="mut">(${attempt * 2}s)</span></div>`;
      if (attempt < 90 && document.body.contains(m)) setTimeout(() => tryPlay(attempt + 1), 2000); else none('Preview generation is taking long. Download still works.')
    };
    tryPlay(0); return
  }
  none(dt === 'Other' ? 'Unknown file type. It is stored safely and can be downloaded.' : '')
}

/* ---------- deletion: request, approve, confirm (three steps, all logged) ---------- */
function requestDeletion(f, after) {
  modal(`<h2 style="margin-top:0">Request deletion</h2><div class="mut">Step 1 of 3. Nothing is deleted yet. A super admin must approve and confirm. Everything is logged.</div>
  <div style="margin:10px 0"><b>${esc(f.name)}</b> <span class="mut">${esc(f.project)} · ${fmtB(f.size)}</span></div>
  <label>Why should it be deleted? (at least 10 characters)</label><textarea id="rs" style="width:100%;min-height:80px"></textarea>
  <div class="row" style="margin-top:14px"><button class="btn bad" id="go">Send request</button><button class="btn" id="no">Cancel</button></div>`, m => {
    $('#no', m).onclick = () => m.remove();
    $('#go', m).onclick = guard(async () => { await POST('/files/' + f.id + '/delete-request', { reason: $('#rs', m).value }); m.remove(); toast('Deletion requested. A super admin must approve it.'); after && after() });
  });
}
const DSTATE = { pending: 'Waiting for approval', approved: 'Approved, waiting for final confirmation', executed: 'Deleted (in recycle bin)', rejected: 'Rejected', canceled: 'Canceled', expired: 'Expired' };
PAGE.deletions = async el => {
  const can = (S.me.permissions || []).some(p => p === '*' || p === 'files.delete');
  const draw = async () => {
    const [list, sum] = await Promise.all([GET('/delete-requests').then(x => x || []), GET('/summary')]);
    const step = r => { const n = { pending: 1, approved: 2, executed: 3 }[r.state] || 0; return `<span class="mut">${[1, 2, 3].map(i => `<span style="display:inline-block;width:18px;height:18px;border-radius:9px;text-align:center;line-height:18px;font-size:11px;margin-right:3px;background:${i <= n ? 'var(--pri)' : 'var(--inp)'};color:${i <= n ? '#fff' : 'var(--mut)'}">${i}</span>`).join('')}</span>` };
    el.innerHTML = `<div class="card"><h3>Deletion requests</h3><div class="mut" style="margin-bottom:10px">Deleting needs three steps: 1 request with a reason, 2 super admin approval with password, 3 final confirmation by typing the file name phrase and the password. Deleted files go to the recycle bin and can be restored until the bin is emptied. Every step is in the audit log.</div>
    <table><tr><th>File</th><th>Requested by</th><th>Reason</th><th>Progress</th><th>Status</th><th></th></tr>${list.map(r => `<tr><td><b>${esc(r.name)}</b><div class="mut">${esc(r.project)}</div></td><td>${esc(r.requested_by)}<div class="mut">${ago(r.requested_at)}</div></td><td style="max-width:260px">${esc(r.reason)}${r.approve_note ? `<div class="mut">Approved by ${esc(r.approved_by)}: ${esc(r.approve_note)}</div>` : ''}${r.closed_note ? `<div class="mut">${esc(r.closed_by)}: ${esc(r.closed_note)}</div>` : ''}</td><td>${step(r)}</td><td>${esc(DSTATE[r.state] || r.state)}</td><td style="white-space:nowrap">${r.state === 'pending' && can ? `<button class="btn sm pri" data-ap="${r.id}">Approve</button> ` : ''}${r.state === 'approved' && can ? `<button class="btn sm bad" data-ex="${r.id}">Confirm and delete</button> ` : ''}${(r.state === 'pending' || r.state === 'approved') ? `<button class="btn sm" data-cl="${r.id}">${can && r.requested_by !== S.me.user.name ? 'Reject' : 'Cancel'}</button>` : ''}</td></tr>`).join('') || '<tr><td colspan="6" class="empty">No deletion requests.</td></tr>'}</table></div>
    ${can ? `<div class="card" style="margin-top:16px"><h3>Recycle bin</h3><div class="mut">${sum.trash} file(s) in the bin. Emptying it removes them from every disk for good and cannot be undone.</div><div class="row" style="margin-top:10px"><button class="btn bad" id="pg" ${sum.trash ? '' : 'disabled'}>Empty recycle bin permanently…</button></div></div>` : ''}`;
    const byId = id => list.find(x => x.id == id);
    el.querySelectorAll('[data-ap]').forEach(b => b.onclick = () => { const r = byId(b.dataset.ap); modal(`<h2 style="margin-top:0">Approve deletion</h2><div class="mut">Step 2 of 3. Requested by ${esc(r.requested_by)}: ${esc(r.reason)}</div><div style="margin:8px 0"><b>${esc(r.name)}</b></div><label>Approval note</label><input id="nt" style="width:100%"><label>Your password</label><input id="pw" type="password" style="width:100%" autocomplete="current-password"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Approve</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/delete-requests/' + r.id + '/approve', { note: $('#nt', m).value, password: $('#pw', m).value }); m.remove(); toast('Approved. One more confirmation is needed.'); draw() })) });
    el.querySelectorAll('[data-ex]').forEach(b => b.onclick = () => { const r = byId(b.dataset.ex); modal(`<h2 style="margin-top:0">Confirm deletion</h2><div class="mut">Step 3 of 3. The file moves to the recycle bin on every disk.</div><div style="margin:8px 0"><b>${esc(r.name)}</b></div><label>Type exactly: <span class="mono">${esc(r.confirm_phrase)}</span></label><input id="cf" style="width:100%" autocomplete="off"><label>Your password</label><input id="pw" type="password" style="width:100%" autocomplete="current-password"><div class="row" style="margin-top:14px"><button class="btn bad" id="go">Delete</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/delete-requests/' + r.id + '/execute', { confirm: $('#cf', m).value, password: $('#pw', m).value }); m.remove(); toast('Moved to the recycle bin'); draw() })) });
    el.querySelectorAll('[data-cl]').forEach(b => b.onclick = guard(async () => { const n = prompt('Note (why close this request?)'); if (n === null) return; await POST('/delete-requests/' + b.dataset.cl + '/close', { note: n }); draw() }));
    const pg = $('#pg', el); if (pg) pg.onclick = () => modal(`<h2 style="margin-top:0">Empty the recycle bin</h2><div class="mut">This permanently removes ${sum.trash} file(s) from all disks. It cannot be undone. Logged.</div><label>Type exactly: <span class="mono">PURGE ${sum.trash} FILES</span></label><input id="cf" style="width:100%" autocomplete="off"><label>Your password</label><input id="pw" type="password" style="width:100%" autocomplete="current-password"><div class="row" style="margin-top:14px"><button class="btn bad" id="go">Delete forever</button></div>`, m => $('#go', m).onclick = guard(async () => { const r = await POST('/trash/purge', { confirm: $('#cf', m).value, password: $('#pw', m).value }); m.remove(); toast(r.purged + ' file(s) removed permanently'); draw() }));
  }; await draw();
};

function fileDialog(id, after) {
  Promise.all([GET('/files/' + id), GET('/files/' + id + '/versions')]).then(([f, v]) => modal(`<h2 style="margin-top:0">${esc(f.name)}</h2>
  ${/^(png|jpe?g|gif|webp|bmp)$/i.test(f.ext || '') ? `<img src="/api/v1/files/${id}/thumbnail" style="max-width:100%;border-radius:10px;margin-bottom:8px">` : ''}
  <div class="mut">Project ${esc(f.project)} · ${esc(f.doctype)} · ${fmtB(f.size)} · version ${f.version}${f.encrypted ? ' · encrypted' : ''}<br>SHA-256 <span class="mono">${esc((f.sha256 || '').slice(0, 24))}…</span><br>Stored on ${(f.copies || []).map(c => esc(c.disk_id || c)).join(', ') || '-'}<br>Uploaded ${fmtT(f.upload_ts)} by ${esc(f.uploaded_by)}</div>
  <label>Tags (comma separated)</label><input id="tg" style="width:100%" value="${esc((f.tags || []).join(', '))}"><label>Description</label><input id="ds" style="width:100%" value="${esc(f.description || '')}">
  ${v.length > 1 ? `<label>Versions</label>${v.map(x => `<div class="row mut">v${x.version} ${fmtT(x.upload_ts)} ${fmtB(x.size)} ${x.is_current ? '<b>current</b>' : `<button class="btn sm" data-rv="${x.id}">Restore this version</button>`}</div>`).join('')}` : ''}
  <div class="row" style="margin-top:14px"><button class="btn pri" id="sv">Save</button><button class="btn" id="vw">View</button><a class="btn" href="/api/v1/files/${id}/download">Download</a><button class="btn bad" id="dl">Request deletion</button></div>`, m => {
    $('#sv', m).onclick = guard(async () => { await PUT('/files/' + id + '/tags', { tags: $('#tg', m).value.split(',').map(s => s.trim()).filter(Boolean) }); await PUT('/files/' + id + '/meta', { description: $('#ds', m).value }); m.remove(); toast('Saved'); after() });
    $('#vw', m).onclick = () => viewer(id);
    $('#dl', m).onclick = () => { m.remove(); requestDeletion(f, after) };
    m.querySelectorAll('[data-rv]').forEach(b => b.onclick = guard(async () => { await POST('/files/' + b.dataset.rv + '/restore-version'); m.remove(); toast('Version restored as new version'); after() }));
  })).catch(e => toast(e.message, 'err'));
}
PAGE.search = async el => {
  el.innerHTML = `<div class="card"><form class="row" id="sf"><input name="q" class="grow" placeholder="Search names, tags, descriptions…" value="${esc(S.q || '')}"><select name="doctype"><option value="">Any type</option>${['image', 'video', 'audio', 'document', 'spreadsheet', 'archive', 'cad', 'log', 'other'].map(t => `<option>${t}</option>`).join('')}</select><input name="tag" placeholder="tag" size="10"><input name="from" type="date"><input name="to" type="date"><label style="margin:0;display:flex;gap:4px"><input type="checkbox" name="dup" value="1">duplicates</label><label style="margin:0;display:flex;gap:4px"><input type="checkbox" name="trash" value="1">trash</label><button class="btn pri">Search</button></form></div><div id="res" style="margin-top:16px"></div>`;
  const run = guard(async () => {
    const f = Object.fromEntries([...new FormData($('#sf', el)).entries()]); S.q = f.q; const r = await GET('/search', f);
    $('#res', el).innerHTML = `<div class="card"><h3>${r.total} result(s)${r.fuzzy_used ? ' · fuzzy match used' : ''}</h3><table><tr><th>Name</th><th>Project</th><th>Type</th><th>Size</th><th>Uploaded</th><th></th></tr>${r.files.map(x => `<tr><td><a data-fd="${x.id}">${esc(x.name)}</a></td><td>${esc(x.project)}</td><td>${esc(x.doctype)}</td><td>${fmtB(x.size)}</td><td class="mut">${ago(x.upload_ts)}</td><td>${x.deleted ? `<button class="btn sm" data-rs="${x.id}">Restore</button>` : `<button class="btn sm" data-view="${x.id}">View</button> <a class="btn sm" href="/api/v1/files/${x.id}/download">Download</a>`}</td></tr>`).join('')}</table></div>`;
    el.querySelectorAll('[data-fd]').forEach(a => a.onclick = () => fileDialog(a.dataset.fd, run)); el.querySelectorAll('[data-rs]').forEach(b => b.onclick = guard(async () => { await POST('/files/' + b.dataset.rs + '/restore'); run() }));
  });
  $('#sf', el).onsubmit = e => { e.preventDefault(); run() }; if (S.q) run();
};
PAGE.alerts = async el => {
  const st = S.alertState || 'open'; const list = (await GET('/alerts', { state: st })) || [];
  el.innerHTML = `<div class="tabs">${['open', 'acked', 'closed', 'all'].map(t => `<a class="${t === st ? 'on' : ''}" data-t="${t}">${t}</a>`).join('')}</div><div class="card">${alertTable(list, true)}</div>`;
  el.querySelectorAll('[data-t]').forEach(a => a.onclick = () => { S.alertState = a.dataset.t; draw() });
  el.querySelectorAll('[data-ack]').forEach(b => b.onclick = guard(async () => { const n = prompt('Note (optional):') ?? ''; await POST('/alerts/' + b.dataset.ack + '/ack', { note: n }); draw() }));
};
PAGE.jobs = async el => {
  const jobs = (await GET('/jobs')) || []; el.innerHTML = `<div class="row" style="margin-bottom:12px"><button class="btn" id="ur">Toggle urgent rebuild speed</button></div><div class="card"><table><tr><th>#</th><th>Kind</th><th>Set</th><th>State</th><th>Progress</th><th>Message</th><th></th></tr>${jobs.map(j => `<tr><td>${j.id}</td><td>${esc(j.kind)}</td><td>${esc(j.set_id)}</td><td><span class="pill">${esc(j.state)}</span></td><td style="min-width:140px"><div class="bar"><i style="width:${j.total_bytes ? j.bytes_done / j.total_bytes * 100 : j.state === 'done' ? 100 : 0}%"></i></div><span class="mut">${j.files_done}/${j.total_files} files${j.errors ? ' · ' + j.errors + ' errors' : ''}</span></td><td class="mut">${esc(j.message)}</td><td>${j.state === 'running' || j.state === 'queued' ? `<button class="btn sm" data-c="${j.id}">Cancel</button>` : ''}</td></tr>`).join('')}</table></div>`;
  el.querySelectorAll('[data-c]').forEach(b => b.onclick = guard(async () => { await POST('/jobs/' + b.dataset.c + '/cancel'); draw() }));
  $('#ur', el).onclick = guard(async () => { S.urgent = !S.urgent; await POST('/urgent', { on: S.urgent }); toast('Urgent mode ' + (S.urgent ? 'on' : 'off')) });
};
PAGE.policies = async el => {
  let [pol, tpl] = await Promise.all([GET('/policies'), GET('/templates')]); pol = pol || []; tpl = tpl || [];
  el.innerHTML = `<div class="card"><div class="row"><h3 class="grow" style="margin:0">Policies</h3><button class="btn pri sm" id="np">+ Policy</button></div><div class="mut" style="margin:6px 0">The first matching policy (lowest priority number) decides redundancy profile and encryption.</div><table><tr><th>Prio</th><th>Name</th><th>Match</th><th>Profile</th><th>Encrypt</th><th>Template</th><th></th></tr>${pol.map(p => `<tr><td>${p.priority}</td><td>${esc(p.name)}</td><td class="mut">${['project', 'doctype', 'ext', 'tag', 'endpoint'].filter(k => p[k]).map(k => k + '=' + esc(p[k])).join(' ') || 'everything'}</td><td>${esc(p.profile)}</td><td>${p.encrypt ? ic('lock', 14) : ''}</td><td>${esc(p.template)}</td><td><button class="btn sm" data-d="${p.id}">Delete</button></td></tr>`).join('')}</table></div><div class="card" style="margin-top:16px"><h3>Folder templates</h3>${tpl.map(t => `<div><b>${esc(t.name)}</b> <span class="mono mut">${esc(t.pattern)}</span></div>`).join('')}</div>`;
  $('#np', el).onclick = () => modal(`<h2 style="margin-top:0">New policy</h2>${['name', 'project', 'doctype', 'ext', 'tag', 'endpoint'].map(k => `<label>${k}</label><input id="f_${k}" style="width:100%">`).join('')}<label>Priority</label><input id="f_priority" type="number" value="100"><label>Profile</label><select id="f_profile"><option>P1</option><option>P2</option></select><label>Template</label><select id="f_template">${tpl.map(t => `<option>${esc(t.name)}</option>`).join('')}</select><label><input type="checkbox" id="f_encrypt"> Encrypt (AES-256-GCM)</label><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Save</button></div>`, m => $('#go', m).onclick = guard(async () => { const b = { enabled: true, priority: +$('#f_priority', m).value, profile: $('#f_profile', m).value, template: $('#f_template', m).value, encrypt: $('#f_encrypt', m).checked }; ['name', 'project', 'doctype', 'ext', 'tag', 'endpoint'].forEach(k => b[k] = $('#f_' + k, m).value); await POST('/policies', b); m.remove(); draw() }));
  el.querySelectorAll('[data-d]').forEach(b => b.onclick = guard(async () => { await DEL('/policies/' + b.dataset.d); draw() }));
};
PAGE.ingest = async el => {
  const g = await GET('/ingest');
  el.innerHTML = `<div class="card"><h3>Endpoints</h3><table><tr><th>Name</th><th>Port</th><th>Project</th><th>Enabled</th></tr>${(g.endpoints || []).map(e => `<tr><td>${esc(e.name)}</td><td>${e.port}</td><td>${esc(e.project)}</td><td>${e.enabled ? ic('check', 14) : '-'}</td></tr>`).join('')}</table><div class="mut" style="margin-top:8px">Hot folder and SFTP endpoints are set in /etc/hexarch/config.json. Web and API uploads need no endpoint.</div></div>
  <div class="card" style="margin-top:16px"><div class="row"><h3 class="grow" style="margin:0">Credentials</h3><button class="btn pri sm" id="nc">+ Credential</button></div><table><tr><th>Endpoint</th><th>User</th><th>Project</th><th></th></tr>${(g.credentials || []).map(c => `<tr><td>${esc(c.endpoint)}</td><td>${esc(c.username)}</td><td>${esc(c.project)}</td><td><button class="btn sm" data-e="${esc(c.endpoint)}" data-u="${esc(c.username)}">Delete</button></td></tr>`).join('')}</table></div>`;
  $('#nc', el).onclick = () => modal(`<h2 style="margin-top:0">New ingest credential</h2><label>Endpoint</label><select id="e">${(g.endpoints || []).map(e => `<option>${esc(e.name)}</option>`).join('')}</select><label>User name</label><input id="u" style="width:100%"><label>Password (8+)</label><input id="p" type="password" style="width:100%"><label>Project</label><input id="pr" style="width:100%"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Save</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/ingest/credentials', { endpoint: $('#e', m).value, username: $('#u', m).value, password: $('#p', m).value, project: $('#pr', m).value }); m.remove(); draw() }));
  el.querySelectorAll('[data-e]').forEach(b => b.onclick = guard(async () => { await DEL('/ingest/credentials?endpoint=' + encodeURIComponent(b.dataset.e) + '&username=' + encodeURIComponent(b.dataset.u)); draw() }));
};
const PERM_LABEL = {};
async function userMgr(box) {
  const [us, roles] = await Promise.all([GET('/users').then(x => x || []), GET('/roles').then(x => x || [])]);
  const opts = sel => roles.map(r => `<option ${r.name === sel ? 'selected' : ''}>${esc(r.name)}</option>`).join('');
  const st = u => u.disabled ? '<span class="pill CRITICAL">disabled</span>' : u.locked_until * 1000 > Date.now() ? '<span class="pill WARNING">locked</span>' : '<span class="pill OK">active</span>';
  box.innerHTML = `<div class="row" style="margin-bottom:12px"><h3 style="margin:0;flex:1">Users <span class="mut">${us.length}</span></h3><button class="btn pri" id="nu">+ New user</button></div>
  <div class="card"><table><tr><th>User</th><th>Role</th><th>E-mail</th><th>Last sign-in</th><th>Status</th><th></th></tr>${us.map(u => `<tr><td><b>${esc(u.name)}</b><div class="mut">${esc(u.full_name)}</div></td><td><span class="pill INFO">${esc(u.role)}</span></td><td class="mut">${esc(u.email || '-')}</td><td class="mut">${ago(u.last_login)}</td><td>${st(u)}${u.must_change ? ' <span class="mut">must change password</span>' : ''}</td><td class="row" style="flex-wrap:wrap"><button class="btn sm" data-e="${u.id}">Edit</button><button class="btn sm" data-g="${u.id}">Projects</button><button class="btn sm" data-h="${u.id}" data-n="${esc(u.name)}">Sessions</button></td></tr>`).join('')}</table></div>`;
  const byId = id => us.find(u => String(u.id) === String(id));
  $('#nu', box).onclick = () => modal(`<h2 style="margin-top:0">New user</h2><label>User name</label><input id="n" style="width:100%"><label>Full name</label><input id="fn" style="width:100%"><label>E-mail</label><input id="em" style="width:100%"><label>Role</label><select id="r">${opts('standard')}</select><label>Temporary password</label><input id="p" type="password" style="width:100%"><div class="mut" style="margin-top:6px">The user must choose a new password at first sign-in.</div><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Create user</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/users', { name: $('#n', m).value, full_name: $('#fn', m).value, email: $('#em', m).value, role: $('#r', m).value, password: $('#p', m).value }); m.remove(); toast('User created'); draw() }));
  box.querySelectorAll('[data-e]').forEach(b => b.onclick = () => { const u = byId(b.dataset.e); modal(`<h2 style="margin-top:0">Edit ${esc(u.name)}</h2><label>Full name</label><input id="fn" value="${esc(u.full_name)}" style="width:100%"><label>E-mail</label><input id="em" value="${esc(u.email)}" style="width:100%"><label>Role</label><select id="r">${opts(u.role)}</select><div class="row" style="margin-top:14px;flex-wrap:wrap"><button class="btn pri" id="go">Save</button><button class="btn" id="dis">${u.disabled ? 'Enable account' : 'Disable account'}</button><button class="btn" id="pw">Reset password</button><button class="btn" id="un">Unlock</button><button class="btn" id="fl">Force sign-out</button><button class="btn bad" id="del">Delete user</button></div>`, m => {
    $('#go', m).onclick = guard(async () => { await PUT('/users/' + u.id, { full_name: $('#fn', m).value, email: $('#em', m).value, role: $('#r', m).value }); m.remove(); toast('Saved'); draw() });
    $('#dis', m).onclick = guard(async () => { await PUT('/users/' + u.id, { disabled: !u.disabled }); m.remove(); draw() });
    $('#pw', m).onclick = guard(async () => { const p = prompt('New temporary password:'); if (p) { await POST('/users/' + u.id + '/password', { password: p }); toast('Password reset, user must change it at next sign-in') } });
    $('#un', m).onclick = guard(async () => { await POST('/users/' + u.id + '/unlock'); toast('Unlocked'); m.remove(); draw() });
    $('#fl', m).onclick = guard(async () => { await DEL('/users/' + u.id + '/sessions'); toast('All sessions ended') });
    $('#del', m).onclick = guard(async () => { if (confirm('Delete user ' + u.name + '? Their files stay in the archive.')) { await DEL('/users/' + u.id); m.remove(); draw() } });
  }) });
  box.querySelectorAll('[data-g]').forEach(b => b.onclick = guard(async () => { const gs = (await GET('/users/' + b.dataset.g + '/grants')) || []; modal(`<h2 style="margin-top:0">Project access</h2>${gs.map(g => `<div class="row"><b>${esc(g.project)}</b> <span class="pill INFO">${esc(g.level)}</span></div>`).join('') || '<div class="mut">No grants. A user without a grant only sees the project named like their user name.</div>'}<label>Project</label><input id="pj" style="width:100%"><label>Level</label><select id="lv"><option>read</option><option>write</option><option>none</option></select><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Set</button></div>`, m => $('#go', m).onclick = guard(async () => { await PUT('/users/' + b.dataset.g + '/grants', { project: $('#pj', m).value, level: $('#lv', m).value }); m.remove(); toast('Saved') })) }));
  box.querySelectorAll('[data-h]').forEach(b => b.onclick = guard(async () => { const [ss, lg] = await Promise.all([GET('/users/' + b.dataset.h + '/sessions'), GET('/users/' + b.dataset.h + '/logins')]); modal(`<h2 style="margin-top:0">${esc(b.dataset.n)}: sign-ins</h2><h4>Active sessions</h4>${(ss || []).map(s => `<div class="row"><span class="mono">${esc(s.ip)}</span><span class="mut">started ${ago(s.created)}, last seen ${ago(s.last_seen)}</span></div>`).join('') || '<div class="mut">None.</div>'}<h4>Sign-in history</h4><table><tr><th>Time</th><th>Address</th><th>Result</th><th></th></tr>${(lg || []).slice(0, 20).map(e => `<tr><td class="mut">${new Date(e.ts * 1000).toLocaleString()}</td><td class="mono">${esc(e.ip)}</td><td><span class="pill ${e.result === 'ok' ? 'OK' : 'WARNING'}">${esc(e.result)}</span></td><td class="mut">${esc(e.detail)}</td></tr>`).join('')}</table>`) }));
}
async function roleMgr(box) {
  const [roles, perms] = await Promise.all([GET('/roles').then(x => x || []), GET('/permissions').then(x => x || [])]);
  const groups = [...new Set(perms.map(p => p.group))];
  const has = (r, k) => r.permissions.includes('*') || r.permissions.includes(k);
  box.innerHTML = `<div class="row" style="margin-bottom:12px"><h3 style="margin:0;flex:1">Roles and permissions</h3><button class="btn pri" id="nr">+ New role</button></div>
  <div class="card" style="overflow:auto"><table><tr><th>Permission</th>${roles.map(r => `<th style="text-align:center">${esc(r.name)}<div class="mut" style="font-weight:400">${r.users} user${r.users === 1 ? '' : 's'}${r.builtin ? ', built in' : ''}</div></th>`).join('')}</tr>
  ${groups.map(g => `<tr><td colspan="${roles.length + 1}" class="mut" style="text-transform:uppercase;font-size:11px;letter-spacing:.06em">${esc(g)}</td></tr>` + perms.filter(p => p.group === g).map(p => `<tr><td><span class="mono">${esc(p.key)}</span><div class="mut">${esc(p.description)}</div></td>${roles.map(r => `<td style="text-align:center">${has(r, p.key) ? '<span class="pill OK">yes</span>' : '<span class="mut">-</span>'}</td>`).join('')}</tr>`).join('')).join('')}
  <tr><td></td>${roles.map(r => `<td style="text-align:center">${r.builtin ? '' : `<button class="btn sm" data-er="${esc(r.name)}">Edit</button> <button class="btn sm bad" data-dr="${esc(r.name)}">Delete</button>`}</td>`).join('')}</tr></table></div>`;
  const editor = r => modal(`<h2 style="margin-top:0">${r ? 'Edit role ' + esc(r.name) : 'New role'}</h2><label>Name</label><input id="n" value="${r ? esc(r.name) : ''}" ${r ? 'disabled' : ''} style="width:100%"><label>Description</label><input id="d" value="${r ? esc(r.description) : ''}" style="width:100%">${groups.map(g => `<h4>${esc(g)}</h4>` + perms.filter(p => p.group === g).map(p => `<label class="row" style="gap:8px"><input type="checkbox" data-p="${p.key}" ${r && has(r, p.key) ? 'checked' : ''}><span><span class="mono">${esc(p.key)}</span><span class="mut"> ${esc(p.description)}</span></span></label>`).join('')).join('')}<div class="row" style="margin-top:14px"><button class="btn pri" id="go">Save role</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/roles', { name: $('#n', m).value, description: $('#d', m).value, permissions: [...m.querySelectorAll('[data-p]:checked')].map(x => x.dataset.p) }); m.remove(); toast('Role saved'); draw() }));
  $('#nr', box).onclick = () => editor(null);
  box.querySelectorAll('[data-er]').forEach(b => b.onclick = () => editor(roles.find(r => r.name === b.dataset.er)));
  box.querySelectorAll('[data-dr]').forEach(b => b.onclick = guard(async () => { if (confirm('Delete role ' + b.dataset.dr + '?')) { await DEL('/roles/' + b.dataset.dr); draw() } }));
}
PAGE.users = async el => {
  el.innerHTML = `<div id="um"></div><div id="rl" style="margin-top:22px"></div>
  <div class="card" style="margin-top:16px"><h3>My API tokens</h3><div id="tk"></div><button class="btn sm" id="mt">Create token</button></div>`;
  const tk = async () => { const t = (await GET('/me/tokens')) || []; $('#tk', el).innerHTML = t.map(x => `<div class="row"><span class="mono">${esc(x.name)}</span><span class="mut">${ago(x.last_used)}</span><button class="btn sm" data-x="${x.id}">Delete</button></div>`).join('') || '<span class="mut">None.</span>'; el.querySelectorAll('[data-x]').forEach(b => b.onclick = guard(async () => { await DEL('/me/tokens/' + b.dataset.x); tk() })) }; tk();
  $('#mt', el).onclick = guard(async () => { const n = prompt('Token name:'); if (!n) return; const r = await POST('/me/tokens', { name: n }); modal(`<h2 style="margin-top:0">Copy your token now</h2><div class="mono" style="word-break:break-all;padding:10px;background:var(--inp);border-radius:10px">${esc(r.token)}</div><div class="mut" style="margin-top:8px">It is shown once. Use it as: Authorization: Bearer TOKEN</div>`); tk() });
  await userMgr($('#um', el)); await roleMgr($('#rl', el));
};
/* ---------- network, time, logs ---------- */
PAGE.network = async el => {
  const [n, t] = await Promise.all([GET('/network'), GET('/time')]);
  const cur = (n.interfaces || []).find(i => (i.addresses || []).length && i.up) || (n.interfaces || [])[0] || {};
  const d = n.desired || {};
  const first = localStorage.getItem('hx-first') === '1';
  const dhcp = n.any_dhcp ? '<div class="banner WARNING" style="margin-bottom:12px">An address on this server comes from DHCP. This archive is meant for a fixed address: set one below.</div>' : '';
  const intro = first ? '<div class="banner INFO" style="margin-bottom:12px"><b>First-run setup, step 2:</b> give this server a fixed IP address. HexArch never uses DHCP.</div>' : '';
  el.innerHTML = `${intro}${dhcp}
  <div class="grid2">
  <div class="card"><h3>Static IP address</h3>
    <div class="mut" style="margin-bottom:8px">Network manager: <b>${esc(n.manager)}</b>${n.in_container ? ', running in a container: the change is saved and a host script is generated.' : ''}</div>
    <label>Interface</label><select id="if" style="width:100%">${(n.interfaces || []).map(i => `<option value="${esc(i.name)}" ${(d.interface || cur.name) === i.name ? 'selected' : ''}>${esc(i.name)}  ${esc(i.mac)}  ${(i.addresses || []).map(a => a.cidr).join(', ')}${i.up ? '' : ' (down)'}</option>`).join('')}</select>
    <label>IP address with prefix</label><input id="ad" style="width:100%" placeholder="192.168.10.20/24" value="${esc(d.address || ((cur.addresses || [])[0] || {}).cidr || '')}">
    <label>Gateway (leave empty for an isolated network)</label><input id="gw" style="width:100%" value="${esc(d.gateway || n.gateway || '')}">
    <label>DNS servers, comma separated (optional)</label><input id="dn" style="width:100%" value="${esc((d.dns || n.dns || []).join(', '))}">
    <label>MTU (optional)</label><input id="mt" style="width:100%" value="${d.mtu || ''}">
    <label>VLAN id (optional, 1-4094, when the switch port is a trunk)</label><input id="vl" style="width:100%" value="${d.vlan || ''}">
    <div class="row" style="margin-top:14px"><button class="btn" id="pv">Preview</button><button class="btn pri" id="ap">Apply</button>${first ? '<button class="btn" id="sk">Skip for now</button>' : ''}</div>
    <div class="mut" style="margin-top:10px">Apply keeps the old settings if you do not confirm within 90 seconds, so a wrong address cannot lock you out.</div>
    <div id="pvo"></div>
    ${n.pending ? `<div class="banner WARNING" style="margin-top:12px">Change to ${esc(n.pending.address)} applied. Confirm within ${n.pending_seconds_left} s or it is rolled back. <button class="btn sm" id="cf">Confirm, keep it</button></div>` : ''}
  </div>
  <div class="card"><h3>Current network</h3>
    <table><tr><th>Interface</th><th>MAC</th><th>Addresses</th><th></th></tr>${(n.interfaces || []).map(i => `<tr><td><b>${esc(i.name)}</b></td><td class="mono mut">${esc(i.mac)}</td><td class="mono">${(i.addresses || []).map(a => esc(a.cidr) + (a.dhcp_lease ? ' <span class="pill WARNING">DHCP</span>' : '')).join('<br>') || '-'}</td><td><span class="pill ${i.up ? 'OK' : 'CRITICAL'}">${i.up ? 'up' : 'down'}</span></td></tr>`).join('')}</table>
    <div class="mut" style="margin-top:10px">Gateway ${esc(n.gateway || '-')} &middot; DNS ${esc((n.dns || []).join(', ') || '-')} &middot; Host ${esc(n.hostname)}</div>
    <div class="mut" style="margin-top:10px">Several network cards: use one for the ingest and user network and one for the storage or standby link. Configure each interface here in turn. A standby server needs its own fixed address.</div>
  </div></div>
  <div class="card" style="margin-top:16px"><h3>Time</h3>
    <div class="mut" style="margin-bottom:10px">Offline network: choose where the server gets its time. ${t.synced ? '<span class="pill OK">clock ok</span>' : '<span class="pill WARNING">check clock</span>'} ${t.mode === 'ntp' ? 'Offset ' + (t.offset_s * 1000).toFixed(1) + ' ms, ' + t.servers_reachable + ' server(s) reachable.' : ''} ${t.clock_jump_detected ? '<span class="pill WARNING">clock was stepped</span>' : ''}</div>
    <div class="row" style="gap:20px;align-items:flex-start;flex-wrap:wrap"><div style="flex:1;min-width:300px">
      <label class="row" style="gap:8px"><input type="radio" name="tm" value="host" ${t.mode === 'host' ? 'checked' : ''}> <span><b>Use the host clock</b><br><span class="mut">No external time source. HexArch warns if the clock jumps.</span></span></label>
      <label class="row" style="gap:8px;margin-top:10px"><input type="radio" name="tm" value="ntp" ${t.mode === 'ntp' ? 'checked' : ''}> <span><b>Follow an NTP server on the network</b><br><span class="mut">HexArch measures the drift and alerts. chrony or w32time does the correction.</span></span></label>
      <input id="ns" style="width:100%;margin-top:6px" placeholder="10.0.0.5, 10.0.0.6" value="${esc((t.servers || []).join(', '))}"></div>
    <div style="flex:1;min-width:300px"><label class="row" style="gap:8px"><input type="checkbox" id="se" ${t.ntp_server_enabled ? 'checked' : ''}> <span><b>Run the built-in NTP server</b><br><span class="mut">Other machines on the air-gapped network can use this server as their time source (UDP 123). ${t.ntp_server_addr ? 'Listening on ' + esc(t.ntp_server_addr) + ', stratum ' + t.ntp_server_stratum + ', ' + t.ntp_requests_served + ' requests served.' : ''}</span></span></label>
    <a id="ch" class="mut" style="cursor:pointer">Show chrony configuration</a></div></div>
    <div class="row" style="margin-top:14px"><button class="btn pri" id="st">Save time settings</button></div></div>`;
  const body = () => ({ interface: $('#if', el).value, address: $('#ad', el).value.trim(), gateway: $('#gw', el).value.trim(), dns: $('#dn', el).value.split(',').map(x => x.trim()).filter(Boolean), mtu: +$('#mt', el).value || 0, vlan: +$('#vl', el).value || 0 });
  $('#pv', el).onclick = guard(async () => { const r = await POST('/network/validate', body()); $('#pvo', el).innerHTML = '<pre class="mono" style="white-space:pre-wrap;margin-top:12px">' + esc(Object.entries(r.files || {}).map(([k, v]) => '# ' + k + '\n' + v).join('\n') + (r.commands || []).join('\n') + (n.in_container ? '\n' + r.container_script : '')) + '</pre>' });
  $('#ap', el).onclick = guard(async () => { if (!confirm('Apply this static address? If you cannot reach the server on the new address you have 90 seconds before it rolls back.')) return; const r = await POST('/network/apply', body()); localStorage.removeItem('hx-first'); if (r.host_script) { modal('<h2 style="margin-top:0">Run this on the Docker host</h2><pre class="mono" style="white-space:pre-wrap">' + esc(r.host_script) + '</pre>') } else toast('Applied. Confirm the change from the new address.'); draw() });
  const cf = $('#cf', el); if (cf) cf.onclick = guard(async () => { await POST('/network/confirm'); toast('Network settings kept'); draw() });
  const sk = $('#sk', el); if (sk) sk.onclick = () => { localStorage.removeItem('hx-first'); S.page = 'dashboard'; render() };
  $('#st', el).onclick = guard(async () => { await PUT('/time', { mode: el.querySelector('[name=tm]:checked').value, servers: $('#ns', el).value.split(',').map(x => x.trim()).filter(Boolean), ntp_server_enabled: $('#se', el).checked }); toast('Time settings saved'); draw() });
  $('#ch', el).onclick = guard(async () => { const r = await fetch('/api/v1/time/chrony', { headers: { 'X-HexArch': '1' }, credentials: 'same-origin' }); modal('<h2 style="margin-top:0">chrony.conf</h2><pre class="mono">' + esc(await r.text()) + '</pre>') });
};

PAGE.logs = async el => {
  const lv = S.logLevel || '', q = S.logQ || '';
  const [rows, hist, host] = await Promise.all([GET('/logs', { q, level: lv, limit: 300 }), GET('/logs/histogram', { hours: 24, bucket_minutes: 60 }), GET('/host')]);
  const mx = Math.max(1, ...(hist || []).map(b => b.info + b.warning + b.critical));
  const bars = (hist || []).map((b, i) => { const w = 100 / hist.length, h1 = b.info / mx * 80, h2 = b.warning / mx * 80, h3 = b.critical / mx * 80; return `<g><title>${new Date(b.ts * 1000).toLocaleTimeString()}: ${b.info} info, ${b.warning} warning, ${b.critical} critical</title><rect x="${i * w + .3}%" width="${w - .6}%" y="${80 - h1 - h2 - h3}" height="${h3}" fill="var(--bad,#e5484d)"/><rect x="${i * w + .3}%" width="${w - .6}%" y="${80 - h1 - h2}" height="${h2}" fill="#e5a50a"/><rect x="${i * w + .3}%" width="${w - .6}%" y="${80 - h1}" height="${h1}" fill="var(--pri)"/></g>` }).join('');
  const temps = Object.entries(host.temps_c || {}).map(([k, v]) => `<span class="pill ${v > 75 ? 'WARNING' : 'OK'}">${esc(k)} ${v.toFixed(0)} C</span>`).join(' ') || '<span class="mut">no sensors exposed by this machine</span>';
  el.innerHTML = `<div class="grid2"><div class="card"><h3>Log lines, last 24 hours</h3><svg viewBox="0 0 100 80" preserveAspectRatio="none" width="100%" height="120" style="display:block">${bars}</svg><div class="mut" style="margin-top:6px"><span style="color:var(--pri)">info</span> &middot; <span style="color:#e5a50a">warning</span> &middot; <span style="color:#e5484d">critical</span></div></div>
  <div class="card"><h3>Server</h3><div class="row" style="gap:24px;flex-wrap:wrap"><div><div class="mut">Load</div><b>${host.load1.toFixed(2)}</b> <span class="mut">of ${host.cpus} CPUs</span></div><div><div class="mut">Memory free</div><b>${host.mem_available_mb} MB</b> <span class="mut">of ${host.mem_total_mb}</span></div><div><div class="mut">Uptime</div><b>${Math.floor(host.uptime_s / 3600)} h</b></div></div><div style="margin-top:10px">${temps}</div><div class="mut" style="margin-top:10px">Prometheus: scrape <span class="mono">/api/v1/metrics</span> with an API token. Ready-made Prometheus and Grafana containers are in container/monitoring.</div></div></div>
  <div class="card" style="margin-top:16px"><div class="row" style="margin-bottom:10px"><input id="q" placeholder="Search the log" value="${esc(q)}" style="flex:1"><select id="lv"><option value="">all levels</option><option ${lv === 'WARNING' ? 'selected' : ''} value="WARNING">warning and above</option><option ${lv === 'CRITICAL' ? 'selected' : ''} value="CRITICAL">critical only</option></select><button class="btn" id="go">Search</button><button class="btn" id="ex">Download</button></div>
  <table><tr><th style="width:170px">Time</th><th style="width:90px">Level</th><th>Message</th></tr>${(rows || []).map(r => `<tr><td class="mut">${new Date(r.ts * 1000).toLocaleString()}</td><td><span class="pill ${r.level === 'INFO' ? 'INFO' : r.level}">${r.level.toLowerCase()}</span></td><td class="mono" style="white-space:pre-wrap">${esc(r.message)}</td></tr>`).join('') || '<tr><td colspan=3 class="mut">No matching log lines.</td></tr>'}</table></div>`;
  $('#go', el).onclick = () => { S.logQ = $('#q', el).value; S.logLevel = $('#lv', el).value; draw() };
  $('#q', el).onkeydown = e => { if (e.key === 'Enter') $('#go', el).click() };
  $('#ex', el).onclick = () => { const t = (rows || []).map(r => new Date(r.ts * 1000).toISOString() + ' ' + r.level + ' ' + r.message).join('\n'); const a = document.createElement('a'); a.href = URL.createObjectURL(new Blob([t], { type: 'text/plain' })); a.download = 'hexarch-log.txt'; a.click() };
};
PAGE.integrations = async el => {
  const [tok, hooks, bk, se] = await Promise.all([GET('/me/tokens'), GET('/webhooks').catch(() => null), GET('/backup').catch(() => null), GET('/search/engine')]);
  const sc = { read: 'read only', write: 'read and write', full: 'full' };
  const eng = `<div class="card"><h3>Search engine</h3><div class="kpi">${se.active === 'opensearch' ? 'OpenSearch' : 'Built-in'}<small>${se.opensearch_configured ? (se.opensearch_healthy ? 'OpenSearch is healthy' : 'OpenSearch is not answering: using the built-in engine') : 'OpenSearch is not configured: using the built-in engine'}</small></div><div class="mut">Indexed since start ${se.indexed_since_start}${se.last_error ? ' · last error: ' + esc(se.last_error) : ''}${se.reindex.running ? ` · reindexing ${se.reindex.done} of ${se.reindex.total}` : ''}</div><div class="row" style="margin-top:12px"><button class="btn" id="ri" ${se.opensearch_healthy ? '' : 'disabled'}>Reindex from catalog</button></div></div>`;
  const keys = `<div class="card"><div class="row"><h3 class="grow" style="margin:0">API keys</h3><button class="btn pri sm" id="nk">New key</button></div><table><tr><th>Name</th><th>Access</th><th>Projects</th><th>Expires</th><th>Last used</th><th></th></tr>${(tok || []).map(t => `<tr><td>${esc(t.name)}</td><td>${sc[t.scope] || t.scope}</td><td class="mut">${esc(t.projects || 'all')}</td><td class="mut">${t.expires ? fmtT(t.expires) : 'never'}</td><td class="mut">${t.last_used ? fmtT(t.last_used) : 'never'}</td><td><button class="btn sm bad" data-dk="${t.id}">Delete</button></td></tr>`).join('') || '<tr><td colspan=6 class="mut">No keys yet.</td></tr>'}</table><div class="mut" style="margin-top:8px">Use as <span class="mono">Authorization: Bearer hxa_...</span>. A key is shown once when created.</div></div>`;
  const wh = hooks ? `<div class="card"><div class="row"><h3 class="grow" style="margin:0">Webhooks</h3><button class="btn pri sm" id="nw">New webhook</button></div><table><tr><th>Name</th><th>URL</th><th>Events</th><th>Last result</th><th></th></tr>${hooks.map(w => `<tr><td>${esc(w.name)}</td><td class="mono">${esc(w.url)}</td><td class="mut">${esc(w.events)}</td><td class="mut">${w.last_at ? fmtT(w.last_at) + ' · ' + esc(w.last_status) : 'never'}${w.failures ? ' · ' + w.failures + ' failures' : ''}</td><td><button class="btn sm" data-tw="${w.id}">Test</button> <button class="btn sm bad" data-dw="${w.id}">Delete</button></td></tr>`).join('') || '<tr><td colspan=5 class="mut">No webhooks.</td></tr>'}</table><div class="mut" style="margin-top:8px">Events are signed JSON (header X-HexArch-Signature, HMAC-SHA256).</div></div>` : '';
  const bkc = bk ? `<div class="card"><h3>Backup to external drive</h3><div class="mut">Target folder (setting <span class="mono">backup_target</span>): <b>${esc(bk.target || 'not set')}</b></div>${bk.finished ? `<div style="margin:8px 0">Last run ${fmtT(bk.finished)}: <span class="pill ${bk.last_result === 'ok' ? 'OK' : 'WARNING'}">${esc(bk.last_result)}</span> · copied ${bk.copied}, skipped ${bk.skipped}, failed ${bk.failed}${bk.last_error ? '<div class="mut">' + esc(bk.last_error) + '</div>' : ''}</div>` : '<div class="mut" style="margin:8px 0">No backup run yet.</div>'}${bk.running ? `<div class="banner WARNING">Running: ${bk.copied + bk.skipped + bk.failed} of ${bk.total}</div>` : ''}<div class="row"><button class="btn pri" id="br" ${bk.target ? '' : 'disabled'}>Back up now</button><button class="btn" id="bv" ${bk.target ? '' : 'disabled'}>Verify backup</button></div></div>` : '';
  const rep = `<div class="card"><h3>Reports</h3><div class="row"><a class="btn" href="/api/v1/reports/audit" download>Audit log (CSV)</a><a class="btn" href="/api/v1/reports/compliance?format=html" target="_blank">Compliance report</a><a class="btn" href="/api/v1/reports/compliance" target="_blank">Compliance (JSON)</a><a class="btn" href="/api/v1/diagnostics" download>Support bundle</a></div></div>`;
  el.innerHTML = `<div class="grid2">${eng}${rep}</div><div style="margin-top:16px">${keys}</div><div style="margin-top:16px">${wh}</div><div style="margin-top:16px">${bkc}</div>`;
  GET('/proxies/status').then(p => { const d = document.createElement('div'); d.className = 'card'; d.style.marginTop = '16px'; d.innerHTML = `<div class="row"><h3 class="grow" style="margin:0">Previews and file formats</h3><button class="btn sm" id="pf">Supported formats</button><button class="btn sm" id="pb">Build missing previews</button></div><div class="mut" style="margin-top:8px">Video and audio files get a small preview copy (ffmpeg) so people can play them in the browser before downloading. ${p.ffmpeg ? 'ffmpeg: <span class="mono">' + esc(p.ffmpeg) + '</span>' : '<b>ffmpeg is not installed on this server</b>, so previews are off. The original is still played when the browser supports it.'}<br>Done ${p.done} · working ${p.working} · queued ${p.queued} · missing ${p.missing} · failed ${p.failed}${p.last_error ? ' · last error: ' + esc(p.last_error) : ''}<br>Any file type is accepted and stored. Unknown types are kept as "Other".</div>`; el.append(d); $('#pb', d).onclick = guard(async () => { const r = await POST('/proxies/backfill'); toast(r.queued + ' file(s) queued'); setTimeout(draw, 1500) }); $('#pf', d).onclick = guard(async () => { const m = await GET('/formats'); const by = {}; m.forEach(x => (by[x.class] = by[x.class] || []).push(x)); modal(`<h2 style="margin-top:0">Supported formats</h2><div class="mut">${m.length} known extensions. Any other extension is still stored, classified by its content when possible.</div><table><tr><th>Class</th><th>Count</th><th>Preview</th><th>Examples</th></tr>${Object.keys(by).sort().map(k => `<tr><td>${esc(k)}</td><td>${by[k].length}</td><td class="mut">${esc(by[k][0].preview)}</td><td class="mono" style="font-size:11px">${esc(by[k].slice(0, 8).map(x => x.ext).join(' '))}</td></tr>`).join('')}</table>`) }) });
  $('#ri', el).onclick = guard(async () => { await POST('/search/reindex'); toast('Reindex started'); setTimeout(draw, 1500) });
  $('#nk', el).onclick = () => modal(`<h2 style="margin-top:0">New API key</h2><label>Name</label><input id="n" style="width:100%"><label>Access</label><select id="s"><option value="read">Read only</option><option value="write">Read and write files</option><option value="full">Full (same as my account)</option></select><label>Projects (comma list, empty = all)</label><input id="p" style="width:100%"><label>Expires after days (0 = never)</label><input id="d" type="number" value="0" style="width:100px"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Create</button></div>`, m => $('#go', m).onclick = guard(async () => { const r = await POST('/me/tokens', { name: $('#n', m).value, scope: $('#s', m).value, projects: $('#p', m).value, expires_days: +$('#d', m).value }); m.remove(); modal(`<h2 style="margin-top:0">Copy your key now</h2><div class="mut">It is not shown again.</div><div class="mono" style="word-break:break-all;margin:10px 0;padding:8px;background:var(--inp);border-radius:8px">${esc(r.token)}</div>`, mm => mm.onclick = e => { if (e.target === mm) { mm.remove(); draw() } }) }));
  el.querySelectorAll('[data-dk]').forEach(b => b.onclick = guard(async () => { if (confirm('Delete this key? Scripts using it stop working.')) { await DEL('/me/tokens/' + b.dataset.dk); draw() } }));
  if ($('#nw', el)) $('#nw', el).onclick = () => modal(`<h2 style="margin-top:0">New webhook</h2><label>Name</label><input id="n" style="width:100%"><label>URL (http or https)</label><input id="u" style="width:100%"><label>Events (alert, file.stored, job.done, job.failed, or *)</label><input id="e" value="*" style="width:100%"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Create</button></div>`, m => $('#go', m).onclick = guard(async () => { const r = await POST('/webhooks', { name: $('#n', m).value, url: $('#u', m).value, events: $('#e', m).value }); m.remove(); modal(`<h2 style="margin-top:0">Signing secret</h2><div class="mut">Shown once. Use it to check X-HexArch-Signature.</div><div class="mono" style="word-break:break-all;margin:10px 0;padding:8px;background:var(--inp);border-radius:8px">${esc(r.secret)}</div>`, mm => mm.onclick = e => { if (e.target === mm) { mm.remove(); draw() } }) }));
  el.querySelectorAll('[data-tw]').forEach(b => b.onclick = guard(async () => { const r = await POST('/webhooks/' + b.dataset.tw + '/test'); toast('Test: ' + r.result, r.result === 'ok' ? 'ok' : 'err'); draw() }));
  el.querySelectorAll('[data-dw]').forEach(b => b.onclick = guard(async () => { if (confirm('Delete this webhook?')) { await DEL('/webhooks/' + b.dataset.dw); draw() } }));
  if ($('#br', el)) { $('#br', el).onclick = guard(async () => { await POST('/backup/run'); toast('Backup started'); setTimeout(draw, 1500) }); $('#bv', el).onclick = guard(async () => { const r = await POST('/backup/verify'); toast(`Checked ${r.checked}, ${r.bad} bad${r.first_problem ? ': ' + r.first_problem : ''}`, r.bad ? 'err' : 'ok') }) }
};
PAGE.audit = async el => {
  const [a, v] = await Promise.all([GET('/audit', { limit: 200 }), GET('/audit/verify')]); a.records = a.records || [];
  el.innerHTML = `<div class="banner ${v.intact ? 'OK' : 'CRITICAL'}">${v.intact ? `Audit chain intact · ${v.records} records` : 'Audit chain BROKEN at record ' + v.broken_at}</div><div class="card"><table><tr><th>#</th><th>Time</th><th>User</th><th>Action</th><th>Object</th><th>Result</th><th>Detail</th></tr>${a.records.map(r => `<tr><td>${r.id}</td><td class="mut">${fmtT(r.ts)}</td><td>${esc(r.user)}</td><td>${esc(r.action)}</td><td class="mono">${esc(r.object)}</td><td>${esc(r.result)}</td><td class="mut">${esc(r.detail)}</td></tr>`).join('')}</table></div>`;
};
PAGE.ha = async el => {
  const h = await GET('/ha');
  const vip = await GET('/ha/vip').catch(() => null);
  const repl = await GET('/ha/replication').catch(() => null);
  const standby = h.mode === 'standby';
  const vipAddr = vip && vip.configured ? vip.cidr.split('/')[0] : '';
  const vipCard = `<div class="card"><h3>Application address (floating)</h3>${vip && vip.configured ? `<div class="kpi" style="font-size:20px"><a href="https://${esc(vipAddr)}" target="_blank">https://${esc(vipAddr)}</a><small>${vip.held_by_this_node ? 'held by this node' : 'held by the active node'}</small></div><div class="mut">${esc(vip.cidr)} on ${esc(vip.iface)} · ${esc(vip.message || 'moves automatically on takeover')}. Everyone uses this one address for the app.</div>` : `<div class="mut">One floating address for the application, always answered by the active server. The install scripts set it up; to set or change it here:</div><div class="row" style="margin-top:10px;gap:8px"><input id="vipc" placeholder="192.168.10.50/24" style="width:180px"><input id="vipi" placeholder="interface, e.g. eth0" style="width:160px"><button class="btn" id="vips">Save</button></div>`}</div>`;
  const replCard = repl && repl.pg ? `<div class="card"><h3>Catalog replication</h3>${repl.replica ? `<div class="kpi" style="font-size:18px">${repl.receiver_up ? '&#10003; receiving' : '&#10007; not receiving'}<small>from ${esc(repl.sender_host || 'the active server')}</small></div><div class="mut">Replay lag ${repl.replay_lag_seconds || 0}s. The standby catalog is read-only and becomes writable at takeover.</div>` : repl.peers && repl.peers.length ? `<table><tr><th>Peer</th><th>State</th><th>Behind by</th></tr>${repl.peers.map(p => `<tr><td class="mono">${esc(p.client_addr)}</td><td>${esc(p.state)} (${esc(p.sync_state)})</td><td>${p.lag_bytes} bytes</td></tr>`).join('')}</table>` : '<div class="mut">No standby is streaming yet. Add the second server below.</div>'}</div>` : '';
  const pairCard = `<div class="card" id="pairc"><h3>Add a second server</h3><div class="mut" style="line-height:1.7">1. On the second server run <span class="mono">sudo bash install-server2.sh</span> (one command; it installs Docker, copies this catalog and starts the standby).<br>2. Enter its IP here. HexArch checks the containers, the version and the replication over an authenticated channel.</div><div class="row" style="margin-top:10px;gap:8px"><input id="pip" placeholder="second server IP" style="width:180px"><button class="btn pri" id="pgo">Check second server</button></div><div id="pout" style="margin-top:10px"></div></div>`;
  const failCard = standby ? `<div class="card"><h3>Take over</h3><div class="mut">This node is the standby. Take over when the active server is off or fenced; the catalog is promoted and the floating address moves here.</div><div class="row" style="margin-top:12px"><button class="btn bad" id="to">Take over…</button></div></div>` : `<div class="card"><h3>Planned switchover and failback</h3><div class="mut">Release stops writes on this node; the peer takes over. Failback is one click: this node releases and the peer takes over (use after the peer has rejoined and is in sync).</div>${h.foreign_disks && h.foreign_disks.length ? `<div class="banner WARNING" style="margin-top:10px">${h.foreign_disks.length} disk(s) from another server are visible.</div>` : ''}<div class="row" style="margin-top:12px;gap:8px;flex-wrap:wrap"><button class="btn" id="bk">Snapshot catalog now</button><button class="btn" id="rl">Release (planned switchover)</button><button class="btn pri" id="fb">Fail back to the other server…</button><button class="btn bad" id="to">Take over…</button></div></div>`;
  el.innerHTML = `<div class="grid g2"><div class="card"><h3>This node</h3><div class="kpi">${esc(h.node)}<small>${esc(h.mode)}</small></div><div class="mut">Epoch ${h.epoch} · configured role ${esc(h.configured_role)}<br>Last catalog snapshot ${fmtT(h.last_catalog_backup)}<br>${h.writes_frozen ? '<b style="color:var(--crit)">Writes frozen: ' + esc(h.writes_frozen) + '</b>' : 'Writes allowed'}${standby && h.message ? '<br>' + esc(h.message) : ''}</div></div>
  ${vipCard}${replCard}${pairCard}${failCard}<div class="card"><h3>Rebuild catalog</h3><div class="mut">Disaster recovery: rebuild the catalog from the manifests on the disks.</div><div class="row" style="margin-top:12px"><button class="btn" id="rc">Rebuild catalog from disks</button></div></div></div>`;
  const b = id => $(id, el);
  if (b('#vips')) b('#vips').onclick = guard(async () => { await PUT('/settings', { ha_vip_cidr: b('#vipc').value.trim(), ha_vip_iface: b('#vipi').value.trim() }); toast('Floating address saved'); draw() });
  if (b('#pgo')) b('#pgo').onclick = guard(async () => {
    const ip = b('#pip').value.trim(); if (!ip) return;
    b('#pout').innerHTML = '<div class="mut">Checking ' + esc(ip) + '…</div>';
    const r = await POST('/ha/pair-check', { peer: ip });
    const row = (ok, t) => `<div class="row" style="gap:8px;margin:4px 0"><span style="color:${ok ? 'var(--ok)' : 'var(--crit)'}">${ok ? '&#10003;' : '&#10007;'}</span><span>${t}</span></div>`;
    b('#pout').innerHTML = row(r.reachable, 'reachable and authenticated') + (r.reachable ? row(r.version_match, 'same version (' + esc(r.peer_version || '?') + ')') + row(r.peer_replica || r.peer_mode === 'standby', 'peer runs as standby (' + esc(r.peer_node || '') + ')') + row(r.streaming_to_peer || r.streaming_to_us, 'catalog replication streaming' + (r.lag_bytes ? ', behind by ' + r.lag_bytes + ' bytes' : '')) : '') + (r.problems || []).map(p => `<div class="banner WARNING" style="margin-top:6px">${esc(p)}</div>`).join('') + (r.reachable && (r.streaming_to_peer || r.streaming_to_us) && !(r.problems || []).length ? '<div class="banner OK" style="margin-top:8px">Second server is paired and replicating. Use the floating address for the app.</div>' : '');
  });
  if (b('#bk')) b('#bk').onclick = guard(async () => { const r = await POST('/ha/backup'); toast('Snapshot ' + r.snapshot) });
  if (b('#rl')) b('#rl').onclick = guard(async () => { if (confirm('Stop writing and release the disks? This server will become read-only until it takes over again.')) { await POST('/ha/release'); toast('Released. Safe to move the JBOD.'); draw() } });
  if (b('#fb')) b('#fb').onclick = () => modal(`<h2 style="margin-top:0">Fail back to the other server</h2><p>This node stops writing and releases; the other server takes over (its catalog is promoted, the floating address moves). Only continue when the other server has rejoined and its replication is in sync (see Catalog replication above).</p><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Fail back now</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/ha/switchover'); m.remove(); toast('Failed back: the other server is active now'); draw() }));
  if (b('#rc')) b('#rc').onclick = guard(async () => { if (confirm('Rebuild the catalog from manifests?')) { const r = await POST('/ha/rebuild-catalog'); toast('Catalog rebuilt: ' + r.files + ' files'); draw() } });
  if (b('#to')) b('#to').onclick = () => modal(`<h2 style="margin-top:0">Take over</h2><p>Only continue if the other server is <b>powered off</b> (or fenced). Two servers writing to the same disks would corrupt data.</p><label>Type SERVER-OFF to confirm (or RELEASED after a planned release on the other node)</label><input id="c" style="width:100%"><div class="row" style="margin-top:14px"><button class="btn bad" id="go">Take over now</button></div>`, m => $('#go', m).onclick = guard(async () => { const r = await POST('/ha/takeover', { confirm: $('#c', m).value }); m.remove(); toast(`Took over ${r.disks_adopted} disks, epoch ${r.new_epoch}`); draw() }));
};
PAGE.keys = async el => {
  const o = await GET('/keys/overview'); const k = o.status;
  const on = o.encrypt_all_new;
  const state = !k.initialized ? 'Not set up' : (k.unlocked ? 'Unlocked' : 'Locked');
  const steps = `<ol class="mut" style="margin:8px 0 0 18px;line-height:1.7"><li class="${k.initialized ? 'done' : ''}">${k.initialized ? '&#10003; ' : ''}Set a password (passphrase) or split key</li><li>${k.initialized ? '&#10003; ' : ''}Download and keep the key ring backup</li><li>${on || o.policies.length ? '&#10003; ' : ''}Choose what is encrypted: all new files, or only some projects (Policies)</li></ol>`;
  const setup = !k.initialized ? `<div class="mut">Encryption is <b>off</b> by default. Files are stored in plain form until you turn it on here. It takes three steps.</div>${steps}<div class="row" style="margin-top:14px"><button class="btn pri" id="ki">Set up encryption</button></div>` :
    `<div class="kpi">${k.unlocked ? ic('unlock', 18) : ic('lock', 18)} ${state}<small>${esc(k.mode)}${k.k ? ` · ${k.k} of ${k.shares} shares` : ''}</small></div><div class="mut">Key ${esc(k.key_id)} · created ${esc(k.created)}</div>
    <div class="row" style="margin-top:12px;gap:8px">${k.unlocked ? '<button class="btn" id="lk">Lock</button>' : '<button class="btn pri" id="ul">Unlock</button>'}${k.mode === 'passphrase' ? '<button class="btn" id="cp">Change password</button>' : ''}<button class="btn" id="bk">Download key ring backup</button></div>`;
  const scope = k.initialized ? `<div class="card" style="margin-top:16px"><h3>What gets encrypted</h3>
    <label class="row" style="gap:10px;margin:8px 0"><input type="checkbox" id="all" ${on ? 'checked' : ''} ${k.unlocked ? '' : 'disabled'}><span>Encrypt all new files</span></label>
    <div class="mut">${k.unlocked ? 'When off, only files that match a policy with Encrypt set are encrypted.' : 'Unlock the key ring to change this.'} Files already stored keep the form they have.</div>
    <div class="mut" style="margin-top:8px">Policies that encrypt: ${o.policies.length ? o.policies.map(esc).join(', ') : 'none'}. For one project only, add a policy with Encrypt on the Policies page.</div>
    <div style="margin-top:8px"><b>${o.encrypted_files}</b> of ${o.total_files} current files are encrypted.</div></div>` : '';
  const help = `<div class="card" style="margin-top:16px"><h3>Backup and recovery</h3><div class="mut" style="line-height:1.7">
    <b>Keep the password offline.</b> If it is lost, encrypted files cannot be recovered by anyone, including us.<br>
    <b>Restart:</b> the key ring is locked after every restart. Unlock it here before reading encrypted files.<br>
    <b>Backup:</b> the key ring file is also copied to every disk (_ARCHIVE/keyring.json) with a free decrypt tool, so a disk can be read on another PC with the password.<br>
    <b>Disk locks (BitLocker):</b> on a Windows host this page can turn BitLocker on, lock and unlock disks and keeps the recovery keys sealed. BitLocker is not post-quantum. The file password above protects the files themselves.</div></div>`;
  const SU = { 'aes256gcm': ['AES-256-GCM (default)', 'Fast, FIPS-approved. Quantum-resistant at 256 bits for the data itself.'], 'xchacha20': ['XChaCha20-Poly1305', 'Fast on CPUs without AES hardware. Same key handling as the default.'], 'hybrid-pqc': ['Post-quantum hybrid (X25519 + ML-KEM-768) with AES-256-GCM', 'Each file key is wrapped with both a classic and a post-quantum key exchange (FIPS 203). Safe unless both are broken. Uploads keep working while the key ring is locked.'], 'hybrid-pqc-xc': ['Post-quantum hybrid with XChaCha20-Poly1305', 'Same hybrid wrapping, XChaCha20 for the data.'] };
  const suite = k.initialized ? `<div class="card" style="margin-top:16px"><h3>Algorithm</h3><div class="mut">Used for files stored from now on. Files already stored keep theirs and stay readable. Off unless encryption is turned on above.</div>${o.suites.map(x => `<label class="row" style="gap:10px;margin:10px 0;align-items:flex-start"><input type="radio" name="su" value="${x}" ${o.suite === x ? 'checked' : ''} ${k.unlocked ? '' : 'disabled'}><span><b>${esc(SU[x][0])}</b><br><span class="mut">${esc(SU[x][1])}</span></span></label>`).join('')}<div class="mut">${o.pqc_keys ? 'Post-quantum keys exist in the key ring.' : 'Post-quantum keys are created the first time a hybrid suite is chosen.'} Reading the files outside HexArch needs the free decrypt tool on the disk (_ARCHIVE/tools) and the password.</div></div>` : '';
  el.innerHTML = `<div class="card"><h3>Encryption</h3>${setup}</div>${scope}${suite}<div id="blc"></div>${help}`;
  el.querySelectorAll('input[name=su]').forEach(i => i.onchange = guard(async () => { try { await PUT('/keys/suite', { suite: i.value }); toast('New files use ' + SU[i.value][0]); draw() } catch (x) { draw(); throw x } }));
  GET('/bitlocker/status').then(bl => {
    const st = { protected: 'Protected', unprotected: 'Not encrypted', locked: 'Locked', unknown: 'Unknown', unsupported: 'Not available' };
    $('#blc', el).innerHTML = `<div class="card" style="margin-top:16px"><h3>Disk encryption (BitLocker)</h3><div class="mut" style="margin-bottom:8px">${esc(bl.note)}</div>${bl.supported && bl.disks.length ? `<table><tr><th>Disk</th><th>Set</th><th>State</th><th>Recovery key</th><th></th></tr>${bl.disks.map(d => `<tr><td class="mono">${esc(d.disk_id)}</td><td>${esc(d.live_set || '-')}</td><td>${st[d.state] || d.state}${d.percent ? ' ' + esc(d.percent) : ''}</td><td>${d.key_escrowed ? 'Stored' : 'Not stored'}</td><td>${d.can_enable ? `<button class="btn sm" data-a="enable" data-d="${esc(d.disk_id)}">Turn on</button>` : ''}${d.can_import_key ? `<button class="btn sm" data-a="import-key" data-d="${esc(d.disk_id)}">Store key</button>` : ''}${d.can_lock ? `<button class="btn sm" data-a="lock" data-d="${esc(d.disk_id)}" data-w="${d.lock_needs_warning ? 1 : 0}">Lock</button>` : ''}${d.can_unlock ? `<button class="btn pri sm" data-a="unlock" data-d="${esc(d.disk_id)}">Unlock</button>` : ''}</td></tr>`).join('')}</table>` : ""}</div>`;
    $('#blc', el).querySelectorAll('button[data-a]').forEach(bt => bt.onclick = () => {
      const a = bt.dataset.a, d = bt.dataset.d;
      if (a === 'unlock' || a === 'import-key') return guard(async () => { await POST('/bitlocker/' + d + '/' + a); toast('Done'); draw() })();
      const word = (a === 'enable' ? 'ENABLE ' : 'LOCK ') + d;
      modal(`<h2 style="margin-top:0">${a === 'enable' ? 'Turn on BitLocker' : 'Lock disk'} ${esc(d)}</h2><div class="mut">${a === 'enable' ? 'Encrypts the whole disk. This takes time and slows the disk while it runs. The recovery password is stored here before encryption starts, so the key ring must be unlocked.' : 'Locking makes the disk unreadable until it is unlocked.'}</div>${bt.dataset.w === '1' ? '<label class="row" style="gap:10px;margin-top:10px"><input type="checkbox" id="ack"><span><b>This disk holds live data of a set.</b> Locking takes this copy offline and the set becomes degraded.</span></label>' : ''}<label>Type <b>${esc(word)}</b> to confirm</label><input id="cf" style="width:100%"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Continue</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/bitlocker/' + d + '/' + a, { confirm: $('#cf', m).value, ack_live_set: !!($('#ack', m) && $('#ack', m).checked) }); m.remove(); toast('Done'); draw() }));
    });
  }).catch(() => { });
  const b = id => $(id, el);
  if (b('#lk')) b('#lk').onclick = guard(async () => { await POST('/keys/lock'); draw() });
  if (b('#all')) b('#all').onchange = guard(async e => { try { await PUT('/keys/default', { on: e.target.checked }); toast(e.target.checked ? 'All new files will be encrypted' : 'Only policy files will be encrypted'); draw() } catch (x) { e.target.checked = !e.target.checked; throw x } });
  if (b('#bk')) b('#bk').onclick = guard(async () => { const j = await GET('/keys/backup'); const a = document.createElement('a'); a.href = URL.createObjectURL(new Blob([JSON.stringify(j, null, 2)], { type: 'application/json' })); a.download = 'hexarch-keyring.json'; a.click(); toast('Key ring backup downloaded. Store it with the password offline.') });
  if (b('#cp')) b('#cp').onclick = () => modal(`<h2 style="margin-top:0">Change password</h2><label>Current password</label><input id="c0" type="password" style="width:100%"><label>New password (10 characters or more)</label><input id="c1" type="password" style="width:100%"><label>New password again</label><input id="c2" type="password" style="width:100%"><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Change</button></div>`, m => $('#go', m).onclick = guard(async () => { if ($('#c1', m).value !== $('#c2', m).value) throw new Error('The two new passwords differ'); await POST('/keys/passphrase', { current: $('#c0', m).value, new: $('#c1', m).value }); m.remove(); toast('Password changed. Files were not touched.'); draw() }));
  if (b('#ul')) b('#ul').onclick = () => modal(`<h2 style="margin-top:0">Unlock</h2><label>Password, or one share per line</label><textarea id="s" rows="4" style="width:100%"></textarea><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Unlock</button></div>`, m => $('#go', m).onclick = guard(async () => { await POST('/keys/unlock', { secret: $('#s', m).value.split('\n').map(x => x.trim()).filter(Boolean) }); m.remove(); draw() }));
  if (b('#ki')) b('#ki').onclick = () => modal(`<h2 style="margin-top:0">Set up encryption</h2><label>Protect with</label><select id="md"><option value="passphrase">A password (passphrase)</option><option value="shamir">Split key (k of n shares)</option></select>
    <div id="pw"><label>Password (10 characters or more)</label><input id="pp" type="password" style="width:100%"><label>Password again</label><input id="p2" type="password" style="width:100%"></div>
    <div id="sh" style="display:none"><label>Shares needed (k) / total (n)</label><div class="row"><input id="k" type="number" value="2" style="width:80px"><input id="n" type="number" value="3" style="width:80px"></div></div>
    <label class="row" style="gap:10px;margin-top:12px"><input type="checkbox" id="ea" checked><span>Encrypt all new files now</span></label>
    <div class="mut" style="margin-top:8px">If the password is lost, encrypted files cannot be recovered.</div><div class="row" style="margin-top:14px"><button class="btn pri" id="go">Create</button></div>`, m => {
    $('#md', m).onchange = () => { const p = $('#md', m).value === 'passphrase'; $('#pw', m).style.display = p ? '' : 'none'; $('#sh', m).style.display = p ? 'none' : '' };
    $('#go', m).onclick = guard(async () => {
      const pass = $('#md', m).value === 'passphrase'; if (pass && $('#pp', m).value !== $('#p2', m).value) throw new Error('The two passwords differ');
      const r = await POST('/keys/init', { mode: $('#md', m).value, passphrase: $('#pp', m).value, k: +$('#k', m).value, n: +$('#n', m).value });
      if ($('#ea', m).checked) await PUT('/keys/default', { on: true });
      m.remove(); toast('Encryption is set up. Download the key ring backup next.');
      if (r.shares && r.shares.length) modal(`<h2 style="margin-top:0">Write down these shares</h2><div class="mut">Shown once. Give each to a different person.</div>${r.shares.map((s, i) => `<div class="mono" style="word-break:break-all;margin:8px 0;padding:8px;background:var(--inp);border-radius:8px">${i + 1}: ${esc(s)}</div>`).join('')}`); draw()
    })
  });
};
PAGE.settings = async el => {
  const st = await GET('/settings'); const keys = Object.keys(st).sort();
  el.innerHTML = `<div class="card"><div class="row"><h3 class="grow" style="margin:0">Settings</h3><button class="btn sm" id="tn">Send test notification</button><button class="btn sm" id="sm">Poll SMART now</button></div><form id="sf"><table>${keys.map(k => `<tr><td class="mono">${esc(k)}</td><td><input name="${esc(k)}" value="${/pass|secret/.test(k) && st[k] ? '' : esc(st[k])}" ${/pass|secret/.test(k) ? 'type="password" placeholder="(unchanged)"' : ''} style="width:100%"></td></tr>`).join('')}</table><button class="btn pri" style="margin-top:14px">Save changes</button></form></div>`;
  $('#sf', el).onsubmit = guard(async e => { e.preventDefault(); const ch = {}; new FormData(e.target).forEach((v, k) => { if (v !== st[k] && !(/pass|secret/.test(k) && v === '')) ch[k] = v }); if (!Object.keys(ch).length) return toast('Nothing changed'); await PUT('/settings', ch); toast('Saved ' + Object.keys(ch).length + ' setting(s)') });
  $('#tn', el).onclick = guard(async () => { await POST('/alerts/test'); toast('Test notification sent') });
  $('#sm', el).onclick = guard(async () => { await POST('/smart/poll'); toast('SMART polled') });
};

/* ---------- getting started, guides, help, tour ---------- */
const HELP = {
  start: ['Getting started', 'A checklist of what is needed to go live. Each line shows its live state and opens the right page.', ['Required steps are marked; optional ones can wait.', 'The list updates every time you return here.']],
  dashboard: ['Dashboard', 'Health, capacity and activity at a glance.', ['The pill at the top shows overall health. Click an alert to see what to do.', 'Capacity is usable space after copies are counted.']],
  enclosure: ['Enclosure', 'The physical bays and the disk in each one.', ['Click a disk to see its health, temperature and to flash its locate light.', 'A hot spare takes over automatically when a disk in a set fails.']],
  sets: ['Storage sets', 'A set is a group of disks that hold identical copies of every file. A disk belongs to one set.', ['1:1 keeps 2 copies, 1:2 keeps 3 copies.', 'Each disk can be pulled and read on its own. Run the readability check from this page.']],
  files: ['Files', 'Browse by project and date, open, download and tag files.', ['Deleting needs a request, a second approver and a waiting period.', 'Files stay whole inside one set.']],
  search: ['Search', 'Search names, projects, tags and descriptions. Full-text search uses OpenSearch when present and the built-in engine otherwise.', ['Use quotes for exact phrases.']],
  alerts: ['Alerts', 'Things that need attention, newest first, each with the action to take.', ['Alerts can be sent by e-mail, syslog or SNMP (Settings).']],
  jobs: ['Jobs', 'Rebuilds, verification and other background work with progress.', ['A rebuild after a disk swap starts by itself.']],
  policies: ['Policies', 'Rules for naming, classification, retention and encryption scope.', ['Changes apply to new files.']],
  ingest: ['Ingest', 'Hot folder, SFTP and FTPS endpoints that bring data in automatically.', ['Create a credential per instrument or source.']],
  users: ['Users', 'Accounts, roles and API keys.', ['Administrator manages everything. Standard users upload and read. Auditors read and see logs.', 'New users must change their password at first sign-in.']],
  network: ['Network and time', 'A fixed IP address (never DHCP), DNS, and the time source.', ['Applying an address has a 90 second automatic rollback if you lose contact.', 'Without internet, one server can act as the time reference for the others.']],
  logs: ['Logs and metrics', 'Audit trail, system log and Prometheus metrics.', ['The audit log is tamper-evident: use `hexarch verify-audit`.']],
  integrations: ['Integrations', 'E-mail, syslog, SNMP, OpenSearch and the API.', ['The API reference is at /api/docs.']],
  deletions: ['Deletions', 'Requests waiting for approval and the trash.', ['Nothing is removed from disk until it is approved and the waiting period has passed.']],
  audit: ['Audit', 'Who did what and when.', ['Entries cannot be edited. A chain check detects removal.']],
  ha: ['High availability', 'Active and standby state, the shared service address and takeover.', ['Take over only after the other server is off, or when a fence command is set.']],
  keys: ['Encryption', 'Optional file encryption. Off by default.', ['Back up the key file and keep the password safe: without them encrypted files cannot be read.']],
  settings: ['Settings', 'All system settings.', ['Unknown keys are rejected.']],
  guides: ['Guides', 'Short guides per role and a tour of the features.', []]
};
function helpPanel(pg) {
  const h = HELP[pg] || [pg, '', []];
  modal(`<h2 style="margin-top:0">${esc(h[0])}</h2><p>${esc(h[1])}</p>${h[2].length ? '<ul>' + h[2].map(x => `<li>${esc(x)}</li>`).join('') + '</ul>' : ''}<div class="row" style="margin-top:14px"><button class="btn" id="g1">Open guides</button><button class="btn ghost" id="g2">Feature tour</button><a href="/api/docs" target="_blank" style="margin-left:auto">API reference</a></div>`, m => { $('#g1', m).onclick = () => { m.remove(); S.page = 'guides'; location.hash = 'guides'; render() }; $('#g2', m).onclick = () => { m.remove(); tour() } });
}
const TOUR = [
  ['Welcome to HexArch', 'Long-term storage for research and instrument data. Every file is kept as identical copies on separate disks, checked by checksum, and readable without HexArch.'],
  ['Disks and sets', 'Add disks, group them into a set, and every file is written to all of them. A failed disk is replaced and rebuilt without stopping uploads. Pull any one disk and read it on a Windows PC.'],
  ['Ingest', 'Drop files in the hot folder, or push by SFTP, FTPS or the web page. Names and dates are kept. Duplicates are flagged.'],
  ['Find and open', 'Browse by project and date or search by name, tag and text. Open common formats in the browser viewer.'],
  ['Safe deletion', 'Deleting is a request with a second approver and a waiting period. Nothing disappears by accident.'],
  ['Protection and recovery', 'Optional encryption, a standby server with a shared address, signed offline upgrades with rollback, and a catalog that can be rebuilt from the disks.'],
  ['Where to look when something is wrong', 'The pill at the top turns amber or red. Open Alerts: each one says what to do. The Help button on every page explains that page.']
];
function tour(i = 0) {
  document.querySelectorAll('.modal.tour').forEach(x => x.remove());
  const t = TOUR[i];
  const m = modal(`<div class="mut" style="font-size:12px">${i + 1} of ${TOUR.length}</div><h2 style="margin:6px 0 8px">${esc(t[0])}</h2><p style="font-size:14px;line-height:1.6">${esc(t[1])}</p><div class="row" style="margin-top:18px"><button class="btn ghost" id="tk">Skip tour</button><span style="flex:1"></span>${i ? '<button class="btn" id="tb">Back</button>' : ''}<button class="btn pri" id="tn">${i < TOUR.length - 1 ? 'Next' : 'Finish'}</button></div>`, m => {
    m.classList.add('tour');
    $('#tk', m).onclick = () => m.remove();
    if (i) $('#tb', m).onclick = () => tour(i - 1);
    $('#tn', m).onclick = () => i < TOUR.length - 1 ? tour(i + 1) : m.remove();
  });
}
PAGE.start = async el => {
  const tryG = async p => { try { return await GET(p) } catch (e) { return null } };
  const [me, net, tm, keys, set] = await Promise.all([tryG('/me'), tryG('/network'), tryG('/time'), tryG('/keys'), tryG('/settings')]);
  const s = S.sum, isAdmin = !!net;
  if (localStorage.getItem('hx-tour') === '1' && isAdmin) { localStorage.removeItem('hx-tour'); setTimeout(() => wizard(0), 50); return }
  if (!isAdmin) { el.innerHTML = `<div class="card"><h3>Welcome</h3><p>Setup is done by an administrator. Open Guides for what you can do with your role.</p><button class="btn pri" id="gg">Open guides</button></div>`; $('#gg', el).onclick = () => { S.page = 'guides'; render() }; return }
  const steps = [
    ['Administrator account', 'The first administrator exists. There is no default password.', true, true, null, ''],
    ['Fixed IP address', net && (net.desired || {}).address ? 'Saved: ' + net.desired.address : 'No static address is saved yet. HexArch does not use DHCP.', !!(net && (net.desired || {}).address), true, 'network', 'Set address'],
    ['Time source', tm && tm.mode === 'ntp' ? 'Synchronised from ' + (tm.servers || []).join(', ') : 'Using the server clock. Set an NTP server, or make one server the reference.', !!(tm && (tm.mode === 'ntp' || tm.server_enabled)), true, 'network', 'Set time'],
    ['Catalog database', me && me.database === 'postgresql' ? 'PostgreSQL (the standard catalog).' : 'This install uses SQLite, which is meant for tiny installs only. Recommended: move to PostgreSQL with "hexarch migrate-db" (see docs/OPERATIONS.md).', !!(me && me.database === 'postgresql'), true, null, ''],
    ['Disks', s.disks.length ? s.disks.length + ' disk(s) added.' : 'Scan for disks and add them. Each is prepared with its own identity.', s.disks.length > 0, true, 'sets', 'Add disks'],
    ['First storage set', s.sets.length ? s.sets.length + ' set(s).' : 'Group disks into a set: 2 disks for 1:1, 3 disks for 1:2.', s.sets.length > 0, true, 'sets', 'Create set'],
    ['First file', s.files ? s.files.toLocaleString() + ' file(s) stored.' : 'Upload one file to prove the chain end to end.', s.files > 0, true, 'files', 'Upload'],
    ['Encryption', keys && keys.initialized ? 'Turned on.' : 'Off by default. Turn it on only if you need it, and keep the key backup safe.', !!(keys && keys.initialized), false, 'keys', 'Open'],
    ['Alert delivery', set && set.smtp_host ? 'E-mail is set up.' : 'Send alerts by e-mail, syslog or SNMP so nobody has to watch the page.', !!(set && set.smtp_host), false, 'settings', 'Open settings']
  ];
  const req = steps.filter(x => x[3]), done = req.filter(x => x[2]).length;
  el.innerHTML = `<div class="card" style="margin-bottom:16px"><div class="row"><div style="flex:1"><h3>Setup progress</h3><div class="kpi">${done} of ${req.length}<small>required steps done</small></div></div><div><button class="btn pri" id="wz">Resume setup wizard</button> <button class="btn" id="tr">Feature tour</button> <button class="btn ghost" id="gd">Guides</button></div></div><div class="bar" style="margin-top:10px"><i style="width:${done / req.length * 100}%"></i></div></div>
  <div class="card">${steps.map((x, i) => `<div class="row" style="padding:10px 0;${i ? 'border-top:1px solid var(--card-b)' : ''}"><span class="pill ${x[2] ? 'OK' : x[3] ? 'WARNING' : 'INFO'}" style="min-width:74px;justify-content:center">${x[2] ? 'Done' : x[3] ? 'To do' : 'Optional'}</span><div style="flex:1"><b>${i + 1}. ${esc(x[0])}</b><div class="mut">${esc(x[1])}</div></div>${x[4] ? `<button class="btn sm ${x[2] ? 'ghost' : 'pri'}" data-go="${x[4]}">${esc(x[5])}</button>` : ''}</div>`).join('')}</div>`;
  el.querySelectorAll('[data-go]').forEach(b => b.onclick = () => { S.page = b.dataset.go; location.hash = S.page; render() });
  $('#wz', el).onclick = () => wizard(); $('#tr', el).onclick = () => tour(); $('#gd', el).onclick = () => { S.page = 'guides'; location.hash = 'guides'; render() };
};
PAGE.guides = async el => {
  const g = (t, role, items) => `<div class="card"><h3>${t}</h3><div class="mut" style="margin-bottom:8px">${role}</div><ul style="margin:0;padding-left:18px;line-height:1.7">${items.map(x => `<li>${x}</li>`).join('')}</ul></div>`;
  el.innerHTML = `<div class="row" style="margin-bottom:14px"><div class="mut" style="flex:1">Short guides by role. Every page also has a Help button at the top right.</div><button class="btn" id="tr">Feature tour</button> <a class="btn ghost" href="/api/docs" target="_blank">API reference</a></div>
  <div class="grid g3">
  ${g('Quick start', 'Administrator, about 15 minutes', ['Create the administrator (done at first sign-in).', 'Set the fixed IP address and the time source on Network and time.', 'Add disks and create a set on Storage sets.', 'Upload a file and open it again.', 'Set up alert delivery, then add users.'])}
  ${g('Administrator', 'Full control', ['Disks, sets, spares and rebuilds.', 'Users, roles and API keys.', 'Network, time, standby and takeover.', 'Approve deletions (a second administrator is needed).', 'Encryption, upgrades and backups.'])}
  ${g('Standard user', 'Uploads and reads', ['Upload files by browser, hot folder or SFTP.', 'Add tags and descriptions.', 'Search and open files.', 'Request deletion: an administrator approves it.'])}
  ${g('Auditor', 'Read only', ['Browse and search all files.', 'Read the audit log and metrics.', 'Cannot change anything.'])}
  ${g('When a disk fails', 'What happens', ['A hot spare takes over and a rebuild starts by itself.', 'No spare: replace the disk, add it, and it is rebuilt.', 'Uploads continue the whole time.'])}
  ${g('Moving disks to another server', 'Planned or emergency', ['Planned: use Release on the High availability page, move the disks, then Take over on the other server.', 'Emergency: power the old server off first, then Take over.', 'Any one disk can be read on a Windows PC: see the README on the disk.'])}
  </div>
  <div class="card" style="margin-top:16px"><h3>Documents</h3>Quick start, installation, administrator manual, user manual, API, disaster recovery, security and upgrade guides are in the <span class="mono">docs</span> folder of the package.</div>`;
  $('#tr', el).onclick = () => tour();
};

/* ---------- first-run wizard ---------- */
const WZ = [
  ['welcome', 'Welcome', false], ['network', 'Fixed IP address', true], ['time', 'Time source', true], ['database', 'Catalog database', false],
  ['disks', 'Add disks', true], ['set', 'First storage set', true], ['crypt', 'Encryption', true], ['finish', 'Finish', false]
];
async function wizard(startAt) {
  document.querySelectorAll('.wiz').forEach(x => x.remove());
  const tryG = async p => { try { return await GET(p) } catch (e) { return null } };
  const skipped = () => ((S.set || {}).wizard_skipped || '').split(',').filter(Boolean);
  const saveSkipped = async l => { await PUT('/settings', { wizard_skipped: l.join(',') }); S.set.wizard_skipped = l.join(',') };
  const load = async () => {
    S.sum = norm(await GET('/summary'));
    const [net, tm, keys, set, me] = await Promise.all([tryG('/network'), tryG('/time'), tryG('/keys'), tryG('/settings'), tryG('/me')]);
    S.net = net; S.tm = tm; S.keys = keys; S.set = set || S.set || {}; S.meinfo = me;
  };
  await load();
  const isDone = id => ({
    welcome: true, database: true, finish: false,
    network: !!(S.net && (S.net.desired || {}).address),
    time: !!(S.tm && (S.tm.mode === 'ntp' || S.tm.ntp_server_enabled)),
    disks: S.sum.disks.length > 0, set: S.sum.sets.length > 0, crypt: !!(S.keys && S.keys.initialized)
  })[id];
  let cur = startAt;
  if (cur == null) { cur = WZ.findIndex(([id]) => !isDone(id) && !skipped().includes(id) && ['network', 'time', 'disks', 'set', 'crypt'].includes(id)); if (cur < 0) cur = WZ.length - 1 }
  const root = document.createElement('div'); root.className = 'wiz'; document.body.append(root);
  const go = i => { cur = Math.max(0, Math.min(WZ.length - 1, i)); paint() };
  const next = () => go(cur + 1);
  async function skipStep() { const id = WZ[cur][0]; await saveSkipped([...new Set([...skipped(), id])]); next() }
  const pwScore = v => [v.length >= 12, /[a-z]/.test(v) && /[A-Z]/.test(v), /\d/.test(v), /[^A-Za-z0-9]/.test(v)].filter(Boolean).length;
  function paint() {
    const [id, title, optSkip] = WZ[cur];
    const rail = WZ.map(([i, t], k) => { const d = isDone(i) && i !== 'welcome' && i !== 'database', sk = !d && skipped().includes(i); return `<div class="st ${k === cur ? 'on' : ''} ${d ? 'done' : ''} ${sk ? 'skip' : ''}" data-k="${k}"><i>${d ? '✓' : sk ? '–' : k + 1}</i><span>${esc(t)}${sk ? ' <span class="mut">(skipped)</span>' : ''}</span></div>` }).join('');
    root.innerHTML = `<div class="rail"><div class="brand">${logo}<span>HexArch setup</span></div>${rail}<div class="mut" style="margin-top:22px;font-size:12px">Progress is saved. You can close this and resume from Getting started.</div></div>
      <div><div class="cmp">Setup · step ${cur + 1} of ${WZ.length} · ${esc(title)}</div><div class="body" id="wb"></div></div>`;
    root.querySelectorAll('.st').forEach(e => e.onclick = () => go(+e.dataset.k));
    const b = $('#wb', root);
    const navHtml = (primary, canSkip) => `<div class="nav2">${cur > 0 ? '<button class="btn" id="wback">Back</button>' : ''}<button class="btn ghost" id="wexit">Close setup</button><span style="flex:1"></span>${canSkip ? '<button class="btn ghost" id="wskip" title="Not required. You can do it later from Getting started.">Skip this step</button>' : ''}${primary ? `<button class="btn pri" id="wnext">${primary}</button>` : ''}</div>`;
    const wire = (onNext) => {
      const g = x => $(x, b);
      if (g('#wback')) g('#wback').onclick = () => go(cur - 1);
      g('#wexit').onclick = () => { root.remove(); S.page = 'start'; location.hash = 'start'; render() };
      if (g('#wskip')) g('#wskip').onclick = guard(skipStep);
      if (g('#wnext')) g('#wnext').onclick = guard(async () => { if (onNext) { if ((await onNext()) === false) return } await load(); next() });
    };
    if (id === 'welcome') {
      b.innerHTML = `<h2>Set up this archive</h2><div class="lead">Six short steps. Each one can be done now or later. Nothing is changed until you press the button on that step.</div>
      <div class="card"><ol style="line-height:1.9;margin:0;padding-left:20px"><li>Give the server a fixed IP address</li><li>Choose where it gets its time</li><li>Check the catalog database</li><li>Add disks</li><li>Create the first storage set</li><li>Decide about encryption (optional)</li></ol></div>${navHtml('Start', false)}`;
      wire();
    } else if (id === 'network') {
      const n = S.net || {}, d = n.desired || {}, cur0 = (n.interfaces || []).find(i => (i.addresses || []).length && i.up) || (n.interfaces || [])[0] || {};
      b.innerHTML = `<h2>Fixed IP address</h2><div class="lead">An archive must keep one address. HexArch never uses DHCP. ${d.address ? `<span class="pill OK">Saved: ${esc(d.address)}</span>` : n.any_dhcp ? '<span class="pill WARNING">An address comes from DHCP</span>' : '<span class="pill">No static address saved yet</span>'}</div>
      <div class="card"><label>Interface</label><select id="wif" style="width:100%">${(n.interfaces || []).map(i => `<option value="${esc(i.name)}" ${(d.interface || cur0.name) === i.name ? 'selected' : ''}>${esc(i.name)}  ${(i.addresses || []).map(a => a.cidr).join(', ')}${i.up ? '' : ' (down)'}</option>`).join('')}</select>
      <label>IP address with prefix</label><input id="wad" style="width:100%" placeholder="192.168.10.20/24" value="${esc(d.address || ((cur0.addresses || [])[0] || {}).cidr || '')}">
      <label>Gateway (empty for an isolated network)</label><input id="wgw" style="width:100%" value="${esc(d.gateway || n.gateway || '')}">
      <label>DNS servers, comma separated (optional)</label><input id="wdn" style="width:100%" value="${esc((d.dns || []).join(', '))}">
      <div class="mut" style="margin-top:10px">Applying keeps a 90 second safety net: if you cannot reach the server on the new address, the old one comes back by itself.${n.in_container ? ' This server runs in a container, so HexArch gives you a script to run on the host.' : ''}</div><div id="wout"></div></div>${navHtml('Apply and continue', true).replace('id="wskip"', 'id="wskip" title="Use this if the address is managed outside HexArch"')}`;
      const body = () => ({ interface: $('#wif', b).value, address: $('#wad', b).value.trim(), gateway: $('#wgw', b).value.trim(), dns: $('#wdn', b).value.split(',').map(x => x.trim()).filter(Boolean) });
      wire(async () => {
        const bd = body(); if (!bd.address.includes('/')) throw new Error('Write the address with its prefix, for example 192.168.10.20/24');
        await POST('/network/validate', bd);
        if (!confirm('Apply ' + bd.address + ' on ' + bd.interface + '? If you cannot reach the server on the new address, the old one returns after 90 seconds.')) return false;
        const r = await POST('/network/apply', bd);
        if (r.host_script) $('#wout', b).innerHTML = '<div class="banner INFO" style="margin-top:12px">Run this on the Docker host, then continue.</div><pre class="mono" style="white-space:pre-wrap">' + esc(r.host_script) + '</pre>';
        else toast('Applied. Open the new address and confirm on Network and time.');
        if (r.host_script) return false;
      });
    } else if (id === 'time') {
      const t = S.tm || {};
      b.innerHTML = `<h2>Time source</h2><div class="lead">Audit logs, takeover and certificates depend on a correct clock. On an air-gapped network pick a server on your network, or let this server be the reference for the others.</div>
      <div class="card"><label class="row" style="gap:8px"><input type="radio" name="wtm" value="host" ${t.mode !== 'ntp' ? 'checked' : ''}><span><b>Use this server's clock</b><br><span class="mut">No external source. HexArch warns if the clock jumps.</span></span></label>
      <label class="row" style="gap:8px;margin-top:12px"><input type="radio" name="wtm" value="ntp" ${t.mode === 'ntp' ? 'checked' : ''}><span><b>Follow an NTP server on the network</b></span></label><input id="wns" style="width:100%;margin-top:6px" placeholder="10.0.0.5, 10.0.0.6" value="${esc((t.servers || []).join(', '))}">
      <label class="row" style="gap:8px;margin-top:14px"><input type="checkbox" id="wse" ${t.ntp_server_enabled ? 'checked' : ''}><span><b>Serve time to other machines</b><br><span class="mut">Makes this server the reference (UDP 123). A standby server can follow it.</span></span></label></div>${navHtml('Save and continue', true)}`;
      wire(async () => { const m = b.querySelector('[name=wtm]:checked').value; const sv = $('#wns', b).value.split(',').map(x => x.trim()).filter(Boolean); if (m === 'ntp' && !sv.length) throw new Error('Enter at least one NTP server'); await PUT('/time', { mode: m, servers: sv, ntp_server_enabled: $('#wse', b).checked }) });
    } else if (id === 'database') {
      const db = (S.meinfo || {}).database;
      b.innerHTML = `<h2>Catalog database</h2><div class="lead">The catalog lists every file and where its copies are. It can always be rebuilt from the disks.</div><div class="card"><div class="row"><span class="pill ${db === 'postgresql' ? 'OK' : 'WARN'}">${db === 'postgresql' ? 'Standard' : 'Recommendation'}</span><b>${db === 'postgresql' ? 'PostgreSQL' : db === 'sqlite' ? 'SQLite' : 'Built-in database'}</b></div>
      <p class="mut" style="margin-bottom:0">${db === 'postgresql' ? 'PostgreSQL is the standard catalog. Nothing to do.' : 'SQLite is only for tiny installs and trials. For real use, move the catalog to PostgreSQL: stop HexArch, run <code>hexarch migrate-db -from /var/lib/hexarch/catalog.db -to postgres://user:pass@host:5432/hexarch</code>, put the URL in <code>database_url</code> in the config and start again. The SQLite file is only read, never changed.'}</p></div>${navHtml('Continue', false)}`;
      wire();
    } else if (id === 'disks') {
      b.innerHTML = `<h2>Add disks</h2><div class="lead">Each disk is prepared with its own identity so it can be recognised and moved. Disks with other data are refused.</div><div class="card"><div id="wd" class="mut">Scanning…</div></div>${navHtml('Continue', true)}`;
      wire();
      (async () => {
        const c = (await tryG('/disks/scan')) || []; const blank = c.filter(x => !x.known);
        const box = $('#wd', b); if (!box) return;
        box.className = ''; box.innerHTML = `<div class="mut" style="margin-bottom:8px">${S.sum.disks.length} disk(s) already added. ${blank.length ? blank.length + ' new disk(s) found.' : 'No new disks found.'}</div>` + (blank.length ? blank.map(x => `<label class="row" style="gap:8px;margin:4px 0"><input type="checkbox" class="wdk" value="${esc(x.path)}" ${x.has_foreign_data ? 'disabled' : 'checked'}><span class="mono">${esc(x.path)}</span><span class="mut">${fmtB(x.total_bytes)} · ${esc((x.filesystem || {}).type || '')}${x.has_foreign_data ? ' · has other data, not offered' : ''}</span></label>`).join('') + '<div class="row" style="margin-top:12px"><button class="btn pri" id="wadd">Add selected disks</button></div>' : '<div class="mut">Connect the disks, then reload this step.</div>');
        const ad = $('#wadd', b); if (ad) ad.onclick = guard(async () => { let n = 0; for (const e of b.querySelectorAll('.wdk:checked')) { await POST('/disks/init', { path: e.value }); n++ } toast(n + ' disk(s) added'); await load(); paint() });
      })();
    } else if (id === 'set') {
      const free = S.sum.disks.filter(d => !d.set_id && d.role !== 'spare' && d.state === 'ONLINE');
      b.innerHTML = `<h2>First storage set</h2><div class="lead">A set keeps identical copies of every file on all its disks. 1:1 keeps 2 copies, 1:2 keeps 3. Any one disk can be read on its own.</div>
      <div class="card">${S.sum.sets.length ? `<div class="row"><span class="pill OK">Done</span> ${S.sum.sets.length} set(s) exist. You can add more later on Storage sets.</div>` : free.length < 2 ? '<div class="mut">At least 2 free disks are needed. Go back and add disks.</div>' : `<label>Profile</label><select id="wpf"><option value="P1" ${free.length < 3 ? 'selected' : ''}>1:1 mirror (2 copies)</option><option value="P2" ${free.length >= 3 ? 'selected' : ''}>1:2 (3 copies)</option></select><label>Disks (${free.length} free)</label>${free.map((d, i) => `<label class="row" style="gap:8px;margin:3px 0"><input type="checkbox" class="wsd" value="${esc(d.disk_id)}" ${i < 3 ? 'checked' : ''}><span class="mono">${esc(d.disk_id)}</span><span class="mut">bay ${d.bay || '-'}</span></label>`).join('')}<label>Label (optional)</label><input id="wlb" style="width:100%" placeholder="Survey A">`}</div>${navHtml(S.sum.sets.length ? 'Continue' : 'Create set and continue', !S.sum.sets.length)}`;
      wire(async () => { if (S.sum.sets.length) return; const ds = [...b.querySelectorAll('.wsd:checked')].map(i => i.value); const pf = $('#wpf', b); if (!pf) throw new Error('Add at least 2 disks first'); const need = pf.value === 'P2' ? 3 : 2; if (ds.length !== need) throw new Error('Select exactly ' + need + ' disks for this profile'); await POST('/sets', { profile: pf.value, disks: ds, label: $('#wlb', b).value }); toast('Set created') });
    } else if (id === 'crypt') {
      const on = S.keys && S.keys.initialized;
      b.innerHTML = `<h2>Encryption (optional)</h2><div class="lead">Off by default. Encrypted files open only with the HexArch decrypt tool and the password. If the password and key backup are both lost, those files cannot be recovered.</div>
      <div class="card">${on ? '<div class="row"><span class="pill OK">Turned on</span> Manage it on the Encryption page.</div>' : `<label class="row" style="gap:8px"><input type="radio" name="wen" value="off" checked><span><b>Keep encryption off</b> (recommended unless you need it)</span></label><label class="row" style="gap:8px;margin-top:10px"><input type="radio" name="wen" value="on"><span><b>Set up encryption now</b></span></label><div id="wpw" style="display:none"><label>Password (12 characters or more)</label><input id="wp1" type="password" style="width:100%"><div class="bar" style="margin-top:6px"><i id="wpb" style="width:0"></i></div><label>Password again</label><input id="wp2" type="password" style="width:100%"><label class="row" style="gap:8px;margin-top:10px"><input type="checkbox" id="wea" checked><span>Encrypt all new files</span></label></div>`}</div>${navHtml(on ? 'Continue' : 'Save and continue', !on)}`;
      if (!on) { b.querySelectorAll('[name=wen]').forEach(r => r.onchange = () => { $('#wpw', b).style.display = b.querySelector('[name=wen]:checked').value === 'on' ? '' : 'none' }); $('#wp1', b).oninput = () => { const s = pwScore($('#wp1', b).value); $('#wpb', b).style.width = s * 25 + '%'; $('#wpb', b).parentNode.className = 'bar ' + (s < 4 ? 'crit' : '') } }
      wire(async () => { if (on) return; if (b.querySelector('[name=wen]:checked').value === 'off') return; const p1 = $('#wp1', b).value; if (p1 !== $('#wp2', b).value) throw new Error('The two passwords differ'); if (pwScore(p1) < 4) throw new Error('Use 12+ characters with upper and lower case, a digit and a symbol'); await POST('/keys/init', { mode: 'passphrase', passphrase: p1 }); if ($('#wea', b).checked) await PUT('/keys/default', { on: true }); toast('Encryption is set up. Download the key backup on the Encryption page.') });
    } else {
      const rows = WZ.filter(([i]) => ['network', 'time', 'disks', 'set', 'crypt'].includes(i)).map(([i, t]) => { const d = isDone(i), sk = !d && skipped().includes(i); return `<div class="row" style="padding:8px 0;border-top:1px solid var(--card-b)"><span class="pill ${d ? 'OK' : sk ? '' : 'WARNING'}" style="min-width:74px;justify-content:center">${d ? 'Done' : sk ? 'Skipped' : 'To do'}</span><b style="flex:1">${esc(t)}</b>${d ? '' : `<a data-k="${WZ.findIndex(x => x[0] === i)}">Open step</a>`}</div>` }).join('');
      b.innerHTML = `<h2>Setup summary</h2><div class="lead">Skipped or open steps stay on the Getting started page.</div><div class="card" style="padding-top:4px">${rows}</div><div class="nav2"><button class="btn" id="wback">Back</button><span style="flex:1"></span><button class="btn pri" id="wfin">Open the dashboard</button></div>`;
      b.querySelectorAll('[data-k]').forEach(a => a.onclick = () => go(+a.dataset.k));
      $('#wback', b).onclick = () => go(cur - 1);
      $('#wfin', b).onclick = guard(async () => { await PUT('/settings', { wizard_done: 'true' }); root.remove(); S.page = 'dashboard'; location.hash = 'dashboard'; render() });
    }
  }
  paint();
}

window.addEventListener('hashchange', () => { const h = location.hash.slice(1); if (PAGE[h] && h !== S.page && S.me) { S.page = h; render() } });
if (PAGE[location.hash.slice(1)]) S.page = location.hash.slice(1);
render();
