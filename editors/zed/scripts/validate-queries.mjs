#!/usr/bin/env node
// Validate the Zed C/AL extension (editors/zed): manifest, language config and
// every languages/cal/*.scm query against the real tree-sitter-cal grammar.
// The tree-sitter CLI comes from editors/tree-sitter-cal/node_modules (npm ci there).

import { spawnSync } from 'node:child_process';
import {
  copyFileSync,
  existsSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const zedDir = path.resolve(scriptDir, '..');
const repoRoot = path.resolve(zedDir, '..', '..');
const grammarDir = path.join(repoRoot, 'editors', 'tree-sitter-cal');
const langDir = path.join(zedDir, 'languages', 'cal');
const casesDir = path.join(repoRoot, 'testdata', 'cases');
const template = JSON.parse(readFileSync(path.join(repoRoot, '.prereviewcal.json'), 'utf8')).fileNaming.template;
const suffix = path.extname(template).toLowerCase();

const REPO_URL = 'https://github.com/spesotskiy/preReviewCAL';
const NAV_OBJECT_TYPES = ['Table', 'Form', 'Report', 'Dataport', 'Codeunit', 'XMLport', 'MenuSuite', 'Page', 'Query'];
const SCM_FILES = ['highlights.scm', 'outline.scm', 'brackets.scm', 'indents.scm', 'injections.scm', 'folds.scm', 'textobjects.scm'];

const results = [];

function check(group, name, ok, details = '') {
  const pass = Boolean(ok);
  results.push(pass);
  console.log(`${pass ? 'PASS' : 'FAIL'} [${group}] ${name}${details ? ` (${details})` : ''}`);
}

function git(args) {
  return spawnSync('git', args, { cwd: repoRoot, encoding: 'utf8' });
}

function findTreeSitter() {
  if (process.env.TREE_SITTER_CLI) return process.env.TREE_SITTER_CLI;
  const bin = process.platform === 'win32' ? 'tree-sitter.exe' : 'tree-sitter';
  const local = path.join(grammarDir, 'node_modules', 'tree-sitter-cli', bin);
  if (!existsSync(local)) {
    throw new Error(`tree-sitter CLI not found at ${local}; run "npm ci" in editors/tree-sitter-cal`);
  }
  return local;
}

function runTreeSitter(treeSitter, args) {
  const result = spawnSync(treeSitter, args, {
    cwd: grammarDir,
    encoding: 'utf8',
    maxBuffer: 256 * 1024 * 1024,
  });
  if (result.error) throw result.error;
  return result;
}

// ---------------------------------------------------------------------------
// Minimal TOML helpers (the files use a small, flat subset of TOML).
// ---------------------------------------------------------------------------

function topLevel(text) {
  const idx = text.search(/^\[/m);
  return idx === -1 ? text : text.slice(0, idx);
}

function section(text, header) {
  const start = text.indexOf(header);
  if (start === -1) return '';
  const rest = text.slice(start + header.length);
  const next = rest.search(/^\[/m);
  return next === -1 ? rest : rest.slice(0, next);
}

function tomlString(block, key) {
  const m = block.match(new RegExp(`^${key}\\s*=\\s*"([^"]*)"\\s*$`, 'm'));
  return m ? m[1] : null;
}

function tomlStringArray(block, key) {
  const m = block.match(new RegExp(`^${key}\\s*=\\s*\\[([^\\]]*)\\]`, 'm'));
  if (!m) return [];
  return [...m[1].matchAll(/"([^"]*)"/g)].map((x) => x[1]);
}

// ---------------------------------------------------------------------------
// S-expression helpers for .scm files
// ---------------------------------------------------------------------------

// Splits a query file into its top-level patterns (parenthesized or bracketed groups).
function splitPatterns(text) {
  const patterns = [];
  let depth = 0;
  let inString = false;
  let inComment = false;
  let cur = '';
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (inComment) {
      if (ch === '\n') inComment = false;
      continue;
    }
    if (inString) {
      if (ch === '\\') {
        if (depth > 0) cur += ch + (text[i + 1] || '');
        i++;
        continue;
      }
      if (ch === '"') inString = false;
      if (depth > 0) cur += ch;
      continue;
    }
    if (ch === ';') {
      inComment = true;
      continue;
    }
    if (ch === '"') {
      inString = true;
      if (depth > 0) cur += ch;
      continue;
    }
    if (ch === '(' || ch === '[') {
      if (depth === 0) cur = '';
      depth++;
    }
    if (depth > 0) cur += ch;
    if (ch === ')' || ch === ']') {
      depth--;
      if (depth === 0) patterns.push(cur);
    }
  }
  return patterns;
}

// Parses `tree-sitter query` output into captures grouped by fixture basename.
function parseQueryOutput(stdout) {
  const byFixture = new Map();
  let fixture = null;
  let pattern = -1;
  for (const line of stdout.split(/\r?\n/)) {
    if (!line.trim()) continue;
    if (!line.startsWith(' ')) {
      fixture = line.trim().split(/[\\/]/).pop().slice(0, -suffix.length);
      if (!byFixture.has(fixture)) byFixture.set(fixture, []);
      pattern = -1;
      continue;
    }
    const pm = line.match(/^\s*pattern:\s*(\d+)/);
    if (pm) {
      pattern = Number(pm[1]);
      continue;
    }
    const cm = line.match(/^\s*capture:\s*(?:\d+\s*-\s*)?([^,]+),\s*start:\s*\((\d+),\s*(\d+)\),\s*end:\s*\((\d+),\s*(\d+)\)/);
    if (cm && fixture !== null) {
      byFixture.get(fixture).push({
        pattern,
        name: cm[1].trim(),
        start: [Number(cm[2]), Number(cm[3])],
        end: [Number(cm[4]), Number(cm[5])],
      });
    }
  }
  return byFixture;
}

function walkObjects(dir) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkObjects(full));
    else if (entry.isFile() && entry.name.toLowerCase().endsWith(suffix)) out.push(full);
  }
  return out;
}

// ---------------------------------------------------------------------------
// 1. Manifest and language config
// ---------------------------------------------------------------------------

function validateManifestAndConfig() {
  const ext = readFileSync(path.join(zedDir, 'extension.toml'), 'utf8');
  const top = topLevel(ext);
  check('extension', 'schema_version = 1', /^schema_version\s*=\s*1\s*$/m.test(top));
  check('extension', 'id = "cal"', tomlString(top, 'id') === 'cal');
  check('extension', 'name = "C/AL (NAV 2017)"', tomlString(top, 'name') === 'C/AL (NAV 2017)');
  check('extension', 'version = "0.2.2"', tomlString(top, 'version') === '0.2.2');
  check('extension', 'repository = preReviewCAL URL', tomlString(top, 'repository') === REPO_URL);

  const grammar = section(ext, '[grammars.cal]');
  const gRepo = tomlString(grammar, 'repository');
  const gPath = tomlString(grammar, 'path');
  const rev = tomlString(grammar, 'rev');
  check('extension', '[grammars.cal] repository = repo URL', gRepo === REPO_URL, String(gRepo));
  check('extension', 'grammar rev is a 40-char hex SHA', /^[0-9a-f]{40}$/.test(rev || ''), String(rev));
  const revExists = Boolean(rev) && git(['cat-file', '-e', `${rev}^{commit}`]).status === 0;
  check('extension', 'grammar rev exists in git', revExists);
  check(
    'extension',
    'grammar path exists in working tree (src/parser.c)',
    Boolean(gPath) && existsSync(path.join(repoRoot, gPath, 'src', 'parser.c')),
    String(gPath),
  );
  check(
    'extension',
    'grammar path resolves at rev (src/parser.c)',
    revExists && git(['cat-file', '-e', `${rev}:${gPath}/src/parser.c`]).status === 0,
  );
  check(
    'extension',
    'grammar at rev equals working tree (queries are validated against the same grammar Zed fetches)',
    revExists && git(['diff', '--quiet', rev, '--', gPath]).status === 0,
  );

  const cfg = readFileSync(path.join(langDir, 'config.toml'), 'utf8');
  check('config', 'name = "C/AL"', tomlString(cfg, 'name') === 'C/AL');
  check('config', 'grammar = "cal"', tomlString(cfg, 'grammar') === 'cal');

  const suffixes = tomlStringArray(cfg, 'path_suffixes');
  check('config', 'no global suffix registrations', suffixes.length === 0);
  check('config', 'headers cannot bypass fileNaming.template', !/^first_line_pattern\s*=/m.test(cfg));
  check('config', 'line_comments = ["// "]', tomlStringArray(cfg, 'line_comments').includes('// '));
  check(
    'config',
    'block_comment is a Zed table with start "{" and end "}"',
    /^block_comment\s*=\s*\{[^}]*start\s*=\s*"\{"[^}]*end\s*=\s*"\}"/m.test(cfg),
  );
  check('config', 'tab_size = 2 and hard_tabs = false', /^tab_size\s*=\s*2\s*$/m.test(cfg) && /^hard_tabs\s*=\s*false\s*$/m.test(cfg));
  check(
    'config',
    'brackets: (), [], {}, \'\', "" with close/newline/not_in',
    ['"{"', '"["', '"("', "\"'\"", '"\\""'].every((s) => cfg.includes(`start = ${s}`)) &&
      /not_in\s*=\s*\["string",\s*"comment"\]/.test(cfg),
  );

}

function validateAssociations(tmp) {
  const custom = '{prefix}_{id}_{name}.navobj';
  writeFileSync(path.join(tmp, '.prereviewcal.json'), JSON.stringify({
    fileNaming: { template: custom, typePrefixes: { Table: 'TAB' } },
  }));
  const headers = NAV_OBJECT_TYPES.map((type, i) => {
    const name = `copy${i}.navobj`;
    writeFileSync(path.join(tmp, name), `OBJECT ${type} 18 Customer\n`);
    return name;
  });
  const samples = walkObjects(casesDir).map((source, i) => {
    const name = `example${i}.navobj`;
    copyFileSync(source, path.join(tmp, name));
    return name;
  });
  for (const [name, text] of [
    ['notes.navobj', 'Hello world'], ['bad.navobj', 'OBJECT Table abc Name'],
    ['blank.navobj', ''], ['wrong.navobj', 'OBJECT Foo 1 Bar'],
    ['other.txt', 'OBJECT Table 18 Customer'], ['other.cal', 'OBJECT Table 18 Customer'],
  ]) writeFileSync(path.join(tmp, name), text);
  const run = spawnSync('go', ['run', './cmd/prereviewcal', 'zed', tmp], { cwd: repoRoot, encoding: 'utf8' });
  if (run.status !== 0) throw new Error(run.stderr || String(run.error));
  const patterns = JSON.parse(run.stdout).file_types['C/AL'];
  const matches = name => patterns.some(glob => path.posix.matchesGlob('project/' + name, glob));
  check('associations', 'all nine header types', headers.every(matches));
  check('associations', 'nonstandard names in testdata', samples.length > 0 && samples.every(matches), String(samples.length));
  check('associations', 'custom prefix, extension, nested paths and case', matches('objects/TaB_42_Name.NAVOBJ'));
  for (const name of ['notes.navobj','blank.navobj','bad.navobj','wrong.navobj','other.txt','other.cal',
    't_42_Name.navobj','TAB_4x_Name.navobj','TAB_42_Name.txt','TAB_42_Name.navobj.bak']) {
    check('associations', 'ignore ' + name, !matches(name));
  }
}

// ---------------------------------------------------------------------------
// 2. Queries against the real grammar
// ---------------------------------------------------------------------------

function buildFixtures(tmp) {
  const real = (key, rel) => {
    const src = path.join(casesDir, rel);
    if (!existsSync(src)) throw new Error(`fixture not found: ${src}`);
    const dst = path.join(tmp, `${key}${suffix}`);
    copyFileSync(src, dst);
    return dst;
  };
  const synthetic = (key, text) => {
    const dst = path.join(tmp, `${key}${suffix}`);
    writeFileSync(dst, text);
    return dst;
  };

  // Same header as testdata r50102; the RDLDATA payload is the only difference.
  const header = [
    'OBJECT Report 50999 Synthetic RDL Report',
    '{',
    '  OBJECT-PROPERTIES',
    '  {',
    '    Date=01.01.26;',
    '    Time=12:00:00;',
    '    Version List=SYNTH;',
    '  }',
    '  PROPERTIES',
    '  {',
    '  }',
    '  CODE',
    '  {',
    '    VAR',
    '      Counter@1000 : Integer;',
    '',
    '    BEGIN',
    '    END.',
    '  }',
  ];
  const rdlPayload = [
    '  RDLDATA',
    '  {',
    '    <?xml version="1.0" encoding="utf-8"?>',
    '    <Report xmlns="http://schemas.microsoft.com/sqlserver/reporting/2016/01/reportdefinition">',
    '      <Body><ReportItems><Textbox Name="Title"/></ReportItems></Body>',
    '    </Report>',
    '    END_OF_RDLDATA',
    '  }',
  ];
  const rdlText = [...header, ...rdlPayload, '}', ''].join('\r\n');
  const noRdlText = [...header, '}', ''].join('\r\n');

  const textSyntheticText = [
    'OBJECT Codeunit 50998 Synthetic TextConst',
    '{',
    '  OBJECT-PROPERTIES',
    '  {',
    '    Date=01.01.26;',
    '    Time=12:00:00;',
    '    Modified=Yes;',
    '    Version List=SYNTH;',
    '  }',
    '  PROPERTIES',
    '  {',
    '  }',
    '  CODE',
    '  {',
    '    VAR',
    "      Msg@1000 : TextConst 'ENU=Hello;RUS=Привет;@@@=Locked';",
    '    BEGIN',
    '    END.',
    '  }',
    '}',
    '',
  ].join('\r\n');

  const mlPropertySyntheticText = [
    'OBJECT Table 50997 Synthetic ML Properties',
    '{',
    '  OBJECT-PROPERTIES',
    '  {',
    '    Date=01.01.26;',
    '    Time=12:00:00;',
    '    Modified=Yes;',
    '    Version List=SYNTH;',
    '  }',
    '  PROPERTIES',
    '  {',
    '    CaptionML=[ENU=Custom Entry;RUS=Пользовательская запись];',
    '    ToolTipML=ENU=Inline tip;',
    '    OptionCaptionML=[ENU=Opt1,Opt2;RUS=Опц1,Опц2;@@@=Locked];',
    '  }',
    '  FIELDS',
    '  {',
    '    { 1 ; ;Entry No. ;Integer ;CaptionML=ENU=Entry No. }',
    '    { 2 ; ;Description ;Text50 ;CaptionML=[ENU=Item No.;RUS=Номер] }',
    '  }',
    '  KEYS',
    '  {',
    '  }',
    '  CODE',
    '  {',
    '    BEGIN',
    '    END.',
    '  }',
    '}',
    '',
  ].join('\r\n');

  const mlNegativeSyntheticText = [
    'OBJECT Table 50996 Synthetic ML Negative',
    '{',
    '  PROPERTIES',
    '  {',
    '  }',
    '  FIELDS',
    '  {',
    '    { 1 ; ;No. ;Code20 ;OptionString=ENU=One }',
    '  }',
    '  KEYS',
    '  {',
    '  }',
    '  CODE',
    '  {',
    '    PROCEDURE Check@1();',
    '    BEGIN',
    "      MESSAGE('ENU=test;RUS=тест');",
    '    END;',
    '    BEGIN',
    '    END.',
    '  }',
    '}',
    '',
  ].join('\r\n');

  return {
    codeunit: real('codeunit', 'all_rules_codeunit/input/c50100 - All Rules Combined.txt'),
    codeunitCase: real('codeunitCase', 'case_empty_cleanup/input/c50035 - Case Cleanup.txt'),
    table: real('table', 'all_rules_table/input/t50101 - Custom Entry.txt'),
    report: real('report', 'all_rules_report/input/r50102 - Custom Report.txt'),
    rdlSynthetic: synthetic('rdlSynthetic', rdlText),
    noRdlSynthetic: synthetic('noRdlSynthetic', noRdlText),
    mlTextSynthetic: synthetic('mlTextSynthetic', textSyntheticText),
    mlPropertySynthetic: synthetic('mlPropertySynthetic', mlPropertySyntheticText),
    mlNegativeSynthetic: synthetic('mlNegativeSynthetic', mlNegativeSyntheticText),
  };
}

function validateQueries(tmp, treeSitter) {
  const fixtures = buildFixtures(tmp);
  const keys = Object.keys(fixtures);
  const fixtureText = Object.fromEntries(keys.map((k) => [k, readFileSync(fixtures[k], 'utf8')]));

  const pathsFile = path.join(tmp, 'paths.txt');
  writeFileSync(pathsFile, Object.values(fixtures).join('\n') + '\n');

  const parse = runTreeSitter(treeSitter, ['parse', '-j', '--paths', pathsFile]);
  let summaries = [];
  try {
    summaries = JSON.parse(parse.stdout).parse_summaries || [];
  } catch {
    summaries = [];
  }
  for (const key of keys) {
    const summary = summaries.find((s) => path.basename(s.file).slice(0, -suffix.length) === key);
    check('fixtures', `grammar parses ${key} without ERROR/MISSING`, Boolean(summary && summary.successful));
  }

  const captures = new Map();
  for (const scm of SCM_FILES) {
    const scmPath = path.join(langDir, scm);
    const res = runTreeSitter(treeSitter, ['query', scmPath, '--paths', pathsFile]);
    const compiled = res.status === 0;
    check(`query:${scm}`, 'compiles against tree-sitter-cal', compiled, compiled ? '' : (res.stderr || res.stdout).trim().split('\n').slice(-2).join(' | '));
    captures.set(scm, compiled ? parseQueryOutput(res.stdout) : new Map());
  }

  const caps = (scm, key) => captures.get(scm).get(key) || [];
  const count = (scm, key, name) => caps(scm, key).filter((c) => c.name === name).length;
  const captureText = (key, c) => {
    if (c.start[0] !== c.end[0]) return '';
    const lines = fixtureText[key].split(/\r?\n/);
    const line = lines[c.start[0]] || '';
    return Buffer.from(line, 'utf8').subarray(c.start[1], c.end[1]).toString('utf8');
  };
  const constantTexts = (key) =>
    caps('highlights.scm', key).filter((c) => c.name === 'constant').map((c) => captureText(key, c));
  const constantOnLine = (key, line, text) =>
    caps('highlights.scm', key).some(
      (c) => c.name === 'constant' && c.start[0] === line && captureText(key, c) === text,
    );

  // highlights.scm
  const hlKeys = ['codeunit', 'codeunitCase', 'table', 'report'];
  const hlNames = new Set(hlKeys.flatMap((k) => caps('highlights.scm', k).map((c) => c.name)));
  for (const name of ['keyword', 'comment', 'string', 'number', 'type', 'function', 'variable', 'property', 'operator', 'punctuation.bracket', 'punctuation.delimiter']) {
    check('highlights.scm', `non-empty @${name} captures`, hlNames.has(name));
  }

  // Structured language codes in TextConst and *ML metadata properties
  const realCodeunitConstants = constantTexts('codeunit');
  check(
    'highlights.scm',
    'real codeunit: TextConst ENU/RUS language codes captured as @constant',
    realCodeunitConstants.includes('ENU') && realCodeunitConstants.includes('RUS'),
    realCodeunitConstants.join(','),
  );
  const realTableConstants = constantTexts('table');
  check(
    'highlights.scm',
    'real table: unbracketed CaptionML language code captured as @constant',
    realTableConstants.includes('ENU'),
    realTableConstants.join(','),
  );

  const textLines = fixtureText.mlTextSynthetic.split(/\r?\n/);
  const textConstLine = textLines.findIndex((l) => l.includes(': TextConst'));
  const textConstConstants = constantTexts('mlTextSynthetic');
  check(
    'highlights.scm',
    'synthetic TextConst: ENU, RUS and @@@ captured as @constant',
    textConstLine >= 0 &&
      ['ENU', 'RUS', '@@@'].every((code) => constantOnLine('mlTextSynthetic', textConstLine, code)),
    textConstConstants.join(','),
  );

  const mlPropLines = fixtureText.mlPropertySynthetic.split(/\r?\n/);
  const bracketCaptionLine = mlPropLines.findIndex((l) => l.includes('CaptionML=[ENU=Custom Entry;RUS='));
  const unbracketedTooltipLine = mlPropLines.findIndex((l) => l.includes('ToolTipML=ENU='));
  const unbracketedFieldCaptionLine = mlPropLines.findIndex((l) => l.includes('CaptionML=ENU=Entry No.'));
  const bracketFieldCaptionLine = mlPropLines.findIndex((l) => l.includes('CaptionML=[ENU=Item No.;RUS='));
  const mlPropConstants = constantTexts('mlPropertySynthetic');
  check(
    'highlights.scm',
    'synthetic bracketed CaptionML: ENU and RUS captured as @constant',
    bracketCaptionLine >= 0 &&
      constantOnLine('mlPropertySynthetic', bracketCaptionLine, 'ENU') &&
      constantOnLine('mlPropertySynthetic', bracketCaptionLine, 'RUS'),
    mlPropConstants.join(','),
  );
  check(
    'highlights.scm',
    'synthetic bracketed OptionCaptionML: ENU, RUS and @@@ captured as @constant',
    mlPropConstants.includes('@@@'),
    mlPropConstants.join(','),
  );
  check(
    'highlights.scm',
    'synthetic unbracketed *ML properties: ENU captured as @constant',
    unbracketedTooltipLine >= 0 &&
      constantOnLine('mlPropertySynthetic', unbracketedTooltipLine, 'ENU') &&
      unbracketedFieldCaptionLine >= 0 &&
      constantOnLine('mlPropertySynthetic', unbracketedFieldCaptionLine, 'ENU'),
    mlPropConstants.join(','),
  );
  check(
    'highlights.scm',
    'synthetic bracketed field CaptionML: ENU and RUS captured as @constant',
    bracketFieldCaptionLine >= 0 &&
      constantOnLine('mlPropertySynthetic', bracketFieldCaptionLine, 'ENU') &&
      constantOnLine('mlPropertySynthetic', bracketFieldCaptionLine, 'RUS'),
    mlPropConstants.join(','),
  );
  check(
    'highlights.scm',
    'negative: MESSAGE string and OptionString=ENU=One produce zero @constant captures',
    count('highlights.scm', 'mlNegativeSynthetic', 'constant') === 0,
    String(count('highlights.scm', 'mlNegativeSynthetic', 'constant')),
  );

  // outline.scm
  check('outline.scm', 'codeunit: @item and @name captured', count('outline.scm', 'codeunit', 'item') > 0 && count('outline.scm', 'codeunit', 'name') > 0);
  const objectName = caps('outline.scm', 'codeunit').find((c) => c.name === 'name' && c.start[0] === 0);
  check('outline.scm', 'codeunit: object name captured on the OBJECT line', Boolean(objectName));
  check('outline.scm', 'table: @item captured', count('outline.scm', 'table', 'item') > 0);
  check('outline.scm', 'report: @item captured', count('outline.scm', 'report', 'item') >= 2);

  // folds.scm
  for (const key of hlKeys) {
    check('folds.scm', `${key}: @fold captured`, count('folds.scm', key, 'fold') > 0);
  }
  check('folds.scm', 'codeunit: at least 3 folds (object, code, procedure/trigger/block)', count('folds.scm', 'codeunit', 'fold') >= 3);

  // textobjects.scm
  check('textobjects.scm', 'codeunit: @function.around and @function.inside captured', count('textobjects.scm', 'codeunit', 'function.around') > 0 && count('textobjects.scm', 'codeunit', 'function.inside') > 0);
  check('textobjects.scm', 'codeunit: @class.around (object) captured', count('textobjects.scm', 'codeunit', 'class.around') > 0);
  check('textobjects.scm', 'codeunit: @comment.around captured', count('textobjects.scm', 'codeunit', 'comment.around') > 0);

  // brackets.scm: static pairing + runtime pairing per pattern
  const brackets = readFileSync(path.join(langDir, 'brackets.scm'), 'utf8');
  const bracketPatterns = splitPatterns(brackets);
  const unpaired = bracketPatterns.filter((p) => !/@open\b/.test(p) || !/@close\b/.test(p));
  check('brackets.scm', `every pattern (${bracketPatterns.length}) contains both @open and @close`, bracketPatterns.length > 0 && unpaired.length === 0, unpaired.join(' ; ') || 'all');
  for (const key of hlKeys) {
    const perPattern = new Map();
    for (const c of caps('brackets.scm', key)) {
      const slot = perPattern.get(c.pattern) || { open: 0, close: 0 };
      if (c.name === 'open') slot.open++;
      if (c.name === 'close') slot.close++;
      perPattern.set(c.pattern, slot);
    }
    const broken = [...perPattern.entries()].filter(([, s]) => s.open !== s.close);
    check('brackets.scm', `${key}: @open/@close counts equal per pattern`, broken.length === 0);
  }
  check('brackets.scm', 'codeunit: bracket pairs found', count('brackets.scm', 'codeunit', 'open') > 0 && count('brackets.scm', 'codeunit', 'close') > 0);
  check('brackets.scm', 'codeunitCase: CASE ... END pair found', count('brackets.scm', 'codeunitCase', 'open') > 0 && count('brackets.scm', 'codeunitCase', 'close') > 0);

  // indents.scm: @indent on composite nodes, spanning several lines
  const indents = readFileSync(path.join(langDir, 'indents.scm'), 'utf8');
  check('indents.scm', 'uses @indent, @start, @end and @outdent', ['@indent', '@start', '@end', '@outdent'].every((t) => indents.includes(t)));
  for (const key of hlKeys) {
    const indentCaps = caps('indents.scm', key).filter((c) => c.name === 'indent');
    const multiLine = indentCaps.filter((c) => c.start[0] !== c.end[0]);
    check(
      'indents.scm',
      `${key}: @indent ranges span several lines`,
      multiLine.length > 0,
      `${multiLine.length} multi-line, ${indentCaps.length - multiLine.length} single-line`,
    );
  }
  check('indents.scm', 'codeunit: @outdent captured on END/}', count('indents.scm', 'codeunit', 'outdent') > 0);

  // injections.scm
  const injections = readFileSync(path.join(langDir, 'injections.scm'), 'utf8');
  check('injections.scm', 'injection.content with injection.language "xml"', injections.includes('@injection.content') && injections.includes('(#set! injection.language "xml")'));
  check('injections.scm', 'RDLDATA report (testdata): rdl_content injected', count('injections.scm', 'report', 'injection.content') > 0);
  check('injections.scm', 'synthetic RDLDATA report: rdl_content injected', count('injections.scm', 'rdlSynthetic', 'injection.content') > 0);
  const rdlCap = caps('injections.scm', 'rdlSynthetic').find((c) => c.name === 'injection.content');
  if (rdlCap) {
    const lines = fixtureText.rdlSynthetic.split(/\r?\n/).slice(rdlCap.start[0], rdlCap.end[0] + 1).join('\n');
    check('injections.scm', 'injected content is XML (<?xml ...>)', lines.includes('<?xml'));
  } else {
    check('injections.scm', 'injected content is XML (<?xml ...>)', false, 'no injection capture');
  }
  check(
    'injections.scm',
    'no injection for report without RDLDATA (negative)',
    count('injections.scm', 'noRdlSynthetic', 'injection.content') === 0,
  );
  check(
    'injections.scm',
    'no injection for codeunit/table (no RDLDATA/WORDLAYOUT)',
    count('injections.scm', 'codeunit', 'injection.content') === 0 && count('injections.scm', 'table', 'injection.content') === 0,
  );
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

function main() {
  validateManifestAndConfig();

  const treeSitter = findTreeSitter();
  const tmp = mkdtempSync(path.join(os.tmpdir(), 'zed-cal-validate-'));
  try {
    validateAssociations(tmp);
    validateQueries(tmp, treeSitter);
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }

  const passed = results.filter(Boolean).length;
  const failed = results.length - passed;
  console.log(`\n${passed}/${results.length} checks passed${failed ? `, ${failed} FAILED` : ''}`);
  process.exit(failed ? 1 : 0);
}

try {
  main();
} catch (err) {
  console.error(String(err && err.message ? err.message : err));
  process.exit(1);
}
