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

function ruleScopes(rule) {
  return Array.isArray(rule.scope) ? rule.scope : [rule.scope];
}

function findRule(config, scope) {
  return (config.textMateRules || []).find((rule) => ruleScopes(rule).includes(scope));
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

const NAV_PROPERTY_SOURCE = `OBJECT Table 50200 Property Names
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
  }
  PROPERTIES
  {
    OnInsert=BEGIN
               IF Name = '' THEN
                 ERROR('x');
             END;

    Permissions=TableData 18=rimd;
    CaptionML=[ENU=Name,DEU=Name];
    ToolTipML=ENU=Begin here @456;
    SourceExpr=FORMAT("No.");
  }
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        ;OnValidate=VAR
                                                                  Tmp@1000 : TEMPORARY Record 18;
                                                                BEGIN
                                                                  IF "No." = '' THEN
                                                                    Description := 'OnValidate=BEGIN';
                                                                END;
                                                                 }
    { 2   ;   ;Name                ;Text50        ;OptionString=Title Case,Trim;
                                                   Editable=No }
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

const KEYS_SOURCE = `OBJECT Table 91 User Setup
{
  FIELDS
  {
    { 1   ;   ;User ID             ;Code50        }
  }
  KEYS
  {
    {    ;User ID                                 ;Clustered=Yes }
    {    ;Salespers./Purch. Code                   }
  }
  FIELDGROUPS
  {
  }
  CODE
  {
    PROCEDURE Check@1();
    VAR
      Msg@1000 : Code[20];
    BEGIN
    END;
  }
}`;

const COMPOSITE_KEY_SOURCE = `  KEYS
  {
    {    ;Code,Posting Date,Entry No./Line No.    ;SumIndexFields=Amount;
                                                   Clustered=Yes }
  }`;

function expectKeyField(doc, line, text) {
  expectToken(doc, line, text, 'meta.key-fields.cal');
  expectPlain(doc, line, text);
}

const LANGUAGE_CODE = 'variable.other.language-code.cal';
const ENTRY_SEPARATOR = 'punctuation.separator.language-entry.cal';
const OPERATOR = 'keyword.operator.cal';
const STRING = 'string.quoted.single.cal';
const PROPERTY_STRING = 'string.unquoted.property.cal';
const PROPERTY_NAME = 'support.type.property-name.cal';
const BRACKETS = 'punctuation.section.brackets.cal';
const BLOCK = 'punctuation.section.block.cal';
const LANGUAGE_COLORS = {
  [LANGUAGE_CODE]: '#4FC1FF',
  [OPERATOR]: '#D4D4D4',
  [ENTRY_SEPARATOR]: '#D4D4D4',
  [BRACKETS]: '#D4D4D4',
  [BLOCK]: '#D4D4D4',
  [STRING]: '#CE9178',
  [PROPERTY_STRING]: '#CE9178',
  [PROPERTY_NAME]: '#9CDCFE',
};

function expectDarkColor(doc, line, text, scope, occurrence = 0) {
  const token = expectToken(doc, line, text, scope, occurrence);
  const dark = require('../package.json').contributes.configurationDefaults['editor.tokenColorCustomizations']['[*Dark*]'];
  const rule = findRule(dark, scope);
  assert.ok(rule, `missing [*Dark*] rule for ${scope}`);
  assert.equal(rule.settings.foreground, LANGUAGE_COLORS[scope], `Dark+ color for "${text}" on line ${line + 1}`);
  return token;
}

function languageCodes(doc) {
  return doc.tokens.flat().filter((token) => token.scopes.includes(LANGUAGE_CODE)).map((token) => token.text);
}

function tokenStartingAt(doc, line, col) {
  const token = doc.tokens[line].find((t) => t.start === col);
  assert.ok(token, `no token starts at column ${col} on line ${line + 1}`);
  return token;
}

describe('C/AL TextMate grammar', () => {
  describe('object header and structure', () => {
    it('highlights the OBJECT header', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      expectToken(doc, 0, 'OBJECT', 'keyword.other.object.cal');
      expectToken(doc, 0, 'Codeunit', 'keyword.other.applicationobject.cal');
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
      expectToken(doc, line, 'CODEUNIT', 'keyword.other.applicationobject.cal', 0);
      expectToken(doc, line, 'RUN', 'entity.name.function.cal');
      expectToken(doc, line, '::', 'keyword.operator.cal');
      expectToken(doc, line, 'CODEUNIT', 'keyword.other.applicationobject.cal', 1);
      expectToken(doc, line, '"Sales-Post"', 'variable.other.quoted.cal');
      assert.deepEqual(
        tokenAt(doc, line, 'RUN').scopes,
        ['meta.block.cal', 'entity.name.function.cal'],
      );
    });

    it('highlights the EventSubscriber attribute and its arguments', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, '[EventSubscriber(');
      const bracket = expectToken(doc, line, '[', 'punctuation.section.brackets.cal');
      assert.equal(bracket.start, doc.lines[line].indexOf('['));
      expectToken(doc, line, 'EventSubscriber', 'entity.other.attribute.cal');
      expectToken(doc, line, ']', 'punctuation.section.brackets.cal');
      expectToken(doc, line, '(', 'punctuation.section.parens.cal');
      expectToken(doc, line, 'Codeunit', 'keyword.other.applicationobject.cal');
      expectToken(doc, line, '1', 'constant.numeric.cal');
      expectToken(doc, line, "''", 'string.quoted.single.cal');
      expectToken(doc, line, 'false', 'constant.language.boolean.cal');
    });

    it('highlights NAV 2017 handler, test and service procedure attributes', async () => {
      const src = [
        'OBJECT Codeunit 50101 Attr Highlight',
        '{',
        '  CODE',
        '  {',
        '    [Test]',
        "    [HandlerFunctions('HandleMsg')]",
        '    [TransactionModel(AutoRollback)]',
        '    [TestPermissions(Disabled)]',
        '    PROCEDURE TestOne@1();',
        '    BEGIN',
        '    END;',
        '',
        '    [MessageHandler]',
        '    LOCAL PROCEDURE HandleMsg@2(Message@1000 : Text[1024]);',
        '    BEGIN',
        '    END;',
        '',
        '    [ServiceEnabled]',
        '    PROCEDURE ApiCall@3();',
        '    BEGIN',
        '    END;',
        '  }',
        '}',
      ].join('\n');
      const doc = await tokenize(src);
      for (const name of ['Test', 'HandlerFunctions', 'TransactionModel', 'TestPermissions', 'MessageHandler', 'ServiceEnabled']) {
        const line = lineNumber(doc, `[${name}`);
        expectToken(doc, line, name, 'entity.other.attribute.cal');
      }
      expectToken(doc, lineNumber(doc, 'HandlerFunctions'), "'HandleMsg'", 'string.quoted.single.cal');
    });

    it('highlights the LOCAL PROCEDURE OnBeforeCompanyOpen declaration', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, 'LOCAL PROCEDURE OnBeforeCompanyOpen');
      const local = expectToken(doc, line, 'LOCAL', 'keyword.control.cal');
      assert.equal(local.start, doc.lines[line].indexOf('LOCAL'));
      expectToken(doc, line, 'PROCEDURE', 'keyword.control.cal');
      expectToken(doc, line, 'OnBeforeCompanyOpen', 'entity.name.function.cal');
      expectToken(doc, line, 'Cust', 'variable.other.declaration.cal');
      expectToken(doc, line, 'Record', 'keyword.other.builtintypes.cal');
      expectToken(doc, line, '18', 'constant.numeric.cal');
    });

    it('highlights TextConst and keeps its string literal intact', async () => {
      const doc = await tokenize(CODEUNIT_EXPORT);
      const line = lineNumber(doc, 'TextConst');
      expectToken(doc, line, 'TextConst', 'keyword.other.builtintypes.cal');
      expectToken(doc, line, 'ENU', LANGUAGE_CODE);
      expectToken(doc, line, '=', OPERATOR);
      expectToken(doc, line, 'Do BEGIN IF it', STRING);
      expectToken(doc, line, "''", STRING);
      expectToken(doc, line, 's {x} // y', STRING);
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
      expectToken(doc, line, 'PROCEDURE', 'keyword.control.cal');
      expectToken(doc, line, 'ProcessEntries', 'entity.name.function.cal');
      expectToken(doc, line, 'ItemNo', 'variable.other.declaration.cal');
      expectToken(doc, line, 'Code', 'keyword.other.builtintypes.cal');
      expectToken(doc, line, 'PostingDate', 'variable.other.declaration.cal');
      expectToken(doc, line, 'Date', 'keyword.other.builtintypes.cal', 1);
      expectToken(doc, line, 'Decimal', 'keyword.other.builtintypes.cal');
    });

    it('highlights calls but not control keywords followed by parentheses', async () => {
      const doc = await tokenize(PROCEDURE_SOURCE);
      const call = lineNumber(doc, "ProcessEntries('ITEM-01'");
      expectToken(doc, call, 'ProcessEntries', 'entity.name.function.cal');
      expectToken(doc, call, "'ITEM-01'", 'string.quoted.single.cal');
      const cond = lineNumber(doc, 'IF (ItemNo');
      expectToken(doc, cond, 'IF', 'keyword.control.cal');
      expectToken(doc, cond, 'AND', 'keyword.operators.cal');
      expectToken(doc, cond, 'NOT', 'keyword.operators.cal');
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
      expectToken(doc, lineNumber(doc, 'PROCEDURE D'), 'PROCEDURE', 'keyword.control.cal');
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

  describe('AL 30 aligned scopes', () => {
    it('highlights trigger names and their VAR or BEGIN bodies', async () => {
      const doc = await tokenize(NAV_PROPERTY_SOURCE);
      const insert = lineNumber(doc, 'OnInsert=BEGIN');
      expectToken(doc, insert, 'OnInsert', 'entity.name.function.trigger.cal');
      expectToken(doc, insert, 'BEGIN', 'keyword.control.cal');
      const validate = lineNumber(doc, 'OnValidate=VAR');
      expectToken(doc, validate, 'OnValidate', 'entity.name.function.trigger.cal');
      expectToken(doc, validate, 'VAR', 'keyword.control.cal');
      expectToken(doc, validate + 2, 'BEGIN', 'keyword.control.cal');
      const mixed = await tokenize('  onRun=begin\n  end;');
      expectToken(mixed, 0, 'onRun', 'entity.name.function.trigger.cal');
      expectToken(mixed, 0, 'begin', 'keyword.control.cal');
    });

    it('highlights NAV property names and keeps their values protected', async () => {
      const doc = await tokenize(NAV_PROPERTY_SOURCE);
      const date = lineNumber(doc, 'Date=21.11.26');
      expectToken(doc, date, 'Date', 'support.type.property-name.cal');
      expectToken(doc, date, '21.11', 'constant.numeric.cal');
      const perm = lineNumber(doc, 'Permissions=TableData');
      expectToken(doc, perm, 'Permissions', 'support.type.property-name.cal');
      expectToken(doc, perm, '18', 'constant.numeric.cal');
      const ml = lineNumber(doc, 'CaptionML=[');
      expectToken(doc, ml, 'CaptionML', 'support.type.property-name.cal');
      expectToken(doc, ml, '[', 'punctuation.section.brackets.cal');
      expectToken(doc, ml, 'ENU', LANGUAGE_CODE);
      expectToken(doc, ml, '=', OPERATOR, 1);
      expectToken(doc, ml, 'Name,DEU=Name', PROPERTY_STRING);
      const option = lineNumber(doc, 'OptionString=Title');
      expectToken(doc, option, 'OptionString', 'support.type.property-name.cal');
      expectToken(doc, option, 'Title Case,Trim', 'string.unquoted.property.cal');
      const editable = lineNumber(doc, 'Editable=No');
      expectToken(doc, editable, 'Editable', 'support.type.property-name.cal');
      expectPlain(doc, editable, 'No');
      const tip = lineNumber(doc, 'ToolTipML=');
      expectToken(doc, tip, 'ENU', LANGUAGE_CODE);
      expectToken(doc, tip, '=', OPERATOR, 1);
      expectToken(doc, tip, 'Begin here @456', PROPERTY_STRING);
      expectToken(doc, lineNumber(doc, 'SourceExpr='), 'FORMAT', 'entity.name.function.cal');
    });

    it('keeps code comparisons and declarations out of property scopes', async () => {
      const doc = await tokenize(NAV_PROPERTY_SOURCE);
      const cond = lineNumber(doc, 'IF Name = ');
      expectPlain(doc, cond, 'Name');
      expectToken(doc, cond, '=', 'keyword.operator.cal');
      const fieldCond = lineNumber(doc, 'IF "No." = ');
      expectToken(doc, fieldCond, '"No."', 'variable.other.quoted.cal');
      expectToken(doc, fieldCond, '=', 'keyword.operator.cal');
      expectToken(doc, lineNumber(doc, "Description := 'OnValidate"), "'OnValidate=BEGIN'", 'string.quoted.single.cal');
      const tmp = lineNumber(doc, 'Tmp@1000');
      expectToken(doc, tmp, 'TEMPORARY', 'keyword.control.cal');
      expectToken(doc, tmp, 'Record', 'keyword.other.builtintypes.cal');
      expectToken(doc, tmp, '@1000', 'constant.other.anchor.cal');
      expectToken(doc, tmp, '18', 'constant.numeric.cal');
    });

    it('does not treat comparisons, strings, comments or similar names inside code as properties', async () => {
      const doc = await tokenize(`OnRun=VAR
  Editable@1000 : Boolean;
BEGIN
  IF Editable = TRUE THEN
    Msg := 'Editable=No;OnRun=BEGIN';
  // Caption=Yes
  { Hidden=TRUE }
  Editable := TRUE;
  EditableNo := Editable + 1;
  OnRunner := 1;
  OnTotal := 1;
END;`);
      const cond = lineNumber(doc, 'IF Editable = TRUE');
      expectPlain(doc, cond, 'Editable');
      expectToken(doc, cond, '=', 'keyword.operator.cal');
      expectToken(doc, cond, 'TRUE', 'constant.language.boolean.cal');
      expectToken(doc, lineNumber(doc, "Msg := 'Editable=No"), "'Editable=No;OnRun=BEGIN'", 'string.quoted.single.cal');
      expectToken(doc, lineNumber(doc, '// Caption=Yes'), '// Caption=Yes', 'comment.line.double-slash.cal');
      expectToken(doc, lineNumber(doc, '{ Hidden=TRUE }'), 'Hidden', 'comment.block.cal');
      const declaration = lineNumber(doc, 'Editable@1000');
      expectToken(doc, declaration, 'Boolean', 'keyword.other.builtintypes.cal');
      expectToken(doc, declaration, '@1000', 'constant.other.anchor.cal');
      const assign = lineNumber(doc, 'Editable := TRUE');
      expectPlain(doc, assign, 'Editable');
      expectToken(doc, assign, ':=', 'keyword.operator.cal');
      expectPlain(doc, lineNumber(doc, 'EditableNo := '), 'EditableNo');
      expectPlain(doc, lineNumber(doc, 'OnRunner := 1'), 'OnRunner');
      expectPlain(doc, lineNumber(doc, 'OnTotal := 1'), 'OnTotal');
    });

    it('highlights control, operator, builtin and array tokens with the AL 30 scopes', async () => {
      const doc = await tokenize(`PROCEDURE Ops@1(Items@1000 : ARRAY [2] OF Integer);
BEGIN
  IF (Items[1] IN [1,2]) AND NOT (Items[2] = 0) XOR TRUE THEN
    Items[1] := 7 DIV 2 MOD 3;
END;`);
      const proc = lineNumber(doc, 'PROCEDURE Ops');
      expectToken(doc, proc, 'ARRAY', 'keyword.control.cal');
      expectToken(doc, proc, 'OF', 'keyword.control.cal');
      expectToken(doc, proc, 'Integer', 'keyword.other.builtintypes.cal');
      expectToken(doc, proc, '(', 'punctuation.section.parens.cal', 0);
      const cond = lineNumber(doc, 'IF (Items[1] IN');
      expectToken(doc, cond, 'IN', 'keyword.control.cal');
      expectToken(doc, cond, '[', 'punctuation.section.brackets.cal', 0);
      expectToken(doc, cond, 'AND', 'keyword.operators.cal');
      expectToken(doc, cond, 'NOT', 'keyword.operators.cal');
      expectToken(doc, cond, 'XOR', 'keyword.operators.cal');
      expectToken(doc, cond, 'TRUE', 'constant.language.boolean.cal');
      const assign = lineNumber(doc, 'Items[1] := 7');
      expectToken(doc, assign, 'DIV', 'keyword.operators.cal');
      expectToken(doc, assign, 'MOD', 'keyword.operators.cal');
    });

    it('colors only the anchor, leaving numbers, literals and comments alone', async () => {
      const doc = await tokenize("PROCEDURE P@1(Cust@1000 : Record 18);\nMESSAGE('@2'); // @3\n{ @4 }");
      const scope = 'constant.other.anchor.cal';
      const anchors = doc.tokens.flat().filter(t => t.scope === scope);
      assert.deepEqual(anchors.map(t => t.text), ['@1', '@1000']);
      expectToken(doc, 0, '18', 'constant.numeric.cal');
      expectToken(doc, 1, '@2', 'string.quoted.single.cal');
      expectToken(doc, 1, '@3', 'comment.line.double-slash.cal');
      expectToken(doc, 2, '@4', 'comment.block.cal');

      const defaults = require('../package.json').contributes.configurationDefaults['editor.tokenColorCustomizations'];
      for (const [rules, color] of [
        [defaults, '#BF5787'],
        [defaults['[Default High Contrast]'], '#FF91B8'],
        [defaults['[*Light*]'], '#A52660'],
        [defaults['[*Dark*]'], '#707880'],
      ]) {
        assert.ok(rules, 'missing theme token color customizations');
        const rule = findRule(rules, scope);
        assert.ok(rule, `missing ${scope} rule for ${color}`);
        assert.equal(rule.settings.foreground, color);
      }
      assert.equal(defaults['[*Dark*][Default High Contrast]'], undefined);
    });
  });

  describe('Dark+ palette', () => {
    const config = require('../package.json').contributes.configurationDefaults;
    const defaults = config['editor.tokenColorCustomizations'];
    const dark = defaults['[*Dark*]'];

    it('limits Dark+ TextMate overrides to C/AL in dark themes', () => {
      for (const rule of dark.textMateRules) {
        for (const scope of ruleScopes(rule)) {
          assert.match(scope, /^[A-Za-z0-9_.-]+\.cal$/, `[*Dark*] scope ${scope} must target C/AL only`);
        }
      }
      for (const [label, config] of [
        ['fallback', defaults],
        ['[*Light*]', defaults['[*Light*]']],
        ['[Default High Contrast]', defaults['[Default High Contrast]']],
      ]) {
        assert.ok(config && Array.isArray(config.textMateRules), `missing ${label} textMateRules`);
        assert.deepEqual(
          config.textMateRules.flatMap(ruleScopes),
          ['constant.other.anchor.cal'],
          `${label} must only style the anchor`,
        );
      }
    });

    it('applies exact Dark+ colors to declarations, anchors, TextConst strings and comments', async () => {
      const doc = await tokenize(`PROCEDURE Calc@1(UseCurrFactorOnly@1078 : Boolean);
VAR
  ResidualRoundingErr@1008 : TextConst 'ENU=Residual'; // Post VAT
  Counter@1009 : Integer;
BEGIN
  IF UseCurrFactorOnly THEN
    Counter := Counter + 1;
END;`);
      const proc = lineNumber(doc, 'PROCEDURE Calc');
      const decl = lineNumber(doc, 'ResidualRoundingErr@1008');
      for (const [line, text, scope, color] of [
        [proc, 'PROCEDURE', 'keyword.control.cal', '#C586C0'],
        [proc, 'Calc', 'entity.name.function.cal', '#DCDCAA'],
        [proc, '@1', 'constant.other.anchor.cal', '#707880'],
        [proc, 'UseCurrFactorOnly', 'variable.other.declaration.cal', '#9CDCFE'],
        [proc, '@1078', 'constant.other.anchor.cal', '#707880'],
        [proc, 'Boolean', 'keyword.other.builtintypes.cal', '#569CD6'],
        [decl, 'ResidualRoundingErr', 'variable.other.declaration.cal', '#9CDCFE'],
        [decl, '@1008', 'constant.other.anchor.cal', '#707880'],
        [decl, 'TextConst', 'keyword.other.builtintypes.cal', '#569CD6'],
        [decl, 'ENU', 'variable.other.language-code.cal', '#4FC1FF'],
        [decl, '=', 'keyword.operator.cal', '#D4D4D4'],
        [decl, '// Post VAT', 'comment.line.double-slash.cal', '#6A9955'],
        [lineNumber(doc, 'IF UseCurrFactorOnly'), 'IF', 'keyword.control.cal', '#C586C0'],
        [lineNumber(doc, 'Counter := Counter + 1'), '1', 'constant.numeric.cal', '#B5CEA8'],
      ]) {
        const token = expectToken(doc, line, text, scope);
        const rule = findRule(dark, token.scope);
        assert.ok(rule, `missing [*Dark*] rule for ${token.scope}`);
        assert.equal(rule.settings.foreground, color, `Dark+ color for "${text}" on line ${line + 1}`);
      }
      expectDarkColor(doc, decl, 'Residual', 'string.quoted.single.cal', 1);
    });

    it('keeps string and comment colors on embedded @123', async () => {
      const doc = await tokenize("PROCEDURE P@1(Cust@1000 : Boolean);\nMESSAGE('Use@123'); // Post @123\n{ @123 }");
      const anchors = doc.tokens.flat().filter((token) => token.scope === 'constant.other.anchor.cal');
      assert.deepEqual(anchors.map((token) => token.text), ['@1', '@1000']);
      const inString = expectToken(doc, 1, '@123', 'string.quoted.single.cal', 0);
      const inComment = expectToken(doc, 1, '@123', 'comment.line.double-slash.cal', 1);
      const inBlock = expectToken(doc, 2, '@123', 'comment.block.cal');
      assert.equal(findRule(dark, inString.scope).settings.foreground, '#CE9178');
      assert.equal(findRule(dark, inComment.scope).settings.foreground, '#6A9955');
      assert.equal(findRule(dark, inBlock.scope).settings.foreground, '#6A9955');
    });

    it('defines semantic token colors only for [*Dark*] with :cal selectors', () => {
      const semantic = config['editor.semanticTokenColorCustomizations'];
      assert.deepEqual(Object.keys(semantic), ['[*Dark*]']);
      assert.deepEqual(semantic['[*Dark*]'].rules, {
        'variable:cal': '#9CDCFE',
        'variable.readonly:cal': '#4FC1FF',
        'parameter:cal': '#9CDCFE',
        'property:cal': '#9CDCFE',
        'function:cal': '#DCDCAA',
        'method:cal': '#DCDCAA',
        'enumMember:cal': '#4FC1FF',
        'type:cal': '#4EC9B0',
        'keyword:cal': '#569CD6',
      });
    });
  });

  describe('language codes in TextConst and *ML properties', () => {
    it('highlights every language entry of a single-line TextConst', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50400 Single Line
{
  CODE
  {
    PROCEDURE Single@1();
    VAR
      Msg@1000 : TextConst '@@@=%1 = Doc No.;ENU=Proceed with %1?;RUS=Продолжить для %1?';
    BEGIN
    END;
  }
}`);
      const line = lineNumber(doc, 'TextConst');
      expectToken(doc, line, 'TextConst', 'keyword.other.builtintypes.cal');
      expectDarkColor(doc, line, '@@@', LANGUAGE_CODE);
      expectDarkColor(doc, line, '=', OPERATOR, 0);
      expectDarkColor(doc, line, '%1 = Doc No.', STRING);
      expectToken(doc, line, '=', STRING, 1);
      expectDarkColor(doc, line, ';', ENTRY_SEPARATOR, 0);
      expectDarkColor(doc, line, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, line, '=', OPERATOR, 2);
      expectDarkColor(doc, line, 'Proceed with %1?', STRING);
      expectDarkColor(doc, line, ';', ENTRY_SEPARATOR, 1);
      expectDarkColor(doc, line, 'RUS', LANGUAGE_CODE);
      expectDarkColor(doc, line, '=', OPERATOR, 3);
      expectDarkColor(doc, line, 'Продолжить для %1?', STRING);
      assert.deepEqual(languageCodes(doc), ['@@@', 'ENU', 'RUS']);
    });

    it('keeps multiline TextConst values as strings, including quoted ; = RUS= and escapes', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50401 Multiline
{
  CODE
  {
    PROCEDURE Multi@1();
    VAR
      Msg@1000 : TextConst '@@@={Locked};
        ENU="Value; with = sign; RUS=fake; ""q"" and ''s''";
        RUS=Значение ''%1''';
    BEGIN
    END;
  }
}`);
      const first = lineNumber(doc, "TextConst '@@@");
      expectDarkColor(doc, first, '@@@', LANGUAGE_CODE);
      expectDarkColor(doc, first, '=', OPERATOR);
      expectDarkColor(doc, first, '{Locked}', STRING);
      expectDarkColor(doc, first, ';', ENTRY_SEPARATOR);

      const quoted = lineNumber(doc, 'ENU="Value');
      expectDarkColor(doc, quoted, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, quoted, '=', OPERATOR, 0);
      expectDarkColor(doc, quoted, 'Value; with = sign; RUS=fake; ', STRING);
      expectToken(doc, quoted, '=', STRING, 1);
      expectToken(doc, quoted, '=', STRING, 2);
      expectToken(doc, quoted, 'RUS', STRING);
      expectToken(doc, quoted, 'fake', STRING);
      expectDarkColor(doc, quoted, '""', STRING, 0);
      expectDarkColor(doc, quoted, '""', STRING, 1);
      expectDarkColor(doc, quoted, "''", STRING, 0);
      expectDarkColor(doc, quoted, "''", STRING, 1);
      expectDarkColor(doc, quoted, ';', STRING, 0);
      expectDarkColor(doc, quoted, ';', STRING, 1);
      expectDarkColor(doc, quoted, ';', STRING, 2);
      expectDarkColor(doc, quoted, ';', ENTRY_SEPARATOR, 3);

      const last = lineNumber(doc, 'RUS=Значение');
      expectDarkColor(doc, last, 'RUS', LANGUAGE_CODE);
      expectDarkColor(doc, last, '=', OPERATOR);
      expectDarkColor(doc, last, 'Значение ', STRING);
      expectDarkColor(doc, last, '%1', STRING);
      assert.equal(tokenStartingAt(doc, last, doc.lines[last].lastIndexOf("'")).scope, STRING);
      const outside = tokenStartingAt(doc, last, doc.lines[last].lastIndexOf(';'));
      assert.ok(!outside.scopes.includes(STRING), `statement ; after the literal is inside a string: [${outside.scopes}]`);
      assert.deepEqual(languageCodes(doc), ['@@@', 'ENU', 'RUS']);
    });

    it('keeps embedded and trailing quotes from hiding the next delimiter', async () => {
      const text = await tokenize(`OBJECT Codeunit 50403 Mid Quotes
{
  CODE
  {
    PROCEDURE Quotes@1();
    VAR
      Msg@1000 : TextConst 'ENU=Say "x";RUS=Ok"';
    BEGIN
    END;
  }
}`);
      const line = lineNumber(text, 'TextConst');
      expectDarkColor(text, line, 'ENU', LANGUAGE_CODE);
      expectDarkColor(text, line, '=', OPERATOR, 0);
      expectDarkColor(text, line, 'Say "x"', STRING);
      expectDarkColor(text, line, ';', ENTRY_SEPARATOR);
      expectDarkColor(text, line, 'RUS', LANGUAGE_CODE);
      expectDarkColor(text, line, '=', OPERATOR, 1);
      expectDarkColor(text, line, 'Ok"', STRING);
      assert.deepEqual(languageCodes(text), ['ENU', 'RUS']);

      const ml = await tokenize(`OBJECT Table 50411 Mid Quotes ML
{
  PROPERTIES
  {
    CaptionML=[ENU=Say "x";DEU=Ja"];
  }
}`);
      const caption = lineNumber(ml, 'CaptionML=[');
      expectDarkColor(ml, caption, 'ENU', LANGUAGE_CODE);
      expectDarkColor(ml, caption, 'Say ', PROPERTY_STRING);
      expectDarkColor(ml, caption, '"x"', PROPERTY_STRING);
      expectDarkColor(ml, caption, ';', ENTRY_SEPARATOR);
      expectDarkColor(ml, caption, 'DEU', LANGUAGE_CODE);
      expectDarkColor(ml, caption, 'Ja"', PROPERTY_STRING);
      assert.deepEqual(languageCodes(ml), ['ENU', 'DEU']);
    });

    it('handles case-insensitive keyword, empty literal and empty entry', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50402 Edge Cases
{
  CODE
  {
    PROCEDURE Edge@1();
    VAR
      Lower@1000 : textconst 'ENU=ok';
      Empty@1001 : TextConst '';
      Gap@1002 : TextConst 'ENU=;RUS=Привет';
      LeadQuote@1003 : TextConst 'ENU=''%1'' must not be empty.;RUS=''%1'' пусто';
    BEGIN
    END;
  }
}`);
      const lower = lineNumber(doc, 'Lower@1000');
      expectToken(doc, lower, 'textconst', 'keyword.other.builtintypes.cal');
      expectDarkColor(doc, lower, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, lower, '=', OPERATOR);
      expectDarkColor(doc, lower, 'ok', STRING);

      const empty = lineNumber(doc, 'Empty@1001');
      expectToken(doc, empty, 'TextConst', 'keyword.other.builtintypes.cal');
      expectDarkColor(doc, empty, "'", STRING, 0);
      expectDarkColor(doc, empty, "'", STRING, 1);

      const gap = lineNumber(doc, 'Gap@1002');
      expectDarkColor(doc, gap, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, gap, '=', OPERATOR, 0);
      expectDarkColor(doc, gap, ';', ENTRY_SEPARATOR, 0);
      expectDarkColor(doc, gap, 'RUS', LANGUAGE_CODE);
      expectDarkColor(doc, gap, '=', OPERATOR, 1);
      expectDarkColor(doc, gap, 'Привет', STRING);

      const leadQuote = lineNumber(doc, 'LeadQuote@1003');
      expectDarkColor(doc, leadQuote, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, leadQuote, '=', OPERATOR, 0);
      expectDarkColor(doc, leadQuote, "''", STRING, 0);
      expectDarkColor(doc, leadQuote, '%1', STRING, 0);
      expectDarkColor(doc, leadQuote, ';', ENTRY_SEPARATOR, 0);
      expectDarkColor(doc, leadQuote, 'RUS', LANGUAGE_CODE);
      expectDarkColor(doc, leadQuote, '=', OPERATOR, 1);
      expectDarkColor(doc, leadQuote, ' пусто', STRING);
      assert.deepEqual(languageCodes(doc), ['ENU', 'ENU', 'RUS', 'ENU', 'RUS']);
    });

    it('highlights bracketed *ML properties with multiline, comma and quoted values', async () => {
      const doc = await tokenize(`OBJECT Table 50410 Bracketed ML
{
  PROPERTIES
  {
    CaptionML=[ENU="Entry; ""x"" = ] RUS=fake";DEU=Nr.];
    ToolTipML=[ENU=Begin case;
               DEU=Anfang];
    OptionCaptionML=[ENU=Title Case,Trim;RUS=Регистр,Обрезать];
  }
}`);
      const caption = lineNumber(doc, 'CaptionML=[');
      expectDarkColor(doc, caption, 'CaptionML', PROPERTY_NAME);
      expectDarkColor(doc, caption, '[', BRACKETS);
      expectDarkColor(doc, caption, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, caption, '=', OPERATOR, 1);
      expectDarkColor(doc, caption, 'Entry; ', PROPERTY_STRING);
      expectDarkColor(doc, caption, ';', ENTRY_SEPARATOR, 1);
      expectDarkColor(doc, caption, '""', PROPERTY_STRING, 0);
      expectDarkColor(doc, caption, 'x', PROPERTY_STRING);
      expectDarkColor(doc, caption, ']', PROPERTY_STRING, 0);
      expectToken(doc, caption, '=', PROPERTY_STRING, 2);
      expectDarkColor(doc, caption, 'RUS', PROPERTY_STRING);
      expectDarkColor(doc, caption, 'fake', PROPERTY_STRING);
      expectDarkColor(doc, caption, 'DEU', LANGUAGE_CODE);
      expectDarkColor(doc, caption, '=', OPERATOR, 4);
      expectDarkColor(doc, caption, 'Nr.', PROPERTY_STRING);
      expectDarkColor(doc, caption, ']', BRACKETS, 1);

      const tip = lineNumber(doc, 'ToolTipML=[');
      expectDarkColor(doc, tip, 'ToolTipML', PROPERTY_NAME);
      expectDarkColor(doc, tip, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, tip, '=', OPERATOR, 1);
      expectDarkColor(doc, tip, 'Begin case', PROPERTY_STRING);
      expectDarkColor(doc, tip, ';', ENTRY_SEPARATOR);
      const tipLast = lineNumber(doc, 'DEU=Anfang');
      expectDarkColor(doc, tipLast, 'DEU', LANGUAGE_CODE);
      expectDarkColor(doc, tipLast, '=', OPERATOR);
      expectDarkColor(doc, tipLast, 'Anfang', PROPERTY_STRING);
      expectDarkColor(doc, tipLast, ']', BRACKETS);

      const option = lineNumber(doc, 'OptionCaptionML=[');
      expectDarkColor(doc, option, 'OptionCaptionML', PROPERTY_NAME);
      expectDarkColor(doc, option, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, option, 'Title Case,Trim', PROPERTY_STRING);
      expectDarkColor(doc, option, ';', ENTRY_SEPARATOR);
      expectDarkColor(doc, option, 'RUS', LANGUAGE_CODE);
      expectDarkColor(doc, option, 'Регистр,Обрезать', PROPERTY_STRING);
      expectDarkColor(doc, option, ']', BRACKETS);
      assert.deepEqual(languageCodes(doc), ['ENU', 'DEU', 'ENU', 'DEU', 'ENU', 'RUS']);
    });

    it('highlights unbracketed single-line *ML values and keeps the field brace and separator outside', async () => {
      const doc = await tokenize(`OBJECT Table 50420 Unbracketed ML
{
  FIELDS
  {
    { 1   ;   ;No.                 ;Code20        ;CaptionML=ENU=Entry No. }
  }
  PROPERTIES
  {
    ToolTipML=ENU=Begin here @456;
    CaptionML=@@@={Locked};
  }
}`);
      const field = lineNumber(doc, 'CaptionML=ENU=Entry No.');
      expectDarkColor(doc, field, 'CaptionML', PROPERTY_NAME);
      expectDarkColor(doc, field, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, field, '=', OPERATOR, 1);
      expectDarkColor(doc, field, 'Entry No.', PROPERTY_STRING);
      expectDarkColor(doc, field, '}', BLOCK);

      const tip = lineNumber(doc, 'ToolTipML=ENU=');
      expectDarkColor(doc, tip, 'ToolTipML', PROPERTY_NAME);
      expectDarkColor(doc, tip, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, tip, '=', OPERATOR, 1);
      expectDarkColor(doc, tip, 'Begin here @456', PROPERTY_STRING);
      expectDarkColor(doc, tip, '@456', PROPERTY_STRING);

      const locked = lineNumber(doc, 'CaptionML=@@@');
      expectDarkColor(doc, locked, '@@@', LANGUAGE_CODE);
      expectDarkColor(doc, locked, '=', OPERATOR, 1);
      expectDarkColor(doc, locked, '{Locked}', PROPERTY_STRING);
      assert.deepEqual(languageCodes(doc), ['ENU', 'ENU', '@@@']);
    });

    it('keeps quoted delimiters and embedded codes in *ML text', async () => {
      const doc = await tokenize(`OBJECT Table 50421 Quoted
{
  PROPERTIES
  {
    CaptionML=ENU="Read;ToolTipML=RUS=foo } ""ok""";Description=Done;
    ToolTipML=[ENU=Open "a;b] = c;RUS=fake" here;DEU=Text];
    OptionCaptionML=[ENU=[None];RUS=Нет];
  }
}`);
      const inline = lineNumber(doc, 'CaptionML=ENU=');
      expectDarkColor(doc, inline, 'RUS', PROPERTY_STRING);
      expectDarkColor(doc, inline, '}', PROPERTY_STRING);
      expectDarkColor(doc, inline, 'Description', PROPERTY_NAME);
      expectDarkColor(doc, lineNumber(doc, 'ToolTipML=['), 'RUS', PROPERTY_STRING);
      expectDarkColor(doc, lineNumber(doc, 'OptionCaptionML=['), '[None]', PROPERTY_STRING);
      assert.deepEqual(languageCodes(doc), ['ENU', 'ENU', 'DEU', 'ENU', 'RUS']);
    });

    it('does not highlight language codes in ordinary strings', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50430 Neg Strings
{
  CODE
  {
    PROCEDURE Neg@1();
    VAR
      Msg@1000 : Text;
    BEGIN
      MESSAGE('ENU=test;RUS=тест');
      Msg := '@@@=1;ENU=2';
      MESSAGE('TextConst ''ENU=test''');
    END;
  }
}`);
      expectToken(doc, lineNumber(doc, "MESSAGE('ENU=test"), "'ENU=test;RUS=тест'", STRING);
      expectToken(doc, lineNumber(doc, "Msg := '@@@"), "'@@@=1;ENU=2'", STRING);
      expectToken(doc, lineNumber(doc, "MESSAGE('TextConst"), "'TextConst ''ENU=test'''", STRING);
      assert.deepEqual(languageCodes(doc), []);
    });

    it('does not highlight language codes in comments', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50431 Neg Comments
{
  CODE
  {
    PROCEDURE Neg@1();
    BEGIN
      // TextConst 'ENU=test'
      { TextConst 'ENU=test' }
    END;
  }
}`);
      const lineComment = lineNumber(doc, '// TextConst');
      expectToken(doc, lineComment, "// TextConst 'ENU=test'", 'comment.line.double-slash.cal');
      const blockComment = lineNumber(doc, '{ TextConst');
      expectToken(doc, blockComment, '{', 'comment.block.cal');
      expectToken(doc, blockComment, 'ENU', 'comment.block.cal');
      assert.deepEqual(languageCodes(doc), []);
    });

    it('keeps fake codes inside a TextConst value, including continuation lines and uncoded text', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50440 Fake Codes
{
  CODE
  {
    PROCEDURE Fake@1();
    VAR
      Msg@1000 : TextConst 'ENU=Set ABC=123
        DEF=456;RUS=Ok';
      Plain@1001 : TextConst 'Plain text ABC=1';
    BEGIN
    END;
  }
}`);
      const first = lineNumber(doc, "TextConst 'ENU=Set");
      expectDarkColor(doc, first, 'ENU', LANGUAGE_CODE);
      expectDarkColor(doc, first, '=', OPERATOR, 0);
      expectDarkColor(doc, first, 'Set ABC=123', STRING);
      expectToken(doc, first, '=', STRING, 1);

      const continuation = lineNumber(doc, 'DEF=456');
      expectDarkColor(doc, continuation, 'DEF=456', STRING);
      expectDarkColor(doc, continuation, ';', ENTRY_SEPARATOR);
      expectDarkColor(doc, continuation, 'RUS', LANGUAGE_CODE);
      expectDarkColor(doc, continuation, '=', OPERATOR, 1);
      expectDarkColor(doc, continuation, 'Ok', STRING);

      const plain = lineNumber(doc, 'Plain@1001');
      expectDarkColor(doc, plain, 'Plain text ABC=1', STRING);
      assert.deepEqual(languageCodes(doc), ['ENU', 'RUS']);
    });

    it('keeps fake codes inside bracketed *ML values', async () => {
      const doc = await tokenize(`OBJECT Table 50441 Fake ML
{
  PROPERTIES
  {
    CaptionML=[Plain ABC=1];
    OptionCaptionML=[ENU=case begin,@456;RUS=Ок];
  }
}`);
      const plain = lineNumber(doc, 'CaptionML=[Plain');
      expectDarkColor(doc, plain, 'Plain ABC=1', PROPERTY_STRING);
      const option = lineNumber(doc, 'OptionCaptionML=[');
      expectDarkColor(doc, option, 'case begin,@456', PROPERTY_STRING);
      assert.deepEqual(languageCodes(doc), ['ENU', 'RUS']);
    });

    it('does not highlight language codes in non-ML properties', async () => {
      const doc = await tokenize(`OBJECT Table 50450 Plain Properties
{
  PROPERTIES
  {
    OptionString=ENU=One,RUS=Two;
    Caption=ENU=Plain;
  }
}`);
      const option = lineNumber(doc, 'OptionString=');
      expectDarkColor(doc, option, 'OptionString', PROPERTY_NAME);
      expectDarkColor(doc, option, 'ENU=One,RUS=Two', PROPERTY_STRING);
      const caption = lineNumber(doc, 'Caption=');
      expectDarkColor(doc, caption, 'Caption', PROPERTY_NAME);
      expectDarkColor(doc, caption, 'ENU=Plain', PROPERTY_STRING);
      assert.deepEqual(languageCodes(doc), []);
    });

    it('does not treat TextConst assignments or members as declarations', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50460 Identifiers
{
  CODE
  {
    PROCEDURE Ids@1();
    BEGIN
      Rec.TextConst := 'ENU=1';
      TextConst := 'ENU=1';
    END;
  }
}`);
      const member = lineNumber(doc, (l) => l.trim().startsWith('Rec.TextConst'));
      expectPlain(doc, member, 'TextConst');
      expectDarkColor(doc, member, "'ENU=1'", STRING);
      const assign = lineNumber(doc, (l) => l.trim().startsWith('TextConst :='));
      expectPlain(doc, assign, 'TextConst');
      expectDarkColor(doc, assign, "'ENU=1'", STRING);
      assert.deepEqual(languageCodes(doc), []);
    });
  });

  describe('OBJECT-PROPERTIES Version List', () => {
    it('keeps the whole value, including brackets and braces, as one unquoted string', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50500 Version Brackets
{
  OBJECT-PROPERTIES
  {
    Date=21.11.26;
    Time=12:00:00;
    Version List=[{NAVW110.00.00.30699}];
  }
  PROPERTIES
  {
    OnRun=BEGIN
            MESSAGE('x');
          END;

  }
  CODE
  {
    PROCEDURE V@1();
    BEGIN
    END;
  }
}`);
      const line = lineNumber(doc, 'Version List=[{');
      expectToken(doc, line, 'Version List', PROPERTY_NAME);
      expectToken(doc, line, '=', OPERATOR);
      assert.deepEqual(
        doc.tokens[line].filter((t) => t.scope === PROPERTY_STRING).map((t) => t.text),
        ['[{NAVW110.00.00.30699}]'],
      );
      for (const ch of ['[', '{', '}', ']']) {
        expectToken(doc, line, ch, PROPERTY_STRING);
      }
      const semicolon = tokenAt(doc, line, ';');
      assert.ok(!semicolon.scopes.includes(PROPERTY_STRING), `";" must stay outside the value: [${semicolon.scopes}]`);
      expectToken(doc, line + 1, '}', BLOCK);
      expectToken(doc, lineNumber(doc, '  PROPERTIES'), 'PROPERTIES', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, 'OnRun=BEGIN'), 'OnRun', 'entity.name.function.trigger.cal');
      expectToken(doc, lineNumber(doc, '  CODE'), 'CODE', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, 'PROCEDURE V@1'), 'PROCEDURE', 'keyword.control.cal');
      expectToken(doc, lineNumber(doc, 'PROCEDURE V@1') + 1, 'BEGIN', 'keyword.control.cal');
    });

    it('treats stray ; { } [ ] quotes and // inside the value as text and keeps the next sections intact', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50501 Complex Version
{
  OBJECT-PROPERTIES
  {
    Version List=NAVW1;A}B{C//D'x';
    Version List=}}]];
    Version List=A{B;
    Date=21.11.26;
  }
  PROPERTIES
  {
  }
  CODE
  {
    PROCEDURE C@1();
    BEGIN
    END;
  }
}`);
      const complex = lineNumber(doc, "Version List=NAVW1;");
      assert.deepEqual(
        doc.tokens[complex].filter((t) => t.scope === PROPERTY_STRING).map((t) => t.text),
        ["NAVW1;A}B{C//D'x'"],
      );
      expectToken(doc, complex, 'Version List', PROPERTY_NAME);
      expectToken(doc, complex, '=', OPERATOR);

      const braces = lineNumber(doc, 'Version List=}}]];');
      assert.deepEqual(
        doc.tokens[braces].filter((t) => t.scope === PROPERTY_STRING).map((t) => t.text),
        ['}}]]'],
      );

      const open = lineNumber(doc, 'Version List=A{B;');
      assert.deepEqual(
        doc.tokens[open].filter((t) => t.scope === PROPERTY_STRING).map((t) => t.text),
        ['A{B'],
      );

      expectToken(doc, lineNumber(doc, 'Date=21.11.26'), 'Date', PROPERTY_NAME);
      expectToken(doc, lineNumber(doc, '  PROPERTIES'), 'PROPERTIES', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, '  CODE'), 'CODE', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, 'PROCEDURE C@1'), 'PROCEDURE', 'keyword.control.cal');
      expectToken(doc, lineNumber(doc, 'PROCEDURE C@1') + 2, 'END', 'keyword.control.cal');
      expectToken(doc, doc.lines.length - 1, '}', BLOCK);
    });

    it('keeps an empty value on the same line without swallowing the next lines', async () => {
      const doc = await tokenize(`OBJECT Table 50502 Empty Version
{
  OBJECT-PROPERTIES
  {
    Version List=;
    Date=21.11.26;
  }
  PROPERTIES
  {
    Caption=Foo;
  }
}`);
      const empty = lineNumber(doc, 'Version List=;');
      expectToken(doc, empty, 'Version List', PROPERTY_NAME);
      expectToken(doc, empty, '=', OPERATOR);
      assert.deepEqual(doc.tokens[empty].filter((t) => t.scope === PROPERTY_STRING), []);
      expectToken(doc, lineNumber(doc, 'Date=21.11.26'), 'Date', PROPERTY_NAME);
      expectToken(doc, lineNumber(doc, '  PROPERTIES'), 'PROPERTIES', 'keyword.other.section.cal');
      expectToken(doc, lineNumber(doc, 'Caption=Foo'), 'Caption', PROPERTY_NAME);
    });

    it('does not style Version List used as code, while field single-line Caption still stops before }', async () => {
      const doc = await tokenize(`OBJECT Codeunit 50503 Neg Version
{
  CODE
  {
    PROCEDURE N@1();
    BEGIN
      Rec."Version List" := 'X';
      IF "Version List" = 'A' THEN
        Caption := 'Hello {x};';
    END;
  }
}`);
      const assign = lineNumber(doc, 'Rec."Version List"');
      expectToken(doc, assign, '"Version List"', 'variable.other.quoted.cal');
      expectToken(doc, assign, "'X'", STRING);
      const cond = lineNumber(doc, 'IF "Version List"');
      expectToken(doc, cond, 'IF', 'keyword.control.cal');
      expectToken(doc, cond, '"Version List"', 'variable.other.quoted.cal');
      expectToken(doc, cond, "'A'", STRING);
      assert.ok(
        doc.tokens.flat().every((t) => t.scope !== PROPERTY_NAME && t.scope !== PROPERTY_STRING),
        'Version List in code must not get property scopes',
      );

      const field = await tokenize(`OBJECT Table 50504 Field Caption
{
  FIELDS
  {
    { 1   ;   ;Name                ;Text30        ;Caption=Foo }
  }
}`);
      const line = lineNumber(field, 'Caption=Foo');
      expectToken(field, line, 'Caption', PROPERTY_NAME);
      expectToken(field, line, 'Foo', PROPERTY_STRING);
      expectToken(field, line, '}', BLOCK);
    });
  });

  describe('table KEYS entries', () => {
    it('keeps Salespers./Purch. Code in one neutral token', async () => {
      const doc = await tokenize(KEYS_SOURCE);
      expectKeyField(doc, lineNumber(doc, '{    ;Salespers./Purch. Code'), 'Salespers./Purch. Code');
      const first = lineNumber(doc, '{    ;User ID');
      expectKeyField(doc, first, 'User ID');
      expectToken(doc, first, 'Clustered', 'support.type.property-name.cal');
    });

    it('handles disabled and wrapped keys without consuming the next entry', async () => {
      const doc = await tokenize(`  KEYS
  {
    { No ;Account No.,
          Posting Date
    }
    {    ;Location Code }
  }`);
      expectKeyField(doc, 2, 'Account No.');
      expectKeyField(doc, 3, 'Posting Date');
      expectToken(doc, 4, '}', 'punctuation.section.block.cal');
      expectKeyField(doc, 5, 'Location Code');
    });

    it('leaves an empty KEYS section before CODE', async () => {
      const doc = await tokenize('  KEYS\n  {\n  }\n  CODE\n  {\n    VAR\n      Value@1 : Code[10];\n  }');
      expectToken(doc, 3, 'CODE', 'keyword.other.section.cal');
      expectToken(doc, 6, 'Code', 'keyword.other.builtintypes.cal');
    });

    it('checks every field of a composite key with Code, Date, spaces and punctuation', async () => {
      const doc = await tokenize(COMPOSITE_KEY_SOURCE);
      const line = lineNumber(doc, '{    ;Code,Posting Date');
      for (const name of ['Code', 'Posting Date', 'Entry No./Line No.']) {
        expectKeyField(doc, line, name);
      }
    });

    it('keeps properties after the second ; of a KEYS entry, including multi-line ones', async () => {
      const doc = await tokenize(COMPOSITE_KEY_SOURCE);
      const first = lineNumber(doc, 'SumIndexFields=Amount');
      expectToken(doc, first, 'SumIndexFields', 'support.type.property-name.cal');
      expectToken(doc, first, '=', 'keyword.operator.cal');
      expectPlain(doc, first, 'Amount');
      const next = lineNumber(doc, 'Clustered=Yes');
      expectToken(doc, next, 'Clustered', 'support.type.property-name.cal');
      expectToken(doc, next, '=', 'keyword.operator.cal');
      expectPlain(doc, next, 'Yes');
      expectToken(doc, next, '}', 'punctuation.section.block.cal');
    });

    it('keeps KEYS and FIELDGROUPS headers, braces and the empty FIELDGROUPS section as before', async () => {
      const doc = await tokenize(KEYS_SOURCE);
      const keys = lineNumber(doc, '  KEYS');
      expectToken(doc, keys, 'KEYS', 'keyword.other.section.cal');
      expectToken(doc, keys + 1, '{', 'punctuation.section.block.cal');
      const groups = lineNumber(doc, '  FIELDGROUPS');
      expectToken(doc, groups, 'FIELDGROUPS', 'keyword.other.section.cal');
      expectToken(doc, groups - 1, '}', 'punctuation.section.block.cal');
      expectToken(doc, groups + 1, '{', 'punctuation.section.block.cal');
      expectToken(doc, groups + 2, '}', 'punctuation.section.block.cal');
      expectToken(doc, lineNumber(doc, '  CODE'), 'CODE', 'keyword.other.section.cal');
    });

    it('keeps Code as a type in CODE and FIELDS names outside key-field scopes', async () => {
      const doc = await tokenize(KEYS_SOURCE);
      expectToken(doc, lineNumber(doc, 'Msg@1000 : Code[20]'), 'Code', 'keyword.other.builtintypes.cal');
      expectToken(doc, lineNumber(doc, '  FIELDS'), 'FIELDS', 'keyword.other.section.cal');
      expectPlain(doc, lineNumber(doc, '{ 1   ;'), 'User ID');
    });
  });
});
