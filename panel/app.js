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
    dirty = false;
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
 ${s.ETA?.[group] > 0 ? '<small class="forecast">Bu hızla yaklaşık ' + esc(s.ETA[group]) + ' dk kaldı</small>' : ''}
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
      path = recent[0] || '';
    $('terminal').innerHTML =
      `<div class="launchTitle"><i>${icon('terminal')}</i><div><h3>Antigravity CLI</h3><p>${state.Editing ? 'Hesap işlemi sürüyor' : state.Pending ? 'Yarım kalan görev var' : state.Busy ? 'Yeni bir terminal daha açabilirsin' : 'Seçilen projede çalışmaya başla'}</p></div></div>
 <div class="folder"><button data-cmd="pick" title="${esc(path || 'Proje klasörü seç')}" ${disabled(locked)}>${icon('folder')}<span dir="auto">${esc(path || 'Proje klasörü seç')}</span></button>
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
  function drawStudio() {
    const root = state.StudioRoot,
      board = state.Studio || {},
      items = board.Tasks || [];
    const waiting = items.filter((t) => t.Phase === 'sırada').length;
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
    const list = items
      .slice()
      .reverse()
      .map((t) => {
        const action = {
          sırada: ['studioCancel', 'İptal'],
          tamamlandı: ['studioUndo', 'Geri al'],
          kesildi: t.Files?.length
            ? ['studioRestore', 'Kurtar']
            : t.Workspace
              ? ['studioRecheck', 'Doğrula']
              : ['studioCancel', 'İptal'],
          başarısız: t.Workspace ? ['studioRecheck', 'Doğrula'] : null,
        }[t.Phase];
        return `<div class="workRow"><span class="workPhase">${esc(t.Phase)}</span><div><strong>${esc(t.Task)}</strong><small>${esc(t.Files?.length ? t.Files.join(' · ') : t.ID)}</small></div><button data-cmd="studioInspect" data-id="${esc(t.ID)}" class="subtle">İncele</button>${action ? `<button class="outlined" data-cmd="${action[0]}" data-id="${esc(t.ID)}"${disabled(locked)}>${action[1]}</button>` : ''}</div>`;
      })
      .join('');
    $('studio').innerHTML =
      `<div class="workHead"><div><h3>Görev merkezi <small>4.0</small></h3><p title="${esc(root)}">${esc(root ? projectTitle(root) + ' · ' + label : 'Başlamak için Git projesi seç')}</p></div>
    <button data-cmd="timeline" class="subtle">${icon('history')}Geçmiş</button>
    <button data-cmd="studioNew" class="outlined"${disabled(locked || board.Blocked)}>${icon('plus')}Görev ekle</button>
    ${active && !board.Paused ? '<button data-cmd="studioPause" class="outlined">Duraklat</button>' : `<button data-cmd="studioRun" class="primary"${disabled(locked || !waiting || board.Blocked)}>Kuyruğu başlat</button>`}</div>
    ${list ? '<div class="workList">' + list + '</div>' : ''}
    <div class="workFoot"><span>${release?.Newer ? 'Yeni sürüm yayımlandı · ' + esc(release.Version) : release?.Checked ? 'GitHub sürümü · ' + esc(release.Version) : 'Neon 4.0.0'}</span><button class="subtle" data-cmd="versionCheck">Güncellemeleri denetle</button></div>`;
  }
  async function studioNew() {
    if (!state.StudioRoot) {
      if (!(await change('pick')) || !state.StudioRoot) return;
    }
    const Root = state.StudioRoot;
    modal(
      'Kuyruğa görev ekle',
      `<p>${esc(Root)}</p><textarea id="workText" rows="5" maxlength="6000" placeholder="Neon bu projede ne yapsın?" aria-label="Görev"></textarea><button type="button" data-cmd="dictate" class="outlined">Sesle yaz · Win + H</button><p class="hint">Windows sesle yazma kullanılır. Metni kontrol edip sıraya ekle. Çalışan kuyruk yeni görevleri otomatik alır.</p>`,
      'Sıraya ekle',
      async () => {
        const Text = $('workText').value.trim();
        if (!Text) return $('workText').focus();
        if (await change('studioAdd', { Root, Text }, 'Görev sıraya eklendi.')) closeDialog();
      },
    );
    $('workText').focus();
  }
  function studioAction(cmd, id) {
    const Root = state.StudioRoot,
      t = state.Studio?.Tasks?.find((x) => x.ID === id);
    if (cmd === 'studioInspect' && t) {
      modal(
        'Görev ayrıntıları',
        `<p>${esc(t.Task)}</p><p>${esc(t.Summary || t.Phase)}</p><p class="hint">${esc(t.Checkpoint || t.ID)}</p><p>${esc(t.Files?.join(' · '))}</p>`,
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
      studioRun: [
        'Görev kuyruğunu başlat',
        'Bu projedeki görevler model kotası kullanır. Test komutları yerel bilgisayarda çalışır. Yalnız güvendiğin projelerde başlat.',
        'Başlat',
      ],
      studioCancel: ['Görevi iptal et', 'Bu görev kuyruktan çıkarılacak.', 'İptal et'],
      studioRestore: [
        'Kesintiden kurtar',
        'Yalnızca doğrulanmış ve projeyle uyumlu bir yama uygulanabilir.',
        'Kurtar',
      ],
    }[cmd];
    modal(
      title,
      `<p>${esc(t?.Task || Root)}</p><p>${body}</p>`,
      ok,
      async () => {
        closeDialog();
        await change(cmd, { Root, Text: id || '' }, 'İşlem tamamlandı.');
      },
      cmd === 'studioUndo',
    );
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
      showMenu(b, [
        ['pick', 'folder', 'Yeni klasör seç'],
        'line',
        ...state.Prefs.Recent.map((path, i) => ['project', 'folder', path, i]),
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
      case 'studioPause':
        change(cmd, { Root: state.StudioRoot }, 'Kuyruk mevcut görevden sonra duracak.');
        break;
      case 'studioUndo':
      case 'studioRun':
      case 'studioCancel':
      case 'studioRecheck':
      case 'studioRestore':
      case 'studioInspect':
        studioAction(cmd, b.dataset.id);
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
  document.addEventListener('keydown', (e) => {
    if ((e.ctrlKey && e.key.toLowerCase() === 'r') || e.key === 'F5') {
      e.preventDefault();
      refresh();
    }
    if (e.key === 'Escape' && !$('menu').hidden) {
      e.preventDefault();
      closeMenu(true);
    }
    if (e.key === 'Enter' && e.target.id === 'nickname') {
      e.preventDefault();
      actionFn?.();
    }
    if (['ArrowUp', 'ArrowDown'].includes(e.key) && !$('menu').hidden) {
      const buttons = Array.from($('menu').querySelectorAll('button:enabled'));
      e.preventDefault();
      buttons[
        (buttons.indexOf(document.activeElement) + (e.key === 'ArrowDown' ? 1 : -1) + buttons.length) %
          buttons.length
      ]?.focus();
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
