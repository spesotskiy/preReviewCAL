#!/usr/bin/env node
// Validate the tree-sitter-cal grammar against every .txt object under
// testdata/ (0 ERROR / 0 MISSING) and check parse performance on a synthetic
// 400-procedure (~388 KB) codeunit.

import { spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdtempSync,
  readdirSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const grammarDir = path.resolve(scriptDir, '..');
const repoRoot = path.resolve(grammarDir, '..', '..');
const testdataDir = path.join(repoRoot, 'testdata');
const PERF_LIMIT_MS = 100;
const PERF_PROCEDURES = 400;

function findTreeSitter() {
  if (process.env.TREE_SITTER_CLI) return process.env.TREE_SITTER_CLI;
  const binName = process.platform === 'win32' ? 'tree-sitter.exe' : 'tree-sitter';
  const candidates = [
    path.join(grammarDir, 'node_modules', 'tree-sitter-cli', binName),
    path.join(grammarDir, 'node_modules', '.bin', process.platform === 'win32' ? 'tree-sitter.cmd' : 'tree-sitter'),
  ];
  for (const candidate of candidates) {
    if (existsSync(candidate)) return candidate;
  }
  return 'tree-sitter';
}

const treeSitter = findTreeSitter();

function runTreeSitter(args, { allowFailure = false } = {}) {
  const result = spawnSync(treeSitter, args, {
    cwd: grammarDir,
    encoding: 'utf8',
    maxBuffer: 256 * 1024 * 1024,
    env: { ...process.env },
  });
  if (result.error) throw result.error;
  if (result.status !== 0 && !allowFailure) {
    const details = [result.stdout, result.stderr].filter(Boolean).join('\n');
    throw new Error(
      `tree-sitter ${args.join(' ')} exited with ${result.status}\n${details}`,
    );
  }
  return result;
}

function collectTxtFiles(dir) {
  const found = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      found.push(...collectTxtFiles(full));
    } else if (entry.isFile() && entry.name.toLowerCase().endsWith('.txt')) {
      // NAV command result logs share the .txt extension with C/AL exports.
      if (dir === path.join(testdataDir, 'finsql') && /^navcommandresult_.*\.txt$/i.test(entry.name)) continue;
      found.push(full);
    }
  }
  return found;
}

function buildLargeCodeunit(numProcs) {
  const lines = [];
  const w = (line) => lines.push(line);
  w('OBJECT Codeunit 50991 Scale Bench Codeunit');
  w('{');
  w('  OBJECT-PROPERTIES');
  w('  {');
  w('    Date=21.11.26;');
  w('    Time=12:00:00;');
  w('    Modified=Yes;');
  w('    Version List=SCALE;');
  w('  }');
  w('  PROPERTIES');
  w('  {');
  w('    OnRun=VAR');
  w('            UnusedRunVar@1000 : Integer;');
  w('            RunDate@1001 : Date;');
  w('          BEGIN');
  w('            rundate:=today;');
  w("            Process1('ITEM-01',rundate,false);");
  w('          END;');
  w('  }');
  w('  CODE');
  w('  {');
  w('    VAR');
  w('      UsedGlobal@1001 : Integer;');
  w('');
  for (let proc = 1; proc <= numProcs; proc++) {
    w(`    procedure Process${proc}@${proc}(ItemNo${proc}@1000 : Code[20];PostingDate${proc}@1001 : Date;UnusedParam${proc}@1002 : Boolean) Result : Decimal;`);
    w('    var');
    w(`      ItemLedgEntry${proc}@1003 : Record 32;`);
    w(`      UnusedLocal${proc}@1004 : Integer;`);
    w(`      ConfirmMsg${proc}@1005 : TextConst 'ENU=Proceed with %1 for item ${proc}?;RUS=Продолжить ли операцию %1 для позиции ${proc}?';`);
    w(`      TotalQty${proc}@1006 : Decimal;`);
    w('    begin');
    w('      usedglobal:=1;;');
    w('');
    w('');
    w(`      if (itemno${proc}='') then`);
    w('        exit();');
    w('');
    w(`      with itemledgentry${proc} do begin`);
    w(`        setrange("Item No.",itemno${proc});`);
    w(`        setrange("Posting Date",postingdate${proc});`);
    w('        if findset then');
    w('        begin');
    w('            repeat');
    w(`              totalqty${proc}:=totalqty${proc}+Quantity;`);
    w('            until next=0;');
    w('        end;');
    w('      end;');
    w('');
    w(`      if ((totalqty${proc}>0) and`);
    w('         (usedglobal>0)) then begin');
    w(`        if confirm(confirmmsg${proc},false,companyname) then`);
    w(`          result:=(totalqty${proc});`);
    w('      end;');
    w('    end;');
    w('');
  }
  w('    BEGIN');
  w('    {');
  w('      Documentation must never be modified by rules:');
  w('      if a=b then begin end;');
  w('    }');
  w('    END.');
  w('  }');
  w('}');
  return Buffer.from(lines.join('\r\n') + '\r\n', 'utf8');
}

function durationMs(duration) {
  if (!duration) return 0;
  return (duration.secs || 0) * 1000 + (duration.nanos || 0) / 1e6;
}

const tmpDir = mkdtempSync(path.join(os.tmpdir(), 'tree-sitter-cal-'));
let exitCode = 0;
try {
  // 1. Parse every .txt file under testdata/ and require zero errors/missing nodes.
  const files = collectTxtFiles(testdataDir).sort();
  if (files.length === 0) {
    throw new Error(`no .txt files found under ${testdataDir}`);
  }
  const pathsFile = path.join(tmpDir, 'paths.txt');
  writeFileSync(pathsFile, files.join('\n') + '\n');
  const parseResult = runTreeSitter(['parse', '-j', '--paths', pathsFile], {
    allowFailure: true,
  });
  let report;
  try {
    report = JSON.parse(parseResult.stdout);
  } catch (err) {
    throw new Error(
      `tree-sitter parse -j did not return JSON: ${err}\n${parseResult.stdout}\n${parseResult.stderr}`,
    );
  }
  const summaries = report.parse_summaries || [];
  if (summaries.length !== files.length) {
    throw new Error(
      `expected ${files.length} parse summaries, got ${summaries.length}`,
    );
  }
  const failed = summaries.filter((s) => !s.successful);
  if (failed.length > 0) {
    throw new Error(
      `parse failures (ERROR/MISSING nodes):\n` +
        failed.map((s) => `  ${s.file}`).join('\n'),
    );
  }
  console.log(
    `testdata: parsed ${summaries.length} files, 0 ERROR, 0 MISSING (all successful)`,
  );

  // 2. Performance gate on a 400-procedure (~388 KB) synthetic codeunit.
  const synthetic = buildLargeCodeunit(PERF_PROCEDURES);
  const perfFile = path.join(tmpDir, 'scale-400.txt');
  writeFileSync(perfFile, synthetic);
  const perfResult = runTreeSitter(['parse', '-j', perfFile], {
    allowFailure: true,
  });
  const perfReport = JSON.parse(perfResult.stdout);
  const summary = (perfReport.parse_summaries || [])[0];
  if (!summary || !summary.successful) {
    throw new Error('synthetic 400-procedure codeunit failed to parse cleanly');
  }
  const sizeKb = synthetic.length / 1024;
  const parseMs = durationMs(summary.duration);
  console.log(
    `performance: ${PERF_PROCEDURES} procedures, ${synthetic.length} bytes (${sizeKb.toFixed(1)} KB), parsed in ${parseMs.toFixed(2)} ms (gate < ${PERF_LIMIT_MS} ms)`,
  );
  if (synthetic.length < 360 * 1024) {
    throw new Error(
      `synthetic benchmark file unexpectedly small: ${synthetic.length} bytes`,
    );
  }
  if (parseMs >= PERF_LIMIT_MS) {
    throw new Error(
      `parse speed gate failed: ${parseMs.toFixed(2)} ms >= ${PERF_LIMIT_MS} ms`,
    );
  }
} catch (err) {
  console.error(String(err && err.message ? err.message : err));
  exitCode = 1;
} finally {
  rmSync(tmpDir, { recursive: true, force: true });
}
process.exit(exitCode);
