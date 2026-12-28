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
          version: '5.0.0',
          checks: [{ id: 'hooks', label: 'Kancalar', status: 'warn', detail: '<img src=x> sorun', fix: 'hooks' }],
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
          version: '5.0.0',
          checks: [{ id: 'hooks', label: 'Kancalar', status: 'warn', detail: 'geçersiz JSON', fix: 'hooks' }],
        };
      }
      if (r.Action === 'studioDoctorFix') {
        return {
          Actions: ['CLI kancaları onarıldı (1 hesap)'],
          Report: {
            version: '5.0.0',
            checks: [{ id: 'hooks', label: 'Kancalar', status: 'ok', detail: 'hazır' }],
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


test('interrupted workers show saved progress and require an explicit resume', async (t) => {
  const root = 'C:\\örnek';
  const { get, click, calls } = await panel(t, {
    state: { StudioRoot: root, Studio: { Tasks: [{
      ID: 'keep-two', Phase: 'başarısız', Task: 'üç parçayı birleştir', Agents: 3,
      WorkersPending: true, BranchOnly: true,
      Specialists: [
        { Role: 'Arayüz', State: 'kaydedildi' },
        { Role: 'İş mantığı', State: 'başarısız', Error: 'kesildi' },
        { Role: 'Test', State: 'korundu' },
      ],
    }] } },
  });
  assert.match(get('#studio .workRow').textContent, /2\/3 uzman/);
  assert.ok(get('[data-cmd="studioPrune"]').disabled);
  assert.ok(get('[data-cmd="studioCancel"]'));
  await click('[data-cmd="studioInspect"]');
  assert.match(get('#dialog .specCard').textContent, /kaydedildi/);
  await click('#dialog [data-cmd="close"]');
  await click('[data-cmd="studioResume"]');
  assert.match(get('#dialog').textContent, /1 uzman/);
  assert.match(get('#dialog').textContent, /kota/i);
  assert.match(get('#dialog').textContent, /ayrı dal/i);
  assert.ok(!calls.some((r) => r.Action === 'studioResume'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioResume');
  assert.equal(calls.at(-1).Text, 'keep-two');
  assert.equal(calls.at(-1).Root, root);
});

test('paused and blocked boards never launch an interrupted worker from a click', async (t) => {
  for (const option of ['Paused', 'Blocked']) {
    const { get, calls } = await panel(t, {
      state: { StudioRoot: 'C:\\example', Studio: { [option]: true, Tasks: [
        { ID: 'cut', Phase: 'kesildi', Task: 'kaydı koru', WorkersPending: true, Agents: 1 },
      ] } },
    });
    const button = get('[data-cmd="studioResume"]');
    assert.ok(button?.disabled, option);
    button.click();
    assert.ok(!calls.some((r) => r.Action === 'studioResume'));
  }
});

test('unpause is available with only a pending checkpoint and does not start the queue', async (t) => {
  const { click, calls, get } = await panel(t, {
    state: { StudioRoot: 'C:\\recovery', Studio: { Paused: true, Tasks: [
      { ID: 'cut', Phase: 'kesildi', Task: 'blocked', WorkersPending: true, Agents: 1 },
    ] } },
  });
  assert.ok(!get('[data-cmd="studioUnpause"]')?.disabled);
  await click('[data-cmd="studioUnpause"]');
  assert.equal(calls.at(-1).Action, 'studioUnpause');
  assert.ok(!calls.some((r) => r.Action === 'studioRun'));
});

test('project conversations are loaded on demand and a pending ID needs confirmation', async (t) => {
  const root = 'C:\\örnek';
  const first = 'ab00cdef-1d11-4abc-8444-112233445566';
  const { get, click, calls } = await panel(t, {
    state: { CanResume: true, Prefs: { Recent: [root], Refresh: 60 } },
    onPost: ({ Action }) => Action === 'sessionList' ? [
      { ID: first, Model: 'gemini-sample', Available: true, Pending: true, Updated: Date.now() },
      { ID: 'b1234abc-aaaa-4a22-9eee-000000000001', Model: '<img src=x>', Available: true, Active: true },
      { ID: 'e4432354-bbbb-4a22-a111-000000000002', Available: false },
    ] : undefined,
  });
  assert.ok(!calls.some((x) => x.Action === 'sessionList'));
  await click('[data-cmd="sessionList"]');
  assert.equal(calls.at(-1).Root, root);
  assert.match(get('#dialog').textContent, /ab00cdef/);
  assert.match(get('#dialog').textContent, /gemini-sample/);
  assert.equal(get('#dialog img'), null);
  assert.ok(get('[data-cmd="sessionOpen"][data-id^="b123"]').disabled);
  assert.ok(get('[data-cmd="sessionOpen"][data-id^="e443"]').disabled);
  await click('[data-cmd="sessionOpen"][data-id^="ab00"]');
  assert.match(get('#dialog').textContent, /devam mesajı/i);
  assert.ok(!calls.some((x) => x.Action === 'sessionOpen'));
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'sessionOpen');
  assert.equal(calls.at(-1).Root, root);
  assert.equal(calls.at(-1).Text, first);
});

test('Auto call limit validates numeric input and shows exact usage per task', async (t) => {
  const { get, click, calls } = await panel(t, {
    state: { StudioRoot: 'C:\\demo', Studio: {
      CallLimit: 5,
      Tasks: [{
        ID: 'q1', Task: 'testler', Phase: 'kesildi', ModelCalls: 4,
        CallsByRole: { plan: 1, swarm: 2, review: 1 },
      }],
    } },
  });
  assert.match(get('.workRow').textContent, /4\/5 çağrı/);
  await click('[data-cmd="studioInspect"]');
  assert.match(get('#dialog').textContent, /Planlama 1/);
  assert.match(get('#dialog').textContent, /Uzman 2/);
  await click('#dialog [data-cmd="close"]');
  await click('[data-cmd="projectSettings"]');
  assert.equal(get('#projLimit').value, '5');
  for (const bad of ['', '-1', '2.7', '201']) {
    get('#projLimit').value = bad;
    await click('#dialog [data-cmd="confirm"]');
    assert.ok(!calls.some((r) => r.Action === 'projectSettings'));
    assert.match(get('#dialog #dError').textContent, /0.*200/);
  }
  get('#projLimit').value = '9';
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).CallLimit, 9);
});

test('resume merged review explains reused approvals, retest and remaining budget', async (t) => {
  const { get, click, calls } = await panel(t, {
    state: { StudioRoot: 'C:\\review', Studio: { CallLimit: 7, Tasks: [{
      ID: 'verify', Phase: 'başarısız', Task: 'büyük yama', Workspace: 'combined',
      ReviewChunks: 4, ApprovedChunks: 2, SavedChecks: 1, ModelCalls: 5,
    }] } },
  });
  assert.match(get('.workRow').textContent, /2\/4 bölüm/);
  await click('[data-cmd="studioResume"]');
  assert.match(get('#dialog').textContent, /testler yeniden/i);
  assert.match(get('#dialog').textContent, /değişme/);
  assert.match(get('#dialog').textContent, /2 çağrı/);
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'studioResume');
  await click('[data-cmd="studioInspect"]');
  assert.match(get('#dialog').textContent, /1 inceleme/);
  assert.ok(get('#dialog [data-cmd="studioRecheck"]'));
});


test('background refresh preserves task ID, keyboard focus and list scroll position', async (t) => {
  const { get, win, state } = await panel(t, {
    state: { StudioRoot: 'C:\\one', Studio: { Tasks: [
      { ID: 'older', Task: 'A', Phase: 'sırada' },
      { ID: 'newer', Task: 'B', Phase: 'sırada' },
    ] } },
  });
  const target = '[data-cmd="studioInspect"][data-id="older"]';
  get('#workList').scrollTop = 110;
  get(target).focus();
  await win.neonRefresh();
  assert.equal(win.document.activeElement, get(target));
  assert.equal(get('#workList').scrollTop, 110);
  state.Studio.Tasks.shift();
  await win.neonRefresh();
  assert.notEqual(win.document.activeElement?.dataset.id, 'newer');
});

test('task filters reset between projects and support unaccented Turkish search', async (t) => {
  const { get, click, win, state } = await panel(t, {
    state: { StudioRoot: 'C:\\one', Studio: { Tasks: [
      { ID: 'a1', Task: 'GİRİŞ çıkışını doğrula', Phase: 'sırada' },
      { ID: 'b1', Task: 'Logo', Phase: 'tamamlandı' },
    ] } },
  });
  await click('[data-cmd="studioFilter"][data-filter="sırada"]');
  const search = get('#taskSearch');
  search.value = 'giris cikisini';
  search.dispatchEvent(new win.Event('input', { bubbles: true }));
  assert.match(get('#workList').textContent, /GİRİŞ/);
  state.StudioRoot = 'C:\\two';
  state.Studio = { Tasks: [{ ID: 'c1', Task: 'Dağıtım', Phase: 'tamamlandı' }] };
  await win.neonRefresh();
  assert.equal(get('#taskSearch').value, '');
  assert.equal(get('[data-filter="all"]').getAttribute('aria-pressed'), 'true');
  assert.match(get('#workList').textContent, /Dağıtım/);
});

test('system diagnostics run a clearly labelled offline rehearsal without a project or Google login', async (t) => {
  const { get, win, click, calls } = await panel(t, {
    state: { Bound: [false, false, false], Busy: true },
    onPost(r) {
      if (r.Action === 'studioDoctor') return { checks: [] };
      if (r.Action === 'rehearse') return {
        Mode: 'offline', Passed: true, ModelCalls: 0, LocksReleased: true,
        MissingRecordStopped: true, DurationMs: 407,
        Sessions: [1, 2, 3].map((Terminal) => ({
          Terminal, Order: [1, 2, 3], Backup: true, Restored: true, NoReplay: true,
        })),
      };
    },
  });
  await click('[data-cmd="studioDoctor"]');
  const before = calls.length;
  await click('#dialog [data-cmd="rehearse"]');
  assert.deepEqual(calls.slice(before).map((r) => Object.keys(r)), [['Action']]);
  assert.equal(calls.at(-1).Action, 'rehearse');
  assert.match(get('#dialog').textContent, /çevrimdışı/i);
  assert.match(get('#dialog').textContent, /407 ms/);
  assert.match(get('#dialog').textContent, /0 model çağrısı/);
  assert.equal(win.document.querySelectorAll('#dialog .rehearsalRow').length, 3);
  assert.match(get('#dialog .rehearsalRow').textContent, /1 → 2 → 3/);
  await click('#dialog [data-cmd="studioDoctor"]');
  assert.equal(get('#dTitle').textContent, 'Sistem durumu');
});

test('local flow asks before running and describes the failed screen without HTML injection', async (t) => {
  const root = 'C:\\demo';
  const sample = { ok: false, steps: 8, durationMs: 1250, output: 'C:\\demo\\png',
    screens: [
      { name: 'masaustu', width: 1440, height: 960, ok: true, completed: 8 },
      { name: 'tablet', width: 768, height: 1024, ok: false, completed: 1, failedStep: 2, reason: '<img src=x> öğe yok' },
      { name: 'mobil', width: 390, height: 844, ok: true, completed: 8 },
    ] };
  const { get, click, calls, win } = await panel(t, {
    state: { StudioRoot: root, Bound: [false, false, false], Studio: {
      Tasks: [{ ID: 'done1', Phase: 'başarısız', Task: 'arayüz', PageTest: sample }],
    } },
    onPost: (r) => r.Action === 'pageFlow' ? sample : undefined,
  });
  await click('[data-cmd="studioDoctor"]');
  await click('#dialog [data-cmd="pageFlow"]');
  assert.match(get('#dialog').textContent, /neon\.akis\.json/);
  assert.equal(calls.filter(r => r.Action === 'pageFlow').length, 0);
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'pageFlow');
  assert.equal(calls.at(-1).Root, root);
  assert.equal(win.document.querySelectorAll('#dialog .flowScreen').length, 3);
  assert.equal(get('#dialog img'), null);
  assert.match(get('#dialog').textContent, /Tablet/);
  assert.match(get('#dialog').textContent, /2\. adım/);
  assert.match(get('#dialog').textContent, /C:\\demo\\png/);
  await click('#dialog [data-cmd="close"]');
  await click('[data-cmd="studioInspect"]');
  assert.match(get('#dialog').textContent, /2\. adım/);
  assert.equal(get('#dialog img'), null);
});

test('project map navigates actual file relationships in memory and searches without a model', async (t) => {
  const root = 'C:\\demo';
  const report = {
    total: 90, scanned: 78, links: 137, limited: true, matched: true,
    files: [
      { path: 'src/kota.ts', uses: ['src/saat.ts'], usedBy: ['a/<img src=x>.tsx'], tests: ['src/kota.test.ts'] },
      { path: 'src/saat.ts', usedBy: ['src/kota.ts'] },
    ],
  };
  const { get, click, calls, win } = await panel(t, {
    state: { StudioRoot: root, Bound: [false, false, false] },
    onPost: (r) => r.Action === 'projectMap' ? report : undefined,
  });
  await click('[data-cmd="studioDoctor"]');
  assert.equal(calls.some(r => r.Action === 'projectMap'), false);
  await click('#dialog [data-cmd="projectMap"]');
  assert.equal(get('#dTitle').textContent, 'Proje haritası');
  assert.equal(calls.at(-1).Root, root);
  assert.equal(calls.at(-1).Text, '');
  assert.equal(win.document.activeElement, get('#mapQuery'));
  assert.match(get('#dialog').textContent, /137 bağlantı/);
  assert.match(get('#dialog').textContent, /Kısmi/);
  assert.match(get('#dialog').textContent, /0 model çağrısı/);
  assert.equal(get('#dialog img'), null);
  assert.equal(get('#mapSelected').textContent, 'src/kota.ts');
  assert.match(get('#mapDetail').textContent, /Testler/);
  await click('#mapDetail [data-path="src/saat.ts"]');
  assert.equal(get('#mapSelected').textContent, 'src/saat.ts');
  assert.equal(calls.filter(r => r.Action === 'projectMap').length, 1);
  await click('#mapList [data-path="src/kota.ts"]');
  await click('#mapDetail [data-path="src/kota.test.ts"]');
  assert.equal(calls.at(-1).Text, 'src/kota.test.ts');
  get('#mapQuery').value = '  kota süresi  ';
  get('#mapQuery').dispatchEvent(new win.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await turn();
  assert.equal(calls.at(-1).Text, 'kota süresi');
  assert.equal(calls.at(-1).Root, root);
});

test('project map empty state is accessible and never browses without a selected project', async (t) => {
  const empty = await panel(t);
  await empty.click('[data-cmd="studioDoctor"]');
  assert.equal(empty.get('#dialog [data-cmd="projectMap"]'), null);
  const { get, click } = await panel(t, {
    state: { StudioRoot: 'C:\\empty' },
    onPost: (r) => r.Action === 'projectMap' ? { total: 0, scanned: 0, links: 0, files: [] } : undefined,
  });
  await click('[data-cmd="studioDoctor"]');
  await click('#dialog [data-cmd="projectMap"]');
  assert.match(get('#dialog').textContent, /uygun dosya bulunamadı/i);
});

test('wait notices distinguish estimated and confirmed deadlines and disappear after wake-up', async (t) => {
  const now = Date.now();
  const one = { Key: 'wait11', Project: 'C:\\demo', Phase: 'waiting', Kind: 'terminal', Slot: 0,
    Model: 'gemini', Started: now - 3600000, WaitUntil: now + 600000 };
  const two = { ...one, Key: 'retry1', WaitEstimated: true, Phase: 'rechecking', WaitUntil: now + 8000 };
  const { win, state, get, calls } = await panel(t, { state: { Auto: false, Sessions: [one, two] } });
  const notices = win.document.querySelectorAll('#sessions .jobWait');
  assert.equal(notices.length, 2);
  assert.match(get('#sessions').textContent, /Seçili hesap dolu/);
  assert.match(notices[0].textContent, /Sonraki kontrol/);
  assert.match(notices[0].textContent, /10 dk/);
  assert.match(notices[1].textContent, /Tahmini kontrol/);
  assert.match(get('#sessions').textContent, /Kota doğrulanıyor/);
  state.Sessions = [{ ...one, Slot: 1, Phase: 'working' }];
  win.dispatchEvent(new win.Event('focus'));
  await turn();
  assert.equal(get('#sessions .jobWait'), null);
  assert.equal(calls.at(-1).Action, 'state');
});


test('routing uses projected order per group and explains skipped slots without a new query', async (t) => {
  const until = Date.now() + 1200000;
  const gem = {
    policy: 'quota', next: 3, order: [3, 2], slots: [
      { slot: 1, state: 'cooldown', load: 0, retry_at: until },
      { slot: 2, state: 'probe', load: 1, weight: 75, measured_at: Date.now() },
      { slot: 3, state: 'probe', load: 0, weight: 67, measured_at: Date.now() },
    ],
  };
  const other = {
    policy: 'balanced', next: 2, order: [2, 1, 3],
    slots: [1, 2, 3].map((slot) => ({ slot, state: 'probe', load: slot === 2 ? 0 : 1 })),
  };
  const { get, click, calls, win } = await panel(t, { state: {
    Routes: [gem, other], Names: ['<img src=x>', '', ''], Bound: [true, true, true],
    Empty: [[until, 0], [0, 0], [0, 0]],
  }, cards: [fixture(1, 0, 0.4), fixture(2, 0.8, 0.75), fixture(3, 0.67, 0.7)] });
  assert.equal(get('#flow .active').textContent.trim(), '03');
  assert.match(get('#switchText').textContent, /Hesap 3/);
  assert.deepEqual([...win.document.querySelectorAll('#flow .node')].map((n) => n.textContent.trim()), ['03', '02', '01']);
  assert.match(get('#flow .cooling').title, /Beklemede/);
  await click('#flow .active');
  assert.ok(get('#dialog').open);
  assert.match(get('#routeDetails').textContent, /1 oturum/);
  assert.match(get('#routeDetails').textContent, /75/);
  assert.match(get('#routeDetails').textContent, /eşit yük/i);
  assert.ok(!get('#routeDetails img'));
  assert.ok(!get('#routeDetails').textContent.includes('@example'));
  get('#dialog').close();
  await click('[data-cmd="other"]');
  assert.equal(get('#flow .active').textContent.trim(), '02');
  assert.ok(!get('#flow .cooling'));
  assert.equal(calls.length, 2);
});

test('routing avoids claiming an active slot while all accounts wait or state is unavailable', async (t) => {
  const when = Date.now() + 90000;
  const plan = { policy: 'circular', order: [], next: 0, retry_at: when, estimated: true,
    slots: [1, 2, 3].map((slot) => ({ slot, state: slot === 3 ? 'unbound' : 'cooldown',
      load: 0, retry_at: slot < 3 ? when : 0, estimated: true })) };
  const { get, click } = await panel(t, { state: { Routes: [plan, plan] } });
  assert.ok(!get('#flow .active'));
  assert.match(get('#switchText').textContent, /Tahmini kontrol/);
  assert.ok(get('#flow [data-cmd="add"]'));
  await click('#flow [data-cmd="route"]');
  assert.match(get('#routeDetails').textContent, /Tahmini/);
  const failed = await panel(t, { state: { Routes: [plan, plan], HubError: true } });
  assert.ok(!failed.get('#flow .active'));
  assert.match(failed.get('#switchText').textContent, /okunamadı/);
});


test('a pending session can be inspected without sending a continuation or changing other sessions', async (t) => {
  const root = 'C:\\demo';
  const id = '3903c107-cbad-4a01-84aa-391038ce9b23';
  const uncertain = '4103c107-cbad-4a01-84aa-391038ce9b23';
  const { get, click, calls } = await panel(t, {
    state: { Prefs: { Recent: [root], Refresh: 60 } },
    onPost: (r) => r.Action === 'sessionList' ? [
      { ID: id, Available: true, Pending: true },
      { ID: uncertain, Available: true, NeedsCheck: true },
    ] : undefined,
  });
  await click('[data-cmd="sessionList"]');
  assert.match(get('#dialog').textContent, /Kontrol gerekli/);
  assert.ok(!get('[data-cmd="sessionOpen"][data-id^="4103"][data-pending="1"]'));
  await click('[data-cmd="sessionInspect"][data-id^="3903"]');
  assert.equal(calls.at(-1).Action, 'sessionOpen');
  assert.equal(calls.at(-1).Value, true);
  assert.equal(calls.at(-1).Root, root);
  assert.equal(calls.at(-1).Text, id);
  assert.equal(calls.filter((r) => r.Action === 'sessionOpen').length, 1);
});


test('the project list offers confirmed recovery only for a missing record with a local backup', async (t) => {
  const root = 'C:\\demo';
  const id = 'b8ea0e1b-cbad-4a01-84aa-391038ce9b23';
  const backup = Date.now() - 100000;
  const { get, click, calls } = await panel(t, {
    state: { Prefs: { Recent: [root], Refresh: 60 } },
    onPost: (r) => r.Action === 'sessionList' ? [
      { ID: id, Available: false, Pending: true, BackupTime: backup },
      { ID: 'b1c208bc-cbad-4a01-84aa-391038ce9b23', Available: true, BackupTime: Date.now() },
      { ID: '75edc072-cbad-4a01-84aa-391038ce9b23', Available: false },
    ] : undefined,
  });
  await click('[data-cmd="sessionList"]');
  assert.match(get('#dialog').textContent, /Yedek var/);
  assert.ok(!get('[data-cmd="sessionRecover"][data-id^="b1c2"]'));
  assert.ok(!get('[data-cmd="sessionRecover"][data-id^="75ed"]'));
  assert.ok(!get('[data-cmd="sessionOpen"][data-id^="b8ea"]'));
  await click('[data-cmd="sessionRecover"]');
  assert.match(get('#dialog').textContent, /mesaj gönder/i);
  assert.equal(calls.filter((x) => x.Action === 'recover').length, 0);
  await click('#dialog [data-cmd="confirm"]');
  assert.equal(calls.at(-1).Action, 'recover');
  assert.equal(calls.at(-1).BackupTime, backup);
  assert.equal(calls.at(-1).Root, root);
  assert.equal(calls.at(-1).Text, id);
});

// The WebView serializes doctorReport and doctorCheck with their Go JSON
// tags. The outer fix response is an untagged map with Actions and Report.
test('doctor reads its Windows JSON contract and keeps other repairs actionable after a fix', async (t) => {
  const doctor = {
    version: '5.0.0',
    ready: false,
    checks: [
      { id:'handoff', status:'error', label:'Konuşma geçişi', detail:'Hesap 3 · <img src=broken> farklı klasör' },
      { id:'hooks', status:'warn', label:'CLI kancaları', detail:'Okunamadı', fix:'hooks' },
      { id:'tray', status:'info', label:'Bildirim simgesi', detail:'kapalı', fix:'tray' },
    ],
  };
  const { click, get, calls } = await panel(t, {
    onPost(r, state) {
      if (r.Action === 'studioDoctor') return doctor;
      if (r.Action === 'studioDoctorFix') return {
        Actions:['Kancalar düzeltildi'], State:state, Report: { ...doctor, checks: [doctor.checks[0], doctor.checks[2]] },
      };
    },
  });
  await click('[data-cmd="studioDoctor"]');
  assert.match(get('#dialog').textContent, /Konuşma geçişi/);
  assert.match(get('#dialog').textContent, /Hesap 3 · <img src=broken>/);
  assert.match(get('#dialog').textContent, /5\.0\.0/);
  assert.ok(!get('#dialog img'));
  assert.equal(get('#dialog .doctorBadge.error').textContent,'Hata');
  await click('#dialog [data-fix="hooks"]');
  assert.equal(calls.at(-1).Text, 'hooks');
  assert.match(get('#dialog .fixBanner').textContent, /Kancalar düzeltildi/);
  assert.ok(!get('#dialog [data-fix="hooks"]'));
  assert.equal(get('#dialog [data-fix="tray"]').disabled, false);
  assert.equal(get('#dialog [data-fix="all"]').disabled, false);
});

test('conversation search and status filters are local, accent tolerant and distinguish matching prefixes', async (t) => {
  const rows = [
    { ID: '835fa01b-1122-4000-8321-000000000011', Model: 'Gemini-Flash', Available: true, NeedsCheck: true },
    { ID: '835fa01b-1133-4000-8821-000000000022', Model: 'Test', Available: true, Pending: true },
    { ID: '4923a700-1133-4000-8821-000000000033', Model: 'Test', Available: false, BackupTime: Date.now() },
    { ID: '20b3a700-1133-4000-8821-000000000044', Model: 'Test', Available: false },
    { ID: 'f0b3a700-1133-4000-8821-000000000055', Available: true, Active: true },
    { ID: 'd0b3a700-1133-4000-8821-000000000066', Available: true },
  ];
  const { get, click, calls, win } = await panel(t, {
    state: { Prefs: { Recent: ['C:\\kod'], Refresh: 60 } },
    onPost: ({ Action }) => Action === 'sessionList' ? rows : undefined,
  });
  await click('[data-cmd="sessionList"]');
  const before = calls.length;
  const visible = () => [...win.document.querySelectorAll('.conversationRow:not([hidden])')];
  const input = get('#sessionSearch');
  const set = (q) => {
    input.value = q;
    input.dispatchEvent(new win.Event('input', { bubbles: true }));
  };
  assert.ok(input);
  assert.equal(win.document.activeElement, input);
  assert.equal(visible().length, 6);
  assert.notEqual(visible()[0].querySelector('[data-cmd="copySession"]').textContent,
    visible()[1].querySelector('[data-cmd="copySession"]').textContent);
  assert.deepEqual(visible().map((row) => row.dataset.status), ['review','pending','backup','missing','active','ready']);
  set('  GEMİNİ  ');
  assert.equal(visible().length, 1);
  assert.match(visible()[0].textContent, /Kontrol gerekli/);
  set('acik');
  assert.match(visible()[0].textContent, /Açık/);
  set('835fa01b');
  assert.equal(visible().length, 2);
  const filter = get('#sessionFilter');
  filter.value = 'pending';
  filter.dispatchEvent(new win.Event('change', { bubbles: true }));
  assert.equal(visible().length, 1);
  assert.equal(visible()[0].querySelector('[data-cmd="sessionOpen"]').dataset.id, rows[1].ID);
  set('0000000011');
  assert.equal(visible().length, 0);
  assert.match(get('#sessionCount').textContent, /0\s*\/\s*6/);
  await click('#sessionReset');
  assert.equal(input.value, '');
  assert.equal(visible().length, rows.length);
  assert.equal(win.document.activeElement, input);
  assert.equal(calls.length, before);
});

test('copying a session uses the complete ID only and offers manual selection if clipboard is blocked', async (t) => {
  const id = 'aa002020-1122-4000-abcd-123456789abc';
  const { get, click, win, calls } = await panel(t, {
    state: { Prefs: { Recent: ['C:\\ornek'], Refresh: 60 } },
    onPost: ({ Action }) => Action === 'sessionList' ? [{ ID: id, Available: true, Pending: true }] : undefined,
  });
  let value = '', denied = false;
  Object.defineProperty(win.navigator, 'clipboard', { value: { writeText: async (s) => {
    if (denied) throw new Error('permission denied');
    value = s;
  } } });
  await click('[data-cmd="sessionList"]');
  const before = calls.length;
  await click('[data-cmd="copySession"]');
  assert.equal(value, id);
  assert.match(get('#sessionCopyStatus').textContent, /kopyalandı/);
  denied = true;
  await click('[data-cmd="copySession"]');
  const fallback = get('#sessionManual');
  assert.equal(fallback.value, id);
  assert.ok(!fallback.hidden && fallback.readOnly);
  assert.equal(win.document.activeElement, fallback);
  assert.equal(fallback.selectionEnd - fallback.selectionStart, id.length);
  assert.equal(calls.length, before);
  assert.ok(get('#dialog').open);
});

test('ambiguous conversation prefixes stay distinct in both confirmation dialogs', async (t) => {
  const first = 'bb002020-1111-4000-abcd-123456789abc';
  const other = 'bb002020-2222-4000-abcd-123456789abc';
  const { get, click, calls } = await panel(t, {
    state: { Prefs: { Recent: ['C:\\ornek'], Refresh: 60 } },
    onPost: ({ Action }) => Action === 'sessionList' ? [
      { ID: first, Available: true, Pending: true },
      { ID: other, Available: false, BackupTime: Date.now() },
    ] : undefined,
  });
  for (const [cmd, id] of [['sessionOpen', first], ['sessionRecover', other]]) {
    await click('[data-cmd="sessionList"]');
    await click('[data-cmd="' + cmd + '"][data-id="' + id + '"]');
    assert.ok(get('#dialog').textContent.includes(id));
    await click('#dialog [data-cmd="close"]');
  }
  assert.ok(!calls.some(({ Action }) => ['sessionOpen','recover'].includes(Action)));
});

test('unfinished conversations beyond the usual history window are searchable and still require confirmation', async (t) => {
  const rows = Array.from({ length: 72 }, (_, i) => ({
    ID: i.toString(16).padStart(8, '0') + '-ff12-4321-8abc-987654321000',
    Available: true, Pending: true,
  }));
  const { get, click, calls, win } = await panel(t, {
    state: { Prefs: { Recent: ['C:\\demo'], Refresh: 60 } },
    onPost: ({ Action }) => Action === 'sessionList' ? rows : undefined,
  });
  await click('[data-cmd="sessionList"]');
  assert.match(get('#sessionCount').textContent, /72\s*\/\s*72/);
  const id = rows.at(-1).ID;
  const input = get('#sessionSearch');
  input.value = id;
  input.dispatchEvent(new win.Event('input', { bubbles: true }));
  assert.match(get('#sessionCount').textContent, /1\s*\/\s*72/);
  await click('.conversationRow:not([hidden]) [data-cmd="sessionOpen"]');
  assert.ok(get('#dialog').textContent.includes(id.slice(0, 8)));
  await click('#dialog [data-cmd="close"]');
  assert.ok(!calls.some(({ Action }) => Action === 'sessionOpen'));
});

async function pluginPanel(t) {
  const host = new JSDOM('<iframe></iframe>', {
    runScripts: 'dangerously',
    url: 'https://app.example.invalid',
  });
  t.after(() => host.window.close());
  const pane = host.window.document.querySelector('iframe').contentWindow;
  const sent = [];
  host.window.postMessage = (msg) => sent.push(msg);
  pane.document.open();
  pane.document.write(read('../extras/antigravity-app/panel.html'));
  pane.document.close();
  const receive = (data, source = host.window) => pane.dispatchEvent(new pane.MessageEvent('message', {
    source, data: { jsonrpc: '2.0', ...data },
  }));
  const hello = sent.find((m) => m.method === 'ui/initialize');
  assert.ok(hello);
  receive({ id: hello.id, result: {} });
  await turn();
  return { pane, sent, receive };
}

test('Antigravity plugin displays trace quota, confirmed zero and unknown independently', async (t) => {
  const { pane, sent, receive } = await pluginPanel(t);
  const result = {
    method: 'ui/notifications/tool-result',
    params: { structuredContent: {
      active: 1, ready: true, automatic: true,
      accounts: [
        { slot: 1, ready: true, short: '<1%', weekly: '45%' },
        { slot: 2, ready: true, empty: true, short: '0%', weekly: '<1%' },
        { slot: 3, ready: false, short: '—', weekly: '—' },
      ],
    } },
  };
  const texts = () => [...pane.document.querySelectorAll('#accounts .meter span')].map((e) => e.textContent);
  receive(result, pane);
  assert.deepEqual(texts(), Array(6).fill('—'));
  receive(result);
  assert.deepEqual(texts(), ['<%1', '%45', '%0', '<%1', '—', '—']);
  const bars = pane.document.querySelectorAll('#accounts progress');
  assert.equal(bars[0].getAttribute('aria-valuetext'), '%1’den az');
  assert.equal(bars[0].hasAttribute('value'), false);
  assert.equal(bars[2].value, 0);
  assert.equal(bars[2].getAttribute('aria-valuetext'), '%0');
  assert.equal(bars[5].getAttribute('aria-valuetext'), 'Bilinmiyor');
  assert.ok(!sent.some((msg) => msg.method === 'tools/call'));
});

test('plugin queue moves the right job and retains position across pages', async (t) => {
  const { pane, sent, receive } = await pluginPanel(t);
  const $ = (id) => pane.document.getElementById(id);
  const update = () => $('queueProject').dispatchEvent(new pane.Event('input'));
  const reply = async (payload) => {
    const msg = sent.at(-1);
    assert.equal(msg.params.name, 'neon_kuyruk');
    receive({ id: msg.id, result: { structuredContent: payload } });
    await turn();
  };
  const job = (n, position) => ({
    id: '20261227-140000-' + String(n).padStart(10, '0'), phase: 'sırada', position, agents: 2,
    branch_only: n === 2, call_limit: 3, model_calls: 0,
  });
  const first = job(1, 1), second = job(2, 2), ninth = job(9, 9);
  const page = (n, tasks) => ({ tasks, page: n, pages: 2, total: 9 });
  const changes = () => [...$('queueList').querySelectorAll('.queueItem button')];
  $('queueTab').click();
  $('queueProject').value = 'C:\\Projects\\sample';
  update();
  $('queueCheck').click();
  await reply(page(1, [first, second]));
  assert.equal(changes().length, 1);
  assert.equal(changes()[0].disabled, false);
  assert.match($('queueList').textContent, /Ayrı dal/);
  assert.match($('queueList').textContent, /0\/3/);
  assert.match($('queueState').textContent, /9 görev/);
  assert.equal($('queuePrev').disabled, true);
  assert.equal($('queueNext').disabled, false);
  $('queueNext').click();
  assert.equal(sent.at(-1).params.arguments.page, 2);
  assert.equal(changes()[0].disabled, true);
  await reply(page(2, [ninth]));
  assert.equal($('queueNext').disabled, true);
  assert.equal($('queuePrev').disabled, false);
  assert.equal(changes().length, 1, 'first job on page 2 can still advance');
  changes()[0].click();
  const command = sent.at(-1).params.arguments;
  assert.equal(command.action, 'move');
  assert.equal(command.id, ninth.id);
  assert.equal(command.direction, 'one');
  await reply({ id: ninth.id, message: 'Sıra güncellendi' });
  assert.equal(sent.at(-1).params.arguments.action, 'status');
  assert.equal(sent.at(-1).params.arguments.id, ninth.id);
  await reply(page(1, [first, { ...ninth, position: 8 }]));
  assert.match($('queueState').textContent, /Sıra güncellendi/);
  assert.equal($('queuePrev').disabled, true);
  assert.equal($('queueNext').disabled, false);
  const current = $('queueList').querySelector('[aria-current="true"]');
  assert.ok(current, 'moved row remains visible and announces its new position');
  assert.ok(current.textContent.includes(ninth.id));
  assert.equal(pane.document.activeElement, current);
  const detached = changes()[0];
  const before = sent.length;
  $('queueProject').value = 'C:\\Projects\\other';
  update();
  assert.equal($('queueList').textContent, '');
  assert.equal($('queuePages').hidden, true);
  detached.click();
  assert.equal(sent.length, before, 'a previous project button must never move another project’s task');
});

test('plugin queue confirms a successful add even if the refresh is interrupted', async (t) => {
  const { pane, sent, receive } = await pluginPanel(t);
  const $ = (id) => pane.document.getElementById(id);
  $('queueTab').click();
  $('queueProject').value = 'C:\\Projects\\sample';
  $('queueTask').value = 'Local queue simulation';
  $('queueTask').dispatchEvent(new pane.Event('input'));
  $('queueAdd').click();
  assert.equal(sent.at(-1).params.arguments.action, 'add');
  const id = '20261227-140000-0123456789';
  receive({ id: sent.at(-1).id, result: { structuredContent: { id, message: 'Sıraya eklendi' } } });
  await turn();
  assert.equal(sent.at(-1).params.arguments.id, id);
  receive({ id: sent.at(-1).id, error: { code: -32000, message: 'Offline' } });
  await turn();
  assert.match($('queueState').textContent, /Sıraya eklendi/);
  assert.match($('queueState').textContent, /yenilenemedi/);
  assert.equal($('queueTask').value, '');
  assert.equal(sent.filter((msg) => msg.params?.arguments?.action === 'add').length, 1);
  assert.equal($('queueCheck').disabled, false);
});


const cockpitFixture = () => ({
  Version:'6.0.0', StudioRoot:'C:\\örnek', Prefs:{Recent:['C:\\örnek','C:\\api'],Refresh:0},
  Studio:{Tasks:[{ID:'t1',Task:'Ara',Phase:'sırada'},{ID:'t2',Task:'Kaydet',Phase:'sırada'},{ID:'t3',Task:'Örnek',Phase:'taslak'},{ID:'t4',Task:'Güzel',Phase:'tamamlandı'}]},
  Sessions:[
    {Key:'123456',Project:'C:\\örnek',Model:'Neon',Kind:'terminal',Slot:1,Phase:'working',Started:Date.now()-60000},
    {Key:'999999',Project:'C:\\api',Model:'<img>',Kind:'terminal',Slot:2,Phase:'waiting',Started:Date.now()-20000},
  ],
});
test('Cockpit filters sessions by exact project, preserves attention and never reads a diff implicitly', async t=>{
 const {click,get,calls,state,win}=await panel(t,{state:cockpitFixture()});
 await click('[data-cmd="center"]');
 assert.equal(get('#controlView').querySelectorAll('.controlRow').length,2);
 assert.equal(get('#controlView img'),null);
 await click('[data-cmd="controlFilter"][data-index="1"]');
 assert.equal(get('#controlView').querySelectorAll('.controlRow').length,1);
 state.Sessions[1].Phase='working';win.dispatchEvent(new win.Event('focus'));await turn();
 assert.match(get('#controlView').textContent,/Çalışıyor/);
 assert.equal(calls.filter(r=>r.Action==='refresh').length,1);
 assert.ok(!calls.some(r=>r.Action==='liveDiff'));
});
test('Live code metadata is local, files are opt in, rendered as text and canceled on dialog replacement',async t=>{
 const {click,get,calls,state,win}=await panel(t,{state:cockpitFixture(),onPost:r=>r.Action==='liveDiff'?{Files:[{Path:'örnek.txt',Added:2,Removed:1}],Hidden:1,Patch:r.Text?'+<img src="test">':''}:undefined});
 await click('[data-cmd="changes"]');
 assert.equal(calls.at(-1).Text,'');
 assert.ok(get('#dialog').textContent.includes('örnek.txt'));
 await click('[data-cmd="selectFile"]');
 assert.equal(calls.at(-1).Text,'örnek.txt');
 assert.match(get('#dialog .diffView').textContent,/<img/);
 assert.equal(get('#dialog img'),null);
 state.StudioRoot='C:\\api';win.dispatchEvent(new win.Event('focus'));await turn();
 assert.equal(get('#dialog .diffView'),null);
});
test('Usage history bins observed points across dates, distinguishes no data and zero; never refreshes Google',async t=>{
 const stamp=date=>[date.getFullYear(),String(date.getMonth()+1).padStart(2,'0'),String(date.getDate()).padStart(2,'0')].join('-');
 const data=[{Date:stamp(new Date()),Slot:1,Gemini:4.5,Other:0},{Date:stamp(new Date()),Slot:2,Gemini:null,Other:2}];
 const {get,click,calls}=await panel(t,{state:cockpitFixture(),onPost:r=>r.Action==='usageHistory'?data:undefined});
 await click('[data-cmd="usage"]');
 assert.match(get('#usageChart').textContent,/4,5/);
 assert.equal(get('#usageChart').querySelectorAll('.barGroup').length,7);
 await click('[data-cmd="chartRange"][data-range="week"]');
 assert.equal(get('#usageChart').querySelectorAll('.barGroup').length,6);
 await click('[data-cmd="chartRange"][data-range="month"]');
 assert.equal(get('#usageChart').querySelectorAll('.barGroup').length,3);
 await click('[data-cmd="chartModel"][data-index="1"]');
 assert.match(get('#usageChart').textContent,/0 puan/);
 assert.equal(calls.filter(r=>r.Action==='usageHistory').length,1);
 assert.equal(calls.filter(r=>r.Action==='refresh').length,1);
});
test('Kanban supports keyboard reorder, internal drag/drop and no fabricated completed state',async t=>{
 const {win,click,get,calls}=await panel(t,{state:cockpitFixture()});
 await click('[data-cmd="boardMode"]');
 assert.equal(get('#taskBoard').querySelectorAll('[draggable="true"]').length,3);
 assert.equal(get('#taskBoard [data-task="t4"]').draggable,false);
 await click('[data-cmd="boardMove"][data-id="t1"][data-step="down"]');
 assert.equal(calls.at(-1).Action,'boardDrop');assert.equal(calls.at(-1).Name,'');
 const drag=(el,event)=>el.dispatchEvent(new win.Event(event,{bubbles:true,cancelable:true}));
 drag(get('[data-task="t2"]'),'dragstart');drag(get('[data-task="t1"]'),'drop');
 await turn();
 assert.equal(calls.at(-1).ID,'t2'); assert.equal(calls.at(-1).Name,'t1');
 drag(get('[data-task="t4"]'),'dragstart');drag(get('[data-task="t2"]'),'drop');
 await turn();assert.equal(calls.filter(r=>r.Action==='boardDrop').length,2);
 await click('[data-cmd="boardMove"][data-id="t3"][data-step="switch"]');
 assert.equal(calls.filter(r=>r.Action==='boardDrop').length,2);
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Text,'sırada');assert.equal(calls.at(-1).Kind,'taslak');
});
test('Terminal groups use selected root, preserve literal Unicode and never supply a shell command',async t=>{
 const {get,click,calls}=await panel(t,{state:cockpitFixture(),onPost:r=>r.Action==='terminalGroups'?[{Name:'Sabah',Entries:[{Label:'İstemci',Dir:'arayüz'}]}]:undefined});
 await click('[data-cmd="groups"]');
 assert.match(get('#dialog').textContent,/İstemci/);
 await click('[data-cmd="groupStart"]');
 assert.equal(calls.at(-1).Action,'groupStart');
 assert.equal(calls.at(-1).Root,'C:\\örnek');
 assert.equal(calls.at(-1).Name,'Sabah');
 assert.equal(calls.at(-1).Text,undefined);
 await click('[data-cmd="groups"]');
 get('#groupTitle').value='Yeni';
 get('[data-group-dir]').value='arayüz';
 await click('[data-cmd="groupSave"]');
 assert.ok(calls.find(r=>r.Action==='groupSave'&&r.Name==='Yeni'&&JSON.parse(r.Text)[0].Dir==='arayüz'));
});
test('Voice shortcut requires click, mirrors editable text without auto-submitting and supports explicit options',async t=>{
 const {get,click,calls,win}=await panel(t,{state:cockpitFixture()});
 assert.ok(!calls.some(r=>r.Action==='dictate'));
 await click('[data-cmd="voiceTask"]');
 assert.equal(calls.at(-1).Action,'dictate');
 const input=get('#workText');
 input.value='Üç uzmanla ayrı dalda testleri yenile';
 input.dispatchEvent(new win.Event('input',{bubbles:true}));
 assert.match(get('#voicePreview').textContent,/testleri yenile/);
 assert.ok(!calls.some(r=>r.Action==='studioAdd'));
 await click('[data-cmd="voiceOptions"]');
 assert.equal(get('#workAgents').value,'3');assert.equal(get('#workBranch').checked,true);
 assert.equal(input.value,'testleri yenile');
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Action,'studioAdd');
 assert.equal(calls.at(-1).Text,'testleri yenile');
 assert.equal(calls.at(-1).Branch,true);
 assert.ok(!calls.some(r=>r.Action==='studioRun'));
});
test('Quota policy, verified forecast and priority queue are explicitly controlled',async t=>{
 const state=cockpitFixture();
 state.Routes=[{policy:'balanced',next:1,order:[1,2],priority:true,slots:[
 {state:'eligible',load:1,reserve_pct:20,forecast:{minutes:25,samples:4,window:'5h',measured_at:Date.now()}},
 {state:'eligible',load:1},{state:'unbound',load:0}],waiting:[{position:1,kind:'terminal',ready_at:Date.now()+5000}]}];
 const {get,click,calls}=await panel(t,{state});
 await click('[data-cmd="route"]');
 assert.match(get('#dialog').textContent,/25 dk/);
 assert.match(get('#dialog').textContent,/1\. Terminal/);
 await click('[data-cmd="reserveOpen"][data-slot="1"]');
 get('#quotaPercent').value='31';
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Action,'quotaReserve');
 assert.equal(calls.at(-1).Slot,1);assert.equal(calls.at(-1).Seconds,31);
 await click('[data-cmd="route"]');
 await click('[data-cmd="quotaPriority"]');
 assert.equal(calls.at(-1).Action,'quotaPriority');
 assert.equal(calls.at(-1).Value,false);
});
test('Recovery, night mode and update actions require confirmation and decline invalid budgets',async t=>{
 const {get,click,calls}=await panel(t,{state:{...cockpitFixture(),Release:{Newer:true,Version:'6.1.0',Asset:'demo.zip'}}});
 await click('[data-cmd="night"]');
 get('#nightBudget').value='201';await click('#dialog [data-cmd="confirm"]');
 assert.ok(!calls.some(r=>r.Action==='nightStart'));
 get('#nightBudget').value='17';await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Action,'nightStart'); assert.equal(calls.at(-1).Seconds,17);
 await click('[data-cmd="resumeAll"]');assert.ok(!calls.some(r=>r.Action==='resumeAll'));
 await click('#dialog [data-cmd="confirm"]');assert.equal(calls.at(-1).Action,'resumeAll');
 await click('[data-cmd="installLatest"]');assert.ok(!calls.some(r=>r.Action==='installLatest'));
 await click('#dialog [data-cmd="confirm"]');assert.equal(calls.at(-1).Action,'installLatest');
});

test('Drafts keep full text and require explicit confirmation to enter the live queue',async t=>{
 const {get,click,calls,win}=await panel(t,{state:cockpitFixture()});
 await click('[data-cmd="studioNew"]');
 get('#workText').value='Öneri';
 await click('#asDraft');
 assert.match(get('#dialog [data-cmd="confirm"]').textContent,/Tasla/);
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Action,'saveDraft');
 await click('[data-cmd="studioEdit"][data-id="t3"]');
 assert.equal(get('#workText').value,'Örnek');
 get('#workText').value='İncelendi';
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Action,'studioEdit');
 await click('[data-cmd="boardMove"][data-id="t3"]');
 assert.equal(get('#dialog').open,true);
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.at(-1).Expected,'Örnek');
 assert.ok(!calls.some(r=>r.Action==='studioRun'||r.Action==='studioAdd'));
});

test('Disk age preview never applies without confirmation, stale preview is invalidated, retention is opt-in',async t=>{
 const {get,click,calls,win}=await panel(t,{onPost:r=> {
    if(r.Action==='retentionDays') return 0;
    if(r.Action==='diskReport')return {Days:r.Seconds,Count:2,Protected:1,Bytes:2048};
 }});
 await click('[data-cmd="disk"]');
 assert.equal(get('#diskAge').value,'14');
 assert.equal(get('#diskAuto').checked,false);
 assert.match(get('#diskInfo').textContent,/2/);
 assert.equal(calls.at(-1).Value,false);
 get('#diskAge').value='20';
 get('#diskAge').dispatchEvent(new win.Event('input',{bubbles:true}));
 assert.equal(get('[data-cmd="diskApply"]').disabled,true);
 await click('[data-cmd="diskPreview"]');
 assert.equal(calls.at(-1).Seconds,20);
 await click('[data-cmd="diskApply"]');
 assert.ok(!calls.some(r=>r.Action==='diskReport'&&r.Value));
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.find(r=>r.Action==='diskReport'&&r.Value).Seconds,20);
 await click('[data-cmd="disk"]');
 await click('#diskAuto');
 get('#diskAge').value='366';
 await click('[data-cmd="diskSave"]');
 assert.ok(!calls.some(r=>r.Action==='setRetention'));
 get('#diskAge').value='30';
 await click('[data-cmd="diskSave"]');
 assert.ok(!calls.some(r=>r.Action==='setRetention'));
 await click('#dialog [data-cmd="confirm"]');
 assert.equal(calls.find(r=>r.Action==='setRetention').Seconds,30);
});
