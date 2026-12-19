'use strict';

const { describe, it } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vsctm = require('vscode-textmate');
const onig = require('vscode-oniguruma');

const GRAMMAR_PATH = path.join(__dirname, '..', 'syntaxes', 'cal.tmLanguage.json');

let grammarPromise = null;

function loadGrammar() {
  if (!grammarPromise) {
    const wasm = fs.readFileSync(path.join(path.dirname(require.resolve('vscode-oniguruma')), 'onig.wasm'));
    const onigLib = onig.loadWASM(wasm.buffer.slice(wasm.byteOffset, wasm.byteOffset + wasm.byteLength))
      .then(() => ({
        createOnigScanner: (patterns) => new onig.OnigScanner(patterns),
        createOnigString: (text) => new onig.OnigString(text),
      }));
    const registry = new vsctm.Registry({
      onigLib,
      loadGrammar: async (scopeName) => (scopeName === 'source.cal'
        ? vsctm.parseRawGrammar(fs.readFileSync(GRAMMAR_PATH, 'utf8'), GRAMMAR_PATH)
        : null),
    });
    grammarPromise = registry.loadGrammar('source.cal');
  }
  return grammarPromise;
}

async function tokenize(source) {
  const grammar = await loadGrammar();
  let ruleStack = vsctm.INITIAL;
  const lines = source.split('\n');
  const tokens = lines.map((text) => {
    const result = grammar.tokenizeLine(text, ruleStack);
    ruleStack = result.ruleStack;
    return result.tokens.map((token) => ({
      text: text.slice(token.startIndex, token.endIndex),
      start: token.startIndex,
      end: token.endIndex,
      scope: token.scopes[token.scopes.length - 1],
      scopes: token.scopes.slice(1),
    }));
  });
  return { lines, tokens };
}

function lineNumber(doc, match, nth = 0) {
  const test = typeof match === 'function' ? match : (line) => line.includes(match);
  const found = doc.lines.flatMap((line, index) => (test(line) ? [index] : []));
  assert.ok(found.length > nth, `no line ${nth} matching ${String(match)}`);
  return found[nth];
}

function tokenAt(doc, line, text, occurrence = 0) {
  let col = -1;
  for (let i = 0; i <= occurrence; i++) {
    col = doc.lines[line].indexOf(text, col + 1);
    assert.notEqual(col, -1, `"${text}" not found on line ${line + 1}: ${doc.lines[line]}`);
  }
  const token = doc.tokens[line].find((t) => t.start <= col && col + text.length <= t.end);
  assert.ok(token, `no token covers "${text}" on line ${line + 1}`);
  return token;
}

function expectToken(doc, line, text, scope, occurrence = 0) {
  const token = tokenAt(doc, line, text, occurrence);
  assert.equal(
    token.scope,
    scope,
    `"${text}" on line ${line + 1} (token "${token.text}"): scopes [${token.scopes.join(' ')}]`,
  );
  return token;
}

function expectPlain(doc, line, text, occurrence = 0) {
  const token = tokenAt(doc, line, text, occurrence);
  assert.ok(
    token.scopes.every((scope) => scope.startsWith('meta.')),
    `"${text}" on line ${line + 1} must not be styled, got [${token.scopes.join(' ')}]`,
  );
}

const CODEUNIT_EXPORT = `OBJECT Codeunit 50100 All Rules Combined
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
  }
  PROPERTIES
  {
    OnRun=BEGIN
            CODEUNIT.RUN(CODEUNIT::"Sales-Post",SalesHeader);
          END;

  }
  CODE
  {
    [EventSubscriber(Codeunit,1,OnBeforeCompanyOpen,'',false,false)]
    LOCAL PROCEDURE OnBeforeCompanyOpen@1(VAR Cust@1000 : Record 18);
    VAR
      Msg@1001 : TextConst 'ENU=Do BEGIN IF it''s {x} // y';
    BEGIN
      // BEGIN CODEUNIT.RUN(x)
      CASE Cust.Name OF
        'A': MESSAGE('{0} END');
      END;
      IF (Cust.Blocked = FALSE) AND NOT Cust.Blocked THEN
        CODEUNIT.RUN(CODEUNIT::"Sales-Post",Cust);
      {
        Documentation: if a=b then begin end;
      }
    END;

    BEGIN
    {
      Documentation must never be modified by rules:
      if a=b then begin end;
    }
    END.
  }
}`;

const TABLE_EXPORT = `OBJECT Table 50101 Custom Entry
{
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        ;OnValidate=BEGIN
                                                                  IF "No." <> '' THEN
                                                                    Description := 'x';
                                                                END;

                                                                 }
    { 2   ;   ;Name                ;Text50        }
  }
}`;

const PROCEDURE_SOURCE = `OBJECT Codeunit 4 Procedures
{
  CODE
  {
    PROCEDURE ProcessEntries@1(ItemNo@1000 : Code[20];PostingDate@1001 : Date) Result : Decimal;
    BEGIN
      ProcessEntries('ITEM-01',PostingDate);
      IF (ItemNo = '') AND NOT (Result = 0) THEN
        CONFIRM('Proceed?',FALSE);
    END;
  }
}`;

const STRING_SOURCE = `OBJECT Codeunit 3 Neg Strings
{
  CODE
  {
    PROCEDURE C@1();
    VAR
      Msg@1000 : Text;
    BEGIN
      Msg := 'CODEUNIT.RUN(CODEUNIT::"X") BEGIN { // END; CASE';
      Msg := 'it''s';
    END;
  }
}`;

const COMMENT_SOURCE = `OBJECT Codeunit 1 Neg Comments
{
  CODE
  {
    PROCEDURE A@1();
    BEGIN
      { CASE x OF }
      // BEGIN
    END;
  }
}`;

const IDENTIFIER_SOURCE = `OBJECT Codeunit 2 Neg Identifiers
{
  CODE
  {
    PROCEDURE B@1();
    VAR
      BeginNo@1000 : Integer;
      Rec@1001 : Record 18;
    BEGIN
      BeginNo := EndDate + CodeunitTotal;
      Rec.Date := 1;
      ItemBEGINNING(1);
    END;
  }
}`;

describe('C/AL TextMate grammar', () => {
  describe('object header and structure', () => {
    it('highlights the OBJECT header', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      expectToken(doc, 0, 'OBJECT', 'keyword.other.object.cal');
      expectToken(doc, 0, 'Codeunit', 'storage.type.object.cal');
      expectToken(doc, 0, '50100', 'constant.numeric.object-id.cal');
      expectToken(doc, 0, 'All Rules Combined', 'entity.name.type.object.cal');
    });

    it('keeps section headers and structural braces as punctuation', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      expectToken(doc, lineNumber(doc, (l) => l === '  PROPERTIES'), 'PROPERTIES', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, (l) => l === '  CODE'), 'CODE', 'keyword.other.section.cal');
      expectToken(doc, 1, '{', 'punctuation.section.block.cal');
      expectToken(doc, lineNumber(doc, (l) => l === '  }', 0), '}', 'punctuation.section.block.cal');
      expectToken(doc, doc.lines.length - 1, '}', 'punctuation.section.block.cal');
    });
  });

  describe('Codeunit with BEGIN, CODEUNIT.RUN and OnBeforeCompanyOpen', () => {
    it('highlights BEGIN and END of a trigger', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, 'OnRun=BEGIN');
      expectToken(doc, line, 'BEGIN', 'keyword.control.cal');
      expectToken(doc, line + 2, 'END', 'keyword.control.cal');
    });

    it('highlights the CODEUNIT.RUN(CODEUNIT::...) call', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, 'CODEUNIT.RUN(CODEUNIT::"Sales-Post",SalesHeader)');
      expectToken(doc, line, 'CODEUNIT', 'support.class.cal', 0);
      expectToken(doc, line, 'RUN', 'entity.name.function.cal');
      expectToken(doc, line, '::', 'keyword.operator.cal');
      expectToken(doc, line, 'CODEUNIT', 'support.class.cal', 1);
      expectToken(doc, line, '"Sales-Post"', 'variable.other.quoted.cal');
      assert.deepEqual(
        tokenAt(doc, line, 'RUN').scopes,
        ['meta.block.cal', 'entity.name.function.cal'],
      );
    });

    it('highlights the EventSubscriber attribute and its arguments', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, '[EventSubscriber(');
      const attribute = expectToken(doc, line, '[EventSubscriber', 'support.other.attribute.cal');
      assert.equal(attribute.start, doc.lines[line].indexOf('['));
      expectToken(doc, line, 'Codeunit', 'support.class.cal');
      expectToken(doc, line, '1', 'constant.numeric.cal');
      expectToken(doc, line, "''", 'string.quoted.single.cal');
      expectToken(doc, line, 'false', 'constant.language.boolean.cal');
    });

    it('highlights the LOCAL PROCEDURE OnBeforeCompanyOpen declaration', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, 'LOCAL PROCEDURE OnBeforeCompanyOpen');
      const local = expectToken(doc, line, 'LOCAL', 'storage.modifier.cal');
      assert.equal(local.start, doc.lines[line].indexOf('LOCAL'));
      expectToken(doc, line, 'PROCEDURE', 'storage.type.function.cal');
      expectToken(doc, line, 'OnBeforeCompanyOpen', 'entity.name.function.cal');
      expectToken(doc, line, 'Cust', 'variable.other.declaration.cal');
      expectToken(doc, line, 'Record', 'storage.type.cal');
      expectToken(doc, line, '18', 'constant.numeric.cal');
    });

    it('highlights TextConst and keeps its string literal intact', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, 'TextConst');
      expectToken(doc, line, 'TextConst', 'storage.type.cal');
      expectToken(doc, line, "'ENU=Do BEGIN IF it''s {x} // y'", 'string.quoted.single.cal');
    });

    it('treats a { comment inside BEGIN...END as a comment, not as code', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const open = lineNumber(doc, (l) => l === '      {');
      expectToken(doc, open, '{', 'comment.block.cal');
      const body = lineNumber(doc, 'Documentation: if a=b');
      expectToken(doc, body, 'if', 'comment.block.cal');
      expectToken(doc, body, 'begin', 'comment.block.cal');
      const close = lineNumber(doc, (l) => l === '      }');
      expectToken(doc, close, '}', 'comment.block.cal');
      expectToken(doc, close + 1, 'END', 'keyword.control.cal');
    });

    it('treats a { comment inside a bare BEGIN block as a comment', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const open = lineNumber(doc, (l) => l === '    {');
      expectToken(doc, open, '{', 'comment.block.cal');
      expectToken(doc, lineNumber(doc, 'Documentation must never'), 'Documentation', 'comment.block.cal');
      expectToken(doc, lineNumber(doc, 'if a=b then begin end;', 1), 'if', 'comment.block.cal');
      expectToken(doc, lineNumber(doc, 'END.'), 'END', 'keyword.control.cal');
    });
  });

  describe('procedures, calls and types', () => {
    it('highlights PROCEDURE declarations with parameters and types', async () => {
      const doc = await tokenize(PROCEDURE_SOURCE);
      const line = lineNumber(doc, 'PROCEDURE ProcessEntries');
      expectToken(doc, line, 'PROCEDURE', 'storage.type.function.cal');
      expectToken(doc, line, 'ProcessEntries', 'entity.name.function.cal');
      expectToken(doc, line, 'ItemNo', 'variable.other.declaration.cal');
      expectToken(doc, line, 'Code', 'storage.type.cal');
      expectToken(doc, line, 'PostingDate', 'variable.other.declaration.cal');
      expectToken(doc, line, 'Date', 'storage.type.cal', 1);
      expectToken(doc, line, 'Decimal', 'storage.type.cal');
    });

    it('highlights calls but not control keywords followed by parentheses', async () => {
      const doc = await tokenize(PROCEDURE_SOURCE);
      const call = lineNumber(doc, "ProcessEntries('ITEM-01'");
      expectToken(doc, call, 'ProcessEntries', 'entity.name.function.cal');
      expectToken(doc, call, "'ITEM-01'", 'string.quoted.single.cal');
      const cond = lineNumber(doc, 'IF (ItemNo');
      expectToken(doc, cond, 'IF', 'keyword.control.cal');
      expectToken(doc, cond, 'AND', 'keyword.operator.word.cal');
      expectToken(doc, cond, 'NOT', 'keyword.operator.word.cal');
      expectToken(doc, lineNumber(doc, "CONFIRM('Proceed?'"), 'CONFIRM', 'entity.name.function.cal');
    });
  });

  describe('field definitions in table exports', () => {
    it('keeps the field record braces as punctuation and highlights code inside it', async () => {
      const doc = await tokenize(TABLE_EXPORT);
      const first = lineNumber(doc, '{ 1   ;');
      expectToken(doc, first, '{', 'punctuation.section.block.cal');
      expectToken(doc, first, 'BEGIN', 'keyword.control.cal');
      expectToken(doc, lineNumber(doc, 'IF "No."'), 'IF', 'keyword.control.cal');
      expectToken(doc, lineNumber(doc, 'END;'), 'END', 'keyword.control.cal');
      expectToken(doc, lineNumber(doc, (l) => l.trim() === '}' && l.length > 20), '}', 'punctuation.section.block.cal');
    });

    it('closes single-line field records on the same line', async () => {
      const doc = await tokenize(TABLE_EXPORT);
      const line = lineNumber(doc, '{ 2   ;');
      expectToken(doc, line, '{', 'punctuation.section.block.cal');
      expectToken(doc, line, '}', 'punctuation.section.block.cal');
    });
  });

  describe('embedded RDLDATA section', () => {
    it('ends at the closing brace so the object structure is highlighted again', async () => {
      const doc = await tokenize(`OBJECT Report 50102 Custom Report
{
  RDLDATA
  {
    <Report><Body>{untouched RDL XML}</Body></Report>
  }
  CODE
  {
    PROCEDURE D@1();
    BEGIN
    END;
  }
}`);
      const content = lineNumber(doc, '<Report>');
      expectToken(doc, content, '<Report>', 'meta.embedded.block.cal');
      expectToken(doc, lineNumber(doc, (l) => l === '  }'), '}', 'punctuation.section.block.cal');
      expectToken(doc, lineNumber(doc, '  CODE'), 'CODE', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, 'PROCEDURE D'), 'PROCEDURE', 'storage.type.function.cal');
    });
  });

  describe('negative cases', () => {
    it('keeps keywords in NAV property values from opening code blocks', async () => {
      const doc = await tokenize([
        '    { 3 ; ;Transformation ;Option ;ToolTipML=[ENU=In case a page should begin here;',
        '                                              RUS=Описание];',
        '      OptionCaptionML=[ENU=Title Case,Trim];',
        '      OptionString=Title Case,Trim }',
        '  CODE',
        '  {',
        '    PROCEDURE Next@1();',
      ].join('\n'));
      expectToken(doc, 0, 'case', 'string.unquoted.property.cal');
      expectToken(doc, 0, 'begin', 'string.unquoted.property.cal');
      expectToken(doc, 1, 'Описание', 'string.unquoted.property.cal');
      expectToken(doc, 2, 'Case', 'string.unquoted.property.cal');
      expectToken(doc, 3, 'Case', 'string.unquoted.property.cal');
      expectToken(doc, 3, '}', 'punctuation.section.block.cal');
      expectToken(doc, 4, 'CODE', 'keyword.other.section.cal');
      expectToken(doc, 6, 'Next', 'entity.name.function.cal');
    });

    it('keeps string literals intact: keywords, calls, braces and // inside them are not styled', async () => {
      const doc = await tokenize(STRING_SOURCE);
      const line = lineNumber(doc, "Msg := 'CODEUNIT.RUN");
      const start = doc.lines[line].indexOf("'");
      const end = doc.lines[line].lastIndexOf("'") + 1;
      const literal = doc.tokens[line].find((t) => t.start === start);
      assert.equal(literal.end, end, 'string literal must be one token');
      assert.equal(literal.scope, 'string.quoted.single.cal');
      const inside = doc.tokens[line].filter((t) => t.start >= start && t.end <= end);
      assert.ok(inside.every((t) => t.scope === 'string.quoted.single.cal'), JSON.stringify(inside));
      expectToken(doc, lineNumber(doc, "Msg := 'it''s'"), "'it''s'", 'string.quoted.single.cal');
    });

    it('keeps comments from opening blocks: CASE inside { } does not change BEGIN/END nesting', async () => {
      const doc = await tokenize(COMMENT_SOURCE);
      const comment = lineNumber(doc, '{ CASE x OF }');
      expectToken(doc, comment, 'CASE', 'comment.block.cal');
      const line = lineNumber(doc, '// BEGIN');
      const token = doc.tokens[line].find((t) => t.start === doc.lines[line].indexOf('//'));
      assert.equal(token.scope, 'comment.line.double-slash.cal');
      assert.equal(token.end, doc.lines[line].length);
      expectToken(doc, lineNumber(doc, 'END;'), 'END', 'keyword.control.cal');
      expectToken(doc, lineNumber(doc, (l) => l === '  }'), '}', 'punctuation.section.block.cal');
      expectToken(doc, doc.lines.length - 1, '}', 'punctuation.section.block.cal');
    });

    it('does not style parts of identifiers as keywords, types or builtins', async () => {
      const doc = await tokenize(IDENTIFIER_SOURCE);
      const body = lineNumber(doc, 'BeginNo := EndDate');
      expectPlain(doc, body, 'BeginNo');
      expectPlain(doc, body, 'EndDate');
      expectPlain(doc, body, 'CodeunitTotal');
      expectPlain(doc, lineNumber(doc, 'Rec.Date := 1;'), 'Date');
      expectToken(doc, lineNumber(doc, 'ItemBEGINNING(1);'), 'ItemBEGINNING', 'entity.name.function.cal');
    });
  });
});
