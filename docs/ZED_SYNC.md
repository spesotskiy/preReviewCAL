# Список синхронизации для Zed (`editors/zed` и `editors/tree-sitter-cal`)

Этот файл ведётся, пока разработка и ручное тестирование сосредоточены на **VS Code** и общем LSP-сервере (`internal/lsp`). См. правила процесса в [`AGENTS.md`](../AGENTS.md).

Цель списка — не потерять правки, которые позже нужно перенести в `editors/zed/` и `editors/tree-sitter-cal/` или проверить вживую в Zed одним-двумя заходами.

## Как пополнять список

Когда PR или исправление меняет поведение редактора, добавьте одну строку в подходящий раздел ниже по шаблону:

`- [ ] (<дата или PR/коммит>) Краткое описание изменения — что перенести или проверить в Zed.`

Не нужно записывать чисто внутренние правки CLI/рефакторинги, не влияющие на редактор.

---

## 1. Подсветка и грамматика (`editors/tree-sitter-cal`, `editors/zed/languages/cal/`)

- [ ] (`t3/version-list-text-parsing`) Вынести `Version List=...;` в отдельное текстовое правило (до финальной `;` в конце строки), чтобы скобки `[{...}]`, непарные `{`/`}` и `;` внутри значения не подсвечивались как скобки/код (см. `property-version-list` в `editors/vscode/syntaxes/cal.tmLanguage.json`).
- [ ] (`t3/procedure-autocomplete-plan`) Расширить подсветку атрибутов процедур (`*Handler`, `HandlerFunctions`, `TransactionModel`, `TestPermissions`, `ServiceEnabled`, `External`) по аналогии с правилом `attribute` в `editors/vscode/syntaxes/cal.tmLanguage.json`.

---

## 2. Клиент, настройки, сборка и документация (`editors/zed/`)

- [ ] (`t3/navsync-workspace-selector`) Для NAV Sync дать явно выбрать папку, показать её имя в заголовке и запомнить URI в рабочей области. Проверить изоляцию базовых веток и команд при переключении DEV и TEST.

- [ ] (`t3/test-worktree-conflict-simulation`) Добавить аналог кнопки NAV Sync «Проверить изменения» (`prereviewcal/navSyncCheck` с `workspaceUri` и выбором базы). Проверить диагностики закрытых объектов, очистку при повторном запуске и изоляцию папок. Описать команду в README.
- [ ] (`t3/separate-personal-config`) Проверить приоритет каждого поля `lsp` из личного файла над `initializationOptions` и проектом. При удалении поля должно восстанавливаться наследование. Описать все пять значений шаблона.
- [ ] (`t3/separate-personal-config`) Проверить возможность создания `.prereviewcal.local.json` из встроенного шаблона по аналогии с кнопкой в NAV Sync. Показывать действие только при отсутствии файла, существующий файл не перезаписывать.
- [ ] (`t3/separate-personal-config`) Проверить уведомления об изменении `.prereviewcal.local.json` и обновление настроек LSP и подключения NAV. В README перенести пример `finsql` и `navSync.databaseAlias` в личный файл и указать правило для `.gitignore`.
- [ ] (`e827018`, PR #87) Синхронизировать версию в `editors/zed/extension.toml` и `editors/zed/README.md` (сейчас `0.2.2` против `0.3.0` в VS Code) и перепроверить актуальность `editors/zed/README.md` относительно `editors/vscode/README.md`.
- [ ] (`a656177`, PR #87) Проверить запуск `prereviewcal.exe` из `PATH` на Windows при устаревшем окружении (в VS Code добавлен `editors/vscode/src/windowsServer.ts`); при необходимости уточнить поведение `editors/zed/src/lib.rs` или инструкцию в `editors/zed/README.md`.
- [ ] Отразить в `editors/zed/README.md` описание on-type форматирования (`textDocument/onTypeFormatting`, `lsp.formatOnType`) и проверить настройку `format_on_type` в Zed.
- [ ] (`t3/e0991e97`) В VS Code добавлен клиентский Status Bar статуса объекта в БД NAV (`editors/vscode/src/navStatusBar.ts`), уведомления `prereviewcal/navObjectStatus` / `prereviewcal/navFocus` и команды `prereviewcal.refreshNavStatus` / `prereviewcal.compileInNav`; CodeLens над `OBJECT ...` и LSP-команды (`prereviewcal.nav.refreshStatus`, `prereviewcal.finsql.compile`) идут через общий сервер `internal/lsp/` и при синхронизации Zed стоит проверить их работу.
- [ ] (`docs/precompiler-positioning`) Отразить в `editors/zed/extension.toml` и `editors/zed/README.md` обновлённое позиционирование проекта («C/AL pre-compiler, linter, formatter & LSP for Dynamics NAV 2017») и блок про быстрый пред-компилятор (`CAL072`, `CAL080`–`CAL084`) по аналогии с `editors/vscode/package.json` и `editors/vscode/README.md`.
- [ ] (`t3/nav-db-diff-export`) В VS Code добавлены действия «Diff with NAV DB» (`prereviewcal.diffWithNav`, запрос `prereviewcal/navExportObject` + виртуальный провайдер схемы `prereviewcal-navdb`) и «Export from NAV to repo» (`prereviewcal.exportFromNav`, LSP-команда `prereviewcal.nav.exportToFile`); при синхронизации Zed проверить/поддержать вызов этих же LSP-методов.
- [ ] (`t3/group-formatting-diagnostics-per-file`) В VS Code добавлена настройка `prereviewcal.formatGroupThreshold` (по умолчанию `5`, `0` отключает группировку), которая передаётся в `initializationOptions` только при явном задании в VS Code, иначе сервер использует `lsp.formatGroupThreshold` из `.prereviewcal.json`; отразить настройку и обновлённую таблицу настроек в `editors/zed/README.md` при синхронизации.
- [ ] (`t3/on-type-var-cursor`) В VS Code добавлен middleware `provideOnTypeFormattingEdits` (`editors/vscode/src/onTypeCursor.ts`), который после авто-вставки `VAR` по `Enter` на строке `BEGIN` переносит курсор из строки `BEGIN` в пустую строку объявлений под `VAR` (чистый LSP `onTypeFormatting` не умеет сдвигать курсор выше изменённой строки); при проверке в Zed учесть это поведение редактора.
- [ ] (`t3/navsync-v2`) В VS Code добавлена панель SCM «NAV Sync» (`prereviewcal.navSync`, `editors/vscode/src/navSync.ts`, `navSyncView.ts`, `navSyncBase.ts`) и команды `prereviewcal.navSync.*` (`importBranch`, `restoreBase`, `exportModified`, `exportById`, `compileExisting`, `selectBase`, `refresh`, `diff`, `copyFilter`) поверх упрощённых stateless LSP-методов `prereviewcal/navSyncStatus`, `navSyncBaseRefs`, `navSyncSummary`, `navSyncList`, `navSyncRun`, `navSyncDiff`; при синхронизации Zed решить, какие действия вынести в клиент и проверить вызовы LSP.

---

## 3. Проверить вживую в Zed (изменения в `internal/lsp/`)

Эти возможности реализованы в общем LSP-сервере и должны работать в Zed без изменений клиента, но требуют живой проверки после выхода из заморозки Zed:

- [ ] (26.12.2026) Проверить, что при включённом CAL034 ввод новой процедуры на пустой строке между двумя другими и форматирование документа оставляют по одной пустой строке с обеих сторон. Атрибуты должны остаться рядом с заголовком.
- [ ] (`t3/fix-trailing-comma-call-args`) Проверить CAL081 при вводе запятой в `Proc(A,)` для процедуры с двумя параметрами. Подчёркивается запятая, сообщение указывает номер и имя пропущенного параметра. После ввода корректного аргумента ошибка исчезает.
- [ ] (`28444b9`, PR #90) Проверить `format_on_save` и `code_actions_on_format` (`source.fixAll.prereviewcal`) в Zed с областью форматирования «процедуры и триггеры, изменённые с последнего сохранения».
- [ ] (`f9cb3c0`, PR #92) Проверить сохранение файла в Zed сразу после открытия, пока `prereviewcal lsp` ещё инициализируется (в VS Code для этого добавлен `editors/vscode/src/startupSave.ts`).
- [ ] (`f0f23df`, PR #93) Проверить отображение подсказок первичного ключа `Record.GET` (hover, signature help, inlay hints) в интерфейсе Zed.
- [ ] (`0088230`, волна 2 `t3/signature-help-edge-cases`) Проверить вживую в Zed общий `textDocument/signatureHelp` для собственных и внешних процедур, вызовов через `Rec`/`WITH`, системных методов (`CODEUNIT.RUN`, `PAGE.RUN`, `DIALOG.OPEN`) и встроенных функций/методов `Record`: подсказка только внутри скобок вызова, активный параметр после `,` и во вложенных вызовах, `Record.GET` без изменений.
- [ ] (`t3/scope-reference-search-workspace-folder`) Проверить изоляцию multi-root `workspaceFolders`, границу `.prereviewcal.json` / `symbolsDir` и пропуск скрытых каталогов (`.cline`, `.git`, `.prereviewcal`) при открытии нескольких папок в Zed.
- [ ] (`t3/cal063-recordid-get`) Проверить, что на одноаргументном `Record.GET(RecordID)` в Zed не показывается ложная inlay-подсказка первого поля первичного ключа.
- [ ] (`t3/on-type-formatting-engine`) Проверить `textDocument/onTypeFormatting` (`CAL033`/`CAL012` по `" "`, `"("`, `")"`, `"."`, `","`, `":"` и `CAL032`/`CAL030`/`;;` по `";"` и `"\n"`) и отключение через `lsp.formatOnType: false` в Zed.
- [ ] (`t3/partial-wrapper-reindent`) Проверить автоотступ первого токена новой строки с колонки 0 в `textDocument/onTypeFormatting` (`if `, `cust.`) и сдвиг обёрнутого блока под новым `IF`/`BEGIN` в `ModePartial` при форматировании/сохранении в Zed.
- [ ] (`t3/on-type-followup`) Проверить в Zed: отсутствие дублирующей keyword-подсказки при точном совпадении (`then` + `Enter`) с включённым `formatOnType`, апперкейс zero-arg методов `Record`/`RecordRef` без скобок (`findfirst`, `isempty`, `recordid`) и работу `onTypeFormatting` внутри встроенного триггера с незакрытым `BEGIN`.
- [ ] (`t3/insert-var-on-enter`) Проверить в Zed вставку секции `VAR` по `Enter` между заголовком процедуры и `BEGIN` (`onTypeFormatting`, `ch: "\n"`) — и с курсора на пустой строке под заголовком, и с начала строки `BEGIN`; отступы по `CAL030` и отключение через `lsp.formatOnType: false`.
- [ ] (`t3/indent-floor-balanced-format`) Проверить в Zed форматирование документа при разбалансированном `BEGIN`/`END` (тело с лишним/недостающим `END` не корёжится, `END` не вылетает за пределы функции) и жёсткий пол отступа `>= BEGIN + 2` при `format`/`onTypeFormatting`.
- [ ] (`t3/cal013-temp-quick-fix`) Проверить ручной Quick Fix CAL013 «Добавить модификатор TEMPORARY» (Ctrl+.) для не-TEMPORARY записей с Temp/Tmp и убедиться, что Fix All его не применяет.
- [ ] (`t3/lsp-property-object-references`) Проверить в Zed hover и `Go to Definition` (`F12`) для ссылок на объекты в метаданных: `TableNo`/`SourceTable`/`DataItemTable`, многострочный `Permissions=TableData ...` (включая строки продолжения), `LookupPageID`/`CardPageID`/`DrillDownPageID`/`PagePartID` и `RunObject`.
- [ ] (`t3/nav-demo-vscode-background-build`) Проверить отображение диагностик `finsql` в Zed при ошибках компиляции и импорта NAV 2017 (`[<code>] ... -- Object: ...`, fallback на `LogText` без ссылок на удалённый временный `compile.log`).
- [ ] (`t3/document-precompiler-rules`) Проверить вживую в Zed новые диагностики пред-компилятора из `internal/lsp/`: `CAL083` (целостность объявлений) в Tier-1; `CAL072`, `CAL080`–`CAL082`, `CAL084` в Tier-2 (после debounce/сохранения, с рабочей областью и `--symbols-dir`, без ложных срабатываний на неполной рабочей области); убедиться, что `CAL085` в LSP отключён (без дублей с `SYNTAX` редактора) и работает только в CLI (`check`/`gitlab-review`).
- [ ] (`t3/var-section-completion`) Проверить вживую в Zed умное автодополнение в секциях `VAR` (до `BEGIN`): ввод типа (`rec` → `Record` / `RecordRef`), каскадный выбор объекта (`37` / `Sal`) с автогенерацией имени и `@ID`, ввод после `:` и подсказку `TEMPORARY` при вводе `T` между `:` и `Record` (с автодобавлением префикса `Temp` к имени переменной через `additionalTextEdits`). Обратить внимание на поддержку команды `editor.action.triggerSuggest` в `CompletionItem.command` (в Zed может потребоваться ручной вызов completion после выбора `Record`).
- [ ] (`t3/group-formatting-diagnostics-per-file`) Проверить вживую в Zed группировку форматных диагностик `CAL030`–`CAL034` в окне Problems при пороге по умолчанию `5`: одна строка на правило на файл с раскрывающимся списком мест (`relatedInformation`) и двумя Quick Fix — на изменённые процедуры (diff) и на весь файл.
- [ ] (`t3/procedure-parameter-completion`) Проверить вживую в Zed умное автодополнение параметров процедур (`PROCEDURE` / `LOCAL PROCEDURE` / `EVENT`) и возвращаемого значения после `)`: триггер `;` внутри списка параметров (добавление параметра после `;`), модификаторы `VAR` и `TEMPORARY` (включая `additionalTextEdits` для `Temp`-префикса), а также суффиксы `CAL010`/`CAL011` в автогенерируемых именах; убедиться, что `;` вне заголовков процедур не открывает completion.
- [ ] (`t3/v030-performance-architecture-review`) Проверить в Zed форматирование при вводе после смены настроек и обновление статусов NAV для нескольких открытых объектов одной базы при перезагрузке конфигурации.
- [ ] (`t3/fix-finsql-code-actions`) Проверить в Zed, что сводные `CAL030`–`CAL034` привязаны к первому нарушению (а не к строке `OBJECT`), Quick Fix не появляется на диагностике `finsql` без строки (фильтрация по `context.diagnostics`), а сообщения `finsql` начинаются с `Compilation error: ` / `Compilation warning: `.
- [ ] (`t3/nav-ui-cleanup`) CodeLens (`NAV: Compiled | Compile in NAV`) полностью удалён из `internal/lsp/` (оставлен только статус-бар и уведомления `prereviewcal/navObjectStatus`), а в VS Code меню `NAV Object Actions` скрывает `Diff with NAV DB`, когда `syncState === "match"` или `state === "not_in_db"` — учесть при синхронизации Zed (CodeLens больше не реализуется).
- [ ] (`t3/finsql-auto-export-on-compile-save`) При `finsql.compileOnSave` после успешной компиляции сервер выполняет `exportobjects` и, если нормализованный текст из NAV отличается от сохранённого (C/SIDE мог переставить свойства), атомарно перезаписывает файл экспортом; ручная компиляция и внешние результаты файл не трогают. Проверить вживую в Zed: после сохранения файл перечитывается без цикла повторных сохранений, статус NAV сразу `match`, а `fixScope: diff` не принимает перезагруженный текст за правки.
- [ ] (`t3/procedure-autocomplete-plan`) Проверить вживую в Zed автодополнение создания новых процедур и атрибутов на верхнем уровне `CODE` (включая триггер `[` без ложных срабатываний в `Arr[`/`Code[20]`, границу с глобальным `VAR`, приоритет `LOCAL PROCEDURE` после `[EventSubscriber]`/`[*Handler]`, стандартные сигнатуры обработчиков) и автовставку `BEGIN ... END;` по `Enter` после заголовка процедуры с сохранением позиции курсора внутри тела.
- [ ] (`t3/arch-wave0-safety-benchmarks`) Проверить вживую в Zed, что при редактировании `OnAction=BEGIN EXIT; END;` ↔ `BEGIN END;` на странице предупреждение `CAL074` корректно появляется и исчезает при инкрементальном анализе LSP без повторного открытия файла.
- [ ] (`t3/arch-wave2-caches-profile`) Проверить вживую в Zed единый кэш документа LSP (`docCache`) и инкрементальный Tier-2: после редактирования зависимой таблицы межфайловые диагностики (`CAL080`/`CAL060`/`CAL013`) в открытых объектах обновляются без устаревших значений, а hover/navigation/rename/formatting/on-type работают на общем разборе документа.
- [ ] (`t3/arch-wave3-format-dedup`) Проверить вживую в Zed согласованность `textDocument/onTypeFormatting` и форматирования документа после вынесения общего ядра `format_core.go` (отступы `BEGIN`/`END`/`CASE`/`REPEAT`, пробелы `CAL032`, регистр `CAL033`, неполный код при вводе и `ModePartial`).
