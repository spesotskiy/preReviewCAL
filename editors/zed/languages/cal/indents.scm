; Indentation for NAV 2017 C/AL (Zed: @indent on container nodes, @start/@end bound the range)
(object (brace_open) @start (brace_close)? @end) @indent
(metadata_section (brace_open) @start (brace_close)? @end) @indent
(metadata_entry (brace_open) @start (brace_close)? @end) @indent
(code_section (brace_open) @start (brace_close)? @end) @indent
(rdldata_section (brace_open) @start (brace_close)? @end) @indent
(wordlayout_section (brace_open) @start (brace_close)? @end) @indent
(var_section (kw_var) @start) @indent
(block (kw_begin) @start (kw_end)? @end) @indent
(case_statement (kw_of) @start (kw_end)? @end) @indent
(repeat_statement (kw_repeat) @start) @indent

[
  (brace_close)
  (kw_end)
  (kw_until)
  (kw_else)
] @outdent
