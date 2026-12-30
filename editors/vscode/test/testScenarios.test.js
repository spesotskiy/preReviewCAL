'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const fs = require('node:fs');
const path = require('node:path');
const {
  testScenariosMethod,
  testScenarioKey,
  createTestPackState,
  addToTestPack,
  removeFromTestPack,
  clearTestPack,
  togglePackEntryChecked,
  setAllPackChecked,
  selectPackItemsForRun,
  formatPackCodeunitFilter,
  buildTestRunPlan,
  createEmptyTestFilter,
  toggleFilterTag,
  buildQueryParams,
  buildScenarioQuickPickItems,
  renderTestScenariosHtml,
  escapeHtml,
  testRunMethod,
  buildTestRunParams,
  indexRunOutcomes,
  selectFailedPackItems,
  formatDurationMs,
} = require('../out/testScenarios.js');

function item(overrides) {
  return {
    codeunitId: 134000,
    codeunitName: 'Sales Test',
    methodName: 'TestOrder',
    methodLine: 10,
    path: 'codeunits/COD134000.txt',
    uri: 'file:///repo/codeunits/COD134000.txt',
    format: 'ripside',
    documented: true,
    features: ['Sales', 'Order'],
    scenarioId: '363069',
    scenarioTitle: 'Order posting',
    scenarioLine: 5,
    blocks: [
      { kind: 'given', line: 6, steps: [{ text: 'a customer exists', line: 7 }] },
      { kind: 'when', line: 8, steps: [{ text: 'the order is posted', line: 9 }] },
      { kind: 'then', line: 10, steps: [{ text: 'the invoice exists', line: 11 }] },
    ],
    ...overrides,
  };
}

test('method constant matches the LSP contract', () => {
  assert.equal(testScenariosMethod, 'ripside/testScenarios');
  assert.equal(
    testScenarioKey({ codeunitId: 134000, methodName: 'TestORDER' }),
    '134000|testorder',
  );
});

test('toggleFilterTag adds, removes on second click, case-insensitive, immutable', () => {
  const empty = [];
  const one = toggleFilterTag(empty, 'Order');
  assert.deepEqual(one, ['Order']);
  assert.deepEqual(empty, []);
  assert.deepEqual(toggleFilterTag(one, 'Sales'), ['Order', 'Sales']);
  assert.deepEqual(toggleFilterTag(one, 'order'), []);
  assert.deepEqual(toggleFilterTag(one, 'ORDER'), []);
  assert.deepEqual(one, ['Order'], 'input must not be mutated');
  assert.deepEqual(toggleFilterTag(one, '  '), ['Order']);
});

test('multi-pass pack accumulation: tags, then codeunit id, then changed-in-branch', () => {
  const a = item({ methodName: 'TestA' });
  const b = item({ methodName: 'TestB', codeunitId: 134001 });
  const c = item({ methodName: 'TestC', documented: false, features: undefined, scenarioId: undefined, scenarioTitle: undefined, blocks: undefined });

  // Step 1: by tags.
  let state = createTestPackState();
  const step1 = addToTestPack(state, [a, b]);
  assert.equal(step1.added, 2);
  assert.equal(step1.skipped, 0);
  state = step1.state;
  assert.equal(state.entries.length, 2);

  // Step 2: by codeunit id — one overlaps (different methodName case), one new untagged.
  const overlap = item({ methodName: 'testa' });
  const step2 = addToTestPack(state, [overlap, c]);
  assert.equal(step2.added, 1);
  assert.equal(step2.skipped, 1);
  state = step2.state;
  assert.equal(state.entries.length, 3);
  assert.deepEqual(
    state.entries.map((e) => e.key),
    ['134000|testa', '134001|testb', '134000|testc'],
    'order preserved, duplicate skipped',
  );
  assert.ok(state.entries.every((e) => e.checked === true), 'new entries are checked');

  // Step 3: changed-in-branch adds one more.
  const d = item({ methodName: 'TestD', changedInBranch: true });
  const step3 = addToTestPack(state, [d]);
  assert.equal(step3.added, 1);
  state = step3.state;
  assert.equal(state.entries.length, 4);

  // Earlier state was not mutated by a later add.
  assert.equal(step1.state.entries.length, 2);
});

test('pack selection management: toggle, set-all, remove, clear, select for run', () => {
  let state = addToTestPack(createTestPackState(), [
    item({ methodName: 'TestA' }),
    item({ methodName: 'TestB', codeunitId: 137082 }),
    item({ methodName: 'TestC', codeunitId: 134000 }),
  ]).state;

  state = togglePackEntryChecked(state, '134000|testa', false);
  assert.equal(state.entries[0].checked, false);
  state = togglePackEntryChecked(state, '134000|testa');
  assert.equal(state.entries[0].checked, true, 'toggle without value flips');

  state = setAllPackChecked(state, false);
  assert.ok(state.entries.every((e) => !e.checked));
  assert.deepEqual(selectPackItemsForRun(state, 'selected'), []);
  assert.equal(selectPackItemsForRun(state, 'all').length, 3);

  state = togglePackEntryChecked(state, '137082|testb', true);
  assert.deepEqual(
    selectPackItemsForRun(state, 'selected').map((i) => i.methodName),
    ['TestB'],
  );
  assert.deepEqual(
    selectPackItemsForRun(state, 'single', '134000|testc').map((i) => i.methodName),
    ['TestC'],
  );
  assert.deepEqual(selectPackItemsForRun(state, 'single', '999999|nope'), []);
  assert.deepEqual(selectPackItemsForRun(state, 'single'), []);

  state = removeFromTestPack(state, '137082|testb');
  assert.deepEqual(state.entries.map((e) => e.key), ['134000|testa', '134000|testc']);

  assert.deepEqual(clearTestPack(), { entries: [] });
});

test('formatPackCodeunitFilter and buildTestRunPlan sort, dedupe and group', () => {
  const items = [
    item({ methodName: 'TestB', codeunitId: 137082, codeunitName: 'Purchase Test' }),
    item({ methodName: 'TestA', codeunitId: 134000 }),
    item({ methodName: 'TestC', codeunitId: 134000 }),
    item({ methodName: 'testa', codeunitId: 134000 }),
  ];
  assert.equal(formatPackCodeunitFilter(items), '134000|137082');
  assert.equal(formatPackCodeunitFilter([]), '');

  const plan = buildTestRunPlan(items, { workspace: '/repo', branch: 'feature/x', baseRef: 'origin/master' });
  assert.equal(plan.codeunitFilter, '134000|137082');
  assert.equal(plan.totalMethods, 3, 'case-insensitive duplicate method deduped');
  assert.deepEqual(plan.codeunits.map((c) => c.codeunitId), [134000, 137082]);
  assert.deepEqual(plan.codeunits[0].methods.map((m) => m.methodName), ['TestA', 'TestC']);
  assert.equal(plan.codeunits[0].codeunitName, 'Sales Test');
  assert.equal(plan.codeunits[1].codeunitName, 'Purchase Test');
  assert.equal(plan.codeunits[0].methods[0].scenarioId, '363069');
  assert.equal(plan.codeunits[0].methods[0].scenarioTitle, 'Order posting');
  assert.equal(plan.workspace, '/repo');
  assert.equal(plan.branch, 'feature/x');
  assert.equal(plan.baseRef, 'origin/master');

  const empty = buildTestRunPlan([]);
  assert.equal(empty.codeunitFilter, '');
  assert.equal(empty.totalMethods, 0);
  assert.deepEqual(empty.codeunits, []);
});

test('buildQueryParams forwards all fields and omits empties / format=all', () => {
  const params = buildQueryParams(
    {
      selectedTags: ['Order', 'Sales'],
      codeunitFilter: ' 134000..134999 ',
      textQuery: '  posting ',
      changedOnly: true,
      format: 'ripside',
      includeUntagged: true,
    },
    { workspaceUri: 'file:///repo', baseRef: 'origin/master', autoBase: true },
  );
  assert.deepEqual(params, {
    workspaceUri: 'file:///repo',
    baseRef: 'origin/master',
    autoBase: true,
    selectedTags: ['Order', 'Sales'],
    codeunitFilter: '134000..134999',
    textQuery: 'posting',
    changedOnly: true,
    format: 'ripside',
    includeUntagged: true,
  });

  const minimal = buildQueryParams(
    { selectedTags: [], format: 'all', changedOnly: false },
    { workspaceUri: 'file:///repo' },
  );
  assert.deepEqual(minimal, { workspaceUri: 'file:///repo' });

  const ms = buildQueryParams({ selectedTags: [], format: 'microsoft-atdd' }, {});
  assert.deepEqual(ms, { format: 'microsoft-atdd' });
});

test('buildScenarioQuickPickItems: documented scenario vs untagged test', () => {
  const documented = item({});
  const bare = item({
    codeunitId: 137082,
    codeunitName: 'Purchase Test',
    methodName: 'PlainTest',
    documented: false,
    features: undefined,
    scenarioId: undefined,
    scenarioTitle: undefined,
    blocks: undefined,
  });
  const [first, second] = buildScenarioQuickPickItems([documented, bare]);

  assert.equal(first.label, '[363069] Order posting');
  assert.equal(first.description, 'Sales · Order · COD134000 Sales Test');
  assert.equal(first.detail, 'GIVEN a customer exists | WHEN the order is posted | THEN the invoice exists');
  assert.equal(first.item, documented);

  assert.equal(second.label, '[137082] PlainTest');
  assert.equal(second.description, 'COD137082 Purchase Test');
  assert.equal(second.detail, 'codeunits/COD134000.txt:10');
  assert.equal(second.item, bare);
});

test('renderTestScenariosHtml: strict CSP with nonce, escaped input, key controls', () => {
  const html = renderTestScenariosHtml('abc123nonce', 'vscode-csp://test');
  assert.match(html, /default-src 'none';/);
  assert.match(html, /style-src vscode-csp:\/\/test 'unsafe-inline';/);
  assert.match(html, /script-src 'nonce-abc123nonce';/);
  assert.match(html, /id="tagCloud"/);
  assert.match(html, /Облако тегов|tagCloud/);
  assert.match(html, /id="codeunitFilter"/);
  assert.match(html, /134000\|137082/);
  assert.match(html, /id="textQuery"/);
  assert.match(html, /id="changedOnly"/);
  assert.match(html, /Только изменённые в ветке/);
  assert.match(html, /id="formatFilter"/);
  assert.match(html, /id="addAllToPack"/);
  assert.match(html, /Добавить все найденные в пакет/);
  assert.match(html, /id="resetFiltersBtn"/);
  assert.match(html, /Сбросить фильтры/);
  assert.match(html, /id="resetTagsBtn"/);
  assert.match(html, /id="packList"/);
  assert.match(html, /id="packFilterPreview"/);
  assert.match(html, /Запустить все/);
  assert.match(html, /Запустить выбранные/);
  assert.match(html, /Копировать ID-фильтр/);
  assert.match(html, /Копировать JSON-план/);
  assert.match(html, /Очистить пакет/);
  assert.match(html, /--vscode-editor-background/);
  assert.match(html, /--vscode-button-background/);
  assert.match(html, /--vscode-badge-background/);
  assert.match(html, /--vscode-input-background/);
  assert.match(html, /--vscode-panel-border/);
  // No unescaped dynamic innerHTML in the client script.
  assert.equal(html.includes('innerHTML'), false);
  assert.match(html, /textContent/);
  assert.match(html, /post\(\{ type: 'ready' \}\)/);
  assert.match(html, /PAGE_SIZE/);
  assert.equal(createEmptyTestFilter().includeUntagged, false);

  assert.equal(escapeHtml('<script>&"\''), '&lt;script&gt;&amp;&quot;&#39;');
  assert.equal(escapeHtml('plain'), 'plain');
});

function outcome(overrides) {
  return {
    codeunitId: 134000,
    codeunitName: 'Sales Test',
    methodName: 'TestOrder',
    status: 'passed',
    requested: true,
    durationMs: 420,
    ...overrides,
  };
}

test('testRunMethod and buildTestRunParams: dedupe case-insensitive, forward fields, skip empties', () => {
  assert.equal(testRunMethod, 'ripside/testRun');
  const params = buildTestRunParams(
    [
      item({ methodName: 'TestA' }),
      item({ methodName: 'testa' }),
      item({ methodName: 'TestB', codeunitId: 137082, codeunitName: 'Purchase Test' }),
      item({ methodName: '' }),
      item({ methodName: '   ' }),
      null,
      undefined,
    ],
    'file:///repo',
    120,
  );
  assert.equal(params.workspaceUri, 'file:///repo');
  assert.equal(params.timeoutSeconds, 120);
  assert.equal(params.targets.length, 2);
  assert.deepEqual(params.targets[0], {
    codeunitId: 134000,
    codeunitName: 'Sales Test',
    methodName: 'TestA',
    path: 'codeunits/COD134000.txt',
    methodLine: 10,
    scenarioId: '363069',
    scenarioTitle: 'Order posting',
  });
  assert.equal(params.targets[1].codeunitId, 137082);

  const minimal = buildTestRunParams([item({ codeunitName: undefined, path: undefined, methodLine: undefined, scenarioId: undefined, scenarioTitle: undefined })]);
  assert.deepEqual(minimal, { targets: [{ codeunitId: 134000, methodName: 'TestOrder' }] });
  assert.deepEqual(buildTestRunParams([]), { targets: [] });
});

test('indexRunOutcomes indexes by codeunitId|lowercase method and handles undefined', () => {
  assert.deepEqual(indexRunOutcomes(undefined), {});
  assert.deepEqual(indexRunOutcomes({ results: [] }), {});
  const failed = outcome({ methodName: 'TestFAIL', status: 'failed' });
  const passed = outcome({ methodName: 'TestOK', status: 'passed' });
  const index = indexRunOutcomes({ results: [failed, passed] });
  assert.equal(index['134000|testfail'], failed);
  assert.equal(index['134000|testok'], passed);
  assert.equal(Object.keys(index).length, 2);
});

test('selectFailedPackItems selects failed/incomplete/not_run only, preserves pack order', () => {
  const packItems = [
    item({ methodName: 'TestPassed' }),
    item({ methodName: 'TestFailed' }),
    item({ methodName: 'TestInconclusive' }),
    item({ methodName: 'TestIncomplete' }),
    item({ methodName: 'TestNotRun' }),
    item({ methodName: 'TestMissing' }),
  ];
  const state = addToTestPack(createTestPackState(), packItems).state;
  const run = {
    results: [
      outcome({ methodName: 'TestNotRun', status: 'not_run' }),
      outcome({ methodName: 'TestPassed', status: 'passed' }),
      outcome({ methodName: 'TestFailed', status: 'failed' }),
      outcome({ methodName: 'TestInconclusive', status: 'inconclusive' }),
      outcome({ methodName: 'TestIncomplete', status: 'incomplete' }),
    ],
  };
  assert.deepEqual(
    selectFailedPackItems(state, run).map((i) => i.methodName),
    ['TestFailed', 'TestIncomplete', 'TestNotRun'],
  );
  assert.deepEqual(selectFailedPackItems(state, undefined), []);
});

test('formatDurationMs formats ms, seconds and minutes', () => {
  assert.equal(formatDurationMs(0), '0 ms');
  assert.equal(formatDurationMs(420), '420 ms');
  assert.equal(formatDurationMs(1500), '1.5 s');
  assert.equal(formatDurationMs(2400), '2.4 s');
  assert.equal(formatDurationMs(2000), '2 s');
  assert.equal(formatDurationMs(65000), '1m 5s');
  assert.equal(formatDurationMs(75000), '1m 15s');
  assert.equal(formatDurationMs(-5), '0 ms');
});

test('renderTestScenariosHtml shows run results section with call stack and retry controls', () => {
  const html = renderTestScenariosHtml('nonceXYZ', 'vscode-csp://test');
  assert.match(html, /id="runResults"/);
  assert.match(html, /Результаты запуска/);
  assert.match(html, /callStackFrames/);
  assert.match(html, /retryFailed/);
  assert.match(html, /clearRunResult/);
  assert.match(html, /Повторить упавшие/);
  assert.match(html, /Скрыть результаты/);
  assert.match(html, /Call Stack/);
  assert.match(html, /Лог NAV Client/);
  assert.match(html, /runRunning/);
  assert.match(html, /\.disabled = running/);
  assert.match(html, /default-src 'none';/);
  assert.match(html, /script-src 'nonce-nonceXYZ';/);
  assert.equal(html.includes('innerHTML'), false);
  assert.match(html, /post\(\{ type: 'ready' \}\)/);
  assert.match(html, /PAGE_SIZE/);
});

test('package.json contributes both test-scenario commands and the view-title button', () => {
  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, '..', 'package.json'), 'utf8'));
  const open = pkg.contributes.commands.find((c) => c.command === 'ripside.testScenarios.open');
  assert.ok(open, 'ripside.testScenarios.open command');
  assert.equal(open.title, 'ripSide: Test Scenarios…');
  assert.equal(open.icon, '$(beaker)');

  const quick = pkg.contributes.commands.find((c) => c.command === 'ripside.testScenarios.quickPick');
  assert.ok(quick, 'ripside.testScenarios.quickPick command');
  assert.equal(quick.title, 'ripSide: Go to Test Scenario…');

  const menu = pkg.contributes.menus['view/title'].filter((m) => m.command === 'ripside.testScenarios.open');
  assert.equal(menu.length, 1);
  assert.equal(menu[0].when, 'view == ripside.navSync');
  assert.equal(menu[0].group, 'navigation');

  JSON.stringify(pkg); // parses as valid JSON (already parsed above)
});
