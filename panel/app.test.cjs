const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { JSDOM } = require('jsdom');

const read = (file) => fs.readFileSync(path.join(__dirname, file), 'utf8');
const turn = () => new Promise((resolve) => setImmediate(resolve));
const usage = (a, b) => ({ Short: { remaining_fraction: a }, Weekly: { remaining_fraction: b } });
const fixture = (Slot, a, b) => ({
  Slot,
  Address: 'fixture' + Slot + '@example.invalid',
  Ready: true,
  Gemini: usage(a, b),
  Other: usage(0.24, 0.09),
});

// A local DOM and a fake transport exercise the actual shipped controller.
// These tests never start Antigravity, access a WebView profile or contact Google.
async function panel(t, options = {}) {
  const state = {
    Names: ['', '', ''],
    Bound: [true, true, false],
    Prefs: { Recent: [], Refresh: 60, Reveal: false },
    Events: [],
    Active: 1,
    Auto: true,
    Busy: false,
    ...options.state,
  };
  const cards = options.cards || [fixture(1, 0.7, 0.5), fixture(2, 0.3, 0.9), {}];
  const dom = new JSDOM(read('index.html'), { runScripts: 'outside-only' });
  const win = dom.window;
  t.after(() => win.close());
  win.HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute('open', '');
  };
  win.HTMLDialogElement.prototype.close = function () {
    this.removeAttribute('open');
  };
  const calls = [];
  win.neonPost = async (key, id, r) => {
    calls.push(r);
    const { Action, Slot, Text, Value, Seconds } = r;
    const i = Slot - 1;
    let data = state;
    if (Action === 'refresh') data = { State: state, Cards: cards, Time: Date.now() };
    if (Action === 'rename') state.Names[i] = Text;
    if (Action === 'prefs') {
      Object.assign(state.Prefs, { Refresh: Seconds, Reveal: Value });
      for (const name of ['NoBalance', 'NoBackup', 'Muted', 'PreferQuota']) if (name in r) state.Prefs[name] = r[name];
    }
    if (Action === 'auto') state.Auto = Value;
    if (Action === 'tray') state.Tray = Value;
    if (Action === 'select') state.Active = Slot;
    if (Action === 'remove') {
      state.Bound[i] = false;
      cards[i] = {};
    }
    if (Action === 'connect' || Action === 'renew') {
      state.Bound[i] = true;
      cards[i] = fixture(Slot, 1, 1);
    }
    if (options.onPost) {
      const custom = options.onPost(r, state, cards);
      if (custom !== undefined) data = custom;
    }
    queueMicrotask(() => win.neonAnswer({ id, data: structuredClone(data) }));
    return true;
  };
  win.eval(read('app.js'));
  await turn();
  const get = (sel) => win.document.querySelector(sel);
  const click = async (sel) => {
    const button = get(sel);
    assert.ok(button, sel);
    button.click();
    await turn();
  };
  return { get, click, calls, state, win };
}

test('quota means, model switch and masked addresses', async (t) => {
  const { get, click, calls } = await panel(t);
  assert.equal(get('#count').textContent, '2 / 3');
  assert.equal(get('.short .value').textContent, '%50');
  assert.equal(get('.weekly .value').textContent, '%70');
  assert.equal(get('.who p').title, 'fi•••@example.invalid');
  await click('[data-cmd="other"]');
  assert.equal(get('.short .value').textContent, '%24');
  assert.equal(get('.weekly .value').textContent, '%9');
  assert.equal(calls.length, 2, 'tab switch must not start another query');
  await click('#eye');
  assert.equal(get('.who p').title, 'fixture1@example.invalid');
  await click('#eye');
  assert.ok(!get('#accounts').innerHTML.includes('fixture1@'));
});

test('missing quota, positive fraction below 1% and true zero differ', async (t) => {
  const item = fixture(1, 0.003, 0);
  const { get } = await panel(t, { state: { Bound: [true, false, false] }, cards: [item, {}, {}] });
  assert.match(get('.short.metric strong').textContent, /az/);
  assert.equal(get('.weekly.metric strong').textContent, '%0');
  const broken = await panel(t, { cards: [item, { Problem: 'Google girişi gerekli' }, {}] });
  assert.equal(broken.get('.short .value').textContent, '—');
  assert.ok(broken.get('.missing [data-cmd="renew"]'));
});

test('detach requires confirmation, restoring an empty slot offers explicit first run', async (t) => {
  const { get, click, calls } = await panel(t);
  await click('.more[data-slot="2"]');
  await click('[data-cmd="remove"]');
  assert.match(get('#dialog').textContent, /konuşmalar korunacak/);
  await click('#dialog [data-cmd="close"]');
  assert.equal(
    calls.some((r) => r.Action === 'remove'),
    false,
  );
  await click('.more[data-slot="2"]');
  await click('[data-cmd="remove"]');
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(get('#count').textContent, '1 / 3');
  await click('#add');
  assert.equal(
    calls.some((r) => r.Action === 'connect'),
    false,
  );
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.find((r) => r.Action === 'connect').Slot, 2);
  assert.match(get('#dialog').textContent, /Enable Telemetry/);
  assert.equal(get('#count').textContent, '2 / 3');
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'select');
  assert.equal(calls.at(-1).Slot, 2);
});

test('third account, sign-in choice, manual switch and preferences', async (t) => {
  const { get, click, calls, state } = await panel(t);
  await click('.empty[data-slot="3"]');
  get('#fresh').checked = true;
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.find((r) => r.Action === 'renew').Slot, 3);
  assert.ok(get('#add').hidden);
  await click('#dialog [data-cmd="close"]');
  await click('#auto');
  assert.equal(state.Auto, false);
  assert.equal(get('#auto').getAttribute('aria-checked'), 'false');
  await click('[data-cmd="settings"]');
  get('#frequency').value = '0';
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(state.Prefs.Refresh, 0);
});

test('busy sessions disable account changes but allow parallel launches and quota view', async (t) => {
  const { get, click, calls } = await panel(t, { state: { Busy: true } });
  assert.equal(get('[data-cmd="launch"]').disabled, false);
  for (const sel of ['#auto', '#add', '.useNow', '.empty']) {
    assert.equal(get(sel).disabled, true, sel);
  }
  await click('.more');
  assert.ok(get('[data-cmd="remove"]').disabled);
  await click('#refresh');
  assert.equal(calls.filter((r) => r.Action === 'refresh').length, 2);
});

test('live sessions are escaped, updated, and removed without a new quota query', async (t) => {
  const sample = {
    Key: 'aaa111a',
    Project: 'C:\\x\\<img src=x>',
    Phase: 'tool',
    Kind: 'terminal',
    Slot: 2,
    Model: '<em>Gemini</em>',
    Started: Date.now(),
  };
  const { get, win, state, calls } = await panel(t, {
    state: { Busy: true, Sessions: [sample, { ...sample, Key: 'ddd444', Phase: 'review', Slot: 1 }] },
  });
  assert.equal(get('#sessions h3 span').textContent, '2');
  assert.ok(get('#sessions').textContent.includes('Araç kullanıyor'));
  assert.ok(get('#sessions').textContent.includes('Onay bekliyor'));
  assert.ok(get('#sessions').textContent.includes('Hesap 2'));
  assert.equal(get('.job img, .job em'), null);
  state.Sessions = [];
  win.dispatchEvent(new win.Event('focus'));
  await turn();
  assert.ok(get('.sessionsEmpty'));
  assert.equal(calls.at(-1).Action, 'state');
  const editing = await panel(t, { state: { Editing: true, Busy: true } });
  assert.ok(editing.get('[data-cmd="launch"]').disabled);
});

test('switching quota groups, preferences and opening a backup', async (t) => {
  const ID = '11111111-bbbb-4aaa-8eee-111111111111';
  const { get, click, calls, state } = await panel(t, {
    state: {
      Empty: [[Date.now() + 60000, 0]],
      Backups: [{ ID, Project: 'C:\\x\\<b>test', Model: 'x', When: Date.now(), Changes: 2 }],
    },
  });
  assert.ok(get('.tag.cooling'));
  await click('[data-cmd="other"]');
  assert.equal(get('.tag.cooling'), null);
  await click('[data-cmd="settings"]');
  for (const id of ['#balance', '#backup', '#alerts']) {
    assert.ok(get(id).checked);
    get(id).checked = false;
  }
  await click('[data-cmd="confirm"]');
  assert.ok(state.Prefs.NoBalance && state.Prefs.NoBackup && state.Prefs.Muted);
  await click('#eye');
  assert.ok(state.Prefs.NoBalance && state.Prefs.NoBackup && state.Prefs.Muted);
  await click('[data-cmd="backups"]');
  assert.equal(get('.recoveryRow b'), null);
  await click('[data-cmd="recover"]');
  assert.equal(calls.at(-1).Action, 'recover');
  assert.equal(calls.at(-1).Text, ID);
  assert.deepEqual(Object.keys(calls.at(-1)).sort(), ['Action', 'Text']);
});

test('names and paths remain plain text and the terminal receives no command string', async (t) => {
  const label = 'x<img src=x onerror=alert(1)>';
  const { get, click, calls } = await panel(t, {
    state: {
      Prefs: { Recent: ['C:\\Fixture & test (1)'], Refresh: 60 },
      Pending: true,
      CanResume: true,
    },
  });
  await click('.more');
  await click('[data-cmd="rename"]');
  get('#nickname').value = label;
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(get('.who h3').textContent, label);
  assert.equal(get('#accounts img'), null);
  assert.equal(get('.folder span').textContent, 'C:\\Fixture & test (1)');
  await click('[data-cmd="resume"]');
  assert.equal(calls.at(-1).Action, 'launch');
  assert.equal(calls.at(-1).Value, true);
  assert.deepEqual(Object.keys(calls.at(-1)).sort(), ['Action', 'Value']);
});

test('swarm worktree roles and wait states are visible', async (t) => {
  const run = {
    Key: '12345678',
    Kind: 'swarm',
    Project: 'C:\\x\\agent-2',
    MemoryDir: 'C:\\Demo',
    Phase: 'waiting',
    Slot: 0,
    Started: Date.now(),
  };
  const { get } = await panel(t, {
    state: { Sessions: [run, { ...run, Key: '999999', Kind: 'plan', Phase: 'recovering' }] },
  });
  for (const expected of ['Demo', 'Ajan 2', 'Planlama', 'Kota bekliyor', 'Yeniden bağlanıyor']) {
    assert.ok(get('#sessions').textContent.includes(expected), expected);
  }
});

test('empty setup and canceled folder picker never start the terminal', async (t) => {
  const { get } = await panel(t, { state: { Bound: [false, false, false] } });
  assert.equal(get('#count').textContent, '0 / 3');
  assert.ok(get('[data-cmd="launch"]').disabled);
  const active = await panel(t);
  await active.click('[data-cmd="launch"]');
  assert.equal(active.calls.at(-1).Action, 'pick');
});

test('tray preferences and a tray refresh use the regular dashboard actions', async (t) => {
  const { get, click, calls, state, win } = await panel(t, { state: { Tray: true } });
  await click('[data-cmd="settings"]');
  assert.equal(get('#showTray').checked, true);
  get('#showTray').checked = false;
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(state.Tray, false);
  assert.equal(calls.at(-1).Action, 'tray');
  await win.neonRefresh();
  assert.equal(calls.at(-1).Action, 'refresh');
  assert.ok(!calls.some((r) => r.Action === 'launch'));
});

test('Studio escapes task data and requires explicit confirmation for undo and run', async (t) => {
  const root = 'C:\\proje';
  const state = {
    StudioRoot: root,
    Studio: {
      Tasks: [
        {
          ID: 'demo1',
          Task: '<img src=x onerror=alert(1)>',
          Phase: 'tamamlandı',
          Files: ['<script>.go'],
        },
        { ID: 'demo2', Task: 'test', Phase: 'sırada' },
      ],
      History: [{ ID: 'demo2', Label: '<img src=x>', When: Date.now() }],
    },
  };
  const { click, calls, get } = await panel(t, { state });
  assert.equal(get('#studio img'), null);
  assert.equal(get('#studio script'), null);
  await click('[data-cmd="studioUndo"]');
  assert.ok(!calls.some((r) => r.Action === 'studioUndo'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Root, root);
  assert.equal(calls.at(-1).Text, 'demo1');
  await click('[data-cmd="studioRun"]');
  await click('#dialog [data-cmd="close"]');
  assert.ok(!calls.some((r) => r.Action === 'studioRun'));
  await click('[data-cmd="timeline"]');
  assert.equal(get('#dialog img'), null);
});
test('Dictation only populates task input and does not launch automation', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: { StudioRoot: 'C:\\sample', Studio: { Tasks: [] } },
  });
  await click('[data-cmd="studioNew"]');
  await click('[data-cmd="dictate"]');
  assert.equal(calls.at(-1).Action, 'dictate');
  get('#workText').value = '  testleri güncelle  ';
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioAdd');
  assert.equal(calls.at(-1).Text, 'testleri güncelle');
  assert.ok(!calls.some((r) => r.Action === 'studioRun'));
});

test('Task error escaping, inspect metadata, and retry confirmation', async (t) => {
  const root = 'C:\\proje';
  const { click, calls, get } = await panel(t, {
    state: {
      Version: '4.1.0',
      StudioRoot: root,
      Studio: {
        Tasks: [
          {
            ID: 'fail1',
            Task: 'bozuk iş',
            Phase: 'başarısız',
            Error: 'hata <img src=x onerror=alert(1)>',
            Model: 'gemini-4-neon-high',
            Agents: 2,
            Started: 1000,
            Finished: 65000,
          },
        ],
      },
    },
  });
  assert.ok(get('#studio').textContent.includes('gemini-4-neon-high'));
  assert.ok(get('#studio').textContent.includes('2 uzman'));
  assert.equal(get('#studio img'), null);
  await click('[data-cmd="studioInspect"]');
  assert.equal(get('#dialog img'), null);
  assert.ok(get('#dialog .errorBox').textContent.includes('hata <img src=x'));
  assert.ok(get('#dialog').textContent.includes('1 dk'));
  await click('#dialog [data-cmd="close"]');
  await click('[data-cmd="studioRetry"]');
  assert.ok(!calls.some((r) => r.Action === 'studioRetry'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioRetry');
  assert.equal(calls.at(-1).Root, root);
  assert.equal(calls.at(-1).Text, 'fail1');
});

test('studioNew selects agent count and submits with Ctrl+Enter', async (t) => {
  const { click, calls, get, win } = await panel(t, {
    state: { StudioRoot: 'C:\\sample', Studio: { Tasks: [] } },
  });
  await click('[data-cmd="studioNew"]');
  get('#workText').value = 'hızlı düzeltme';
  get('#workAgents').value = '2';
  get('#workText').dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, bubbles: true }));
  await turn();
  assert.equal(calls.at(-1).Action, 'studioAdd');
  assert.equal(calls.at(-1).Text, 'hızlı düzeltme');
  assert.equal(calls.at(-1).Agents, 2);
});

test('projectMemory escapes notes, supports add/done/delete, and refreshes in place', async (t) => {
  const { click, calls, get, win } = await panel(t, {
    state: {
      StudioRoot: 'C:\\proj',
      Notes: [{ Kind: 'gorev', Text: '<b>görev</b>', Done: false }],
    },
    onPost(r, state) {
      if (r.Action === 'memoryAdd') state.Notes.push({ Kind: r.Kind, Text: r.Text, Done: false });
      if (r.Action === 'memoryDone') state.Notes[r.Slot - 1].Done = true;
      if (r.Action === 'memoryDelete') state.Notes.splice(r.Slot - 1, 1);
    },
  });
  await click('[data-cmd="projectMemory"]');
  assert.equal(get('#dialog b'), null);
  assert.ok(get('#dialog').textContent.includes('<b>görev</b>'));
  get('#noteKind').value = 'karar';
  get('#noteText').value = 'UTC kullan';
  get('#noteText').dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await turn();
  assert.equal(calls.at(-1).Action, 'memoryAdd');
  assert.equal(calls.at(-1).Kind, 'karar');
  assert.equal(calls.at(-1).Text, 'UTC kullan');
  assert.ok(get('#dialog').hasAttribute('open'));
  assert.ok(get('#dialog').textContent.includes('UTC kullan'));
  await click('[data-cmd="memoryDone"][data-slot="1"]');
  assert.equal(calls.at(-1).Action, 'memoryDone');
  assert.equal(calls.at(-1).Slot, 1);
  assert.ok(get('#dialog').textContent.includes('Tamamlandı'));
  await click('[data-cmd="memoryDelete"][data-slot="2"]');
  assert.equal(calls.at(-1).Action, 'memoryDelete');
  assert.equal(calls.at(-1).Slot, 2);
  assert.ok(!get('#dialog').textContent.includes('UTC kullan'));
});

test('projectSettings sends permission and boolean toggles', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: {
      StudioRoot: 'C:\\proj',
      Studio: { Permission: 'genel', Blocked: false, NoMemory: false, AllowMCP: false },
    },
  });
  await click('[data-cmd="projectSettings"]');
  get('#projPerm').value = 'normal';
  get('#projAuto').checked = false;
  get('#projMemory').checked = false;
  get('#projMcp').checked = true;
  await click('#dialog [data-cmd="confirm"]');
  const last = calls.at(-1);
  assert.equal(last.Action, 'projectSettings');
  assert.equal(last.Root, 'C:\\proj');
  assert.equal(last.Text, 'normal');
  assert.equal(last.Blocked, true);
  assert.equal(last.NoMemory, true);
  assert.equal(last.AllowMCP, true);
});

test('studioClean previews, toggles all, and confirms cleanup', async (t) => {
  const { click, calls, get, win } = await panel(t, {
    state: { StudioRoot: 'C:\\proj', Studio: { Tasks: [] } },
    onPost(r) {
      if (r.Action === 'studioCleanPreview') {
        return r.Value
          ? { Swarm: 2, Restore: 0, Transactions: 1, Previews: 1, Checkpoints: 10, Bytes: 2048 }
          : { Swarm: 1, Restore: 0, Transactions: 1, Previews: 0, Checkpoints: 2, Bytes: 1024 };
      }
    },
  });
  await click('[data-cmd="studioClean"]');
  assert.ok(get('#cleanSummary').textContent.includes('1 çalışma alanı'));
  assert.ok(get('#cleanSummary').textContent.includes('1.0 KB'));
  get('#cleanAll').checked = true;
  get('#cleanAll').dispatchEvent(new win.Event('change', { bubbles: true }));
  await turn();
  assert.ok(get('#cleanSummary').textContent.includes('2 çalışma alanı'));
  assert.ok(get('#cleanSummary').textContent.includes('10 kontrol noktası'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioClean');
  assert.equal(calls.at(-1).Root, 'C:\\proj');
  assert.equal(calls.at(-1).Value, true);
});

test('Recent menu pins active project, orders pinned first, and sends real index', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: {
      Prefs: {
        Recent: ['C:\\one', 'C:\\two', 'C:\\three'],
        Pinned: ['C:\\three'],
        Refresh: 60,
      },
    },
  });
  assert.equal(get('.folder span').textContent, 'C:\\one');
  await click('[data-cmd="recent"]');
  const items = Array.from(get('#menu').querySelectorAll('button[data-cmd="project"]'));
  assert.equal(items[0].textContent.trim(), '★ C:\\three');
  assert.equal(items[0].dataset.slot, '2');
  await click('[data-cmd="pinProject"]');
  assert.equal(calls.at(-1).Action, 'pin');
  assert.equal(calls.at(-1).Slot, 0);
});

test('studioEdit and studioPrioritize send ID, Text, and Agents', async (t) => {
  const { click, calls, get, win } = await panel(t, {
    state: {
      Version: '4.2.0',
      StudioRoot: 'C:\\proj',
      Studio: {
        Tasks: [
          { ID: 't1', Task: 'ilk iş', Phase: 'sırada', Agents: 1 },
          { ID: 't2', Task: 'ikinci iş', Phase: 'sırada', Agents: 2 },
        ],
      },
    },
  });
  const prio = Array.from(get('#studio').querySelectorAll('[data-cmd="studioPrioritize"]'));
  assert.equal(prio.find((b) => b.dataset.id === 't1').disabled, true);
  assert.equal(prio.find((b) => b.dataset.id === 't2').disabled, false);
  await click('[data-cmd="studioPrioritize"][data-id="t2"]');
  assert.equal(calls.at(-1).Action, 'studioMove');
  assert.equal(calls.at(-1).ID, 't2');
  assert.equal(calls.at(-1).Text, 'one');
  await click('[data-cmd="studioEdit"][data-id="t2"]');
  assert.equal(get('#workText').value, 'ikinci iş');
  assert.equal(get('#workAgents').value, '2');
  get('#workText').value = 'güncellenmiş iş';
  get('#workAgents').value = '3';
  get('#workText').dispatchEvent(
    new win.KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, bubbles: true }),
  );
  await turn();
  assert.equal(calls.at(-1).Action, 'studioEdit');
  assert.equal(calls.at(-1).ID, 't2');
  assert.equal(calls.at(-1).Text, 'güncellenmiş iş');
  assert.equal(calls.at(-1).Agents, 3);
});

test('studioPatch renders escaped diff and studioReview confirms before calling RPC', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: {
      Version: '4.2.0',
      StudioRoot: 'C:\\proj',
      Studio: {
        Tasks: [
          { ID: 'done1', Task: 'bitti', Phase: 'tamamlandı', Files: ['a.go'] },
        ],
      },
    },
    onPost(r) {
      if (r.Action === 'studioPatch') {
        return {
          Patch: 'diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-old\n+<img src=x onerror=alert(1)>',
          Truncated: true,
        };
      }
      if (r.Action === 'studioReview') {
        return { Approved: false, Report: 'Test ekle <b>şimdi</b>' };
      }
    },
  });
  await click('[data-cmd="studioInspect"]');
  await click('[data-cmd="studioPatch"]');
  await turn();
  assert.equal(get('#patchArea img'), null);
  assert.ok(get('#patchArea .diffFile'));
  assert.ok(get('#patchArea .diffHunk'));
  assert.ok(get('#patchArea .diffDel'));
  assert.ok(get('#patchArea .diffAdd').textContent.includes('<img src=x'));
  assert.ok(get('#patchArea').textContent.includes('kısaltılarak'));
  await click('#dialog [data-cmd="close"]');

  await click('[data-cmd="studioReview"]');
  assert.ok(!calls.some((r) => r.Action === 'studioReview'));
  await click('#dialog [data-cmd="confirm"]');
  await turn();
  assert.equal(calls.at(-1).Action, 'studioReview');
  assert.equal(get('#dialog b'), null);
  assert.ok(get('#dialog .dangerTag').textContent.includes('Düzeltme önerildi'));
  assert.ok(get('#dialog').textContent.includes('<b>şimdi</b>'));
});

test('sparkline renders rate and PreferQuota persists in panel settings', async (t) => {
  const { click, calls, get, state } = await panel(t, {
    cards: [
      {
        Slot: 1,
        Address: 'a@example.invalid',
        Ready: true,
        Gemini: usage(0.7, 0.8),
        Other: usage(0.5, 0.5),
        Trend: { Gemini: { Points: [90, 80, 70], Rate: 12.5 } },
      },
      {},
      {},
    ],
    state: { Bound: [true, false, false] },
  });
  assert.ok(get('.sparkline polyline'));
  assert.ok(get('.sparkWrap').textContent.includes('12,5/sa'));
  await click('[data-cmd="settings"]');
  get('#preferQuota').checked = true;
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(state.Prefs.PreferQuota, true);
  assert.equal(calls.at(-1).PreferQuota, true);
});

test('task filter, live search, and prune confirmation work without losing focus', async (t) => {
  const { click, calls, get, win } = await panel(t, {
    state: {
      Version: '4.3.0',
      StudioRoot: 'C:\\proj',
      Studio: {
        Tasks: [
          { ID: 'q1', Task: 'alpha queued', Phase: 'sırada' },
          { ID: 'd1', Task: 'beta done', Phase: 'tamamlandı', Branch: 'neon/d1' },
          { ID: 'f1', Task: 'gamma failed', Phase: 'başarısız', Error: 'boom' },
        ],
      },
    },
  });
  // Branch-mode completed task hides Undo button.
  assert.equal(get('[data-cmd="studioUndo"]'), null);
  await click('[data-cmd="studioFilter"][data-filter="sorun"]');
  assert.equal(get('#workList').textContent.includes('gamma failed'), true);
  assert.equal(get('#workList').textContent.includes('alpha queued'), false);
  await click('[data-cmd="studioFilter"][data-filter="all"]');
  const search = get('#taskSearch');
  search.focus();
  search.value = 'beta';
  search.dispatchEvent(new win.Event('input', { bubbles: true }));
  await turn();
  assert.equal(win.document.activeElement.id, 'taskSearch');
  assert.equal(get('#workList').textContent.includes('beta done'), true);
  assert.equal(get('#workList').textContent.includes('gamma failed'), false);
  await click('[data-cmd="studioPrune"]');
  assert.ok(!calls.some((r) => r.Action === 'studioPrune'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioPrune');
});

test('diff metadata shows counts and copyPatch uses clipboard API', async (t) => {
  let copied = '';
  const { click, get, win } = await panel(t, {
    state: {
      Version: '4.3.0',
      StudioRoot: 'C:\\proj',
      Studio: { Tasks: [{ ID: 'd1', Task: 'done', Phase: 'tamamlandı', Files: ['a.go'] }] },
    },
    onPost(r) {
      if (r.Action === 'studioPatch') {
        return {
          Patch: 'diff --git a/a.go b/a.go\n@@ -1 +1 @@\n-old\n+new1\n+new2',
          Files: ['a.go'],
          Truncated: false,
        };
      }
    },
  });
  Object.defineProperty(win.navigator, 'clipboard', {
    configurable: true,
    value: { writeText: async (text) => { copied = text; } },
  });
  await click('[data-cmd="studioInspect"]');
  await click('[data-cmd="studioPatch"]');
  await turn();
  assert.ok(get('.diffMeta').textContent.includes('1 dosya'));
  assert.ok(get('.diffMeta').textContent.includes('+2'));
  assert.ok(get('.diffMeta').textContent.includes('-1'));
  await click('[data-cmd="copyPatch"]');
  await turn();
  assert.ok(copied.includes('+new2'));
});

test('projectSettings sends 4.3 options and studioNew supports --dal branch flag', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: {
      Version: '4.3.0',
      StudioRoot: 'C:\\proj',
      Studio: { Permission: 'genel', DefaultAgents: 2, ModelTier: 'medium', Tasks: [] },
    },
  });
  await click('[data-cmd="projectSettings"]');
  get('#projAgents').value = '3';
  get('#projModel').value = 'high';
  get('#projVisual').checked = false;
  get('#projContinue').checked = true;
  await click('#dialog [data-cmd="confirm"]');
  const ps = calls.at(-1);
  assert.equal(ps.Action, 'projectSettings');
  assert.equal(ps.DefaultAgents, 3);
  assert.equal(ps.ModelTier, 'high');
  assert.equal(ps.NoVisual, true);
  assert.equal(ps.ContinueOnError, true);

  await click('[data-cmd="studioNew"]');
  assert.equal(get('#workAgents').value, '2');
  get('#workText').value = 'dal işi';
  get('#workBranch').checked = true;
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioAdd');
  assert.equal(calls.at(-1).Branch, true);
});

test('studioDoctor escapes diagnostic output safely', async (t) => {
  const { click, get } = await panel(t, {
    state: { Version: '4.4.0', StudioRoot: 'C:\\proj', Studio: { Tasks: [] } },
    onPost(r) {
      if (r.Action === 'studioDoctor') {
        return {
          Version: '4.4.0',
          Checks: [{ ID: 'hooks', Label: 'Kancalar', Status: 'warn', Detail: '<img src=x> sorun', Fix: 'hooks' }],
        };
      }
    },
  });
  await click('[data-cmd="studioDoctor"]');
  await turn();
  assert.equal(get('#dialog img'), null);
  assert.ok(get('#dialog .doctorBadge.warn'));
  assert.ok(get('#dialog').textContent.includes('<img src=x> sorun'));
  assert.ok(get('#dialog [data-cmd="studioDoctorFix"][data-fix="hooks"]'));
});

test('studioNew loads, saves, and deletes project templates and projectSettings sends CheckProfile', async (t) => {
  const { click, calls, get, win } = await panel(t, {
    state: {
      Version: '4.4.0',
      StudioRoot: 'C:\\proj',
      Studio: {
        Permission: 'genel',
        CheckProfile: 'siki',
        Templates: [{ Name: 'Test yaz', Task: 'Eksik testleri ekle', Agents: 2, BranchOnly: true }],
        Tasks: [],
      },
    },
    onPost(r, state) {
      if (r.Action === 'studioTemplateSave') {
        state.Studio.Templates.push({ Name: r.Name, Task: r.Text, Agents: r.Agents || 0, BranchOnly: Boolean(r.Branch) });
        return state;
      }
      if (r.Action === 'studioTemplateDelete') {
        state.Studio.Templates = state.Studio.Templates.filter((x) => x.Name !== r.Name);
        return state;
      }
    },
  });

  await click('[data-cmd="projectSettings"]');
  assert.equal(get('#projCheck').value, 'siki');
  get('#projCheck').value = 'test';
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).CheckProfile, 'test');

  await click('[data-cmd="studioNew"]');
  const tplSel = get('#workTpl');
  tplSel.value = '0';
  tplSel.dispatchEvent(new win.Event('change', { bubbles: true }));
  await turn();
  assert.equal(get('#workText').value, 'Eksik testleri ekle');
  assert.equal(get('#workAgents').value, '2');
  assert.equal(get('#workBranch').checked, true);
  assert.equal(get('#tplDelBtn').disabled, false);

  get('#workSaveTpl').checked = true;
  get('#workSaveTpl').dispatchEvent(new win.Event('change', { bubbles: true }));
  await turn();
  assert.equal(get('#tplNameWrap').hidden, false);
  get('#workTplName').value = 'Yeni şablon';
  await click('#dialog [data-cmd="confirm"]');
  await turn();
  assert.ok(calls.some((r) => r.Action === 'studioTemplateSave' && r.Name === 'Yeni şablon'));
  assert.equal(calls.at(-1).Action, 'studioAdd');

  await click('[data-cmd="studioNew"]');
  const tplSel2 = get('#workTpl');
  tplSel2.value = '0';
  tplSel2.dispatchEvent(new win.Event('change', { bubbles: true }));
  await turn();
  await click('#tplDelBtn');
  assert.ok(calls.some((r) => r.Action === 'studioTemplateDelete' && r.Name === 'Test yaz'));
});

test('studioInspect renders specialist breakdown and branch apply/delete confirmations', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: {
      Version: '4.4.0',
      StudioRoot: 'C:\\proj',
      Studio: {
        Tasks: [
          {
            ID: '20260101-120000-abcdef1234',
            Task: 'özellik ekle',
            Phase: 'tamamlandı',
            Branch: 'neon/20260101-120000-abcdef1234',
            Files: ['a.go', 'b_test.go'],
            Specialists: [
              { Role: 'Uygulama', Files: ['a.go'], Summary: '<script>x</script> uygulandı', DurationMs: 12000 },
              { Role: 'Test', Files: ['b_test.go'], Summary: 'testler eklendi', DurationMs: 8000 },
            ],
          },
        ],
      },
    },
  });
  assert.ok(get('#workList [data-cmd="studioBranchApply"]'));
  await click('[data-cmd="studioInspect"]');
  assert.equal(get('#dialog script'), null);
  assert.ok(get('#dialog .specList').textContent.includes('Uygulama'));
  assert.ok(get('#dialog .specList').textContent.includes('<script>x</script> uygulandı'));
  await click('#dialog [data-cmd="studioBranchApply"]');
  assert.ok(!calls.some((r) => r.Action === 'studioBranchApply'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioBranchApply');
  assert.equal(calls.at(-1).Text, 'neon/20260101-120000-abcdef1234');

  await click('[data-cmd="studioInspect"]');
  await click('#dialog [data-cmd="studioBranchDelete"]');
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioBranchDelete');
  assert.equal(calls.at(-1).Text, 'neon/20260101-120000-abcdef1234');
});

test('studioDoctorFix applies fixes and updates modal and studioReport copies markdown', async (t) => {
  let copied = '';
  const { click, calls, get, win } = await panel(t, {
    state: { Version: '4.4.0', StudioRoot: 'C:\\proj', Studio: { Tasks: [] } },
    onPost(r, state) {
      if (r.Action === 'studioDoctor') {
        return {
          Version: '4.4.0',
          Checks: [{ ID: 'hooks', Label: 'Kancalar', Status: 'warn', Detail: 'geçersiz JSON', Fix: 'hooks' }],
        };
      }
      if (r.Action === 'studioDoctorFix') {
        return {
          Actions: ['CLI kancaları onarıldı (1 hesap)'],
          Report: {
            Version: '4.4.0',
            Checks: [{ ID: 'hooks', Label: 'Kancalar', Status: 'ok', Detail: 'hazır' }],
          },
          State: state,
        };
      }
      if (r.Action === 'studioReport') {
        return {
          version: '4.4.0',
          project: 'proj',
          tasks: { total: 4, done: 3, queued: 1, failed: 0, branches: 1, avg_duration_ms: 42000, models: { 'gemini-pro': 3 } },
          daily: [
            { day: '2026-12-21', done: 1, failed: 0, switches: 0 },
            { day: '2026-12-27', done: 2, failed: 0, switches: 1 },
          ],
          markdown: '## Neon Raporu · proj\n- 3 tamamlandı\n',
        };
      }
    },
  });
  Object.defineProperty(win.navigator, 'clipboard', {
    configurable: true,
    value: { writeText: async (text) => { copied = text; } },
  });

  await click('[data-cmd="studioDoctor"]');
  await turn();
  await click('#dialog [data-cmd="studioDoctorFix"][data-fix="hooks"]');
  await turn();
  assert.ok(calls.some((r) => r.Action === 'studioDoctorFix' && r.Text === 'hooks'));
  assert.ok(get('#dialog .fixBanner').textContent.includes('CLI kancaları onarıldı'));
  await click('#dialog [data-cmd="close"]');

  await click('[data-cmd="studioReport"]');
  await turn();
  assert.ok(get('#dialog .reportStats').textContent.includes('42 sn'));
  assert.ok(get('#dialog .reportModels').textContent.includes('gemini-pro'));
  await click('#dialog [data-cmd="copyReport"]');
  await turn();
  assert.ok(copied.includes('## Neon Raporu · proj'));
});

test('Ctrl+K command palette filters and runs actions, and N shortcut opens new task modal', async (t) => {
  const { calls, get, win } = await panel(t, {
    state: {
      Version: '4.4.0',
      StudioRoot: 'C:\\proj',
      Studio: { Tasks: [{ ID: 'q1', Task: 'iş', Phase: 'sırada' }] },
    },
  });
  win.document.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true }));
  await turn();
  assert.equal(get('#dialog').open, true);
  assert.ok(get('#paletteSearch'));
  const search = get('#paletteSearch');
  search.value = 'Panel ayarları';
  search.dispatchEvent(new win.Event('input', { bubbles: true }));
  await turn();
  assert.equal(get('#paletteList').querySelectorAll('.paletteItem').length, 1);
  search.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await turn();
  assert.equal(get('#dTitle').textContent, 'Panel ayarları');
  get('#dialog [data-cmd="close"]').click();
  await turn();

  win.document.dispatchEvent(new win.KeyboardEvent('keydown', { key: 'n', bubbles: true }));
  await turn();
  assert.equal(get('#dTitle').textContent, 'Kuyruğa görev ekle');
  assert.ok(calls.length > 0);
});

