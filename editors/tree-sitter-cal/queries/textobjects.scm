; Text objects for NAV 2017 C/AL (procedures and triggers are functions)
(procedure_declaration) @function.around
(procedure_declaration body: (block) @function.inside)
(trigger) @function.around
(trigger body: (trigger_body) @function.inside)
(line_comment) @comment.around
(block_comment) @comment.around
