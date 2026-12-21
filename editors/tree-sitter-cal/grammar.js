/**
 * Tree-sitter grammar for NAV 2017 C/AL object export files (.txt).
 *
 * Lexical rules mirror internal/cal/lexer.go:
 *   - case-insensitive keywords
 *   - single-quoted strings with '' escaping (single-line)
 *   - double-quoted identifiers with "" escaping
 *   - only // line comments and nested { ... } block comments (no C-style comments)
 *   - numbers and C/AL date/time/long literals (0D, 010117D, 120000T, 0DT, 100L)
 *     without stealing the '..' range operator from 1..10
 *
 * Context-sensitive tokens (structural braces vs nested block comments and the
 * opaque RDLDATA/WORDLAYOUT payloads) live in src/scanner.c.
 */

const ciChars = (word) => {
  let out = '';
  for (const ch of word) {
    if (/[A-Za-z]/.test(ch)) {
      out += `[${ch.toUpperCase()}${ch.toLowerCase()}]`;
    } else if (/[.*+?^${}()|[\]\\]/.test(ch)) {
      out += `\\${ch}`;
    } else {
      out += ch;
    }
  }
  return out;
};

const ci = (word) => new RegExp(ciChars(word));

const keyword = (word) =>
  token(prec(1, ci(word)));

const flag = (ch) =>
  token(prec(1, new RegExp(ch)));

const NON_ASCII_LETTER = '\\u0080-\\uFFFF';

module.exports = grammar({
  name: 'cal',

  extras: $ => [
    /\s/,
    $.line_comment,
    $.block_comment,
  ],

  externals: $ => [
    $.block_comment,
    $.brace_open,
    $.brace_close,
    $.rdl_content,
    $.wordlayout_content,
    $.recovery_anchor,
    $.ml_language_code,
    $.textconst_value,
    $.ml_bracket_text,
    $.ml_inline_text,
  ],

  word: $ => $.identifier,

  rules: {
    source_file: $ => repeat(choice($.object, $._bom)),

    _bom: $ => '\uFEFF',

    object: $ => seq(
      field('keyword', $.kw_object),
      field('type', $.object_type),
      field('id', $.number),
      field('name', $.object_name),
      $.brace_open,
      repeat(choice(
        $.metadata_section,
        $.code_section,
        $.rdldata_section,
        $.wordlayout_section,
      )),
      $.brace_close,
    ),

    object_name: $ => /[^\r\n{]+/,

    object_type: $ => choice(
      $.kw_table,
      $.kw_form,
      $.kw_report,
      $.kw_dataport,
      $.kw_codeunit,
      $.kw_xmlport,
      $.kw_menusuite,
      $.kw_page,
      $.kw_query,
    ),

    // ---------------------------------------------------------------------
    // Metadata sections: OBJECT-PROPERTIES, PROPERTIES, FIELDS, KEYS, ...
    // ---------------------------------------------------------------------

    metadata_section: $ => seq(
      field('name', $.metadata_section_name),
      $.brace_open,
      repeat(choice(
        seq(optional(choice($.property, $.ml_property, $.trigger)), ';'),
        $.metadata_section,
        $.metadata_entry,
      )),
      optional(choice($.property, $.ml_property, $.trigger)),
      $.brace_close,
    ),

    metadata_section_name: $ => token(choice(
      keyword('OBJECT-PROPERTIES'),
      keyword('PROPERTIES'),
      keyword('FIELDS'),
      keyword('KEYS'),
      keyword('FIELDGROUPS'),
      keyword('CONTROLS'),
      keyword('DATASET'),
      keyword('ELEMENTS'),
      keyword('REQUESTPAGE'),
      keyword('LABELS'),
      keyword('MENUNODES'),
      keyword('MENUS'),
    )),

    metadata_entry: $ => seq(
      $.brace_open,
      repeat(seq(optional($._entry_item), ';')),
      optional($._entry_item),
      $.brace_close,
    ),

    _entry_item: $ => choice(
      $.trigger,
      $.property,
      $.ml_property,
      $.metadata_value,
    ),

    property: $ => seq(
      field('name', choice($.identifier, $.version_list_keyword)),
      '=',
      field('value', $.property_value),
    ),

    ml_property_name: $ => token(prec(1, /[A-Za-z_][A-Za-z0-9_]*[Mm][Ll]/)),

    ml_property: $ => seq(
      field('name', $.ml_property_name),
      '=',
      field('value', choice($.ml_bracket_value, $.ml_inline_value)),
    ),

    ml_bracket_value: $ => seq(
      '[',
      optional(seq(
        $._ml_bracket_segment,
        repeat(seq(token.immediate(';'), optional($._ml_bracket_segment))),
      )),
      optional(token.immediate(/[ \t]+/)),
      token.immediate(']'),
    ),

    _ml_bracket_segment: $ => choice(
      $.ml_bracket_entry,
      $.ml_bracket_text,
    ),

    ml_bracket_entry: $ => seq(
      field('language', $.ml_language_code),
      token.immediate('='),
      optional(field('value', $.ml_bracket_text)),
    ),

    ml_inline_value: $ => choice(
      $.ml_inline_entry,
      $.ml_inline_text,
    ),

    ml_inline_entry: $ => seq(
      field('language', $.ml_language_code),
      token.immediate('='),
      optional(field('value', $.ml_inline_text)),
    ),

    trigger: $ => seq(
      field('name', $.identifier),
      '=',
      field('body', $.trigger_body),
    ),

    trigger_body: $ => seq(
      optional($.var_section),
      field('block', $.block),
    ),

    version_list_keyword: $ => token(prec(1, ci('Version List'))),

    metadata_value: $ => repeat1(choice(
      // A column named XML is still an identifier when no '=' follows.
      alias($.ml_property_name, $.identifier),
      $._value_atom,
      $._bare_punctuation,
    )),

    property_value: $ => repeat1(choice(
      $._value_atom,
      $._bare_punctuation,
      '=',
    )),

    _value_atom: $ => choice(
      $.string_literal,
      $.quoted_identifier,
      $.number,
      $.identifier,
      $.bracket_value,
      $.block_value,
      '(',
      ')',
      '::',
    ),

    _bare_punctuation: $ => token(
      /[^\s;{}'"\[\]()A-Za-z0-9_\u0080-\uFFFF]+/
    ),

    bracket_value: $ => /\[[^\[\]]*\]/,

    block_value: $ => seq(
      $.brace_open,
      repeat(choice(
        $.string_literal,
        $.quoted_identifier,
        $.number,
        $.identifier,
        $.bracket_value,
        $.block_value,
        $.raw_punctuation_block,
        '=',
        ';',
        '(',
        ')',
        '::',
      )),
      $.brace_close,
    ),

    raw_punctuation_block: $ => token(
      /[^\s;{}'"\[\]()A-Za-z0-9_\u0080-\uFFFF]+/
    ),

    // ---------------------------------------------------------------------
    // CODE and raw layout sections
    // ---------------------------------------------------------------------

    code_section: $ => seq(
      field('name', $.kw_code),
      $.brace_open,
      repeat(choice(
        $.var_section,
        $.procedure_declaration,
        $.documentation_block,
        ';',
      )),
      $.brace_close,
    ),

    documentation_block: $ => seq(
      field('block', $.block),
      '.',
    ),

    rdldata_section: $ => seq(
      field('name', $.kw_rdldata),
      $.brace_open,
      optional($.rdl_content),
      $.kw_end_of_rdldata,
      $.brace_close,
    ),

    wordlayout_section: $ => seq(
      field('name', $.kw_wordlayout),
      $.brace_open,
      optional($.wordlayout_content),
      $.kw_end_of_wordlayout,
      $.brace_close,
    ),

    // ---------------------------------------------------------------------
    // Declarations (VAR, procedures, triggers)
    // ---------------------------------------------------------------------

    var_section: $ => seq(
      field('keyword', $.kw_var),
      repeat($.variable_declaration),
    ),

    variable_declaration: $ => seq(
      field('name', choice($.identifier, $.quoted_identifier)),
      optional(seq('@', $.number)),
      ':',
      field('type', $.type_ref),
      ';',
    ),

    procedure_declaration: $ => seq(
      repeat($.attribute),
      optional(field('scope', $.kw_local)),
      choice(field('kind', $.kw_procedure), field('kind', $.kw_event)),
      field('name', $.identifier),
      optional(seq('@', $.number)),
      repeat(seq(
        '::',
        choice($.identifier, $.quoted_identifier),
        optional(seq('@', $.number)),
      )),
      field('parameters', $.parameter_list),
      optional(field('return', $.return_spec)),
      ';',
      optional(field('locals', $.var_section)),
      field('body', $.block),
    ),

    return_spec: $ => seq(
      optional(seq(
        field('name', choice($.identifier, $.quoted_identifier)),
        optional(seq('@', $.number)),
      )),
      ':',
      field('type', $.type_ref),
    ),

    parameter_list: $ => seq(
      '(',
      optional(seq(
        $.parameter,
        repeat(seq(';', optional($.parameter))),
      )),
      ')',
    ),

    parameter: $ => seq(
      optional(field('modifier', $.kw_var)),
      field('name', choice($.identifier, $.quoted_identifier)),
      optional(seq('@', $.number)),
      optional(seq(
        ':',
        field('type', $.type_ref),
      )),
    ),

    attribute: $ => seq(
      '[',
      field('name', $.identifier),
      optional(seq(
        '(',
        optional(seq(
          $._attribute_arg,
          repeat(seq(',', optional($._attribute_arg))),
        )),
        ')',
      )),
      ']',
    ),

    _attribute_arg: $ => repeat1($._attribute_atom),

    _attribute_atom: $ => choice(
      $.identifier,
      $.quoted_identifier,
      $.string_literal,
      $.number,
      $.boolean,
      $.kw_var,
      $.kw_of,
      $.kw_in,
      $.kw_not,
      $.kw_and,
      $.kw_or,
      $.kw_xor,
      $.kw_div,
      $.kw_mod,
      $.kw_with,
      $.kw_case,
      $.kw_end,
      $.kw_begin,
      $.kw_local,
      $.kw_procedure,
      $.kw_event,
      '=',
      '.',
      '::',
      '-',
      '+',
    ),

    // ---------------------------------------------------------------------
    // Types
    // ---------------------------------------------------------------------

    type_ref: $ => seq(
      repeat($._type_modifier),
      choice(
        $.array_type,
        seq(field('name', $.kw_textconst), optional($.textconst_string)),
        seq($._simple_type, repeat($._type_modifier)),
      ),
    ),

    _type_modifier: $ => choice(
      $.kw_temporary,
      $.kw_runonclient,
      $.kw_withevents,
      $.kw_indataset,
      $.security_filtering_modifier,
    ),

    security_filtering_modifier: $ => seq(
      $.kw_securityfiltering,
      optional(seq(
        '(',
        optional(seq(
          choice($.identifier, $.number, $.string_literal, '='),
          repeat(seq(
            ',',
            choice($.identifier, $.number, $.string_literal, '='),
          )),
        )),
        ')',
      )),
    ),

    array_type: $ => seq(
      $.kw_array,
      optional(seq(
        '[',
        repeat1(choice($.number, $.identifier, '..', ',', '-', '+')),
        ']',
      )),
      $.kw_of,
      $.type_ref,
    ),

    _simple_type: $ => seq(
      field('name', choice($.identifier, $.quoted_identifier)),
      repeat(choice(
        seq('[', $.number, ']'),
        $.number,
        $.string_literal,
        $.quoted_identifier,
      )),
    ),

    // ---------------------------------------------------------------------
    // C/AL statements
    // ---------------------------------------------------------------------

    block: $ => seq(
      field('keyword', $.kw_begin),
      repeat(choice(';', seq($.statement, ';'))),
      optional($.statement),
      choice(
        field('end_keyword', $.kw_end),
        // Zero-width sentinel emitted by scanner.c at a line-start
        // PROCEDURE/EVENT/OBJECT or structural '}' when a block was left
        // unclosed during live editing. It lets parsing resume at the next
        // procedure/section boundary instead of swallowing the rest of file.
        $.recovery_anchor,
      ),
    ),

    statement: $ => choice(
      $.block,
      $.if_statement,
      $.case_statement,
      $.repeat_statement,
      $.while_statement,
      $.for_statement,
      $.with_statement,
      $.exit_statement,
      $.expression_statement,
    ),

    if_statement: $ => prec.right(seq(
      field('keyword', $.kw_if),
      field('condition', $._expression),
      field('then_keyword', $.kw_then),
      field('body', $.statement),
      optional(seq(
        field('else_keyword', $.kw_else),
        field('alternative', $.statement),
      )),
    )),

    case_statement: $ => seq(
      field('keyword', $.kw_case),
      field('selector', $._expression),
      field('of_keyword', $.kw_of),
      repeat($.case_arm),
      optional(seq(
        field('else_keyword', $.kw_else),
        optional(field('alternative', $.statement)),
        ';',
      )),
      field('end_keyword', $.kw_end),
    ),

    case_arm: $ => seq(
      field('label', $._expression),
      repeat(seq(',', field('label', $._expression))),
      ':',
      optional(field('body', $.statement)),
      ';',
    ),

    repeat_statement: $ => seq(
      field('keyword', $.kw_repeat),
      repeat(choice(';', seq($.statement, ';'))),
      optional($.statement),
      field('until_keyword', $.kw_until),
      field('condition', $._expression),
    ),

    while_statement: $ => seq(
      field('keyword', $.kw_while),
      field('condition', $._expression),
      field('do_keyword', $.kw_do),
      field('body', $.statement),
    ),

    for_statement: $ => seq(
      field('keyword', $.kw_for),
      field('variable', choice($.identifier, $.quoted_identifier)),
      ':=',
      field('from', $._expression),
      field('direction', choice($.kw_to, $.kw_down_to)),
      field('to', $._expression),
      field('do_keyword', $.kw_do),
      field('body', $.statement),
    ),

    with_statement: $ => seq(
      field('keyword', $.kw_with),
      field('record', $._expression),
      field('do_keyword', $.kw_do),
      field('body', $.statement),
    ),

    exit_statement: $ => seq(
      field('keyword', $.kw_exit),
      optional(seq(
        '(',
        optional(field('arguments', $.argument_list)),
        ')',
      )),
    ),

    expression_statement: $ => seq(
      field('left', $._expression),
      optional(seq(
        field('operator', $.assignment_operator),
        field('right', $._expression),
      )),
    ),

    assignment_operator: $ => choice(':=', '+=', '-=', '*=', '/='),

    // ---------------------------------------------------------------------
    // C/AL expressions
    // ---------------------------------------------------------------------

    _expression: $ => choice(
      $.binary_expression,
      $.unary_expression,
      $.postfix_expression,
      $._primary_expression,
    ),

    binary_expression: $ => choice(
      prec.left(1, seq(
        field('left', $._expression),
        field('operator', choice($.kw_or, $.kw_xor)),
        field('right', $._expression),
      )),
      prec.left(2, seq(
        field('left', $._expression),
        field('operator', $.kw_and),
        field('right', $._expression),
      )),
      prec.left(3, seq(
        field('left', $._expression),
        field('operator', choice(
          '=',
          '<>',
          '<',
          '>',
          '<=',
          '>=',
          $.kw_in,
        )),
        field('right', $._expression),
      )),
      prec.left(4, seq(
        field('left', $._expression),
        '..',
        field('right', $._expression),
      )),
      prec.left(5, seq(
        field('left', $._expression),
        field('operator', choice('+', '-')),
        field('right', $._expression),
      )),
      prec.left(6, seq(
        field('left', $._expression),
        field('operator', choice('*', '/', $.kw_div, $.kw_mod)),
        field('right', $._expression),
      )),
    ),

    unary_expression: $ => prec(7, seq(
      field('operator', choice($.kw_not, '+', '-')),
      field('operand', $._expression),
    )),

    postfix_expression: $ => prec(8, seq(
      $._primary_expression,
      repeat1(choice(
        field('member', $.member_access),
        seq('(', optional(field('arguments', $.argument_list)), ')'),
        seq('[', field('index', $._expression), ']'),
        seq('::', field('member', $._member_name)),
      )),
    )),

    // A member accessor must touch its '.' directly (no whitespace): this
    // keeps a half-typed `Rec.` at end of line from swallowing the next
    // PROCEDURE keyword as a member name during live editing.
    member_access: $ => token(choice(
      new RegExp(`\\.[A-Za-z_${NON_ASCII_LETTER}][A-Za-z0-9_${NON_ASCII_LETTER}]*`),
      /\."(?:""|[^"\r\n])*"/,
    )),

    _member_name: $ => choice(
      $.identifier,
      $.quoted_identifier,
    ),

    _primary_expression: $ => choice(
      $.identifier,
      $.quoted_identifier,
      $.string_literal,
      $.number,
      $.boolean,
      $.paren_expression,
      $.array_literal,
    ),

    paren_expression: $ => seq(
      '(',
      field('expression', $._expression),
      ')',
    ),

    array_literal: $ => seq(
      '[',
      optional(seq(
        $._expression,
        repeat(seq(',', $._expression)),
      )),
      ']',
    ),

    argument_list: $ => seq(
      $._expression,
      repeat(seq(',', $._expression)),
    ),

    // ---------------------------------------------------------------------
    // Lexical tokens
    // ---------------------------------------------------------------------

    identifier: $ => new RegExp(
      `[A-Za-z_${NON_ASCII_LETTER}][A-Za-z0-9_${NON_ASCII_LETTER}]*`
    ),

    // Optional closing quote keeps an unterminated 'abc / "abc at the end of
    // one line as a single-line token for live-editing error recovery.
    string_literal: $ => /'(?:''|[^'\r\n])*'?/,

    textconst_string: $ => seq(
      "'",
      optional(seq(
        $._textconst_segment,
        repeat(seq(token.immediate(';'), optional($._textconst_segment))),
      )),
      optional(token.immediate(/[ \t]+/)),
      token.immediate("'"),
    ),

    _textconst_segment: $ => choice(
      $.ml_entry,
      $.textconst_value,
    ),

    ml_entry: $ => seq(
      field('language', $.ml_language_code),
      token.immediate('='),
      optional(field('value', $.textconst_value)),
    ),

    quoted_identifier: $ => /"(?:""|[^"\r\n])*"?/,

    number: $ => /\d+(?:\.\d+)?(?:[dD][tT]|[dDtTlL])?/,

    boolean: $ => token(prec(1, choice(ci('TRUE'), ci('FALSE')))),

    line_comment: $ => /\/\/[^\r\n]*/,

    // Case-insensitive keywords. Structural keywords are individual tokens so
    // queries can highlight them and the grammar can tell BEGIN from END.
    kw_object: $ => keyword('OBJECT'),
    kw_table: $ => keyword('TABLE'),
    kw_form: $ => keyword('FORM'),
    kw_report: $ => keyword('REPORT'),
    kw_dataport: $ => keyword('DATAPORT'),
    kw_codeunit: $ => keyword('CODEUNIT'),
    kw_xmlport: $ => keyword('XMLPORT'),
    kw_menusuite: $ => keyword('MENUSUITE'),
    kw_page: $ => keyword('PAGE'),
    kw_query: $ => keyword('QUERY'),

    kw_code: $ => keyword('CODE'),
    kw_rdldata: $ => keyword('RDLDATA'),
    kw_wordlayout: $ => keyword('WORDLAYOUT'),
    kw_end_of_rdldata: $ => keyword('END_OF_RDLDATA'),
    kw_end_of_wordlayout: $ => keyword('END_OF_WORDLAYOUT'),

    kw_and: $ => keyword('AND'),
    kw_begin: $ => keyword('BEGIN'),
    kw_case: $ => keyword('CASE'),
    kw_div: $ => keyword('DIV'),
    kw_do: $ => keyword('DO'),
    kw_down_to: $ => keyword('DOWNTO'),
    kw_else: $ => keyword('ELSE'),
    kw_end: $ => keyword('END'),
    kw_exit: $ => keyword('EXIT'),
    kw_for: $ => keyword('FOR'),
    kw_if: $ => keyword('IF'),
    kw_in: $ => keyword('IN'),
    kw_mod: $ => keyword('MOD'),
    kw_not: $ => keyword('NOT'),
    kw_of: $ => keyword('OF'),
    kw_or: $ => keyword('OR'),
    kw_repeat: $ => keyword('REPEAT'),
    kw_then: $ => keyword('THEN'),
    kw_to: $ => keyword('TO'),
    kw_until: $ => keyword('UNTIL'),
    kw_while: $ => keyword('WHILE'),
    kw_with: $ => keyword('WITH'),
    kw_xor: $ => keyword('XOR'),

    kw_array: $ => keyword('ARRAY'),
    kw_event: $ => keyword('EVENT'),
    kw_indataset: $ => keyword('INDATASET'),
    kw_local: $ => keyword('LOCAL'),
    kw_procedure: $ => keyword('PROCEDURE'),
    kw_runonclient: $ => keyword('RUNONCLIENT'),
    kw_securityfiltering: $ => keyword('SECURITYFILTERING'),
    kw_temporary: $ => keyword('TEMPORARY'),
    kw_textconst: $ => keyword('TEXTCONST'),
    kw_var: $ => keyword('VAR'),
    kw_withevents: $ => keyword('WITHEVENTS'),
  },
});
