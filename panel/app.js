(() => {
  'use strict';
  const key = '__CAPABILITY__';
  const $ = (id) => document.getElementById(id);
  const esc = (s) =>
    String(s ?? '').replace(
      /[&<>"']/g,
      (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[ch],
    );
  const svg = {
    refresh:
      '<path d="M20 11a8.1 8.1 0 0 0-14.2-5L3 9m0-6v6h6M4 13a8.1 8.1 0 0 0 14.2 5l2.8-3m0 6v-6h-6"/>',
    history: '<path d="M3 11a9 9 0 1 1 2 7M3 5v6h6m3-4v5l3 2"/>',
    settings:
      '<path d="m9 4 1-2h4l1 2 2 1.2h2.3l2 3.5L20 11v2l1.3 2.3-2 3.5H17L15 20l-1 2h-4l-1-2-2-1.2H4.7l-2-3.5L4 13v-2L2.7 8.7l2-3.5H7Z"/><circle cx="12" cy="12" r="3.5"/>',
    info: '<circle r="9" cx="12" cy="12"/><path d="M12 11v5m0-9v.2"/>',
    layers: '<path d="m12 3 10 5-10 5L2 8l10-5Zm-10 9 10 5 10-5M2 16l10 5 10-5"/>',
    plus: '<path d="M5 12h14m-7-7v14"/>',
    eye: '<path d="M2 12q10-16 20 0-10 16-20 0Z"/><circle cx="12" cy="12" r="3"/>',
    eyeOff:
      '<path d="m3 3 18 18m-5-5c-1.4 1.8-5.4 2.3-8 1.2A14 14 0 0 1 2 12q1-2.7 4.4-5.3m4-2C16 3.7 20 8 22 12l-2.4 3.4M10 10a3 3 0 0 0 4 4"/>',
    clock: '<circle cx="12" cy="12" r="9.2"/><path d="M12 6.5V12l3.7 2.3"/>',
    calendar:
      '<rect x="3" y="5" width="18" height="16" rx="3"/><path d="M7 3v4m10-4v4M3 10h18M7 14h1m4 0h1m4 0h.1M7 17h1m4 0h1"/>',
    terminal: '<rect x="2" y="4" width="20" height="16" rx="3"/><path d="m6 9 3 3-3 3m6 0h5"/>',
    folder:
      '<path d="M3 7V5a1 1 0 0 1 1-1h5l2 2h8a2 2 0 0 1 2 2v2M3 7v11a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-8H8a2 2 0 0 0-2 2l-2 7"/>',
    arrow: '<path d="M4 12h16m-7-7 7 7-7 7"/>',
    down: '<path d="m6 9 6 6 6-6"/>',
    more: '<circle cx="5" cy="12" r="1" fill="currentColor"/><circle cx="12" cy="12" r="1" fill="currentColor"/><circle cx="19" cy="12" r="1" fill="currentColor"/>',
    x: '<path d="M6 6l12 12M6 18 18 6"/>',
    check: '<path d="m4 12 5 5L20 6"/>',
    swap: '<path d="M4 8h16l-5-5m5 13H4l5 5"/>',
    edit: '<path d="m14 5 5 5M4 15 16 3q2-2 4 0t0 4L8 19l-5 1Z"/>',
    remove: '<circle cx="9" cy="8" r="4"/><path d="M2 21v-2a6 6 0 0 1 6-6h2a6 6 0 0 1 6 6v2m1-11h5"/>',
    alert:
      '<path d="m10 4-8 14a2 2 0 0 0 2 3h16a2 2 0 0 0 2-3L14 4a2.3 2.3 0 0 0-4 0Z"/><path d="M12 9v4m0 4v.2"/>',
    shield: '<path d="m12 2 8 3v6q0 7-8 11-8-4-8-11V5Z"/><path d="m8.5 11.5 2.2 2.3L16 9"/>',
    google: '<path d="M20 12H12m8 0c0 9-13 12-17 3S9-2 18 5"/>',
  };
  const icon = (n) =>
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' +
    svg[n] +
    '</svg>';
  document.querySelectorAll('[data-icon]').forEach((el) => (el.innerHTML = icon(el.dataset.icon)));
  $('waves').innerHTML = Array.from(
    { length: 30 },
    (_, i) =>
      `<path d="M -5 ${133 + i * 3} C 109 ${85 + i * 6} 187 ${237 - i * 2.2} 276 ${145 + i * 2} S 355 ${20 + i * 6.8} 393 ${22 + i * 6.2}"/>`,
  ).join('');
  let requestNo = 0;
  const waiting = new Map();
  function rpc(Action, fields = {}) {
    return new Promise((ok, fail) => {
      let id = ++requestNo;
      waiting.set(id, { ok, fail });
      window
        .neonPost(key, id, { Action, ...fields })
        .then((valid) => {
          if (!valid) throw Error('Panel bağlantısı kapalı');
        })
        .catch((e) => {
          waiting.delete(id);
          fail(e);
        });
    });
  }
  window.neonAnswer = (msg) => {
    const pending = waiting.get(msg.id);
    if (!pending) return;
    waiting.delete(msg.id);
    if (msg.error) pending.fail(Error(msg.error));
    else pending.ok(msg.data);
  };
  let state = {
    Names: ['', '', ''],
    Bound: [false, false, false],
    Prefs: { Recent: [], Refresh: 60 },
    Events: [],
    Active: 1,
    Auto: true,
  };
  let cards = [],
    group = 'Gemini',
    updated = 0,
    fetching = false,
    locked = false,
    known = false,
    nextRefresh = 0,
    menuBtn,
    toastId,
    actionFn,
    dirty = false,
    reviewing = false,
    taskFilter = 'all',
    taskQuery = '',
    lastPatchText = '',
    lastReportMd = '',
    paletteItems = [],
    paletteIdx = 0;
  const isPinned = (path) =>
    (state.Prefs.Pinned || []).some((p) => p.toLowerCase() === String(path || '').toLowerCase());
  const disabled = (flag) => (flag ? ' disabled' : '');
  const count = () => state.Bound.filter(Boolean).length;
  const card = (n) => cards[n - 1] || {};
  const quota = (n) => card(n)[group] || {};
  const name = (n) => state.Names[n - 1] || 'Hesap ' + n;
  const address = (n) => {
    const s = card(n).Address || '';
    if (!s) return 'Oturum denetleniyor';
    if (state.Prefs.Reveal) return s;
    const [a, b] = s.split('@');
    return a.slice(0, Math.min(2, Math.max(1, a.length - 1))) + '•••@' + b;
  };
  const fraction = (b) =>
    b && !b.disabled && typeof b.remaining_fraction === 'number' ? b.remaining_fraction : null;
  const pct = (v) => (v == null ? '—' : v > 0 && v < 0.01 ? '%1’den az' : '%' + Math.round(v * 100));
  const stamp = (t) =>
    new Date(t).toLocaleString('tr-TR', {
      day: 'numeric',
      month: 'short',
      hour: '2-digit',
      minute: '2-digit',
    });
  const describe = (t) => {
    if (!t || !Number.isFinite(t)) return 'Yenilenme zamanı bilinmiyor';
    let left = Math.ceil((t - Date.now()) / 60000);
    if (left <= 0) return 'Yenilenme bekleniyor';
    if (left < 60) return left + ' dk sonra yenilenir';
    if (left < 1440)
      return (
        Math.floor(left / 60) + ' sa ' + (left % 60 ? (left % 60) + ' dk ' : '') + 'sonra yenilenir'
      );
    return stamp(t) + ' · Yenilenme';
  };
  function updateTime() {
    $('last').textContent = fetching
      ? 'Güncelleniyor…'
      : updated
        ? 'Son güncelleme ' + new Date(updated).toLocaleTimeString('tr-TR')
        : 'Veri bekleniyor';
    document.querySelectorAll('[data-reset]').forEach((el) => {
      el.textContent = describe(Number(el.dataset.reset));
    });
  }
  function notify(text, error = false) {
    const el = $('toast');
    clearTimeout(toastId);
    el.textContent = text;
    el.hidden = false;
    el.classList.toggle('error', error);
    toastId = setTimeout(() => (el.hidden = true), error ? 6500 : 3300);
  }
  function gauge(k, title, glyph, cls, from, to) {
    const registered = state.Bound.flatMap((bound, i) => (bound ? [quota(i + 1)[k]] : []));
    const fractions = registered.map(fraction);
    const v =
      !fractions.length || fractions.includes(null)
        ? null
        : fractions.reduce((s, x) => s + x, 0) / fractions.length;
    const text =
      v == null
        ? '—'
        : v > 0 && v < 0.01
          ? '<small>&lt;%</small>1'
          : '<small>%</small>' + Math.round(v * 100);
    const note = !updated
      ? 'Yükleniyor…'
      : v == null
        ? count()
          ? 'Eksik veri'
          : 'Hesap bekleniyor'
        : registered.length + ' hesap' + (registered.length === 1 ? ' bağlı' : ' ortalaması');
    return `<div class="gauge ${cls}" title="${esc(title)} · ${pct(v)}">
  <div class="ring">
   <svg viewBox="0 0 120 120" aria-hidden="true">
    <defs><linearGradient id="color${k}" x1="0" y1="0" x2="1" y2="1"><stop stop-color="${from}"/><stop offset="1" stop-color="${to}"/></linearGradient></defs>
    <circle cx="60" cy="60" r="50" fill="none" stroke="#2a3241" stroke-width="8.5"/>
    <circle class="arc" cx="60" cy="60" r="50" fill="none" stroke="url(#color${k})" stroke-width="8.5" pathLength="100" stroke-dasharray="${v ? Math.max(0.15, v * 100 - 2.4) : 0} 100" transform="rotate(-88 60 60)" opacity="${v ? 1 : 0}"/>
    <circle cx="60" cy="60" r="40" fill="none" stroke="${to}" opacity=".32" stroke-width="2.5" pathLength="180" stroke-dasharray=".49 2.51"/>
   </svg><span class="value">${text}</span>
  </div>
  <div class="gText"><i class="gIcon">${icon(glyph)}</i><h3>${title}</h3><p>${note}</p></div>
 </div>`;
  }
  function metric(b, title, cls) {
    const f = fraction(b),
      t = Date.parse(b?.reset_time || '');
    const note = !updated
      ? 'Kota okunuyor…'
      : b?.disabled
        ? 'Bu sınır etkin değil'
        : f === null
          ? 'Kota bilgisi yok'
          : !t && f === 1
            ? 'Kota tam'
            : describe(t);
    return `<div class="metric ${cls}${f === null ? ' muted' : f <= 0.1 ? ' low' : ''}">
   <div><span>${title}</span><strong>${pct(f)}</strong></div>
   <span class="meter" role="meter" aria-label="${title}" aria-valuemin="0" aria-valuemax="100" ${f != null ? 'aria-valuenow="' + Math.round(f * 100) + '"' : ''}><i style="width:${100 * (f || 0)}%"></i></span>
   <p ${t ? 'title="' + stamp(t) + '"' : ''}>${icon('refresh')}<span ${t ? 'data-reset="' + t + '"' : ''}>${note}</span></p>
 </div>`;
  }
  function sparkline(trend) {
    const pts = Array.isArray(trend?.Points) ? trend.Points : [];
    if (pts.length < 2) return '';
    const coords = pts
      .map((val, i) => {
        const clamped = Math.max(0, Math.min(100, Number(val) || 0));
        const x = ((i / (pts.length - 1)) * 116 + 2).toFixed(1);
        const y = (23 - (clamped / 100) * 20).toFixed(1);
        return x + ',' + y;
      })
      .join(' ');
    const rate =
      trend.Rate > 0 ? '<small>~%' + esc(trend.Rate.toFixed(1).replace('.', ',')) + '/sa</small>' : '';
    return `<div class="sparkWrap"><svg class="sparkline" viewBox="0 0 120 26" aria-hidden="true"><polyline fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" points="${coords}"/></svg>${rate}</div>`;
  }
  function account(n) {
    const busy = locked || state.Busy || !known;
    if (!state.Bound[n - 1])
      return `<button class="empty" data-cmd="add" data-slot="${n}"${disabled(busy)}><i class="addArt">${icon('plus')}</i><strong>${known ? 'Google hesabı ekle' : 'Hesaplar yükleniyor…'}</strong><p>${known ? n + '. hesap yuvası boş' : ''}</p></button>`;
    const s = card(n),
      active = n === state.Active;
    const initials = (s.Address?.slice(0, 2) || '0' + n).toUpperCase();
    const nick = esc(name(n)),
      email = esc(s.Address ? address(n) : s.Problem || 'Kontrol ediliyor…');
    const until = state.Empty?.[n - 1]?.[group === 'Gemini' ? 0 : 1];
    const marker =
      until > Date.now()
        ? '<span class="tag cooling" title="Tekrar kontrol ' + esc(stamp(until)) + '">Beklemede</span>'
        : active
          ? '<span class="tag">Seçili</span>'
          : '';
    const q = quota(n);
    return `<article class="account ${active ? 'chosen' : ''}">
   <div class="accountHead">
     <div class="avatar a${n}">${esc(initials)}</div>
     <div class="who"><div class="revealName"><h3 title="${nick}">${nick}</h3>${marker}</div><p title="${email}">${email}</p></div>
     ${!active && s.Ready ? `<button class="useNow" data-cmd="select" data-slot="${n}"${disabled(busy)}>Etkinleştir</button>` : ''}
     <button class="square more" data-cmd="more" data-slot="${n}" aria-label="${nick} işlemleri" aria-haspopup="menu">${icon('more')}</button>
   </div>
   ${s.Problem ? `<div class="missing"><p>${icon('alert')}${esc(s.Problem)}</p><button class="outlined" data-cmd="${s.Ready ? 'refresh' : 'renew'}" data-slot="${n}"${disabled(busy && !s.Ready)}>${s.Ready ? 'Tekrar dene' : 'Girişi yenile'}</button></div>` : metric(q.Short, '5 saatlik kota', 'short') + metric(q.Weekly, 'Haftalık kota', 'weekly')}
 ${sparkline(s.Trend?.[group])}${s.ETA?.[group] > 0 ? '<small class="forecast">Bu hızla yaklaşık ' + esc(s.ETA[group]) + ' dk kaldı</small>' : ''}
 </article>`;
  }
  function drawSwitch() {
    const sw = $('auto');
    sw.setAttribute('aria-checked', String(state.Auto));
    sw.disabled = !known || locked || state.Busy;
    const list = Array.from({ length: 3 }, (_, i) => ((state.Active - 1 + i) % 3) + 1);
    const order = list.filter((n) => state.Bound[n - 1]);
    const vacant = list.filter((n) => !state.Bound[n - 1]);
    $('switchText').textContent = !known
      ? 'Hesaplar kontrol ediliyor…'
      : !state.Auto
        ? 'Yalnızca seçilen hesap kullanılır.'
        : count() < 2
          ? 'Geçiş için iki bağlı hesap gerekir.'
          : state.Prefs.NoBalance
            ? 'Kota dolunca sıradaki uygun hesaba geçilir.'
            : 'Yeni oturumlar en az kullanılan uygun hesaba atanır.';
    $('flow').innerHTML = order
      .concat(vacant)
      .map((n, i) => {
        const linked = state.Bound[n - 1];
        const line = i ? `<i class="link ${!state.Auto || !linked ? 'off' : ''}"></i>` : '';
        return (
          line +
          (linked
            ? `<span title="${esc(name(n))}" class="node ${state.Active === n ? 'active' : ''}">0${n}</span>`
            : `<button class="node off" title="Hesap ekle" data-cmd="add" aria-label="${n}. hesabı ekle" data-slot="${n}" ${disabled(locked || state.Busy || !known)}>${icon('plus')}</button>`)
        );
      })
      .join('');
  }
  function drawTerminal() {
    const recent = state.Prefs.Recent || [],
      path = recent[0] || '',
      pinned = Boolean(path && isPinned(path));
    $('terminal').innerHTML =
      `<div class="launchTitle"><i>${icon('terminal')}</i><div><h3>Antigravity CLI</h3><p>${state.Editing ? 'Hesap işlemi sürüyor' : state.Pending ? 'Yarım kalan görev var' : state.Busy ? 'Yeni bir terminal daha açabilirsin' : 'Seçilen projede çalışmaya başla'}</p></div></div>
 <div class="folder"><button data-cmd="pick" title="${esc(path ? (pinned ? '★ ' + path : path) : 'Proje klasörü seç')}" ${disabled(locked)}>${icon('folder')}<span dir="auto">${esc(path ? (pinned ? '★ ' + path : path) : 'Proje klasörü seç')}</span></button>
 ${recent.length ? `<button class="arrow" aria-label="Son projeler" data-cmd="recent">${icon('down')}</button>` : ''}</div>
 <div class="startGroup"><button class="primary" data-cmd="${state.Pending ? 'resume' : 'launch'}"${disabled(locked || !count() || state.Editing)}>${state.Pending ? 'Devam et' : 'Terminali aç'}${icon('arrow')}</button>
 ${state.CanResume ? `<button class="primary again" title="Oturum seçenekleri" aria-label="Oturum seçenekleri" data-cmd="launchMenu"${disabled(locked || state.Editing || !count())}>${icon('down')}</button>` : ''}</div>`;
    $('status').innerHTML = state.Busy
      ? '<span class="live">Neon kullanımda</span> · Hesaplar tüm işler bitince düzenlenebilir'
      : icon('shield') + 'Ek AI kredileri kapalı';
    $('tray').textContent = !known ? 'Neon' : state.Tray ? 'İzleyici açık' : 'İzleyici kapalı';
    $('tray').classList.toggle('online', Boolean(state.Tray));
    $('tray').title = 'Neon · Bildirim alanı ayarları';
  }
  const phaseLabel = {
    checking: 'Kota kontrolü',
    opening: 'Açılıyor',
    working: 'Çalışıyor',
    tool: 'Araç kullanıyor',
    review: 'Onay bekliyor',
    auth: 'Giriş bekliyor',
    idle: 'Hazır',
    error: 'Hata',
    switching: 'Hesap değişiyor',
    waiting: 'Kota bekliyor',
    merging: 'Birleştiriliyor',
    recovering: 'Yeniden bağlanıyor',
  };
  const projectTitle = (path) => path?.split(/[\\/]/).filter(Boolean).pop() || path || 'Proje';
  function drawSessions() {
    const all = state.Sessions || [];
    $('liveCount').textContent = all.length ? all.length + ' oturum' : 'Oturumlar';
    const rows = all
      .map((job) => {
        const swarm = job.Kind === 'swarm' || job.Kind === 'plan';
        const title = job.Kind === 'media' ? 'Kulak ve Göz' : projectTitle(job.MemoryDir || job.Project);
        const type =
          job.Kind === 'merge'
            ? 'Swarm'
            : swarm
              ? job.Kind === 'plan'
                ? 'Planlama'
                : 'Ajan ' + projectTitle(job.Project).split('-').pop()
              : job.Kind === 'print'
                ? 'Tek tur'
                : job.Kind === 'media'
                  ? 'Medya'
                  : 'Terminal';
        const tone =
          job.Phase === 'error'
            ? 'dangerText'
            : ['checking', 'review', 'switching', 'auth', 'waiting', 'recovering'].includes(job.Phase)
              ? 'pendingText'
              : job.Phase === 'idle'
                ? 'quietText'
                : '';
        return `<div class="job">
        <i>${icon(job.Kind === 'media' ? 'layers' : 'terminal')}</i>
        <div title="${esc(job.Project)}"><strong>${esc(title)}</strong><small>${esc(job.Specialty || (job.Kind === 'auto' ? 'Koordinatör' : type))} · ${esc(job.File || job.Key.slice(0, 6))}</small></div>
        <div><strong>${job.Slot ? esc(name(job.Slot)) : job.Phase === 'waiting' ? 'Tüm hesaplar dolu' : 'Seçiliyor'}</strong><small>${esc(job.Model || 'Varsayılan model')}</small></div>
        <span class="jobState ${tone}">${esc(phaseLabel[job.Phase] || 'Bağlı')}</span>
        <time title="Başlangıç">${esc(new Date(job.Started).toLocaleTimeString('tr-TR', { hour: '2-digit', minute: '2-digit' }))}</time>
      </div>`;
      })
      .join('');
    $('sessions').innerHTML = `<div class="sessionTop">
      <h3>Oturumlar <span>${all.length}</span></h3>
      <span class="policy">${!state.Auto ? 'Tek hesap' : state.Prefs.NoBalance ? 'Sırayla geçiş' : 'Dengeli dağıtım'}</span>
      <button data-cmd="backups" class="outlined">${icon('shield')}Yedekler · ${state.Backups?.length || 0}</button>
    </div>${state.HubError ? '<p class="sessionsEmpty">Oturum bilgileri okunamadı.</p>' : rows || '<p class="sessionsEmpty">Açık oturum yok. Yeni terminaller burada görünür.</p>'}`;
  }
  function renderWorkRows(items, board) {
    const firstQueued = items.find((t) => t.Phase === 'sırada')?.ID || '';
    const q = taskQuery.trim().toLowerCase();
    const filtered = items
      .slice()
      .reverse()
      .filter((t) => {
        if (taskFilter === 'sırada' && t.Phase !== 'sırada') return false;
        if (taskFilter === 'tamamlandı' && t.Phase !== 'tamamlandı') return false;
        if (taskFilter === 'sorun' && !['başarısız', 'kesildi'].includes(t.Phase)) return false;
        if (!q) return true;
        const hay = [t.Task, t.ID, t.Model, t.Branch, t.Error, ...(t.Files || [])]
          .filter(Boolean)
          .join(' ')
          .toLowerCase();
        return hay.includes(q);
      });
    if (!filtered.length && items.length) {
      return '<div class="emptyLog">Filtreyle eşleşen görev yok.</div>';
    }
    return filtered
      .map((t) => {
        const phaseCls = ['başarısız', 'kesildi'].includes(t.Phase)
          ? ' dangerText'
          : ['iptal', 'geri alındı', 'değişiklik yok'].includes(t.Phase)
            ? ' quietText'
            : '';
        const meta = [];
        if (t.Model) meta.push(t.Model);
        if (t.Agents > 0) meta.push(t.Agents + ' uzman');
        if (t.Branch)
          meta.push(
            t.Branch + (t.BranchApplied ? ' (uygulandı)' : t.BranchDeleted ? ' (silindi)' : ''),
          );
        const sub =
          (t.Files?.length ? t.Files.join(' · ') : t.Error ? t.Error : t.ID) +
          (meta.length ? ' · ' + meta.join(' · ') : '');
        let actions = '';
        if (t.Phase === 'sırada')
          actions =
            `<button class="outlined" data-cmd="studioPrioritize" data-id="${esc(t.ID)}"${disabled(locked || t.ID === firstQueued)}>Öne al</button>` +
            `<button class="outlined" data-cmd="studioEdit" data-id="${esc(t.ID)}"${disabled(locked || board.Blocked)}>Düzenle</button>` +
            `<button class="outlined" data-cmd="studioCancel" data-id="${esc(t.ID)}"${disabled(locked)}>İptal</button>`;
        else if (t.Phase === 'tamamlandı' && t.Branch && !t.BranchDeleted && !t.BranchApplied)
          actions = `<button class="outlined" data-cmd="studioBranchApply" data-id="${esc(t.ID)}"${disabled(locked)}>Dalı uygula</button>`;
        else if (t.Phase === 'tamamlandı' && !t.Branch && !t.BranchOnly)
          actions = `<button class="outlined" data-cmd="studioUndo" data-id="${esc(t.ID)}"${disabled(locked)}>Geri al</button>`;
        else if (t.Phase === 'kesildi') {
          const [cmd, lbl] = t.Files?.length
            ? ['studioRestore', 'Kurtar']
            : t.Workspace
              ? ['studioRecheck', 'Doğrula']
              : ['studioCancel', 'İptal'];
          actions = `<button class="outlined" data-cmd="${cmd}" data-id="${esc(t.ID)}"${disabled(locked)}>${lbl}</button>`;
        } else if (t.Phase === 'başarısız') {
          if (t.Workspace)
            actions += `<button class="outlined" data-cmd="studioRecheck" data-id="${esc(t.ID)}"${disabled(locked)}>Doğrula</button>`;
          actions += `<button class="outlined" data-cmd="studioRetry" data-id="${esc(t.ID)}"${disabled(locked || board.Blocked)}>Tekrarla</button>`;
        } else if (t.Phase === 'iptal' || t.Phase === 'değişiklik yok') {
          actions = `<button class="outlined" data-cmd="studioRetry" data-id="${esc(t.ID)}"${disabled(locked || board.Blocked)}>Tekrarla</button>`;
        }
        return `<div class="workRow"><span class="workPhase${phaseCls}">${esc(t.Phase)}</span><div><strong>${esc(t.Task)}</strong><small title="${esc(t.Error || sub)}">${esc(sub)}</small></div><div class="workActions"><button data-cmd="studioInspect" data-id="${esc(t.ID)}" class="subtle">İncele</button>${actions}</div></div>`;
      })
      .join('');
  }
  function drawStudio() {
    const prevSearch = document.activeElement?.id === 'taskSearch' ? document.activeElement : null;
    const selStart = prevSearch?.selectionStart ?? null;
    const selEnd = prevSearch?.selectionEnd ?? null;
    const root = state.StudioRoot,
      board = state.Studio || {},
      items = board.Tasks || [],
      notes = state.Notes || [];
    const waiting = items.filter((t) => t.Phase === 'sırada').length;
    const prunable = items.some((t) =>
      ['tamamlandı', 'iptal', 'geri alındı', 'değişiklik yok', 'başarısız'].includes(t.Phase),
    );
    const active = items.some(
      (t) =>
        ![
          'sırada',
          'iptal',
          'geri alındı',
          'kesildi',
          'başarısız',
          'tamamlandı',
          'değişiklik yok',
        ].includes(t.Phase),
    );
    const label = board.Blocked
      ? 'Otomasyon kapalı'
      : board.Paused
        ? 'Duraklatıldı'
        : active
          ? 'Çalışıyor'
          : waiting + ' sırada';
    const release = state.Release;
    const version = state.Version || '4.4.0';
    const shortVer = version.split('.').slice(0, 2).join('.');
    const list = renderWorkRows(items, board);
    const filterBar = items.length
      ? `<div class="workFilterBar">
          <div class="filterChips" role="group" aria-label="Görev filtresi">
            ${[
              ['all', 'Tümü'],
              ['sırada', 'Sırada'],
              ['tamamlandı', 'Tamamlandı'],
              ['sorun', 'Hata'],
            ]
              .map(
                ([v, lbl]) =>
                  `<button type="button" class="filterChip" data-cmd="studioFilter" data-filter="${v}" aria-pressed="${taskFilter === v}">${lbl}</button>`,
              )
              .join('')}
          </div>
          <input id="taskSearch" type="search" placeholder="Görev ara…" aria-label="Görev ara" value="${esc(taskQuery)}">
          <button type="button" class="subtle" data-cmd="studioPrune"${disabled(locked || !prunable)}>Bitenleri temizle</button>
        </div>`
      : '';
    $('studio').innerHTML =
      `<div class="workHead"><div><h3>Görev merkezi <small>${esc(shortVer)}</small></h3><p title="${esc(root)}">${esc(root ? projectTitle(root) + ' · ' + label : 'Başlamak için Git projesi seç')}</p></div>
    <button data-cmd="studioReview" class="subtle"${disabled(locked || reviewing || !root || board.Blocked || !count())}>Denetle</button>
    <button data-cmd="studioReport" class="subtle"${disabled(locked)}>Rapor</button>
    <button data-cmd="projectMemory" class="subtle"${disabled(locked || !root)}>Hafıza${notes.length ? ' · ' + notes.length : ''}</button>
    <button data-cmd="projectSettings" class="subtle"${disabled(locked || !root)}>Proje</button>
    <button data-cmd="timeline" class="subtle">${icon('history')}Geçmiş</button>
    <button data-cmd="studioNew" class="outlined"${disabled(locked || board.Blocked)}>${icon('plus')}Görev ekle</button>
    ${active && !board.Paused ? '<button data-cmd="studioPause" class="outlined">Duraklat</button>' : `<button data-cmd="studioRun" class="primary"${disabled(locked || !waiting || board.Blocked)}>Kuyruğu başlat</button>`}</div>
    ${filterBar}
    ${items.length ? '<div class="workList" id="workList">' + list + '</div>' : ''}
    <div class="workFoot"><span>${release?.Newer ? 'Yeni sürüm yayımlandı · ' + esc(release.Version) : release?.Checked ? 'GitHub sürümü · ' + esc(release.Version) : 'Neon ' + esc(version)}</span><div class="workFootActions"><button class="subtle" data-cmd="studioDoctor">Sistem</button><button class="subtle" data-cmd="studioClean"${disabled(locked || !root)}>Temizle</button><button class="subtle" data-cmd="versionCheck">Güncellemeleri denetle</button></div></div>`;
    if (prevSearch) {
      const nextSearch = $('taskSearch');
      if (nextSearch) {
        nextSearch.focus({ preventScroll: true });
        if (selStart !== null && selEnd !== null && nextSearch.setSelectionRange) {
          nextSearch.setSelectionRange(selStart, selEnd);
        }
      }
    }
  }
  async function studioNew() {
    if (!state.StudioRoot) {
      if (!(await change('pick')) || !state.StudioRoot) return;
    }
    const Root = state.StudioRoot;
    const defAgents = Number(state.Studio?.DefaultAgents || 0);
    const templates = state.Studio?.Templates || [];
    const tplPicker = templates.length
      ? `<div class="tplRow"><select id="workTpl" aria-label="Kayıtlı görev şablonu"><option value="">Şablon seç…</option>${templates
          .map((x, i) => `<option value="${i}">${esc(x.Name)}</option>`)
          .join('')}</select><button type="button" id="tplDelBtn" class="subtle" data-cmd="studioTemplateDelete" disabled>Şablonu sil</button></div>`
      : '';
    modal(
      'Kuyruğa görev ekle',
      `<p>${esc(Root)}</p>${tplPicker}<textarea id="workText" rows="5" maxlength="6000" placeholder="Neon bu projede ne yapsın?" aria-label="Görev"></textarea>
      <div class="row"><label for="workAgents">Uzman sayısı</label><select id="workAgents">
        <option value="0"${defAgents === 0 ? ' selected' : ''}>Otomatik (1–3)</option>
        <option value="1"${defAgents === 1 ? ' selected' : ''}>1 uzman (hızlı)</option>
        <option value="2"${defAgents === 2 ? ' selected' : ''}>2 uzman</option>
        <option value="3"${defAgents === 3 ? ' selected' : ''}>3 uzman</option>
      </select></div>
      <label class="row optLabel">Değişiklikleri ayrı yerel Git dalına yaz (--dal)<input id="workBranch" type="checkbox"></label>
      <label class="row optLabel">Bu görevi şablon olarak kaydet<input id="workSaveTpl" type="checkbox"></label>
      <div id="tplNameWrap" hidden><input id="workTplName" maxlength="48" autocomplete="off" placeholder="Şablon adı (ör. Testleri tamamla)"></div>
      <button type="button" data-cmd="dictate" class="outlined">Sesle yaz · Win + H</button><p class="hint">Windows sesle yazma kullanılır. Ctrl+Enter ile sıraya ekleyebilirsin. Çalışan kuyruk yeni görevleri otomatik alır.</p>`,
      'Sıraya ekle',
      async () => {
        const Text = $('workText').value.trim();
        if (!Text) return $('workText').focus();
        const Agents = Number($('workAgents')?.value || 0);
        const Branch = Boolean($('workBranch')?.checked);
        const saveTpl = Boolean($('workSaveTpl')?.checked);
        const tplName = $('workTplName')?.value.trim() || '';
        if (saveTpl) {
          if (!tplName) return $('workTplName')?.focus();
          const tplParams = Agents > 0 ? { Root, Name: tplName, Text, Agents } : { Root, Name: tplName, Text };
          if (Branch) tplParams.Branch = true;
          try {
            const updatedState = await rpc('studioTemplateSave', tplParams);
            setState(updatedState);
          } catch (e) {
            notify(e.message, true);
            return;
          }
        }
        const params = Agents > 0 ? { Root, Text, Agents } : { Root, Text };
        if (Branch) params.Branch = true;
        if (await change('studioAdd', params, saveTpl ? 'Görev eklendi ve şablon kaydedildi.' : 'Görev sıraya eklendi.'))
          closeDialog();
      },
    );
    $('workText').focus();
  }
  function studioEdit(id) {
    const Root = state.StudioRoot,
      t = state.Studio?.Tasks?.find((x) => x.ID === id);
    if (!t || t.Phase !== 'sırada') return;
    const agents = Number(t.Agents || 0);
    modal(
      'Görevi düzenle',
      `<p>${esc(Root)}</p><textarea id="workText" rows="5" maxlength="6000" placeholder="Neon bu projede ne yapsın?" aria-label="Görev">${esc(t.Task)}</textarea>
      <div class="row"><label for="workAgents">Uzman sayısı</label><select id="workAgents">
        <option value="0"${agents === 0 ? ' selected' : ''}>Otomatik (1–3)</option>
        <option value="1"${agents === 1 ? ' selected' : ''}>1 uzman (hızlı)</option>
        <option value="2"${agents === 2 ? ' selected' : ''}>2 uzman</option>
        <option value="3"${agents === 3 ? ' selected' : ''}>3 uzman</option>
      </select></div>
      <p class="hint">Ctrl+Enter ile kaydedebilirsin.</p>`,
      'Kaydet',
      async () => {
        const Text = $('workText').value.trim();
        if (!Text) return $('workText').focus();
        const Agents = Number($('workAgents')?.value || 0);
        if (await change('studioEdit', { Root, ID: id, Text, Agents }, 'Görev güncellendi.'))
          closeDialog();
      },
    );
    $('workText').focus();
  }
  function renderDiff(patch, truncated, files) {
    lastPatchText = String(patch || '');
    if (!patch) return '<p class="hint">Gösterilecek yama yok.</p>';
    let adds = 0,
      dels = 0;
    const lines = lastPatchText
      .split('\n')
      .map((line) => {
        let cls = '';
        if (line.startsWith('diff --git ')) cls = ' class="diffFile"';
        else if (line.startsWith('@@')) cls = ' class="diffHunk"';
        else if (line.startsWith('+') && !line.startsWith('+++')) {
          cls = ' class="diffAdd"';
          adds++;
        } else if (line.startsWith('-') && !line.startsWith('---')) {
          cls = ' class="diffDel"';
          dels++;
        }
        return `<span${cls}>${esc(line)}</span>`;
      })
      .join('');
    const fileCount = Array.isArray(files) && files.length ? files.length : 0;
    const metaParts = [];
    if (fileCount) metaParts.push(fileCount + ' dosya');
    metaParts.push(`<strong>+${adds}</strong> / <em>-${dels}</em>`);
    const metaBar = `<div class="diffMeta"><span>${metaParts.join(' · ')}</span><button type="button" class="outlined" data-cmd="copyPatch">Panoya kopyala</button></div>`;
    return `${metaBar}<pre class="diffView">${lines}</pre>${truncated ? '<p class="hint">Büyük yama kısaltılarak gösteriliyor.</p>' : ''}`;
  }
  function renderDoctorModal(rep, actions = []) {
    const badgeLabel = { ok: 'Tamam', warn: 'Uyarı', error: 'Hata', info: 'Bilgi' };
    const fixLabel = { hooks: 'Onar', disk: 'Temizle', tray: 'Simgeyi aç' };
    const checks = rep?.Checks || [];
    const hasFix = checks.some((c) => c.Fix && fixLabel[c.Fix]);
    const rows = checks
      .map((c) => {
        const st = ['ok', 'warn', 'error', 'info'].includes(c.Status) ? c.Status : 'info';
        const fixBtn =
          c.Fix && fixLabel[c.Fix]
            ? `<button type="button" class="outlined doctorFixBtn" data-cmd="studioDoctorFix" data-fix="${esc(c.Fix)}"${disabled(locked)}>${fixLabel[c.Fix]}</button>`
            : '';
        return `<div class="doctorRow"><span class="doctorBadge ${st}">${badgeLabel[st]}</span><div><strong>${esc(c.Label)}</strong><small>${esc(c.Detail)}</small></div>${fixBtn}</div>`;
      })
      .join('');
    const banner = actions.length
      ? `<div class="fixBanner">${actions.map((a) => esc(a)).join(' · ')}</div>`
      : '';
    modal(
      'Sistem durumu',
      `<p class="hint">Neon ${esc(rep?.Version || state.Version || '4.4.0')} · Salt okunur yerel denetim</p>${banner}<div class="doctorList">${rows}</div><div class="actions">${hasFix ? `<button type="button" class="primary" data-cmd="studioDoctorFix" data-fix="all"${disabled(locked)}>Sorunları onar</button>` : ''}<button type="button" class="outlined" data-cmd="studioDoctor">Yenile</button></div>`,
    );
  }
  function studioDoctor() {
    modal(
      'Sistem durumu',
      `<div class="emptyLog"><i class="loading">${icon('refresh')}</i><p>Yerel bileşenler denetleniyor…</p></div>`,
    );
    rpc('studioDoctor', { Root: state.StudioRoot || '' })
      .then((rep) => {
        if (!$('dialog').open || $('dTitle')?.textContent !== 'Sistem durumu') return;
        renderDoctorModal(rep);
      })
      .catch((e) => {
        if (!$('dialog').open || $('dTitle')?.textContent !== 'Sistem durumu') return;
        modal('Sistem durumu', `<div class="errorBox">${esc(e.message)}</div>`);
      });
  }
  async function runDoctorFix(target) {
    if (locked) return;
    locked = true;
    draw();
    try {
      const res = await rpc('studioDoctorFix', { Root: state.StudioRoot || '', Text: target || 'all' });
      if (res?.State) setState(res.State);
      const acts = Array.isArray(res?.Actions) ? res.Actions : [];
      if ($('dialog').open && $('dTitle')?.textContent === 'Sistem durumu') {
        renderDoctorModal(res?.Report || {}, acts);
      }
      notify(acts.length ? acts.join(' · ') : 'Onarılacak sorun bulunmadı.');
    } catch (e) {
      notify(e.message, true);
    } finally {
      locked = false;
      draw();
    }
  }
  function studioReport() {
    modal(
      'Proje ve kullanım raporu',
      `<div class="emptyLog"><i class="loading">${icon('refresh')}</i><p>Rapor hazırlanıyor…</p></div>`,
    );
    rpc('studioReport', { Root: state.StudioRoot || '' })
      .then((rep) => {
        if (!$('dialog').open || $('dTitle')?.textContent !== 'Proje ve kullanım raporu') return;
        lastReportMd = String(rep?.markdown || '');
        const t = rep?.tasks || {};
        const daily = Array.isArray(rep?.daily) ? rep.daily : [];
        const maxVal = Math.max(1, ...daily.map((d) => (d.done || 0) + (d.failed || 0)));
        const bars = daily
          .map((d) => {
            const total = (d.done || 0) + (d.failed || 0);
            const h = total ? Math.max(14, Math.round((total / maxVal) * 100)) : 6;
            const dayShort = String(d.day || '').slice(5);
            const tip = `${d.day}: ${d.done || 0} tamamlandı, ${d.failed || 0} hata, ${d.switches || 0} geçiş`;
            return `<div class="dailyCol" title="${esc(tip)}"><div class="dailyBar${total ? '' : ' empty'}" style="height:${h}%"></div><small>${esc(dayShort)}</small></div>`;
          })
          .join('');
        const models = Object.entries(t.models || {})
          .map(([m, c]) => `<span class="modelChip">${esc(m)} · ${esc(c)}</span>`)
          .join('');
        const weekSwitches = daily.reduce((s, d) => s + (d.switches || 0), 0);
        const avgLabel = t.avg_duration_ms ? formatDuration(0, t.avg_duration_ms) : '—';
        modal(
          'Proje ve kullanım raporu',
          `<p class="hint">${esc(rep?.project ? rep.project + ' · ' : '')}Son 7 gün · ${weekSwitches} hesap geçişi</p>
          <div class="reportStats">
            <div class="reportTile"><strong>${esc(t.done || 0)}</strong><small>Tamamlandı</small></div>
            <div class="reportTile"><strong>${esc(t.queued || 0)}</strong><small>Sırada</small></div>
            <div class="reportTile"><strong>${esc(t.failed || 0)}</strong><small>Başarısız</small></div>
            <div class="reportTile"><strong>${esc(t.branches || 0)}</strong><small>Aktif dal</small></div>
            <div class="reportTile"><strong>${esc(avgLabel)}</strong><small>Ort. süre</small></div>
            <div class="reportTile"><strong>${esc(t.total || 0)}</strong><small>Toplam görev</small></div>
          </div>
          ${daily.length ? `<div class="dailyBars" aria-label="Son 7 günlük görev grafiği">${bars}</div>` : ''}
          ${models ? `<div class="reportModels">${models}</div>` : ''}
          <div class="actions"><button type="button" class="primary" data-cmd="copyReport"${disabled(!lastReportMd)}>Markdown kopyala</button><button type="button" class="subtle" data-cmd="close">Kapat</button></div>`,
        );
      })
      .catch((e) => {
        if (!$('dialog').open || $('dTitle')?.textContent !== 'Proje ve kullanım raporu') return;
        modal('Proje ve kullanım raporu', `<div class="errorBox">${esc(e.message)}</div>`);
      });
  }
  function studioReview() {
    const Root = state.StudioRoot;
    if (!Root || reviewing) return;
    modal(
      'Yerel değişiklikleri denetle',
      `<p>${esc(Root)}</p><p>İzlenen yerel değişiklikler HEAD ile karşılaştırılıp salt okunur denetimden geçirilecek. Model kotası kullanılır.</p>`,
      'Denetle',
      async () => {
        reviewing = true;
        draw();
        modal(
          'Kod incelemesi',
          `<div class="emptyLog"><i class="loading">${icon('refresh')}</i><p>Yerel değişiklikler inceleniyor…</p></div>`,
        );
        try {
          const res = await rpc('studioReview', { Root });
          if ($('dialog').open && $('dTitle')?.textContent === 'Kod incelemesi') {
            modal(
              'Kod incelemesi',
              `<p><span class="noteTag${res.Approved ? '' : ' dangerTag'}">${res.Approved ? 'Onaylandı' : 'Düzeltme önerildi'}</span></p><p>${esc(res.Report)}</p>`,
            );
          }
        } catch (e) {
          if ($('dialog').open && $('dTitle')?.textContent === 'Kod incelemesi') closeDialog();
          notify(e.message, true);
        } finally {
          reviewing = false;
          draw();
        }
      },
    );
  }
  function formatDuration(start, end) {
    if (end < start || (!start && !end)) return '';
    const sec = Math.max(1, Math.round((end - start) / 1000));
    if (sec < 60) return sec + ' sn';
    const min = Math.floor(sec / 60);
    return min + ' dk ' + (sec % 60 ? (sec % 60) + ' sn' : '');
  }
  function formatBytes(n) {
    if (!n || n <= 0) return '0 B';
    if (n >= 1048576) return (n / 1048576).toFixed(1) + ' MB';
    if (n >= 1024) return (n / 1024).toFixed(1) + ' KB';
    return n + ' B';
  }
  function formatCleanup(rep) {
    if (!rep) return 'Temizlenecek öğe yok.';
    const parts = [];
    const worktrees = (rep.Swarm || 0) + (rep.Restore || 0);
    if (worktrees > 0) parts.push(worktrees + ' çalışma alanı');
    if (rep.Transactions > 0) parts.push(rep.Transactions + ' yama');
    if (rep.Previews > 0) parts.push(rep.Previews + ' önizleme');
    if (rep.Checkpoints > 0) parts.push(rep.Checkpoints + ' kontrol noktası');
    if (!parts.length) return 'Temizlenecek öğe yok.';
    return parts.join(', ') + (rep.Bytes > 0 ? ' (' + formatBytes(rep.Bytes) + ')' : '');
  }
  function studioAction(cmd, id) {
    const Root = state.StudioRoot,
      t = state.Studio?.Tasks?.find((x) => x.ID === id);
    if (cmd === 'studioInspect' && t) {
      const meta = [t.Phase];
      if (t.Model) meta.push(t.Model);
      if (t.Agents > 0) meta.push(t.Agents + ' uzman');
      if (t.Branch)
        meta.push(
          t.Branch + (t.BranchApplied ? ' (uygulandı)' : t.BranchDeleted ? ' (silindi)' : ''),
        );
      const dur = t.Started && t.Finished ? formatDuration(t.Started, t.Finished) : '';
      if (dur) meta.push(dur);
      const specBlock =
        Array.isArray(t.Specialists) && t.Specialists.length
          ? `<div class="specList">${t.Specialists.map((s) => {
              const sdur = s.DurationMs > 0 ? formatDuration(0, s.DurationMs) : '';
              const sfiles = Array.isArray(s.Files) && s.Files.length ? s.Files.join(' · ') : '';
              return `<div class="specCard"><div class="specHead"><strong>${esc(s.Role || 'Uzman')}</strong><small>${esc([sdur, s.Files?.length ? s.Files.length + ' dosya' : ''].filter(Boolean).join(' · '))}</small></div>${s.Summary ? `<small>${esc(s.Summary)}</small>` : ''}${sfiles ? `<small>${esc(sfiles)}</small>` : ''}${s.Error ? `<div class="errorText">${esc(s.Error)}</div>` : ''}</div>`;
            }).join('')}</div>`
          : '';
      const branchBlock =
        t.Branch && !t.BranchDeleted
          ? `<div class="branchActions"><button type="button" class="primary" data-cmd="studioBranchApply" data-id="${esc(t.ID)}"${disabled(locked || t.BranchApplied)}>${t.BranchApplied ? 'Dal uygulandı' : 'Dalı uygula'}</button><button type="button" class="outlined" data-cmd="studioBranchDelete" data-id="${esc(t.ID)}"${disabled(locked)}>Dalı sil</button></div>`
          : '';
      const patchControls =
        t.Files?.length || t.Workspace
          ? `<button type="button" class="outlined" data-cmd="studioPatch" data-id="${esc(t.ID)}">Yamayı göster</button><div id="patchArea"></div>`
          : '';
      modal(
        'Görev ayrıntıları',
        `<p>${esc(t.Task)}</p>
        <p class="hint">${esc(meta.join(' · '))}</p>
        ${t.Summary ? `<p>${esc(t.Summary)}</p>` : ''}
        ${t.Error ? `<div class="errorBox">${esc(t.Error)}</div>` : ''}
        ${specBlock}
        ${branchBlock}
        <p class="hint">${esc(t.Checkpoint || t.ID)}</p>
        ${t.Files?.length ? `<p>${esc(t.Files.join(' · '))}</p>` : ''}
        ${patchControls}`,
      );
      return;
    }
    const [title, body, ok] = {
      studioRecheck: [
        'Yeniden doğrula',
        'Birleşen kopyada test ve denetim çalışır. Model kotası kullanılır.',
        'Doğrula',
      ],
      studioUndo: [
        'Değişiklikleri geri al',
        'Bu görevin değiştirdiği dosyalar kontrol edilecek. Sonradan düzenlenmiş dosya varsa işlem duracak.',
        'Geri al',
      ],
      studioBranchApply: [
        'Neon dalını uygula',
        'Temiz çalışma ağacında dal ileri sarma veya yama ile projeye uygulanacak. Korumalı dosyalar reddedilir.',
        'Uygula',
      ],
      studioBranchDelete: [
        'Neon dalını sil',
        'Yalnızca bu izole neon/* yerel dalı silinecek. Görev geçmişi korunur.',
        'Dalı sil',
      ],
      studioRun: [
        'Görev kuyruğunu başlat',
        'Bu projedeki görevler model kotası kullanır. Test komutları yerel bilgisayarda çalışır. Yalnız güvendiğin projelerde başlat.',
        'Başlat',
      ],
      studioCancel: ['Görevi iptal et', 'Bu görev kuyruktan çıkarılacak.', 'İptal et'],
      studioRetry: [
        'Görevi yeniden sıraya al',
        'Aynı görev metniyle yeni bir kuyruk kaydı oluşturulacak.',
        'Tekrarla',
      ],
      studioRestore: [
        'Kesintiden kurtar',
        'Yalnızca doğrulanmış ve projeyle uyumlu bir yama uygulanabilir.',
        'Kurtar',
      ],
    }[cmd];
    const targetText =
      cmd === 'studioBranchApply' || cmd === 'studioBranchDelete' ? t?.Branch || id || '' : id || '';
    modal(
      title,
      `<p>${esc(t?.Branch && (cmd === 'studioBranchApply' || cmd === 'studioBranchDelete') ? t.Branch : t?.Task || Root)}</p><p>${body}</p>`,
      ok,
      async () => {
        closeDialog();
        await change(cmd, { Root, Text: targetText }, 'İşlem tamamlandı.');
      },
      cmd === 'studioUndo' || cmd === 'studioBranchDelete',
    );
  }
  function projectMemory() {
    const Root = state.StudioRoot;
    const notes = state.Notes || [];
    const kindLabel = {
      karar: 'Karar',
      gorev: 'Görev',
      ekle: 'Not',
      otomatik: 'Otomatik',
    };
    const rows = notes
      .map(
        (n, i) => `<div class="noteRow">
        <span class="noteTag${n.Done ? ' done' : ''}">${esc(n.Done ? 'Tamamlandı' : kindLabel[n.Kind] || n.Kind)}</span>
        <span class="noteText">${esc(n.Text)}</span>
        <div class="noteActions">
          ${n.Kind === 'gorev' && !n.Done ? `<button class="outlined" data-cmd="memoryDone" data-slot="${i + 1}"${disabled(locked)}>Tamamla</button>` : ''}
          <button class="subtle" data-cmd="memoryDelete" data-slot="${i + 1}"${disabled(locked)}>Sil</button>
        </div>
      </div>`,
      )
      .join('');
    modal(
      'Proje hafızası',
      `<p class="hint">${esc(Root)}</p>
      <div class="noteForm">
        <select id="noteKind" aria-label="Kayıt türü">
          <option value="karar">Karar</option>
          <option value="gorev">Görev</option>
          <option value="ekle">Not</option>
        </select>
        <input id="noteText" maxlength="1500" autocomplete="off" placeholder="Proje notu, karar veya görev ekle…">
        <button type="button" class="primary" data-cmd="memoryAdd"${disabled(locked)}>Ekle</button>
      </div>
      <div class="noteList">${rows || '<div class="emptyLog">Henüz not yok.</div>'}</div>
      <p class="hint">Notlar şifrelenerek saklanır ve yeni oturumlarda bağlama eklenebilir. Hassas veri girmeyin.</p>`,
    );
  }
  function projectSettings() {
    const Root = state.StudioRoot;
    const board = state.Studio || {};
    const perm = board.Permission || 'genel';
    const defAgents = Number(board.DefaultAgents || 0);
    const modelTier = board.ModelTier || 'auto';
    const checkProfile = board.CheckProfile === 'siki' ? 'siki' : 'test';
    modal(
      'Proje ayarları',
      `<p class="hint">${esc(Root)}</p>
      <div class="row"><label for="projPerm">Terminal izinleri</label><select id="projPerm">
        ${[
          ['genel', 'Genel ayarı kullan'],
          ['normal', 'Normal izinler'],
          ['atla', 'Otomatik onayla'],
        ]
          .map(([v, lbl]) => `<option value="${v}"${perm === v ? ' selected' : ''}>${lbl}</option>`)
          .join('')}
      </select></div>
      <div class="row"><label for="projAgents">Varsayılan uzman sayısı</label><select id="projAgents">
        ${[
          [0, 'Otomatik (1–3)'],
          [1, '1 uzman (hızlı)'],
          [2, '2 uzman'],
          [3, '3 uzman'],
        ]
          .map(([v, lbl]) => `<option value="${v}"${defAgents === v ? ' selected' : ''}>${lbl}</option>`)
          .join('')}
      </select></div>
      <div class="row"><label for="projModel">Model seviyesi</label><select id="projModel">
        ${[
          ['auto', 'Otomatik seçim'],
          ['low', 'Hızlı (low)'],
          ['medium', 'Dengeli (medium)'],
          ['high', 'Yüksek (high)'],
        ]
          .map(([v, lbl]) => `<option value="${v}"${modelTier === v ? ' selected' : ''}>${lbl}</option>`)
          .join('')}
      </select></div>
      <div class="row"><label for="projCheck">Doğrulama seviyesi</label><select id="projCheck">
        ${[
          ['test', 'Standart (testler)'],
          ['siki', 'Sıkı (test + vet/lint/typecheck)'],
        ]
          .map(([v, lbl]) => `<option value="${v}"${checkProfile === v ? ' selected' : ''}>${lbl}</option>`)
          .join('')}
      </select></div>
      <label class="row optLabel">Otomasyon (Auto, kuyruk ve Swarm)<input id="projAuto" type="checkbox"${!board.Blocked ? ' checked' : ''}></label>
      <label class="row optLabel">Otomatik proje hafızası<input id="projMemory" type="checkbox"${!board.NoMemory ? ' checked' : ''}></label>
      <label class="row optLabel">MCP kuyruk ve inceleme erişimi<input id="projMcp" type="checkbox"${board.AllowMCP ? ' checked' : ''}></label>
      <label class="row optLabel">Statik sayfalarda görsel doğrulama<input id="projVisual" type="checkbox"${!board.NoVisual ? ' checked' : ''}></label>
      <label class="row optLabel">Kuyrukta hata olursa sıradaki göreve geç<input id="projContinue" type="checkbox"${board.ContinueOnError ? ' checked' : ''}></label>
      <p class="hint">Bu ayarlar proje klasörünün dışında, Windows hesabına özel olarak şifreli saklanır.</p>`,
      'Kaydet',
      async () => {
        const params = {
          Root,
          Text: $('projPerm').value,
          DefaultAgents: Number($('projAgents').value || 0),
          ModelTier: $('projModel').value,
          CheckProfile: $('projCheck').value,
          Blocked: !$('projAuto').checked,
          NoMemory: !$('projMemory').checked,
          AllowMCP: $('projMcp').checked,
          NoVisual: !$('projVisual').checked,
          ContinueOnError: $('projContinue').checked,
        };
        closeDialog();
        await change('projectSettings', params, 'Proje ayarları kaydedildi.');
      },
    );
  }
  let cleanSeq = 0;
  function loadCleanPreview(all) {
    const Root = state.StudioRoot;
    const seq = ++cleanSeq;
    const el = $('cleanSummary');
    if (el) el.textContent = 'Hesaplanıyor…';
    rpc('studioCleanPreview', { Root, Value: all })
      .then((rep) => {
        if (seq !== cleanSeq) return;
        const target = $('cleanSummary');
        if (target) target.textContent = formatCleanup(rep);
      })
      .catch((e) => {
        if (seq !== cleanSeq) return;
        const target = $('cleanSummary');
        if (target) target.textContent = e.message;
      });
  }
  function studioClean() {
    const Root = state.StudioRoot;
    modal(
      'Disk temizliği',
      `<p class="hint">${esc(Root)}</p>
      <p id="cleanSummary">Hesaplanıyor…</p>
      <label class="row optLabel">Eski başarısız çalışma alanlarını ve daha fazla kontrol noktasını da temizle<input id="cleanAll" type="checkbox"></label>
      <p class="hint">Çalışan oturumlar, kesilen görevler ve geçerli HEAD için geri alınabilir yamalar korunur.</p>`,
      'Temizle',
      async () => {
        const Value = Boolean($('cleanAll')?.checked);
        closeDialog();
        await change('studioClean', { Root, Value }, 'Temizlik tamamlandı.');
      },
    );
    loadCleanPreview(false);
  }
  function backups() {
    const entries = state.Backups || [];
    const list = entries
      .map(
        (x) => `<div class="recoveryRow">
      <div title="${esc(x.Project)}"><strong>${esc(projectTitle(x.Project))} · ${esc(x.ID.slice(0, 8))}</strong>
      <p>${esc(stamp(x.When))} · ${esc(x.Model || 'Varsayılan model')} · ${esc(x.Changes)} dosya</p></div>
      <button data-cmd="recover" data-id="${esc(x.ID)}" class="outlined"${disabled(locked || state.Editing || !count())}>Aç</button>
    </div>`,
      )
      .join('');
    modal(
      'Kota geçişi yedekleri',
      '<p>Son 12 konuşma yedeği bu Windows hesabıyla şifrelenir. Konuşma duruyorsa mevcut kayıt açılır. Eksikse yedekten geri yüklenir.</p>' +
        (list || '<div class="emptyLog">Henüz yedek yok.</div>') +
        '<p class="hint">Dosya değişiklikleri geri alınmaz. Açılan terminal otomatik mesaj göndermez ve normal araç izinlerini kullanır.</p>',
    );
  }
  function draw() {
    const cmd = document.activeElement?.dataset?.cmd,
      slot = document.activeElement?.dataset?.slot;
    $('count').textContent = known ? count() + ' / 3' : '– / 3';
    $('gauges').innerHTML =
      gauge('Short', '5 saatlik kota', 'clock', 'short', '#7bf3ce', '#24c8b9') +
      gauge('Weekly', 'Haftalık kota', 'calendar', 'weekly', '#c3aeff', '#8f77fb');
    $('eye').innerHTML =
      icon(state.Prefs.Reveal ? 'eyeOff' : 'eye') +
      '<span>' +
      (state.Prefs.Reveal ? 'Adresleri gizle' : 'Adresleri göster') +
      '</span>';
    $('eye').title = state.Prefs.Reveal ? 'Adresleri gizle' : 'Adresleri göster';
    $('eye').disabled = locked || !count();
    $('add').hidden = count() === 3;
    $('add').disabled = !known || locked || state.Busy;
    $('accounts').innerHTML = [1, 2, 3].map(account).join('');
    $('refresh').disabled = fetching || locked;
    $('refresh').classList.toggle('loading', fetching);
    drawSwitch();
    drawTerminal();
    drawSessions();
    drawStudio();
    updateTime();
    if (cmd && !$('dialog').open && $('menu').hidden && document.activeElement === document.body) {
      document
        .querySelector('[data-cmd="' + cmd + '"]' + (slot ? '[data-slot="' + slot + '"]' : ''))
        ?.focus({ preventScroll: true });
    }
  }

  let revision = 0;
  function setState(s) {
    if (!s) return;
    state = s;
    known = true;
    draw();
  }
  async function refresh() {
    if (fetching || locked) {
      dirty = true;
      return;
    }
    fetching = true;
    dirty = false;
    const old = revision;
    $('refresh').classList.add('loading');
    $('refresh').disabled = true;
    updateTime();
    try {
      const res = await rpc('refresh');
      if (old === revision) {
        cards = res.Cards;
        updated = res.Time;
        setState(res.State);
      } else dirty = true;
    } catch (e) {
      notify(e.message, true);
    } finally {
      fetching = false;
      nextRefresh = Date.now() + state.Prefs.Refresh * 1000;
      $('refresh').disabled = locked;
      $('refresh').classList.remove('loading');
      updateTime();
      if (dirty && !locked) refresh();
    }
  }
  async function check() {
    if (locked) return;
    const before = revision;
    try {
      const s = await rpc('state');
      if (before !== revision || locked) return;
      if (JSON.stringify(s) !== JSON.stringify(state)) {
        const changed =
          JSON.stringify(state.Bound) !== JSON.stringify(s.Bound) ||
          state.Active !== s.Active ||
          (s.Events?.[0]?.Kind === 'bound' && s.Events[0].When !== state.Events?.[0]?.When);
        setState(s);
        if (changed) refresh();
      }
    } catch (e) {
      notify(e.message, true);
    }
  }
  function applyGroup(next) {
    group = next;
    for (const b of document.querySelectorAll('.seg button'))
      b.setAttribute('aria-pressed', String((group === 'Gemini') === (b.dataset.cmd === 'gemini')));
    draw();
  }
  async function change(action, params = {}, message = '', reload = false) {
    if (locked) return;
    locked = true;
    revision++;
    draw();
    try {
      let s = await rpc(action, params);
      if (action === 'connect' || action === 'renew' || action === 'remove') {
        cards[params.Slot - 1] = {};
        updated = 0;
      }
      setState(s);
      if (message) notify(message);
      if (reload) dirty = true;
      if (action === 'prefs') nextRefresh = Date.now() + state.Prefs.Refresh * 1000;
      return true;
    } catch (e) {
      notify(e.message, true);
      if (action === 'connect' || action === 'renew') dirty = true;
      return false;
    } finally {
      locked = false;
      draw();
      if (dirty) refresh();
    }
  }
  function closeMenu(restore = false) {
    $('menu').hidden = true;
    if (menuBtn) {
      menuBtn.removeAttribute('aria-expanded');
      if (restore) menuBtn.focus();
    }
    menuBtn = null;
  }
  function showMenu(anchor, items) {
    if (menuBtn === anchor) {
      closeMenu();
      return;
    }
    closeMenu();
    const m = $('menu');
    menuBtn = anchor;
    anchor.setAttribute('aria-expanded', 'true');
    m.innerHTML = items
      .filter(Boolean)
      .map((x) =>
        typeof x === 'string'
          ? '<hr>'
          : `<button role="menuitem" data-cmd="${x[0]}" data-slot="${x[3] || 0}"${disabled(x[4])} class="${x[5] ? 'red' : ''}">${icon(x[1])}<span>${esc(x[2])}</span></button>`,
      )
      .join('');
    m.hidden = false;
    const r = anchor.getBoundingClientRect();
    m.style.left =
      Math.max(10, Math.min(innerWidth - m.offsetWidth - 10, r.right - m.offsetWidth)) + 'px';
    m.style.top =
      Math.max(
        8,
        r.bottom + m.offsetHeight + 9 > innerHeight ? r.top - m.offsetHeight - 5 : r.bottom + 5,
      ) + 'px';
    m.querySelector('button:not(:disabled)')?.focus({ preventScroll: true });
  }
  function modal(title, body, ok = '', fn = null, red = false) {
    const d = $('dialog');
    actionFn = fn;
    d.innerHTML = `<div class="modalHead"><h2 id="dTitle">${esc(title)}</h2><button data-cmd="close" aria-label="Kapat" class="square">${icon('x')}</button></div>
 ${body}
 <div id="dError" class="errorText" role="alert" hidden></div>
 ${ok ? `<div class="actions"><button class="subtle" data-cmd="close">Vazgeç</button><button class="${red ? 'danger' : 'primary'}" data-cmd="confirm">${esc(ok)}</button></div>` : ''}`;
    if (!d.open) d.showModal();
  }
  function closeDialog() {
    $('dialog').close();
    actionFn = null;
    lastPatchText = '';
    lastReportMd = '';
    paletteItems = [];
    paletteIdx = 0;
  }
  function buildPaletteActions() {
    const root = state.StudioRoot;
    const board = state.Studio || {};
    const items = [];
    const add = (label, meta, run) => items.push({ label, meta, run });
    if (!board.Blocked) add('Yeni görev ekle', 'N', () => studioNew());
    if (root) {
      if (!board.Blocked && (board.Tasks || []).some((t) => t.Phase === 'sırada')) {
        add('Görev kuyruğunu başlat', 'Kuyruk', () => studioAction('studioRun', ''));
      }
      if (!board.Blocked && count()) {
        add('Yerel değişiklikleri denetle', 'İnceleme', () => studioReview());
      }
      add('Proje hafızası', 'Hafıza', () => projectMemory());
      add('Proje ayarları', 'Ayarlar', () => projectSettings());
      add('Disk temizliği', 'Temizle', () => studioClean());
    }
    add('Proje ve kullanım raporu', 'Rapor', () => studioReport());
    add('Sistem durumu (Doktor)', 'Tanı', () => studioDoctor());
    add('Kotaları yenile', 'Ctrl+R', () => refresh());
    add('Panel ayarları', 'Genel', () => settings());
    add('Son etkinlikler', 'Geçmiş', () => history());
    if (count() && !state.Editing) add('Terminali aç', 'Oturum', () => launch(false));
    if (count() && !state.Busy) {
      add(state.Auto ? 'Otomatik geçişi kapat' : 'Otomatik geçişi aç', 'Kota', () =>
        change('auto', { Value: !state.Auto }, state.Auto ? 'Otomatik geçiş kapatıldı.' : 'Otomatik geçiş açıldı.'),
      );
    }
    for (let n = 1; n <= 3; n++) {
      if (state.Bound?.[n - 1] && n !== state.Active && !state.Busy) {
        add(name(n) + ' hesabına geç', 'Hesap ' + n, () =>
          change('select', { Slot: n }, name(n) + ' etkinleştirildi.'),
        );
      }
    }
    (state.Prefs?.Recent || []).forEach((p, idx) => {
      if (idx > 0) {
        add('Projeye geç: ' + projectTitle(p), p, () => change('recent', { Slot: idx }));
      }
    });
    return items;
  }
  function renderPaletteList(query = '') {
    const q = String(query || '').trim().toLowerCase();
    const all = buildPaletteActions();
    paletteItems = q
      ? all.filter((x) => (x.label + ' ' + x.meta).toLowerCase().includes(q))
      : all;
    if (paletteIdx >= paletteItems.length) paletteIdx = Math.max(0, paletteItems.length - 1);
    const list = $('paletteList');
    if (!list) return;
    list.innerHTML = paletteItems.length
      ? paletteItems
          .map(
            (item, i) =>
              `<button type="button" class="paletteItem${i === paletteIdx ? ' active' : ''}" data-cmd="paletteRun" data-index="${i}"><span>${esc(item.label)}</span><small>${esc(item.meta)}</small></button>`,
          )
          .join('')
      : '<div class="emptyLog">Eşleşen komut yok.</div>';
  }
  function runPaletteItem(idx) {
    const item = paletteItems[idx];
    if (!item) return;
    closeDialog();
    item.run();
  }
  function openPalette() {
    closeMenu();
    paletteIdx = 0;
    modal(
      'Hızlı komutlar',
      `<input id="paletteSearch" type="search" autocomplete="off" placeholder="Komut, proje veya hesap ara…" aria-label="Hızlı komut ara"><div id="paletteList" class="paletteList"></div><p class="hint">↑/↓ ile seç, Enter ile çalıştır, Esc ile kapat.</p>`,
    );
    renderPaletteList('');
    $('paletteSearch')?.focus();
  }
  function settings() {
    modal(
      'Panel ayarları',
      `<div class="row"><label for="frequency">Kotaları yenile</label><select id="frequency">
 ${[
   [30, '30 saniyede bir'],
   [60, 'Dakikada bir'],
   [120, '2 dakikada bir'],
   [300, '5 dakikada bir'],
   [0, 'Elle'],
 ]
   .map(
     ([v, label]) =>
       `<option value="${v}" ${state.Prefs.Refresh === v ? 'selected' : ''}>${label}</option>`,
   )
   .join('')}</select></div>
 <label class="row optLabel">E-posta adreslerini göster<input id="showMail" type="checkbox" ${state.Prefs.Reveal ? 'checked' : ''}></label>
 <label class="row optLabel"><span>Bildirim alanında Neon simgesi</span><input id="showTray" type="checkbox" ${state.Tray ? 'checked' : ''}></label>
 <label class="row optLabel">Oturumları hesaplara dengeli dağıt<input id="balance" type="checkbox" ${!state.Prefs.NoBalance ? 'checked' : ''}></label>
 <label class="row optLabel">Eşit yükte kotası yüksek hesabı seç<input id="preferQuota" type="checkbox" ${state.Prefs.PreferQuota ? 'checked' : ''}></label>
 <label class="row optLabel">Kota geçişlerinde şifreli yedek al<input id="backup" type="checkbox" ${!state.Prefs.NoBackup ? 'checked' : ''}></label>
 <label class="row optLabel">Windows bildirimleri<input id="alerts" type="checkbox" ${!state.Prefs.Muted ? 'checked' : ''}></label>
 <p class="hint">Bildirimler için Neon simgesi açık olmalı. Dengeli dağıtım otomatik geçiş açıkken çalışır.</p>

 <div class="row"><div><strong>AI kredileri</strong><p>Neon oturumlarında ek harcama kapalı başlar.</p></div>${icon('shield')}</div>
 `,
      'Kaydet',
      async () => {
        const params = {
          Seconds: Number($('frequency').value),
          Value: $('showMail').checked,
          NoBalance: !$('balance').checked,
          PreferQuota: $('preferQuota').checked,
          NoBackup: !$('backup').checked,
          Muted: !$('alerts').checked,
        };
        const tray = $('showTray').checked;
        closeDialog();
        if (!(await change('prefs', params, 'Ayarlar kaydedildi.'))) return;
        if (tray !== Boolean(state.Tray)) await change('tray', { Value: tray });
      },
    );
  }
  function history() {
    const rows = state.Events || [];
    const desc = (e) => {
      const n = 'Hesap ' + e.Slot;
      return (
        {
          empty: n + ' kotası tükendi',
          bound: n + ' bağlandı',
          selected: n + ' seçildi',
          switched: 'Hesap ' + e.Previous + ' → Hesap ' + e.Slot + ' geçişi',
          renamed: n + ' adı değişti',
          removed: n + ' kaldırıldı',
          autoOn: 'Otomatik geçiş açıldı',
          autoOff: 'Otomatik geçiş kapatıldı',
        }[e.Kind] || 'Hesap güncellendi'
      );
    };
    modal(
      'Son etkinlikler',
      rows.length
        ? rows
            .map(
              (e) =>
                `<div class="historyItem"><span>${icon(e.Kind === 'switched' ? 'swap' : 'history')}${esc(desc(e))}</span><small>${stamp(e.When)}</small></div>`,
            )
            .join('')
        : '<div class="emptyLog">' +
            icon('history') +
            '<p>Henüz etkinlik yok. Hesap değişiklikleri ve otomatik geçişler burada görünecek.</p></div>',
    );
  }
  function connect(n, renew = false) {
    const existing = state.Bound[n - 1];
    const note =
      n === 1
        ? 'Bu profil normal Antigravity oturumuyla ortaktır. Google hesabını değiştirirsen normal agy girişi de değişir.'
        : 'Antigravity bu hesap için ayrı bir yerel oturum kullanır.';
    modal(
      renew ? 'Google girişini yenile' : 'Google hesabı ekle',
      `<p><strong>${esc(name(n))}</strong> için ${renew ? 'Google giriş ekranı açılacak.' : 'kayıtlı bir CLI oturumu varsa kullanılacak. Aksi halde Google giriş ekranı açılacak.'}</p>
    <p>${note} Konuşma geçmişini tüm bağlı hesaplar kullanabilir.</p>
    ${existing ? '' : '<label class="optLabel">Farklı bir hesapla giriş yap<input type="checkbox" id="fresh"></label>'}
    <p class="hint">Şifreni ve doğrulama kodunu yalnızca Google’ın giriş ekranına yaz. Aynı Google hesabı iki yuvaya bağlanamaz.</p>`,
      renew ? 'Girişi yenile' : 'Devam et',
      async () => {
        const fresh = renew || $('fresh')?.checked;
        modal(
          'Google girişi',
          `<div class="emptyLog"><i class="loading">${icon('refresh')}</i><p>Girişi Antigravity penceresinde tamamla. İptal etmek için o pencereyi kapatabilirsin.</p></div>`,
        );
        const ok = await change(fresh ? 'renew' : 'connect', { Slot: n }, '', true);
        const waitingForLogin = $('dialog').open && $('dTitle').textContent === 'Google girişi';
        if (waitingForLogin) closeDialog();
        if (ok && waitingForLogin && !existing) {
          modal(
            'Hesap ' + n + ' bağlandı',
            `<p>Yeni bir Antigravity profiliyse ilk açılışı bir kez tamamla. Hesabı etkinleştir, proje klasörünü seç ve <strong>Terminali aç</strong> düğmesine bas.</p>
         <p>Veri paylaşımını kapalı tutmak için ilk ekrandaki izin kutusunu boş bırak. <strong>/config</strong> içinde <strong>Enable Telemetry</strong> ayarını kontrol edebilirsin.</p>
         <p class="hint">Kota geçişinin bu ekranda beklememesi için ilk kurulumu tamamladıktan sonra <strong>/exit</strong> ile çık.</p>`,
            state.Active === n ? 'Tamam' : 'Bu hesabı etkinleştir',
            () => {
              closeDialog();
              if (state.Active !== n) change('select', { Slot: n }, name(n) + ' etkinleştirildi.');
            },
          );
        } else if (ok) notify('Hesap ' + n + ' bağlandı.');
      },
    );
  }
  async function launch(resume) {
    if (!state.Prefs.Recent?.length) {
      if (!(await change('pick')) || !state.Prefs.Recent?.length) return;
    }
    await change('launch', { Value: resume }, 'Neon terminali açılıyor…');
  }
  function act(b) {
    const cmd = b.dataset.cmd,
      n = Number(b.dataset.slot || 0);
    const blocked = state.Busy || locked;
    if (cmd === 'more') {
      showMenu(b, [
        n !== state.Active && card(n).Ready && ['select', 'swap', 'Etkinleştir', n, blocked],
        ['rename', 'edit', 'Adı düzenle', n, blocked],
        ['renew', 'refresh', 'Girişi yenile', n, blocked],
        'line',
        ['remove', 'remove', 'Hesabı kaldır', n, blocked, true],
      ]);
      return;
    }
    if (cmd === 'recent') {
      const items = state.Prefs.Recent.map((path, i) => ({ path, i, pinned: isPinned(path) }));
      const ordered = [...items.filter((x) => x.pinned), ...items.filter((x) => !x.pinned)];
      const activePinned = state.Prefs.Recent.length && isPinned(state.Prefs.Recent[0]);
      showMenu(b, [
        ['pick', 'folder', 'Yeni klasör seç'],
        state.Prefs.Recent.length && [
          'pinProject',
          'check',
          activePinned ? 'Sabitlemeyi kaldır' : 'Projeyi sabitle',
          0,
        ],
        'line',
        ...ordered.map((x) => ['project', 'folder', (x.pinned ? '★ ' : '') + x.path, x.i]),
        'line',
        ['forget', 'remove', 'Seçimi listeden kaldır', 0],
      ]);
      return;
    }
    if (cmd === 'launchMenu') {
      showMenu(b, [
        ['launch', 'terminal', 'Yeni oturum'],
        ['resume', 'history', 'Son konuşmayı sürdür'],
      ]);
      return;
    }
    closeMenu();
    switch (cmd) {
      case 'palette':
        openPalette();
        break;
      case 'paletteRun':
        runPaletteItem(Number(b.dataset.index || 0));
        break;
      case 'dictate': {
        const field = $('workText');
        if (!field || !$('dialog').open) break;
        field.focus();
        rpc('dictate').catch((e) => notify(e.message, true));
        break;
      }
      case 'studioNew':
        studioNew();
        break;
      case 'studioTemplateDelete': {
        const sel = $('workTpl');
        const idx = sel && sel.value !== '' ? Number(sel.value) : -1;
        const tpl = (state.Studio?.Templates || [])[idx];
        if (!tpl) break;
        change(
          'studioTemplateDelete',
          { Root: state.StudioRoot, Name: tpl.Name },
          'Şablon silindi.',
        ).then((ok) => {
          if (ok && $('dialog').open) studioNew();
        });
        break;
      }
      case 'studioPause':
        change(cmd, { Root: state.StudioRoot }, 'Kuyruk mevcut görevden sonra duracak.');
        break;
      case 'studioPrioritize':
        change(
          'studioMove',
          { Root: state.StudioRoot, ID: b.dataset.id, Text: 'one' },
          'Görev sırada öne alındı.',
        );
        break;
      case 'studioEdit':
        studioEdit(b.dataset.id);
        break;
      case 'studioPatch': {
        const area = $('patchArea');
        if (area) area.innerHTML = '<p class="hint">Yama okunuyor…</p>';
        rpc('studioPatch', { Root: state.StudioRoot, Text: b.dataset.id })
          .then((res) => {
            if ($('patchArea') === area && area)
              area.innerHTML = renderDiff(res.Patch, res.Truncated, res.Files);
          })
          .catch((e) => {
            if ($('patchArea') === area && area)
              area.innerHTML = `<div class="errorBox">${esc(e.message)}</div>`;
          });
        break;
      }
      case 'copyPatch': {
        if (!lastPatchText) break;
        const done = () => notify('Yama panoya kopyalandı.');
        if (navigator.clipboard?.writeText) {
          navigator.clipboard
            .writeText(lastPatchText)
            .then(done)
            .catch(() => notify('Panoya kopyalanamadı.', true));
        } else {
          notify('Pano API bu ortamda kullanılamıyor.', true);
        }
        break;
      }
      case 'copyReport': {
        if (!lastReportMd) break;
        const done = () => notify('Rapor Markdown olarak panoya kopyalandı.');
        if (navigator.clipboard?.writeText) {
          navigator.clipboard
            .writeText(lastReportMd)
            .then(done)
            .catch(() => notify('Panoya kopyalanamadı.', true));
        } else {
          notify('Pano API bu ortamda kullanılamıyor.', true);
        }
        break;
      }
      case 'studioFilter':
        taskFilter = b.dataset.filter || 'all';
        drawStudio();
        break;
      case 'studioPrune':
        modal(
          'Biten görevleri temizle',
          '<p>Tamamlanan, başarısız, iptal edilen, geri alınan ve değişiklik üretmeyen görev kayıtları listeden silinecek. Sıradaki ve kesilen görevler korunur.</p>',
          'Temizle',
          async () => {
            closeDialog();
            await change('studioPrune', { Root: state.StudioRoot }, 'Biten görevler temizlendi.');
          },
          true,
        );
        break;
      case 'studioDoctor':
        studioDoctor();
        break;
      case 'studioDoctorFix':
        runDoctorFix(b.dataset.fix || 'all');
        break;
      case 'studioReport':
        studioReport();
        break;
      case 'studioReview':
        studioReview();
        break;
      case 'pinProject': {
        const msg = isPinned(state.Prefs.Recent[n]) ? 'Sabitleme kaldırıldı.' : 'Proje sabitlendi.';
        change('pin', { Slot: n }, msg);
        break;
      }
      case 'studioUndo':
      case 'studioBranchApply':
      case 'studioBranchDelete':
      case 'studioRun':
      case 'studioCancel':
      case 'studioRecheck':
      case 'studioRestore':
      case 'studioRetry':
      case 'studioInspect':
        studioAction(cmd, b.dataset.id);
        break;
      case 'studioClean':
        studioClean();
        break;
      case 'projectMemory':
        projectMemory();
        break;
      case 'projectSettings':
        projectSettings();
        break;
      case 'memoryAdd': {
        const Text = $('noteText')?.value.trim() || '';
        if (!Text) {
          $('noteText')?.focus();
          break;
        }
        const Kind = $('noteKind')?.value || 'karar';
        change('memoryAdd', { Root: state.StudioRoot, Kind, Text }, 'Not eklendi.').then((ok) => {
          if (ok && $('dialog').open) {
            projectMemory();
            $('noteText')?.focus();
          }
        });
        break;
      }
      case 'memoryDone':
        change('memoryDone', { Root: state.StudioRoot, Slot: n }, 'Görev tamamlandı.').then((ok) => {
          if (ok && $('dialog').open) projectMemory();
        });
        break;
      case 'memoryDelete':
        change('memoryDelete', { Root: state.StudioRoot, Slot: n }, 'Not silindi.').then((ok) => {
          if (ok && $('dialog').open) projectMemory();
        });
        break;
      case 'versionCheck':
        change(cmd, {}, 'Sürüm kontrol edildi.');
        break;
      case 'timeline':
        modal(
          'Proje geçmişi',
          '<div class="timeline">' +
            ((state.Studio?.History || [])
              .map(
                (h) =>
                  `<p><small>${esc(new Date(h.When).toLocaleString('tr-TR'))} · ${esc(h.ID.slice(-6))}</small><br>${esc(h.Label)}</p>`,
              )
              .join('') || '<p>Henüz kayıt yok.</p>') +
            '</div>',
        );
        break;
      case 'refresh':
        refresh();
        break;
      case 'sessions':
        $('sessions').focus({ preventScroll: true });
        $('sessions').scrollIntoView({ block: 'start' });
        break;
      case 'backups':
        backups();
        break;
      case 'recover':
        closeDialog();
        change('recover', { Text: b.dataset.id }, 'Konuşma açılıyor…');
        break;
      case 'history':
        history();
        break;
      case 'settings':
        settings();
        break;
      case 'info':
        modal(
          'Kalan kota nasıl hesaplanır?',
          `<p>Halkalar, seçilen model grubundaki bağlı hesapların kalan yüzde ortalamasını gösterir. Her hesaba eşit ağırlık verilir.</p><p>Bir hesabın beş saatlik veya haftalık kotası tükenirse otomatik geçiş açıkken sıradaki uygun hesaba geçilir. Tüm hesaplar doluysa yenilenme sonrasında <strong>neon devam</strong> ile çalışmayı sürdürebilirsin.</p><p class="hint">Model grubu seçimi yalnızca gösterilen kotaları değiştirir. Antigravity’de model seçmek için <strong>/model</strong> kullan.</p>`,
        );
        break;
      case 'gemini':
        applyGroup('Gemini');
        break;
      case 'other':
        applyGroup('Other');
        break;
      case 'auto':
        change(
          'auto',
          { Value: !state.Auto },
          state.Auto ? 'Otomatik geçiş kapatıldı.' : 'Otomatik geçiş açıldı.',
        );
        break;
      case 'eye':
        change('prefs', { Seconds: state.Prefs.Refresh, Value: !state.Prefs.Reveal });
        break;
      case 'add':
        connect(n || state.Bound.indexOf(false) + 1);
        break;
      case 'renew':
        connect(n, true);
        break;
      case 'remove':
        modal(
          'Hesabı kaldır',
          `<p><strong>${esc(name(n))}</strong> Neon’dan çıkarılacak. Google oturumu, abonelik ve kayıtlı konuşmalar korunacak.</p><p>${count() === 1 ? 'Son hesabı kaldırırsan terminali açmadan önce tekrar bir hesap bağlaman gerekir.' : n === state.Active ? 'Diğer bağlı hesaplardan biri etkin olacak.' : 'İstediğin zaman yeniden bağlayabilirsin.'}</p>`,
          'Kaldır',
          () => {
            closeDialog();
            change('remove', { Slot: n }, 'Hesap Neon’dan kaldırıldı.', true);
          },
          true,
        );
        break;
      case 'rename':
        modal(
          'Hesap adını düzenle',
          `<label for="nickname">Panelde görünen ad</label><input id="nickname" maxlength="30" autocomplete="off" placeholder="Hesap ${n}" value="${esc(state.Names[n - 1])}"><p class="hint">Bu ad yalnızca Neon’da kullanılır. Varsayılan ada dönmek için alanı boş bırakabilirsin.</p>`,
          'Kaydet',
          () => {
            let text = $('nickname').value.trim();
            closeDialog();
            change('rename', { Slot: n, Text: text }, 'Hesap adı güncellendi.');
          },
        );
        $('nickname').focus();
        $('nickname').select();
        break;
      case 'select':
        change('select', { Slot: n }, name(n) + ' etkinleştirildi.');
        break;
      case 'pick':
        change('pick');
        break;
      case 'project':
        change('recent', { Slot: n });
        break;
      case 'forget':
        change('forget', { Slot: n }, 'Klasör son projelerden kaldırıldı.');
        break;
      case 'launch':
        launch(false);
        break;
      case 'resume':
        launch(true);
        break;
      case 'close':
        closeDialog();
        break;
      case 'confirm':
        actionFn?.();
        break;
    }
  }
  document.addEventListener('click', (e) => {
    const b = e.target.closest('button[data-cmd]');
    if (b && !b.disabled) {
      act(b);
      return;
    }
    if (!e.target.closest('#menu')) closeMenu();
    if (e.target === $('dialog')) {
      const r = e.target.getBoundingClientRect();
      if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom)
        closeDialog();
    }
  });
  document.addEventListener('change', (e) => {
    if (e.target.id === 'cleanAll') loadCleanPreview(Boolean(e.target.checked));
    if (e.target.id === 'workTpl') {
      const idx = e.target.value !== '' ? Number(e.target.value) : -1;
      const tpl = (state.Studio?.Templates || [])[idx];
      const delBtn = $('tplDelBtn');
      if (delBtn) delBtn.disabled = !tpl;
      if (tpl) {
        if ($('workText')) $('workText').value = tpl.Task || '';
        if ($('workAgents')) $('workAgents').value = String(tpl.Agents || 0);
        if ($('workBranch')) $('workBranch').checked = Boolean(tpl.BranchOnly);
      }
    }
    if (e.target.id === 'workSaveTpl') {
      const wrap = $('tplNameWrap');
      if (wrap) {
        wrap.hidden = !e.target.checked;
        if (e.target.checked) $('workTplName')?.focus();
      }
    }
  });
  document.addEventListener('input', (e) => {
    if (e.target.id === 'taskSearch') {
      taskQuery = e.target.value;
      const list = $('workList');
      if (list) list.innerHTML = renderWorkRows(state.Studio?.Tasks || [], state.Studio || {});
    }
    if (e.target.id === 'paletteSearch') {
      paletteIdx = 0;
      renderPaletteList(e.target.value);
    }
  });
  document.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      openPalette();
      return;
    }
    if ((e.ctrlKey && e.key.toLowerCase() === 'r') || e.key === 'F5') {
      e.preventDefault();
      refresh();
    }
    if (e.key === 'Escape' && !$('menu').hidden) {
      e.preventDefault();
      closeMenu(true);
    }
    if (e.target.id === 'paletteSearch' && paletteItems.length) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        paletteIdx = (paletteIdx + (e.key === 'ArrowDown' ? 1 : -1) + paletteItems.length) % paletteItems.length;
        renderPaletteList(e.target.value);
        return;
      }
      if (e.key === 'Enter') {
        e.preventDefault();
        runPaletteItem(paletteIdx);
        return;
      }
    }
    if (e.key === 'Enter' && e.target.id === 'nickname') {
      e.preventDefault();
      actionFn?.();
    }
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter' && e.target.id === 'workText') {
      e.preventDefault();
      actionFn?.();
    }
    if (e.key === 'Enter' && e.target.id === 'noteText') {
      e.preventDefault();
      $('dialog').querySelector('[data-cmd="memoryAdd"]')?.click();
    }
    if (['ArrowUp', 'ArrowDown'].includes(e.key) && !$('menu').hidden) {
      const buttons = Array.from($('menu').querySelectorAll('button:enabled'));
      e.preventDefault();
      buttons[
        (buttons.indexOf(document.activeElement) + (e.key === 'ArrowDown' ? 1 : -1) + buttons.length) %
          buttons.length
      ]?.focus();
    }
    const tag = e.target?.tagName;
    const typing = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.target?.isContentEditable;
    if (!typing && !e.ctrlKey && !e.metaKey && !e.altKey && !$('dialog').open && $('menu').hidden) {
      if (e.key === '/' && $('taskSearch')) {
        e.preventDefault();
        $('taskSearch').focus();
      } else if (e.key.toLowerCase() === 'n' && state.StudioRoot && !state.Studio?.Blocked && !locked) {
        e.preventDefault();
        studioNew();
      }
    }
  });
  window.addEventListener('resize', () => closeMenu());
  window.addEventListener('scroll', () => closeMenu());
  document.addEventListener('dragover', (e) => e.preventDefault());
  document.addEventListener('drop', (e) => e.preventDefault());
  window.addEventListener('focus', () => {
    if (known && !locked) check();
  });
  window.neonRefresh = refresh;
  draw();
  rpc('state')
    .then((s) => setState(s))
    .catch((e) => notify(e.message, true))
    .finally(refresh);
  setInterval(() => {
    if (!known || locked) return;
    updateTime();
    if (!fetching && state.Prefs.Refresh && Date.now() >= nextRefresh) refresh();
  }, 1000);
  setInterval(check, 3000);
})();
