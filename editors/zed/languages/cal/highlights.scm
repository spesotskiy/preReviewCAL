; Highlights for NAV 2017 C/AL (tree-sitter-cal)
; Captures follow Zed's standard highlight names.

; ============================================================================
; Comments and literals
; ============================================================================
(line_comment) @comment
(block_comment) @comment
(string_literal) @string
(textconst_string) @string
(number) @number
(boolean) @boolean
(quoted_identifier) @variable

; ============================================================================
; Identifiers, variables, parameters, properties, types
; ============================================================================
(identifier) @variable

; Built-in global functions/objects/vars from internal/cal/builtins.go GlobalBuiltins
((identifier) @function.builtin
 (#match? @function.builtin "(?i)^(ABS|APPLICATIONPATH|ARRAYLEN|BEEP|CALCDATE|CLEAR|CLEARALL|CLEARLASTERROR|CLIENTTYPE|CLOSINGDATE|CODEUNIT|COMMIT|COMPANYNAME|COMPRESSARRAY|CONFIRM|CONVERTSTR|COPYARRAY|COPYSTR|CREATEDATETIME|CREATEGUID|CURRENTCLIENTTYPE|CURRENTDATETIME|CURRENTTRANSACTIONTYPE|CURRPAGE|CURRREPORT|CURRXMLPORT|DATABASE|DATE2DMY|DATE2DWY|DEFAULTCLIENTTYPE|DELCHR|DELSTR|DIALOG|DMY2DATE|DOWNLOAD|DOWNLOADFROMSTREAM|DT2DATE|DT2TIME|DWY2DATE|ENVIRON|ERASE|ERROR|EVALUATE|EXISTS|FILE|FORMAT|GETLASTERRORCALLSTACK|GETLASTERRORCODE|GETLASTERROROBJECT|GETLASTERRORTEXT|GETURL|GUIALLOWED|HYPERLINK|INCSTR|INSSTR|ISCLEAR|ISNULLGUID|LOWERCASE|MAXSTRLEN|MESSAGE|NORMALDATE|OBJECTID|OBJECTTYPE|PADSTR|PAGE|POWER|QUERY|RANDOM|RANDOMIZE|REC|REPORT|ROUND|SELECTLATESTVERSION|SELECTSTR|SERIALNUMBER|SESSIONID|SHELL|SLEEP|STARTSESSION|STOPSESSION|STRCHECKSUM|STRLEN|STRMENU|STRPOS|STRSUBSTNO|SYSTEM|TASKSCHEDULER|TEMPORARYPATH|TIME|TODAY|UPLOAD|UPLOADINTOSTREAM|UPPERCASE|USERID|WORKDATE|XMLPORT|XREC|YIELD)$"))

; Calls and member accesses
((postfix_expression
   (identifier) @function
   .
   "("))

((postfix_expression
   (member_access) @function
   .
   "("))

(member_access) @property

; Built-in methods from internal/cal/builtins.go (AllRecordMethods +
; BuiltinMethodsByType). member_access tokens include the leading '.'.
((postfix_expression
   (member_access) @function.builtin
   .
   "(")
 (#match? @function.builtin "(?i)^[.](ACTION|ACTIVATE|ACTIVE|ADDLINK|ADDTEXT|ASCENDING|BREAK|CALCFIELDS|CALCSUMS|CAPTION|CHANGECOMPANY|CLEARMARKS|CLOSE|COPY|COPYFILTER|COPYFILTERS|COPYLINKS|COUNT|COUNTAPPROX|CREATE|CREATEINSTREAM|CREATEOUTSTREAM|CREATETEMPFILE|CURRENTKEY|DECIMALS|DELETE|DELETEALL|DELETELINK|DELETELINKS|DIRECTION|DOWNLOAD|EDIT|EDITABLE|EOS|ERASE|EXISTS|EXPORT|EXPORTFILE|FIELDACTIVE|FIELDCAPTION|FIELDERROR|FIELDNAME|FILENAME|FILTERGROUP|FIND|FINDFIRST|FINDLAST|FINDSET|GET|GETFILTER|GETFILTERS|GETPOSITION|GETRANGEMAX|GETRANGEMIN|GETRECORD|GETSUBTEXT|GETTABLEVIEW|GETVALUE|GETVIEW|HASFILTER|HASLINKS|IMPORT|IMPORTFILE|INIT|INSERT|ISEMPTY|ISTEMPORARY|LANGUAGE|LEN|LENGTH|LOCKTABLE|LOOKUPMODE|MARK|MARKEDONLY|MODIFY|MODIFYALL|NAME|NEWPAGE|NEXT|NUMBER|OBJECTID|OPEN|PAGENO|POS|PREVIEW|QUIT|READ|READCONSISTENCY|READPERMISSION|READTEXT|RECORDID|RENAME|RESET|RUN|RUNMODAL|RUNREQUESTPAGE|SAVEASCSV|SAVEASEXCEL|SAVEASHTML|SAVEASPDF|SAVEASWORD|SAVEASXML|SAVERECORD|SECURITYFILTERING|SEEK|SETASCENDING|SETAUTOCALCFIELDS|SETCURRENTKEY|SETDESTINATION|SETFILTER|SETPERMISSIONFILTER|SETPOSITION|SETRANGE|SETRECFILTER|SETRECORD|SETSOURCE|SETTABLEVIEW|SETVALUE|SETVIEW|SKIP|TABLE|TABLECAPTION|TABLENAME|TABLENUMBER|TESTFIELD|TEXTENCODING|TEXTMODE|TEXTPOS|TOPNUMBEROFROWS|TOTALSCAUSEDBY|TRANSFERFIELDS|TRUNC|TYPE|UPDATE|UPDATECONTROLS|UPLOAD|URL|USEREQUESTPAGE|VALIDATE|VALUE|VISUAL|WRITE|WRITEMODE|WRITEPERMISSION|WRITETEXT)$"))

(type_ref name: (identifier) @type)
(type_ref name: (quoted_identifier) @type)
(object_type) @type

(attribute name: (identifier) @attribute)

(property name: (identifier) @property)
(property name: (version_list_keyword) @property)

(procedure_declaration name: (identifier) @function)
(trigger name: (identifier) @function)

; System triggers from internal/cal/builtins.go SystemTriggerNames
((trigger name: (identifier) @function.builtin)
 (#match? @function.builtin "(?i)^(ONACTION|ONAFTERASSIGNFIELD|ONAFTERASSIGNVARIABLE|ONAFTERGETCURRRECORD|ONAFTERGETRECORD|ONAFTERINITRECORD|ONAFTERINSERTRECORD|ONAFTERMODIFYRECORD|ONASSISTEDIT|ONBEFOREINSERTRECORD|ONBEFOREMODIFYRECORD|ONBEFOREPASSFIELD|ONBEFOREPASSVARIABLE|ONCLOSEPAGE|ONCONTROLADDIN|ONDELETE|ONDELETERECORD|ONDRILLDOWN|ONFINDRECORD|ONINIT|ONINITREPORT|ONINITXMLPORT|ONINPUTCHANGE|ONINSERT|ONINSERTRECORD|ONLOOKUP|ONMODIFY|ONMODIFYRECORD|ONNEWRECORD|ONNEXTRECORD|ONOPENPAGE|ONPOSTDATAITEM|ONPOSTREPORT|ONPOSTXMLPORT|ONPREDATAITEM|ONPREREPORT|ONPREXMLPORT|ONQUERYCLOSEPAGE|ONRENAME|ONRUN|ONVALIDATE)$"))

(variable_declaration name: (identifier) @variable)
(variable_declaration name: (quoted_identifier) @variable)
(parameter name: (identifier) @variable.parameter)
(parameter name: (quoted_identifier) @variable.parameter)

; ============================================================================
; Keywords
; ============================================================================
[
  (kw_object)
  (kw_code)
  (kw_rdldata)
  (kw_wordlayout)
  (kw_end_of_rdldata)
  (kw_end_of_wordlayout)
  (kw_and)
  (kw_begin)
  (kw_case)
  (kw_div)
  (kw_do)
  (kw_down_to)
  (kw_else)
  (kw_end)
  (kw_exit)
  (kw_for)
  (kw_if)
  (kw_in)
  (kw_mod)
  (kw_not)
  (kw_of)
  (kw_or)
  (kw_repeat)
  (kw_then)
  (kw_to)
  (kw_until)
  (kw_while)
  (kw_with)
  (kw_xor)
  (kw_array)
  (kw_event)
  (kw_indataset)
  (kw_local)
  (kw_procedure)
  (kw_runonclient)
  (kw_securityfiltering)
  (kw_temporary)
  (kw_var)
  (kw_withevents)
  (metadata_section_name)
] @keyword

; ============================================================================
; Operators and punctuation
; ============================================================================
(assignment_operator) @operator
[
  ":=" "+=" "-=" "*=" "/="
  "=" "<>" "<" ">" "<=" ">="
  "+" "-" "*" "/" ".." "::"
] @operator

[
  (brace_open)
  (brace_close)
  "("
  ")"
  "["
  "]"
] @punctuation.bracket

[
  ","
  ";"
  ":"
  "."
  "@"
] @punctuation.delimiter
