# План исправлений №3 (`prereview bugs #3`)

Спецификация доработок PreReviewCAL по результатам отчёта `prereview bugs #3.eml` с учётом всех согласованных правил. Документ разбит на независимые, последовательные задачи с указанием точных файлов, функций, граничных случаев и обязательных тестов — для пошагового выполнения.

> **Базовый коммит:** `8c8d201` (`master`).
>
> **Уже выполнено в `8c8d201` (повторно делать не нужно):**
> - **Пункт 3 (`not extracted as textconst`)** — `CAL006` (`internal/rules/textconst_rule.go`), реальное C/SIDE-экранирование без `#2C`, `skipTestCodeunits`, `ASSERT.*`, проверено в `TestTextConstBugReportSamples`.
> - **Пункт 8 (`after local textconst moved to globals its suffix L must be removed`)** — `CAL004` (`internal/rules/vars_rules.go`, `stripLocalVarSuffix`), переиспользование идентичных глобальных `TextConst` (с `L` и без `L`), проверено в `TestLocalTextConstStripsLSuffix` и `TestLocalTextConstReusesIdenticalGlobal`.

---

## Общие требования для каждой задачи

1. **Идемпотентность:** повторный запуск `Process(...)` на результате первого прогона обязан возвращать `Changed == false` и не порождать лишних изменений.
2. **Diff-режим (`ModePartial`):** не изменять нетронутые строки; применять преобразования только когда затрагиваемые токены/строки попадают в `changedLines` (или `ModeFull` для удаления процедур/триггеров).
3. **Защита `{...}`:** никогда не менять содержимое и отступы внутри блочных комментариев `{...}` (`blockCommentLineSet`).
4. **Проверка после каждой задачи:**
   ```powershell
   go vet ./...
   go test -count=1 ./...
   ```
5. **Документация:** по завершении всех задач актуализировать `RULES_EXAMPLES.md` (примеры и описания изменённых правил).

---

## Задача 1. Типобезопасный `CAL033` и `CAL020` для методов объектов

**Проблема из отчёта:**
Не встроенные пользовательские процедуры переводятся в UPPERCASE, потому что их имена совпадают с встроенными методами **других** типов NAV:
```cal
// Count() — процедура Codeunit, НЕ Record.COUNT()
EXIT(TelemetryData.Count());        // БЫЛО ошибочно: EXIT(TelemetryData.COUNT());

// Update() — процедура Table (Record), НЕ Page/Dialog.UPDATE()
TELRecordToListen.Update(RecID, Enable); // БЫЛО ошибочно: TELRecordToListen.UPDATE(RecID, Enable);
```

**Причина в коде:**
- `internal/rules/format_rules.go` (`applyKeywordCasing`): после проверки `isInteropVarDecl(...)` любой вызов `Recv.Method(` переводится в UPPERCASE, если `cal.IsRecordMethod(tok.Text) || cal.IsObjectZeroArgMethod(tok.Text)` — без учёта типа `Recv`.
- `internal/rules/parens_rules.go` (`fixCallParensInBody`): аналогично проверяет `cal.IsRecordZeroArgMethod(name) || cal.IsObjectZeroArgMethod(name)` без проверки типа `Recv`, из-за чего поле таблицы с именем `Update`/`Close`/`Skip`/`Run` может ошибочно получить `()`.

**Что сделать:**
1. **`internal/cal/builtins.go`:**
   - Сохранить существующие экспортируемые функции/мапы для обратной совместимости, но добавить типо-специфичные наборы методов и хелперы:
     - `IsBuiltinMethodForType(baseType, methodName string) bool`
     - `IsZeroArgMethodForType(baseType, methodName string) bool`
   - Разделение методов по `baseType` (case-insensitive):
     - `Record` (и `Rec`/`xRec`/DataItem): **только** `AllRecordMethods` (0-арг: `RecordZeroArgMethods`). Никаких `UPDATE`, `RUN`, `RUNMODAL`, `CLOSE`, `SKIP`, `BREAK`, `QUIT`, `IMPORT`, `EXPORT`, `NEWPAGE`, `ACTIVATE`, `UPDATECONTROLS`, `EOS`!
     - `Codeunit`: только `RUN` (0-арг: `RUN`).
     - `Page` / `Form` / `CurrPage`: `RUN`, `RUNMODAL`, `CLOSE`, `UPDATE`, `UPDATECONTROLS`, `ACTIVATE`, `SETRECORD`, `GETRECORD`, `SETTABLEVIEW`, `GETTABLEVIEW`, `LOOKUPMODE`, `EDITABLE`, `CAPTION`, `SAVEASEXCEL`, `SAVEASPDF`, `SAVEASWORD`, `SAVERECORD`, `OBJECTID`, `URL`, `RUNREQUESTPAGE` (0-арг: `RUN`, `RUNMODAL`, `CLOSE`, `UPDATE`, `UPDATECONTROLS`, `ACTIVATE`, `SAVERECORD`).
     - `Report` / `CurrReport`: `RUN`, `RUNMODAL`, `RUNREQUESTPAGE`, `BREAK`, `SKIP`, `QUIT`, `NEWPAGE`, `PREVIEW`, `USEREQUESTPAGE`, `SETTABLEVIEW`, `SAVEASHTML`, `SAVEASPDF`, `SAVEASEXCEL`, `SAVEASWORD`, `SAVEASXML`, `OBJECTID`, `LANGUAGE`, `PAGENO`, `TOTALSCAUSEDBY` (0-арг: `RUN`, `RUNMODAL`, `BREAK`, `SKIP`, `QUIT`, `NEWPAGE`, `PREVIEW`, `PAGENO`).
     - `XMLport` / `CurrXMLport`: `RUN`, `IMPORT`, `EXPORT`, `BREAK`, `SKIP`, `QUIT`, `SETTABLEVIEW`, `SETSOURCE`, `SETDESTINATION`, `FILENAME`, `IMPORTFILE`, `EXPORTFILE`, `DIRECTION`, `TEXTENCODING`, `OBJECTID` (0-арг: `RUN`, `IMPORT`, `EXPORT`, `BREAK`, `SKIP`, `QUIT`).
     - `Query`: `OPEN`, `READ`, `CLOSE`, `TOPNUMBEROFROWS`, `SETFILTER`, `SETRANGE`, `SAVEASXML`, `SAVEASCSV` (0-арг: `OPEN`, `READ`, `CLOSE`).
     - `Dialog`: `OPEN`, `UPDATE`, `CLOSE` (0-арг: `CLOSE`).
     - `File`: `OPEN`, `CREATE`, `CLOSE`, `READ`, `WRITE`, `SEEK`, `LEN`, `POS`, `TRUNC`, `TEXTMODE`, `WRITEMODE`, `CREATETEMPFILE`, `CREATEINSTREAM`, `CREATEOUTSTREAM`, `NAME`, `EXISTS`, `ERASE`, `COPY`, `RENAME`, `UPLOAD`, `DOWNLOAD` (0-арг: `CLOSE`, `LEN`, `POS`, `TRUNC`, `CREATETEMPFILE`, `NAME`).
     - `InStream`: `EOS`, `READ`, `READTEXT` (0-арг: `EOS`).
     - `OutStream`: `WRITE`, `WRITETEXT`.
     - `BigText`: `ADDTEXT`, `GETSUBTEXT`, `LENGTH`, `READ`, `TEXTPOS`, `WRITE` (0-арг: `LENGTH`).
     - `RecordRef` / `FieldRef` / `KeyRef` / `TestPage` / `TestRequestPage`: базовые методы соответствующих типов.
     - Статические системные объекты (`CODEUNIT`, `PAGE`, `FORM`, `REPORT`, `XMLPORT`, `QUERY`, `FILE`): соответствующие статические методы (`RUN`, `RUNMODAL`, `IMPORT`, `EXPORT`, `EXISTS`, `ERASE`, `COPY`, `RENAME`, `UPLOAD`, `DOWNLOAD`, `SAVEAS*`).
2. **Определение непосредственного получателя (`internal/rules/engine.go`):**
   - Добавить хелпер `directReceiverInfo(tokens []cal.Token, recvIdx int, scope *localScope, osym *objectSymbols) (baseType string, subtypeID int, ok bool)`:
     - Если перед `recvIdx` (после пропуска возможного индексатора `[...]`) стоит `.` (цепочка `A.B.C` или `A.B().C`) — вернуть `ok = false` (тип промежуточного результата неизвестен; защиту `isInteropVarDecl(chainRootVar(...))` по-прежнему проверять до этого!).
     - Если перед `.` стоит `)` (вызов `Func().Method`) — вернуть `ok = false`.
     - Если `recvIdx` (или корень `Arr[...]`) — идентификатор:
       1. Проверить `scope.vars[lower]` -> вернуть `vd.BaseType`, `vd.SubtypeID`, `true`.
       2. Проверить `osym.dataItems[lower]` -> вернуть `"Record"`, `tableID`, `true`.
       3. Проверить системные имена: `REC`/`XREC` -> `"Record"`, `CURRPAGE` -> `"CurrPage"`, `CURRREPORT` -> `"CurrReport"`, `CURRXMLPORT` -> `"CurrXMLport"`, `CODEUNIT`/`PAGE`/`FORM`/`REPORT`/`XMLPORT`/`QUERY`/`FILE`/`DIALOG` -> соответствующий тип.
3. **`internal/rules/engine.go` + `internal/rules/format_rules.go`:**
   - Прокинуть `ws *objectfile.WorkspaceIndex` в `runFormatRules` -> `formatTrigger` / `formatCodeSection` -> `formatCodeBody` -> `applyKeywordCasing` (передавать `nil` допустимо в unit-тестах).
   - В `applyKeywordCasing` для `prev.Kind == cal.TokDot`:
     - Оставить `isInteropVarDecl(chainRootVar(...))` — всегда `continue`.
     - Вызвать `directReceiverInfo(...)`. Если `!ok`, **не переводить** в UPPERCASE.
     - Если `ws != nil && subtypeID > 0`, проверить `schema := ws.LookupObject(baseType, subtypeID)`: если `schema != nil && schema.HasProc(tok.Text)` — это пользовательская процедура, **не переводить** в UPPERCASE!
     - Переводить `tok.Text` в UPPERCASE, только если `next.Kind == cal.TokLParen && cal.IsBuiltinMethodForType(baseType, tok.Text)`.
4. **`internal/rules/parens_rules.go` (`fixCallParensInBody`):**
   - Заменить слепую проверку `cal.IsRecordZeroArgMethod(name) || cal.IsObjectZeroArgMethod(name)` на проверку через `directReceiverInfo`: `ok && cal.IsZeroArgMethodForType(baseType, name)`.
   - Для `Codeunit` сохранить существующее правило (`recvVar.BaseType == "Codeunit"` -> `needsParens = true`), для `Rec` и `isStandaloneStatementCall` оставить без изменений.

**Тесты (новый файл или расширение `internal/rules/dotnet_guard_test.go` / `builtin_conflict_test.go`):**
- `TelemetryData` (`Codeunit 50100`) + `EXIT(TelemetryData.Count());` -> `Count()` НЕ становится `COUNT()`.
- `TELRecordToListen` (`Record 50101`) + `TELRecordToListen.Update(RecID, Enable);` -> `Update` НЕ становится `UPDATE`.
- `SalesHeader` (`Record 36`) + `SalesHeader.findset()` -> `SalesHeader.FINDSET()`; `SalesHeader.count()` -> `SalesHeader.COUNT()`.
- `SalesHeader.Update` (поле таблицы `Update` в выражении `IF SalesHeader.Update THEN`) -> `CAL020` НЕ добавляет `()`.
- `MyCodeunit.run()` -> `MyCodeunit.RUN()`, `CurrPage.update(FALSE)` -> `CurrPage.UPDATE(FALSE)`.
- Цепочка `SomeRec.GetHelper().Count()` -> `Count()` НЕ меняется.

---

## Задача 2. Лимит длины строки (132 символа) от первичного `BEGIN + 2`

**Проблема из отчёта:**
В триггерах таблиц (`FIELDS` -> `OnValidate=BEGIN`) код уже сдвинут в `.txt` примерно на 62 пробела. Сейчас лимит 132 считается по абсолютной длине строки `.txt`, поэтому короткая строка ложно переносится:
```cal
// В триггере таблицы (baseIndent = 62):
// Длина внутри кода = 72 символа, абсолютная = 136 > 132
IF Cust."Customer Type" <> Cust."Customer Type"::Natural_Person THEN BEGIN
// БЫЛО ошибочно разбито:
IF Cust."Customer Type" <> Cust."Customer Type"::Natural_Person
THEN BEGIN
```

**Согласованное правило (ответ 3):**
Отсчёт длины строки идёт от **первичного `BEGIN + 2`** (т.е. `codeOrigin = baseIndent + indentSize`):
- процедура в `CODE` (`    BEGIN`, `baseIndent = 4`, `indentSize = 2`): отсчёт от колонки `6`;
- `OnRun=BEGIN` (`baseIndent = 10`, `indentSize = 2`): отсчёт от колонки `12`;
- действие на странице / триггер поля в таблице (`baseIndent = 22` / `62`, `indentSize = 2`): отсчёт от `tr.BaseIndent + 2`.

**Что сделать:**
1. В `internal/rules/line_wrap.go` добавить хелперы:
   ```go
   // codeOrigin = baseIndent + indentSize (первичный BEGIN + 2).
   func codeOriginOffset(baseIndent, indentSize int) int {
       if indentSize <= 0 {
           indentSize = 2
       }
       return baseIndent + indentSize
   }

   // lineEffectiveMaxLen возвращает лимит полной строки .txt с учётом смещения codeOrigin.
   // Для строки 0 при firstLineNoIndent (строка начинается сразу с "BEGIN") смещение = 0.
   func lineEffectiveMaxLen(line string, maxLen, codeOrigin int) int {
       if maxLen <= 0 {
           return 0
       }
       lead := countLeadingSpaces(line)
       shift := codeOrigin
       if lead < shift {
           shift = lead
       }
       return maxLen + shift
   }

   // codeBlockRuneLen возвращает длину строки, измеряемую от первичного BEGIN + 2.
   func codeBlockRuneLen(line string, codeOrigin int) int {
       n := utf8.RuneCountInString(line)
       lead := countLeadingSpaces(line)
       shift := codeOrigin
       if lead < shift {
           shift = lead
       }
       if n <= shift {
           return 0
       }
       return n - shift
   }
   ```
2. Передать `baseIndent` (и использовать `codeOrigin := codeOriginOffset(baseIndent, indentSize)`) в:
   - `formatInLists(body, eol, maxLen, baseIndent, indentSize, changedLines)` — сравнивать `codeBlockRuneLen(lineText, codeOrigin) <= maxLen`;
   - `wrapLongLines(body, eol, maxLen, baseIndent, indentSize, changedLines)` — проверять `codeBlockRuneLen(text, codeOrigin) <= maxLen` и передавать `effMax := lineEffectiveMaxLen(text, maxLen, codeOrigin)` в `wrapLineIteratively(text, indentSize, effMax, lineEOL)` (для `packChunks` и проверок длины `parts[0]` внутри `wrapSingleLineOnce`);
   - `checkOverlongLines(...)` (см. также Задачу 6) — проверять `n := codeBlockRuneLen(text, codeOrigin); n > maxLen`, и в сообщении warning выводить именно `n` (длину внутри блока кода).
3. Проверить существующие тесты в `internal/rules/line_wrap_test.go`:
   - В `TestPostWithExpansionLongLineWrappedEndToEnd` проверять длину строк с учётом `codeOrigin` (`baseIndent + 2 = 6` для `CODE`), а не абсолютную длину `.txt` (или убедиться, что все обёрнутые строки укладываются в 132 от `BEGIN + 2`).

**Тесты (`internal/rules/line_wrap_test.go`):**
- Табличный триггер `FIELDS` -> `OnValidate=BEGIN` с `BaseIndent >= 62`: строка `IF Cust."Customer Type" <> Cust."Customer Type"::Natural_Person THEN BEGIN` НЕ переносится и НЕ выдаёт warning.
- Табличный триггер с действительно длинной строкой (> 132 символов от `BEGIN + 2`) — переносится корректно, предупреждений нет.
- `CODE`-процедура: строка длиной ровно 132 символа после 6 пробелов (138 символов в `.txt`) НЕ переносится; строка 133 символа после 6 пробелов — переносится.

---

## Задача 3. Перенос длинного присваивания по самому раннему `:=`

**Проблема из отчёта:**
```cal
// Вход (длинная строка):
"Doc. No. Occurrence" := ArchiveManagement.GetNextOccurrenceNo(36{DATABASE::"Sales Header"},"Document Type","No.");

// БЫЛО (разрывало по '(' в строке с ':='):
"Doc. No. Occurrence" := ArchiveManagement.GetNextOccurrenceNo(
  36 {DATABASE::"Sales Header"}, "Document Type", "No.");

// НУЖНО (сначала разрыв по самому раннему ':=', затем при превышении лимита — разрыв вызова с +2):
"Doc. No. Occurrence" :=
  ArchiveManagement.GetNextOccurrenceNo(
    36 {DATABASE::"Sales Header"}, "Document Type", "No.");
```

**Причина в коде:**
В `internal/rules/line_wrap.go` (`wrapAssignmentLine`) Case 2 (`wrapFunctionCallLine`) стоит **перед** Case 3 (разрывом после `:=`).

**Что сделать:**
1. В `internal/rules/line_wrap.go` (`wrapAssignmentLine`):
   - `assignIdx` уже находит **самый ранний** top-level оператор присваивания (`:=`, `+=`, `-=`, `*=`, `/=`).
   - Для Case 1 (RHS с top-level бинарными операторами `AND`/`OR`/`XOR`/`+`/`-`) — оставить без изменений (уже разрывает после `:=`).
   - **Удалить приоритет Case 2** (разрыв по `(` на той же строке с `:=`): вместо этого сразу выполнять разрыв после `:=`:
     ```go
     if utf8.RuneCountInString(lead+lhs) < utf8.RuneCountInString(lead+codePart) &&
         utf8.RuneCountInString(contIndent+rhs) < utf8.RuneCountInString(lead+codePart) {
         return []string{lead + lhs, contIndent + rhs}, true
     }
     ```
   - На следующей итерации `wrapLineIteratively` строка `contIndent + rhs`, если она **всё ещё** превышает `effMax`, автоматически обработается стратегией 3 (`wrapFunctionCallLine`) с новым отступом `contIndent + indentSize` (+4 от `lead`), получая требуемую структуру:
     ```cal
     "Doc. No. Occurrence" :=
       ArchiveManagement.GetNextOccurrenceNo(
         36 {DATABASE::"Sales Header"}, "Document Type", "No.");
     ```
   - Если `contIndent + rhs` уже укладывается в `effMax`, строка остаётся в 2 строки (лишнего переноса `(` не будет).
   - Убедиться, что финальный `indentCodeBody` сохраняет `frameAssignCont` (+2) и вложенный `frameParenCont` (+4) без потерь отступа (в `format_rules.go` это уже работает — проверить тестом на идемпотентность!).

**Тесты (`internal/rules/line_wrap_test.go`):**
- Длинное присваивание с вызовом функции (как с `rhs` короче лимита, так и с `rhs` длиннее лимита -> 3 строки с отступами `0 / +2 / +4`).
- Точный пример `"Doc. No. Occurrence" := ArchiveManagement.GetNextOccurrenceNo(36 {DATABASE::"Sales Header"}, "Document Type", "No.");` при глубоком отступе (или с `maxLen = 80`) -> разрыв после `:=`, затем после `(`.
- Проверка идемпотентности.

---

## Задача 4. `IF ... THEN;` без переноса `;` и корректное форматирование многострочного `IF` / `WHILE`

**Проблемы из отчёта:**
1. Лишний перенос `;` после `THEN`:
   ```cal
   IF _SalesHeader.FIND('-') THEN;
   // БЫЛО ошибочно:
   IF _SalesHeader.FIND('-') THEN
     ;

   IF ChangeLogEntryTmpL.INSERT THEN; // LCG SVD NAV-40167 31.10.2024
   // БЫЛО ошибочно:
   IF ChangeLogEntryTmpL.INSERT THEN
     ; // LCG SVD NAV-40167 31.10.2024
   ```
   *(Согласовано в ответе 4: оставлять `;` на одной строке **только** после `THEN`. После `ELSE` и `DO` `;` исключением не является.)*

2. Испорченный многострочный `IF` (и `THEN BEGIN` на последней строке аргументов после переноса `IF NOT _SalesHeader.GET(...)` в пункте 10):
   ```cal
   // Вход (пункт 11):
   IF CREATEDATETIME(_TelemarkSelectionHeader."Starting Date", _TelemarkSelectionHeader."Starting Time") < CURRENTDATETIME()
   THEN BEGIN

   // БЫЛО ошибочно:
   IF CREATEDATETIME(
      _TelemarkSelectionHeader."Starting Date",
      _TelemarkSelectionHeader."Starting Time") < CURRENTDATETIME() THEN BEGIN
   ```
   **Причина в коде (3 связанные ошибки):**
   - `applyBeginPlacement` (`internal/rules/format_rules.go`): видит `IF <однострочное условие>\nTHEN BEGIN`, не проверяет длину объединённой строки и склеивает `THEN BEGIN` в первую строку -> строка превышает 132 символа.
   - `wrapConditionLine` (`internal/rules/line_wrap.go`): при отсутствии `AND`/`OR` и когда `lead + condSlice > maxLen`, возвращает `false`; `wrapSingleLineOnce` падает в `wrapFunctionCallLine`, который переносит `CREATEDATETIME(` и оставляет `) < CURRENTDATETIME() THEN BEGIN` на последней строке.
   - `formatCodeBody` (`internal/rules/format_rules.go`) после `wrapLongLines` вызывает `applySpacing` и `indentCodeBody`, но не гарантирует вынос `THEN [BEGIN]` / `DO [BEGIN]` под `IF` / `WHILE` (что также нарушает идемпотентность на втором прогоне!).

**Что сделать:**
1. **`IF ... THEN;` (`internal/rules/format_rules.go`, `applyBeginPlacement`):**
   - В ветке `IF` / `WHILE` при проверке токена `nextIdx` после `closerIdx` (`THEN`/`DO`):
     - Не переносить `nextIdx` на новую строку, если `closerWord == "THEN" && tokens[nextIdx].Kind == cal.TokSemi`.
     - Проверить случай `IF A.INSERT THEN; NextStmt();`: `;` остаётся с `THEN`, а `NextStmt();` переносится правилом Task 3.4 (разделение по `;`).
2. **Не склеивать `IF ... \n THEN`, если объединённая строка длиннее лимита (`internal/rules/format_rules.go`):**
   - Передать `maxLen`, `baseIndent`, `indentSize` в `applyBeginPlacement`.
   - В ветке однострочного условия (`!isMultilineCond && hasNLBeforeCloser`), прежде чем склеивать `THEN [BEGIN]` / `DO [BEGIN]` в первую строку: вычислить предполагаемую длину объединённой строки от `BEGIN + 2` (включая `BEGIN`, если `nextIdx` — `BEGIN` и он попадёт в ту же строку, плюс хвостовой комментарий на строке `THEN`/`BEGIN`, если есть). Если итоговая длина `> maxLen` — **не склеивать**, оставить `THEN [BEGIN]` / `DO [BEGIN]` на отдельной строке под `IF` / `WHILE`!
3. **Перенос длинного `IF` / `WHILE` с вызовом функции без `AND`/`OR` (`internal/rules/line_wrap.go`, `wrapConditionLine`):**
   - Если `closerText != ""` (`THEN`, `THEN BEGIN`, `DO`, `DO BEGIN`) присутствует на строке `IF`/`WHILE`:
     1. Сначала попробовать разбить по `AND`/`OR` (как сейчас).
     2. Если `AND`/`OR` нет и `lead + condSlice` укладывается в `maxLen` -> вернуть `[]string{lead + condSlice, lead + closerText}` (как сейчас).
     3. Если `AND`/`OR` нет и `lead + condSlice` **превышает** `maxLen` -> попытаться перенести сам `condSlice` (например, через `wrapFunctionCallLine(lead, condContIndent, condSlice, maxLen)` или разрыв по бинарным операторам `+`/`-`), и **всегда** добавить `lead + closerText` отдельной строкой в конец:
        ```cal
        IF NOT _SalesHeader.GET(
           _SalesHeader."Document Type"::Order, TelemarkSelectionLine."No.")
        THEN BEGIN
        ```
     4. Это гарантирует, что `wrapSingleLineOnce` никогда не провалится в `wrapFunctionCallLine` с приклеенным `THEN BEGIN` на конце последней строки!
4. **Проверка отступов и идемпотентности (`internal/rules/format_rules.go`, `indentCodeBody`):**
   - Убедиться, что для перенесённого условия `IF Func(\n   arg1,\n   arg2) < X\nTHEN BEGIN` отступы строк аргументов (`+3` для `IF `, `+6` для `WHILE ` через `frameMultilineCond`) и выравнивание `THEN BEGIN` под `IF` полностью совпадают при первом и втором прогонах `Process(...)`.

**Тесты (`internal/rules/control_flow_format_test.go`, `internal/rules/line_wrap_test.go`):**
- `IF _SalesHeader.FIND('-') THEN;` остаётся в одну строку.
- `IF ChangeLogEntryTmpL.INSERT THEN; // LCG SVD NAV-40167 31.10.2024` -> `IF ChangeLogEntryTmpL.INSERT() THEN; // LCG SVD NAV-40167 31.10.2024` (в одну строку).
- `IF CREATEDATETIME(_TelemarkSelectionHeader."Starting Date", _TelemarkSelectionHeader."Starting Time") < CURRENTDATETIME()\r\nTHEN BEGIN` (при `maxLen=132` и вложенном отступе) сохраняет `THEN BEGIN` на отдельной строке и НЕ портит `IF`.
- `IF NOT _SalesHeader.GET(_SalesHeader."Document Type"::Order, TelemarkSelectionLine."No.") THEN BEGIN` (при превышении лимита) переносит аргументы `GET(` и выносит `THEN BEGIN` на отдельную строку под `IF`; повторный прогон идемпотентен.

---

## Задача 5. Очистка закомментированного кода (`CAL035`), пустых строк у `BEGIN`/`END` и лишних `BEGIN ... END;`

### Часть 5A. Закомментированный код с вложенным `//...` и `//THEN ...` (`CAL035`)

> Историческое описание ошибки и первоначального исправления. Сейчас [CAL035](RULES_EXAMPLES.md#cal035) разбирает фрагменты C/AL парсером. Добавлять стандартный шаблон в конфигурацию больше не требуется.

**Проблема из отчёта:**
```cal
skip // VALIDATE("Task ID", 0);//STR13513
del  // SalesHeaderExt.MODIFY(FALSE);

del  //IF SalesHeaderExt.GET("Document Type", "No.") THEN BEGIN //STR13513
skip // SalesHeaderExt.MODIFY(TRUE); //STR13513 ANTONB 18.05.2020 SalesHeaderExt. переносится в rec
del  //END;

del   //IF (_CustFilter = '')
skip       //THEN SQLBigText.ADDTEXT('  ,@CustomerNo = '''' ')
```

**Причина в коде:**
- В `internal/rules/comments_rules.go` (`removeCommentedCode`) `commentedRE.MatchString(content)` проверяется на полной строке после первого `//`, включая хвостовой вложенный комментарий `//STR13513 ...`. Из-за этого не срабатывают `;\s*$` и `\(.*\)\s*;?$`.
- В `internal/config/config.go` (`DefaultCommentedCodePattern`) и `.prereviewcal.json` ветка `THEN` матчит только одиночное `THEN`, но не `THEN <вызов/оператор>` (`//THEN SQLBigText.ADDTEXT(...)`).

**Что сделать:**
1. В `internal/rules/comments_rules.go` добавить хелпер `stripInnerLineComment(s string) string`:
   - Сканирует `s` слева направо с учётом строковых литералов `'...'` (с `''`) и `"..."` (с `""`).
   - При встрече `//` вне кавычек, если перед `//` **не** стоит `:` (чтобы не обрезать `http://`/`https://`), возвращает `strings.TrimSpace(s[:idx])`.
   - В `removeCommentedCode` проверять `markerRE.MatchString(text)` и `keepPrefix` по исходному `text`/`content` (как сейчас), а `commentedRE` проверять по `codeCandidate := stripInnerLineComment(content)` (если `codeCandidate != ""`).
2. Обновить `DefaultCommentedCodePattern` в `internal/config/config.go` и `"commentedCodePattern"` в `.prereviewcal.json`:
   - Добавить распознавание `^(THEN|ELSE)\s+` перед кодом:
     - вызовом (`[\p{L}_][\p{L}\p{N}_"]*(\.[\p{L}\p{N}_"]+)*\s*\(`),
     - присваиванием (`:=` уже ловится),
     - ключевым словом (`(BEGIN|IF|EXIT|WITH|CASE|FOR|WHILE|REPEAT)\b`).
   - Добавить распознавание `^IF\b` для незавершённых многострочных условий (`^IF\s+(\(|NOT\b|[\p{L}_"][^;]*(=|<>|<|>|\.))`), не затрагивая обычный текст вроде `// if you need to check`.
   - Прогнать все существующие тесты в `internal/rules/comments_rules_test.go` (особенно `TestCommentsCodeLinesRemovedExplanatoryKept`), чтобы убедиться в отсутствии ложных срабатываний на поясняющие комментарии.

### Часть 5B. Удаление пустых строк сразу после `BEGIN` и перед `END;` (`CAL034`)

**Проблема из отчёта (пункт 10 `?`):**
После удаления `{ ... }` внутри `BEGIN ... END;` остаётся висящая пустая строка непосредственно после `BEGIN`:
```cal
TelemarkSelectionLine.Source::UnpostedDoc:
  BEGIN

    IF NOT _SalesHeader.GET(...) THEN BEGIN
```

**Что сделать:**
- В `internal/rules/format_rules.go` (`applyBlankLinesAndSemicolons`, шаг 2):
  - Помимо схлопывания 2+ подряд пустых строк до 1, удалять пустые строки:
    1. **Сразу после строки, оканчивающейся на `BEGIN`** (последний код-токен предыдущей непустой строки — слово `BEGIN`).
    2. **Сразу перед строкой, начинающейся с `END`** (первый код-токен следующей непустой строки — слово `END`).
  - Не трогать защищённые строки (`protected[idx]` — внутри `{...}`) и нетронутые строки в `ModePartial` (`changedLines != nil && !changedLines[idx+1]`).
  - Убедиться, что при удалении `{...}` в `CAL035` на шаге 0a пустая строка, оказавшаяся после `BEGIN`, корректно удаляется на шаге 2 (включая `ModePartial`, если она или удалённый блок были в `changedLines`).

### Часть 5C. Снятие лишних `BEGIN ... END;` вокруг одиночного оператора (пункт 12 + ответы 1a–1d)

**Согласованные требования:**
- Убирать `BEGIN ... END;` вокруг **ровно одного оператора** (как простого `LoadFromLine := 2;`, так и составного `IF ... THEN BEGIN ... END;`, `REPEAT ... UNTIL`, `FOR`/`WHILE`, вложенного `CASE`):
  1. в именованных ветках `CASE` (`WorkMode::"Load Cust 2GIS": BEGIN LoadFromLine := 2; END;`);
  2. в ветке `CASE ... ELSE` (`ELSE BEGIN Processed := FALSE; END;`);
  3. в ветках `IF ... THEN BEGIN <1 stmt> END`, `ELSE BEGIN <1 stmt> END` (и `FOR`/`WHILE ... DO BEGIN <1 stmt> END`).
- Если внутри `BEGIN ... END;` помимо одного оператора есть **комментарии** (в т.ч. маркеры `// LCG ... << / >>`) — `BEGIN ... END;` **тоже убирать**, сохраняя сами комментарии!
- **Обязательная защита синтаксиса C/AL:**
  1. **Dangling `ELSE`:** НЕ снимать `BEGIN ... END`, если:
     - блок стоит после `THEN` (в `IF ... THEN BEGIN ... END ELSE ...`) и единственный внутренний оператор является (или оканчивается на) `IF ... THEN ...` без собственного `ELSE`;
     - блок стоит в ветке `CASE` непосредственно перед `CASE`-веткой `ELSE`, и единственный внутренний оператор является (или оканчивается на) `IF ... THEN ...` без `ELSE`.
  2. **Точка с запятой `;` на границе:**
     - Если сразу после `END` стоит `ELSE` (`IF C THEN BEGIN DoA(); END ELSE DoB();`), при снятии `BEGIN ... END` нужно **удалить завершающую `;`** у внутреннего оператора `DoA()`, чтобы получилось валидное `IF C THEN\r\n  DoA()\r\nELSE\r\n  DoB();`!
     - Если сразу после `END` стоит `;` (а `ELSE` нет), а внутренний оператор перед `END` не имел своей `;` (`BEGIN DoA() END;`), сохранить завершающую `;` у `DoA()`.
     - Если у `END;` есть хвостовой комментарий на той же строке — сохранить его, не потеряв.
  3. **Внешний `BEGIN ... END;` тела процедуры / триггера** никогда не трогать (проверять, что `BEGIN` — именно тело `CASE`-ветки, `CASE`-`ELSE`, `THEN`, `ELSE`, `DO`, а не верхний уровень процедуры/триггера!).
  4. **Многопроходность:** запускать итеративно (например, до 10 проходов), чтобы вложенные `CASE -> BEGIN -> IF -> BEGIN -> <1 stmt> END; END;` корректно разворачивались снизу вверх / сверху вниз за один запуск `Process(...)` (идемпотентно).
  5. **Diff-режим (`ModePartial`):** снимать `BEGIN ... END`, только если и `BEGIN`, и `END` (и все нетривиальные токены внутри) лежат на `changedLines`.

**Куда встроить:**
- Новый хелпер `removeUnnecessaryBeginEnd(body string, changedLines map[int]bool, obj *objectfile.ObjectFile, fileBaseOffset int) (string, []Diagnostic)` в новом файле `internal/rules/begin_end_cleanup.go` (или в `case_cleanup.go`).
- Вызывать в `formatCodeBody` (`internal/rules/format_rules.go`) под `RuleBlankLinesAndSemicols` (или `RuleBeginPlacement`) **после** `removeCommentedCode`, `applyCaseCleanup` и `removeEmptyMarkerPairs` (шаги 0a–0c), но **до** `applyBeginPlacement` и `indentCodeBody`!
  *(Порядок критичен: сначала `CAL035` удаляет `{ ... }` внутри ветки `CASE` из пункта 10, остаётся один оператор `IF ...`, и затем `removeUnnecessaryBeginEnd` сразу снимает ставший лишним `BEGIN ... END;` за один проход!)*

**Обновление существующих тестов и golden-кейсов:**
Так как ранее однооператорные `BEGIN ... END;` в `CASE` и `IF` сохранялись, нужно аккуратно проверить и обновить (или дополнить вторым оператором там, где тест проверяет именно форматирование многооператорного `BEGIN ... END;`) затронутые тесты:
- `internal/rules/control_flow_format_test.go` (`TestFormatSingleLineIfThenElse`, `TestFormatMultilineIfAndWhile`, `TestFormatElseIfAndEndElseIf`, `TestFormatCaseArmsAndElse`, `TestControlFlowFormattingEndToEnd`);
- `internal/rules/case_cleanup_test.go` (`TestCaseCleanupEndToEnd`);
- `testdata/cases/case_empty_cleanup/expected/c50035 - Case Cleanup.txt`;
- `testdata/cases/cal030_034_formatting/` и `testdata/cases/all_rules_*` — проверить `go test ./...` и осознанно обновить expected-файлы, где однооператорный `BEGIN ... END;` теперь должен исчезать.

**Новые тесты:**
- Все 7 закомментированных строк из пункта 4 отчёта (`VALIDATE("Task ID", 0);//STR13513`, `SalesHeaderExt.MODIFY(TRUE); //STR13513 ...`, `//THEN SQLBigText.ADDTEXT(...)` удаляются; обычные пояснения и `// - ...` остаются).
- Полный пример `CASE` из пункта 10 (удаление `{...}`, отсутствие пустой строки `?`, снятие `BEGIN ... END;` ветки `CASE`, корректный перенос `IF NOT _SalesHeader.GET(...)`).
- Пример `CASE WorkMode OF WorkMode::"Load Cust 2GIS": BEGIN LoadFromLine := 2; END;` из пункта 12 -> без `BEGIN ... END;`.
- `CASE ... ELSE BEGIN Processed := FALSE; END;` -> без `BEGIN ... END;`.
- `IF Cond THEN BEGIN DoA(); END ELSE DoB();` -> `IF Cond THEN\r\n  DoA()\r\nELSE\r\n  DoB();` (без `;` перед `ELSE`!).
- Dangling `ELSE`: `IF A THEN BEGIN IF B THEN DoB(); END ELSE DoElse();` -> `BEGIN ... END` **сохраняется**!
- `BEGIN` с комментариями/маркерами `// LCG ...` вокруг одного оператора -> `BEGIN ... END;` снимается, комментарии сохраняются.

---

## Задача 6. Точные номера строк в диагностиках `[CAL030]` (и `case_cleanup`)

**Проблема из отчёта:**
```
Citi_Sales/TEST/c133014 - Test - Session Telemetry.txt: line 433: [CAL030] (warn) line exceeds 132-character limit (146 chars) and could not be wrapped automatically
```
Ни в старой, ни в новой версии файла на строке 433 не было длинной строки.

**Причина в коде:**
1. В `internal/rules/format_rules.go` (`formatCodeBody`) вызов `checkOverlongLines(cur, ...)` передаёт `byteOff` (вычисленный по **уже изменённой** строке `cur` после шагов 0a..6) в `obj.LineOfOffset(fileBaseOffset + byteOff)`, который считает `\n` по **исходному `obj.Raw` до Pass 8**!
2. Кроме того, `formatCodeSection` накапливает правки всех процедур и применяет их одним `ApplyEdits` в конце Pass 8, а затем Pass 9 (`runEmptyTriggerRule`) может удалить пустые триггеры выше по файлу.
3. Аналогичная проблема при `pass > 0` в `internal/rules/case_cleanup.go` (`obj.LineOfOffset(fileBaseOffset + tokens[...].Start)`).

**Что сделать:**
1. **Убрать вызов `checkOverlongLines` из `formatCodeBody`** (`internal/rules/format_rules.go`).
2. **Добавить финальный read-only проход в `internal/rules/engine.go`** (после Pass 8 и Pass 9 — т.е. после всех правок, меняющих число строк в файле):
   - Перепарсить итоговый `current` (`objectfile.Parse(current)`).
   - Для каждого триггера (`baseIndent = tr.BaseIndent`) и каждой процедуры в `CODE` (`baseIndent = 4`), с учётом `fscope` (`ModeSkip` пропускать; в `ModePartial` вычислять `us.ChangedBodyLines(body)`), вызвать `checkOverlongLines(body, maxLen, baseIndent, indentSize, changedLines, finalObj, bodyFileOffset)`.
   - Поскольку `finalObj.Raw` — это точный финальный текст, `finalObj.LineOfOffset(bodyFileOffset + byteOff)` (или `finalObj.LineOfOffset(bodyFileOffset) + idx`) даст **точный 1-based номер строки в итоговом файле**!
3. В `internal/rules/case_cleanup.go` заменить `obj.LineOfOffset(fileBaseOffset + tokens[idx].Start)` на `obj.LineOfOffset(fileBaseOffset) + tokens[idx].Line - 1` (чтобы повторные проходы не смешивали байтовый оффсет `cur` с `obj.Raw`).

**Тесты (`internal/rules/line_wrap_test.go`):**
- Файл, в котором **выше** длинной неразбиваемой строки:
  1. `CAL006` добавляет несколько глобальных `TextConst` в `VAR`;
  2. `CAL035` удаляет 10+ строк закомментированного кода;
  3. `CAL030` переносит несколько длинных вызовов.
- Проверить, что `d.Line` в предупреждении `[CAL030]` **точно** указывает на строку в `res.Output` (проверить напрямую: `strings.Split(string(res.Output), "\n")[d.Line-1]` содержит длинную строку и её длина от `BEGIN + 2` совпадает с числом в сообщении!).

---

## Задача 7. Пустые и содержащие только комментарии процедуры и триггеры

**Проблема из отчёта:**
```cal
    BEGIN
      // LCG PO 240117 STR5810
        // LCG PO 050417 STR5999 теперь поле вычисляемое
    END;
```
**Согласованные требования (ответы 2a–2c):**
- **Триггеры** (в `FIELDS`, `PROPERTIES`, `ELEMENTS`, кроме `OnLookup` и `Codeunit.OnRun`):
  - полностью пустые (нет кода, нет переменных, нет комментариев) — **удаляются целиком** (как уже делает `runEmptyTriggerRule`);
  - содержащие **только комментарии** (нет исполняемого кода) — **остаются**, но выдаётся `warning`!
- **Глобальные `PROCEDURE`** (не `LOCAL`):
  - если тело **пустое или содержит только комментарии** (нет исполняемого кода, в т.ч. после `CAL035`) — **остаются** и выдаётся `warning`.
- **`LOCAL PROCEDURE`**:
  - если тело **пустое или содержит только комментарии** (нет исполняемого кода, в т.ч. после `CAL035`):
    - проверяем наличие ссылок/вызовов имени этой процедуры по **всему объекту** (все встроенные триггеры, тела всех остальных процедур в `CODE`, `obj.ExternalRefs`, а также имена `EVENT` и атрибуты);
    - если **вызовов нет** (и в diff-режиме `us.Mode == diffscope.ModeFull`) — **удаляем `LOCAL PROCEDURE` целиком** (включая её атрибуты, заголовок, локальный `VAR`, тело `BEGIN ... END;` и одну сопутствующую пустую строку-разделитель);
    - если **вызовы есть** — **не удаляем** (чтобы не сломать компиляцию), выдаём `warning`!
  - запускать удаление локальных процедур итеративно (если удаление `LocalA` освободило единственное упоминание пустой `LocalB`, удалить и `LocalB`).
- **Обязательные исключения (не удалять и не предупреждать):**
  - издатели событий: `proc.IsEventPublisher()` (`[Integration]`, `[Business]`, `[IntegrationEvent]`, `[BusinessEvent]`);
  - подписчики, тесты и хендлеры: `proc.IsEventSubscriber()` (`[EventSubscriber]`), `[Test]`, а также любой атрибут, оканчивающийся на `Handler` (`[MessageHandler]`, `[ConfirmHandler]`, `[ModalPageHandler]`, `[PageHandler]`, `[ReportHandler]`, `[RequestPageHandler]`, `[StrMenuHandler]`, `[HyperlinkHandler]`, `[SendNotificationHandler]`, `[RecallNotificationHandler]`, `[FilterPageHandler]`);
  - `proc.IsEvent` (`EVENT ...`);
  - триггеры `OnLookup` и `OnRun` в Codeunit.

**Что сделать:**
1. В `internal/cal/parser.go` добавить хелпер `proc.HasHandlerOrTestAttribute() bool` (проверяет `Test` или суффикс `Handler`, case-insensitive).
2. В `internal/rules/vars_rules.go` расширить Pass 9 (`runEmptyTriggerRule` -> например, `runEmptyTriggersAndProcsRule` или отдельный вызов `runEmptyProcsRule` сразу после `runEmptyTriggerRule` в `engine.go`):
   - Хелпер `bodyCodeState(body string) (hasCode bool, hasComments bool)`: лексит тело между внешними `BEGIN` и `END;` (игнорируя внешние `BEGIN`, `END`, `;`, пробелы/переводы строк); если встретился любой код-токен -> `hasCode = true`; если комментарий -> `hasComments = true`.
   - Для триггеров (`FIELDS`/`PROPERTIES`/`ELEMENTS`, `ModeFull`, не `OnLookup`, не `Codeunit.OnRun`):
     - `!hasCode && !hasComments` (и нет локальных VAR) -> удалять (как сейчас);
     - `!hasCode && hasComments` -> выдавать `Diagnostic{Rule: config.RuleUnusedLocalVar, Severity: SeverityWarning, Fixed: false, Message: "trigger '...' contains only comments and no executable code"}`.
   - Для процедур в `CODE` (`ModeFull`, не `IsEvent`, не `IsEventPublisher()`, не `IsEventSubscriber()`, не `HasHandlerOrTestAttribute()`):
     - Если `!hasCode`:
       - не `IsLocal` -> выдавать `warning` (`"global procedure '...' contains no executable code"` / `"...contains only comments"`).
       - `IsLocal` -> проверить, есть ли ссылки на `strings.ToLower(proc.Name)` в:
         - телах всех остальных процедур (`collectAllIdentRefs` — включая квалифицированные `Rec.LocalProc()` и неквалифицированные `LocalProc()`, на случай вызова через `Rec.` внутри Table/Page);
         - всех встроенных триггерах;
         - `obj.ExternalRefs`.
         Если ссылок нет -> удалить диапазон `[proc.StartOffset, procEndWithBlankLine)` и выдать `SeverityInfo, Fixed: true`; иначе -> оставить и выдать `SeverityWarning, Fixed: false` (`"local procedure '...' contains no executable code but is still referenced"`).
   - Убедиться, что при выключенном `CAL001` проход не запускается (как сейчас для `runEmptyTriggerRule`).
   - Внимание к `engine.go`: если удалена `LOCAL PROCEDURE`, в которой использовалась глобальная переменная — в текущем пайплайне `CAL002` уже отработал раньше (это допустимо, либо можно задокументировать; главное проверить идемпотентность на втором прогоне — если после удаления локальной процедуры освободилась глобальная, второй прогон `CAL002` её удалит! Чтобы первый же прогон был **идемпотентным**, при удалении хотя бы одной `LOCAL PROCEDURE` в Pass 9 можно повторно запустить `CAL002`, если `CAL002` включён!).

**Тесты (новый `internal/rules/empty_proc_test.go` или расширение `internal/rules/empty_trigger_test.go`):**
- Триггер с только комментариями (`OnRename=BEGIN // LCG PO ... END;`) -> остаётся + `warning`.
- Глобальная `PROCEDURE` с только комментариями или пустая -> остаётся + `warning`.
- Неиспользуемая `LOCAL PROCEDURE` с только комментариями -> удаляется целиком (вместе с локальным `VAR` и лишней пустой строкой).
- Неиспользуемая полностью пустая `LOCAL PROCEDURE` (в т.ч. опустевшая после удаления закомментированного кода `CAL035`) -> удаляется за один проход (идемпотентно!).
- Используемая `LOCAL PROCEDURE` с только комментариями -> НЕ удаляется + `warning`.
- `[Integration] LOCAL PROCEDURE`, `[Business] LOCAL PROCEDURE`, `[EventSubscriber] LOCAL PROCEDURE`, `[Test] PROCEDURE`, `[MessageHandler] PROCEDURE`, `OnLookup`, `Codeunit.OnRun` -> НЕ удаляются и НЕ выдают warning.
- Diff-режим (`ModeSkip` / `ModePartial`) -> нетронутые процедуры и триггеры не удаляются и не выдают warning.

---

## Рекомендуемый порядок выполнения задач

1. **Задача 1** (типобезопасный `CAL033`/`CAL020`) — изолирована, не затрагивает форматирование строк.
2. **Задача 2** (отсчёт длины от `BEGIN + 2`) — база для всех правил переноса.
3. **Задача 3** (разрыв присваивания по `:=`) — опирается на Задачу 2.
4. **Задача 4** (`IF ... THEN;` и многострочный `IF`/`WHILE`) — опирается на Задачу 2.
5. **Задача 5** (`CAL035`, пустые строки у `BEGIN`/`END`, снятие лишних `BEGIN ... END;`) — меняет структуру блоков и часть старых тестов.
6. **Задача 6** (финальный проход `checkOverlongLines` и точные номера строк) — после стабилизации всех правок строк.
7. **Задача 7** (пустые / comment-only процедуры и триггеры) — финальная очистка + проверка каскадного `CAL002` для идемпотентности.
8. **Финальная проверка:** обновить `RULES_EXAMPLES.md`, прогнать `go vet ./...` и `go test -count=1 ./...`.
