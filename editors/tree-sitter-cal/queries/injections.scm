; Inject XML into the opaque RDLDATA / WORDLAYOUT payload blocks
((rdl_content) @injection.content
 (#set! injection.language "xml"))

((wordlayout_content) @injection.content
 (#set! injection.language "xml"))
