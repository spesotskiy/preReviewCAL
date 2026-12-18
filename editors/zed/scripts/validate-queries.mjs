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
const goObjectfileParser = path.join(repoRoot, 'internal', 'objectfile', 'parser.go');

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

function sameSet(a, b) {
  const x = [...new Set(a)].sort();
  const y = [...new Set(b)].sort();
  return x.length === y.length && x.every((v, i) => v === y[i]);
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
      fixture = line.trim().split(/[\\/]/).pop().replace(/\.cal$/, '');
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

function walkTxt(dir) {
  const out = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...walkTxt(full));
    else if (entry.isFile() && entry.name.toLowerCase().endsWith('.txt')) out.push(full);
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
  check('extension', 'version = "0.1.0"', tomlString(top, 'version') === '0.1.0');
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
  check('config', 'path_suffixes contains "cal"', suffixes.includes('cal'), suffixes.join(', '));
  check(
    'config',
    'path_suffixes does NOT contain "txt"',
    !suffixes.some((s) => /^(\*\.)?txt$/i.test(s)),
    suffixes.join(', '),
  );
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

  const flpMatch = cfg.match(/^first_line_pattern\s*=\s*'([^']*)'\s*$/m);
  const flp = flpMatch ? flpMatch[1] : '';
  let re = null;
  try {
    re = new RegExp(flp);
  } catch {
    re = null;
  }
  check('config', 'first_line_pattern compiles', re !== null, flp);
  if (re) {
    const missed = NAV_OBJECT_TYPES.filter((t) => !re.test(`OBJECT ${t} 18 Customer`));
    check('config', 'first_line_pattern matches all 9 NAV object types', missed.length === 0, missed.join(', ') || 'all 9');
    const negatives = ['', 'OBJECT Foo 1 Bar', 'Hello world', 'OBJECT Table abc Name'];
    const falsePositives = negatives.filter((s) => re.test(s));
    check(
      'config',
      'first_line_pattern does not match ordinary text (4 negatives)',
      falsePositives.length === 0,
      falsePositives.map((s) => JSON.stringify(s)).join(', ') || 'none',
    );
    const txtFiles = walkTxt(casesDir);
    const notMatched = txtFiles.filter((f) => !re.test(readFileSync(f, 'utf8').split(/\r?\n/)[0]));
    check(
      'config',
      `first_line_pattern matches first line of every testdata object (${txtFiles.length} files)`,
      txtFiles.length > 0 && notMatched.length === 0,
      notMatched.map((f) => path.basename(f)).join(', ') || 'all',
    );
  }

  const goSource = readFileSync(goObjectfileParser, 'utf8');
  const goMatch = goSource.match(/regexp\.MustCompile\(`\^OBJECT\\s\+\(([^)]*)\)/);
  const zedTypes = flpMatch ? (flp.match(/\(([^)]*)\)/) || [])[1] : '';
  check(
    'config',
    'object types equal objectHeaderRe in internal/objectfile/parser.go',
    Boolean(goMatch) && sameSet(goMatch[1].split('|'), zedTypes.split('|')),
    goMatch ? goMatch[1] : 'objectHeaderRe not found',
  );
}

// ---------------------------------------------------------------------------
// 2. Queries against the real grammar
// ---------------------------------------------------------------------------

function buildFixtures(tmp) {
  const real = (key, rel) => {
    const src = path.join(casesDir, rel);
    if (!existsSync(src)) throw new Error(`fixture not found: ${src}`);
    const dst = path.join(tmp, `${key}.cal`);
    copyFileSync(src, dst);
    return dst;
  };
  const synthetic = (key, text) => {
    const dst = path.join(tmp, `${key}.cal`);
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

  return {
    codeunit: real('codeunit', 'all_rules_codeunit/input/c50100 - All Rules Combined.txt'),
    codeunitCase: real('codeunitCase', 'case_empty_cleanup/input/c50035 - Case Cleanup.txt'),
    table: real('table', 'all_rules_table/input/t50101 - Custom Entry.txt'),
    report: real('report', 'all_rules_report/input/r50102 - Custom Report.txt'),
    rdlSynthetic: synthetic('rdlSynthetic', rdlText),
    noRdlSynthetic: synthetic('noRdlSynthetic', noRdlText),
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
    const summary = summaries.find((s) => path.basename(s.file).replace(/\.cal$/, '') === key);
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

  // highlights.scm
  const hlKeys = ['codeunit', 'codeunitCase', 'table', 'report'];
  const hlNames = new Set(hlKeys.flatMap((k) => caps('highlights.scm', k).map((c) => c.name)));
  for (const name of ['keyword', 'comment', 'string', 'number', 'type', 'function', 'variable', 'property', 'operator', 'punctuation.bracket', 'punctuation.delimiter']) {
    check('highlights.scm', `non-empty @${name} captures`, hlNames.has(name));
  }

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
