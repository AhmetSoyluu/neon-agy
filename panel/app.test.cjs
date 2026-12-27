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
      for (const name of ['NoBalance', 'NoBackup', 'Muted']) if (name in r) state.Prefs[name] = r[name];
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
