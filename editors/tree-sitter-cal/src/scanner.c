#include <stdbool.h>
#include <stdint.h>
#include <string.h>

#include "tree_sitter/parser.h"

/*
 * External scanner for NAV 2017 C/AL.
 *
 * External token order MUST match the `externals` array in grammar.js:
 *   0: block_comment
 *   1: brace_open
 *   2: brace_close
 *   3: rdl_content
 *   4: wordlayout_content
 *
 * Structural braces take priority over nested { ... } block comments whenever
 * the parser is actually expecting a structural brace. That lets '{' be a
 * structural delimiter in OBJECT/section/FIELDS grammar and a nested comment
 * inside C/AL code and triggers without ambiguity.
 */

enum TokenType {
  BLOCK_COMMENT = 0,
  BRACE_OPEN = 1,
  BRACE_CLOSE = 2,
  RDL_CONTENT = 3,
  WORDLAYOUT_CONTENT = 4,
  RECOVERY_ANCHOR = 5,
};

void *tree_sitter_cal_external_scanner_create(void) {
  return NULL;
}

void tree_sitter_cal_external_scanner_destroy(void *payload) {
  (void)payload;
}

unsigned tree_sitter_cal_external_scanner_serialize(void *payload,
                                                    char *buffer) {
  (void)payload;
  (void)buffer;
  return 0;
}

void tree_sitter_cal_external_scanner_deserialize(void *payload,
                                                  const char *buffer,
                                                  unsigned length) {
  (void)payload;
  (void)buffer;
  (void)length;
}

static bool is_eof(const TSLexer *lexer) {
  return lexer->eof(lexer);
}

static void advance_char(TSLexer *lexer) {
  lexer->advance(lexer, false);
}

/* Case-insensitive ASCII letter match. */
static bool ascii_lower_eq(int32_t a, char b) {
  if (a >= 'A' && a <= 'Z') {
    a = a - 'A' + 'a';
  }
  if (b >= 'A' && b <= 'Z') {
    b = (char)(b - 'A' + 'a');
  }
  return a == (int32_t)(unsigned char)b;
}

/*
 * Scan an opaque RDLDATA / WORDLAYOUT payload.
 *
 * The scanner starts at the first non-whitespace byte after the section's '{'
 * (tree-sitter skips extras before calling us). It stops immediately before
 * the line holding the standalone sentinel (END_OF_RDLDATA /
 * END_OF_WORDLAYOUT), so the grammar can expose the sentinel as its own node
 * and the payload can be captured as an injection content node.
 */
static bool scan_raw_payload(TSLexer *lexer, const char *sentinel,
                             enum TokenType token_type) {
  const size_t sentinel_len = strlen(sentinel);
  bool seen_content = false;
  bool at_line_start = false;

  while (!is_eof(lexer) && lexer->lookahead != 0) {
    if (at_line_start) {
      /* Tentatively end the payload before this line's indentation. */
      if (seen_content) {
        lexer->mark_end(lexer);
      }

      while (lexer->lookahead == ' ' || lexer->lookahead == '\t') {
        advance_char(lexer);
      }

      bool matches = true;
      for (size_t i = 0; i < sentinel_len; i++) {
        if (is_eof(lexer) || lexer->lookahead == 0 ||
            !ascii_lower_eq(lexer->lookahead, sentinel[i])) {
          matches = false;
          break;
        }
        advance_char(lexer);
      }

      if (matches) {
        if (is_eof(lexer) || lexer->lookahead == '\r' ||
            lexer->lookahead == '\n' || lexer->lookahead == 0) {
          if (!seen_content) {
            /* Empty payload: let the grammar match the sentinel directly. */
            return false;
          }
          lexer->result_symbol = token_type;
          return true;
        }
      }

      /* Not a sentinel line; the consumed prefix is part of the payload. */
      at_line_start = false;
      if (is_eof(lexer) || lexer->lookahead == 0) {
        break;
      }
      continue;
    }

    int32_t ch = lexer->lookahead;
    if (ch == '\n') {
      advance_char(lexer);
      seen_content = true;
      at_line_start = true;
      continue;
    }

    advance_char(lexer);
    seen_content = true;
  }

  /* No sentinel line found: do not swallow the rest of the file. */
  return false;
}

/*
 * Scan a nested { ... } block comment.
 *
 * If the comment closes, its entire (possibly multi-line) span is returned.
 * If EOF is reached while unclosed (live editing), the token is truncated at
 * the end of its first line so the rest of the file still parses.
 */
static bool scan_block_comment(TSLexer *lexer) {
  if (lexer->lookahead != '{') {
    return false;
  }

  /* Column of the opening '{' (same column coordinate used below). Used to
   * detect a dedented line inside an unclosed comment during live editing:
   * valid documentation comments close at the opener's indent or deeper,
   * whereas a structural section/object brace is usually dedented. */
  uint32_t opener_column = lexer->get_column(lexer);

  int depth = 0;
  bool marked_end = false;

  for (;;) {
    if (is_eof(lexer) || lexer->lookahead == 0) {
      break;
    }

    int32_t ch = lexer->lookahead;
    if (ch == '\n') {
      /* Tentative end at the previous line's end. */
      lexer->mark_end(lexer);
      marked_end = true;
      advance_char(lexer);

      /* Skip indentation of the next line to compare its column. */
      while (lexer->lookahead == ' ' || lexer->lookahead == '\t') {
        advance_char(lexer);
      }
      if (!is_eof(lexer) && lexer->lookahead != 0 &&
          lexer->get_column(lexer) < opener_column) {
        /* Dedented line: treat the comment as unclosed and resume there. */
        lexer->result_symbol = BLOCK_COMMENT;
        return true;
      }
      continue;
    }

    advance_char(lexer);

    if (ch == '{') {
      depth++;
    } else if (ch == '}') {
      depth--;
      if (depth == 0) {
        lexer->mark_end(lexer);
        lexer->result_symbol = BLOCK_COMMENT;
        return true;
      }
    }
  }

  if (!marked_end) {
    lexer->mark_end(lexer);
  }
  lexer->result_symbol = BLOCK_COMMENT;
  return true;
}

static bool is_ident_char(int32_t ch) {
  return (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') ||
         (ch >= '0' && ch <= '9') || ch == '_' || ch >= 0x80;
}

/*
 * Return true (with zero-width token ending at the current position) when the
 * next token at the start of a line is a safe recovery boundary for an
 * unclosed BEGIN block: PROCEDURE, LOCAL, EVENT, OBJECT or a structural '}'.
 */
static bool is_recovery_boundary(TSLexer *lexer, bool *consumed) {
  static const char *const words[] = {"PROCEDURE", "LOCAL", "EVENT", "OBJECT"};
  int32_t ch = lexer->lookahead;
  if (ch == '}') {
    lexer->mark_end(lexer);
    return true;
  }
  if (!((ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z'))) {
    return false;
  }
  char buf[16];
  size_t len = 0;
  /* mark_end BEFORE consuming the keyword so the anchor is zero-width. */
  lexer->mark_end(lexer);
  *consumed = true;
  while (len < sizeof(buf) - 1 && is_ident_char(lexer->lookahead)) {
    int32_t c = lexer->lookahead;
    if (c >= 'a' && c <= 'z') {
      c = c - 'a' + 'A';
    }
    buf[len++] = (char)c;
    if (lexer->eof(lexer) || lexer->lookahead == 0) {
      break;
    }
    advance_char(lexer);
  }
  /* Finish consuming the rest of an over-long identifier if needed. */
  while (is_ident_char(lexer->lookahead)) {
    advance_char(lexer);
  }
  /* Verify word boundary. */
  if (is_ident_char(lexer->lookahead)) {
    return false;
  }
  buf[len] = '\0';
  for (size_t i = 0; i < sizeof(words) / sizeof(words[0]); i++) {
    if (strcmp(buf, words[i]) == 0) {
      return true;
    }
  }
  return false;
}

static bool is_space(int32_t ch) {
  return ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' ||
         ch == '\f' || ch == '\v';
}

bool tree_sitter_cal_external_scanner_scan(void *payload, TSLexer *lexer,
                                           const bool *valid_symbols) {
  (void)payload;

  bool crossed_newline = false;

  /* Tree-sitter calls the external scanner before skipping ordinary
   * whitespace extras, so skip leading whitespace here with skip=true. */
  while (is_space(lexer->lookahead)) {
    if (lexer->lookahead == '\n' || lexer->lookahead == '\r') {
      crossed_newline = true;
    }
    lexer->advance(lexer, true);
  }
  if (is_eof(lexer) || lexer->lookahead == 0) {
    return false;
  }

  /* Recovery anchor for an unclosed BEGIN block at a line-start procedure or
   * section boundary. Valid only when the parser is at the block termination
   * choice; in well-formed files this token is never enabled there. */
  if (valid_symbols[RECOVERY_ANCHOR] && crossed_newline) {
    bool consumed = false;
    if (is_recovery_boundary(lexer, &consumed)) {
      lexer->result_symbol = RECOVERY_ANCHOR;
      return true;
    }
    if (consumed) {
      /* Do not fall through with an advanced lookahead (e.g. Foo{comment}). */
      return false;
    }
  }

  /* Structural braces win when the parser expects them. */
  if (valid_symbols[BRACE_OPEN] && lexer->lookahead == '{') {
    advance_char(lexer);
    lexer->result_symbol = BRACE_OPEN;
    return true;
  }
  if (valid_symbols[BRACE_CLOSE] && lexer->lookahead == '}') {
    advance_char(lexer);
    lexer->result_symbol = BRACE_CLOSE;
    return true;
  }

  /* Opaque RDLDATA / WORDLAYOUT payloads. In the all-valid error-recovery
   * state both tokens are enabled at once; skip them there so ordinary
   * tokens at the start of a file are not misread as raw layout data. */
  if (valid_symbols[RDL_CONTENT] && !valid_symbols[WORDLAYOUT_CONTENT]) {
    return scan_raw_payload(lexer, "END_OF_RDLDATA", RDL_CONTENT);
  }
  if (valid_symbols[WORDLAYOUT_CONTENT] && !valid_symbols[RDL_CONTENT]) {
    return scan_raw_payload(lexer, "END_OF_WORDLAYOUT", WORDLAYOUT_CONTENT);
  }

  /* Nested { ... } block comments in C/AL code and triggers. */
  if (valid_symbols[BLOCK_COMMENT] && lexer->lookahead == '{') {
    return scan_block_comment(lexer);
  }

  return false;
}
