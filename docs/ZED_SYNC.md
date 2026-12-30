# Список синхронизации для Zed (`editors/zed` и `editors/tree-sitter-cal`)

Этот файл ведётся, пока разработка и ручное тестирование сосредоточены на **VS Code** и общем LSP-сервере (`internal/lsp`). Правила процесса — в [`AGENTS.md`](../AGENTS.md).

**Живой список.** Пункты ниже не выполнены, даже если соответствующий код уже попал в VS Code или в `internal/lsp`. Отметку `[x]` ставит тот, кто проверил поведение вживую в Zed. Ссылка на коммит или PR означает только происхождение изменения.

## Как пополнять список

Когда PR или исправление меняет поведение редактора, добавьте одну строку в подходящий раздел по шаблону:

`- [ ] (<дата или PR/коммит>) Краткое описание изменения — что перенести или проверить в Zed.`

Не нужно записывать чисто внутренние правки CLI, рефакторинги и тесты без влияния на редактор.

---

## 1. Подсветка и грамматика (`editors/tree-sitter-cal`, `editors/zed/languages/cal/`)

- [ ] (`t3/version-list-text-parsing`) Вынести `Version List=...;` в отдельное текстовое правило до финальной `;`, чтобы `[{...}]`, непарные `{`/`}` и `;` внутри значения не подсвечивались как скобки или код. Эталон — `property-version-list` в `editors/vscode/syntaxes/cal.tmLanguage.json`.
- [ ] (`t3/procedure-autocomplete-plan`) Подсвечивать атрибуты процедур (`*Handler`, `HandlerFunctions`, `TransactionModel`, `TestPermissions`, `ServiceEnabled`, `External`) по аналогии с правилом `attribute` в `cal.tmLanguage.json`.

---

## 2. Клиент, настройки, сборка и документация (`editors/zed/`)

- [ ] (переименование `PreReviewCAL` → `ripSide`) Проект переименован: бинарник теперь `rs` / `rs.exe`, сервер запускается как `rs lsp`, настройки VS Code — `ripside.*`, code action — `source.fixAll.ripside`, конфиги — `.ripside.json` / `.ripside.local.json` / каталог `.ripside/`. В замороженном `editors/zed/` позже синхронизировать: `editors/zed/src/lib.rs` (имя бинарника `rs`/`rs.exe`, имя сервера `ripside`, ключи `lsp.ripside.binary.path` и `lsp.ripside.settings.download_url`); `editors/zed/extension.toml` (секция `[language_servers.ripside]`, repository/grammar URL); `editors/zed/scripts/install-dev.ps1` (маркер и секции); `editors/zed/README.md` (команды `rs`, настройки, конфиги). Также обновить `REPO_URL` в `editors/zed/scripts/validate-queries.mjs` после переименования GitHub-репозитория и проверить вручную запуск сервера в Zed. Минимальная CI-правка в `validate-queries.mjs` (`.ripside.json`, `go run ./cmd/rs zed`) уже внесена без разморозки остального расширения.
- [ ] (`e827018`, PR #87) Синхронизировать версии: `editors/zed/extension.toml` — `0.2.2`, `editors/zed/Cargo.toml` — `0.2.0`, `editors/vscode/package.json` — `0.3.0`. Перепроверить `editors/zed/README.md` относительно `editors/vscode/README.md`.
- [ ] (`a656177`, PR #87) Проверить запуск `rs.exe` из `PATH` на Windows при устаревшем окружении (VS Code: `editors/vscode/src/windowsServer.ts`). При необходимости уточнить `editors/zed/src/lib.rs` или инструкцию в `editors/zed/README.md`.
- [ ] (`t3/separate-personal-config`) Проверить в Zed приоритеты полей `lsp` из `.ripside.local.json` над `initialization_options` и проектом. Удаление поля должно возвращать наследование. Описать пять полей шаблона.
- [ ] (`t3/separate-personal-config`) Создание `.ripside.local.json` из шаблона: в VS Code есть `ripside.navSync.createLocalConfig`, кнопка показывается только при отсутствии файла и не перезаписывает существующий. В Zed кнопки нет, файл создаётся вручную копированием `.ripside.local.example.json`. Проверить, что это действие описано в README и что существующий файл не перезаписывается.
- [ ] (`t3/separate-personal-config`) Проверить в Zed перезагрузку при изменении `.ripside.local.json`: обновление настроек LSP и подключения NAV. В `editors/zed/README.md` перенести пример `finsql` и `navSync.databaseAlias` в личный файл и указать правило для `.gitignore`.
- [ ] (`docs/precompiler-positioning`) Перенести в `editors/zed/extension.toml` и `editors/zed/README.md` позиционирование «C/AL pre-compiler, linter, formatter & LSP for Dynamics NAV 2017» и блок про быстрый пред-компилятор (`CAL072`, `CAL080`–`CAL084`) по аналогии с `editors/vscode/package.json` и `editors/vscode/README.md`.
- [ ] (`t3/on-type-formatting-engine`, `t3/group-formatting-diagnostics-per-file`) В `editors/zed/README.md` описать `textDocument/onTypeFormatting`, `lsp.formatOnType`, `formatGroupThreshold` и обновлённую таблицу настроек. Проверить настройку форматирования при вводе в установленной версии Zed. Настройка `formatGroupThreshold` передаётся в `initializationOptions` только при явном задании (VS Code: `editors/vscode/src/initOptions.ts`).
- [ ] (`t3/on-type-var-cursor`) VS Code переносит курсор после авто-вставки `VAR` по `Enter` на `BEGIN` (`editors/vscode/src/onTypeCursor.ts`). Чистый LSP `onTypeFormatting` не может поднять курсор выше изменённой строки. В Zed учесть это ограничение и решить, нужен ли аналог.
- [ ] (`t3/navsync-element-dependencies`) Проверить ответы `ripside/navSyncCheck` со счётчиками `changed`, `elements`, `dependents` и публикацию и очистку ошибок в закрытых объектах, ссылающихся на изменённые процедуры, поля и события.
- [ ] (`t3/navsync-workspace-selector`) Для NAV Sync дать явно выбрать папку, показать её имя в заголовке и запомнить URI в рабочей области. Проверить изоляцию базовых веток и команд при переключении DEV и TEST.
- [ ] (`t3/review-recent-changes`) В VS Code пересылка событий родительского `.ripside.local.json` (вне открытых папок) в LSP через `workspace/didChangeWatchedFiles` без дублей внутри папок; названия команд NAV Sync приведены к виду `ripSide: NAV Sync: …`; `ripside/navSyncCheck` не обрывает пакетную проверку на пустых/непарсируемых файлах и учитывает `FieldClass`/`Enabled`/`FIELDNO`. Проверить аналогичное поведение в Zed.
- [ ] (`t3/test-worktree-conflict-simulation`) Добавить аналог кнопки NAV Sync «Проверить изменения» (`ripside/navSyncCheck` с `workspaceUri` и выбором базы). Проверить диагностики закрытых объектов, очистку при повторном запуске и изоляцию папок. Описать команду в README.
- [ ] (`t3/navsync-v2`) Панель SCM «NAV Sync» (`editors/vscode/src/navSync*.ts`) и команды `ripside.navSync.*` (`importBranch`, `restoreBase`, `exportModified`, `exportById`, `compileExisting`, `selectBase`, `refresh`, `diff`, `copyFilter`, `createLocalConfig`) работают поверх LSP-методов `ripside/navSyncStatus`, `navSyncBaseRefs`, `navSyncSummary`, `navSyncList`, `navSyncRun`, `navSyncDiff`. В Zed решить, какие действия вынести в клиент, и проверить вызовы LSP. Вариант без UI — CLI `rs nav status|list|diff|import|restore|export|compile`.
- [ ] (`t3/e0991e97`) VS Code показывает статус объекта в БД NAV в строке состояния (`editors/vscode/src/navStatusBar.ts`), уведомления `ripside/navObjectStatus` и `ripside/navFocus`, команды `ripside.refreshNavStatus` и `ripside.compileInNav`. LSP-команды `ripside.nav.refreshStatus` и `ripside.finsql.compile` идут через `internal/lsp/`. CodeLens удалён. В Zed проверить уведомления и команды там, где клиент их поддерживает.
- [ ] (`t3/nav-db-diff-export`) В VS Code есть «Diff with NAV DB» (`ripside.diffWithNav`, запрос `ripside/navExportObject`, виртуальный провайдер `ripside-navdb`) и «Export from NAV to repo» (`ripside.exportFromNav`, LSP-команда `ripside.nav.exportToFile`). Проверить доступность этих методов из Zed. Для сравнения и экспорта через CLI см. [NAV Sync](../README.md#синхронизация-с-nav).
- [ ] (`t3/navsync-dual-header`) В multi-root рабочей области панель NAV Sync показывает две кликабельные строки заголовка: `Folder: <имя> / DB: <база>` (команда `ripside.navSync.selectWorkspace`) и `Branch: <ветка> → Base: <база>` без дубля `DB:` (команда `ripside.navSync.selectBase`). В однопапочном режиме остаётся одна строка заголовка. Проверить в Zed переключение папки и иконки строк (`folder-opened`, `git-branch`) там, где клиент их поддерживает.
- [ ] (`t3/vscode-navsync-context-refresh`) В NAV Sync команды «Restore from Base Branch», «Import Branch Changes», «Export Modified Objects» и «Compile Uncompiled Objects» из контекстного меню работают по выбранному объекту или группе (один объект — без списка выбора, с подтверждением перезаписи при `DB_MODIFIED`); строки показывают число изменённых строк `(N)` по полю `changedLines`; уведомление сервера `ripside/navSyncUpdated` обновляет панель. Проверить в Zed передачу `keys` в `ripside/navSyncList` и обновление дерева после фоновой выгрузки `RowVersion`.
- [ ] (`t3/vscode-test-scenarios-ui`) В VS Code добавлены Webview-вкладка «ripSide: Test Scenarios» (`ripside.testScenarios.open`, кнопка `$(beaker)` в панели NAV Sync) с фасетным облаком тегов, фильтрами по Codeunit ID/тексту/формату/«изменённые в ветке» и многократной сборкой пакета запуска, а также быстрая навигация `ripside.testScenarios.quickPick` поверх LSP-метода `ripside/testScenarios`. Реальный запуск тестов в БД NAV выполняется через LSP-метод `ripside/testRun` (и CLI `rs test-scenarios --run`): прогресс прогона, сводка Passed/Failed/Inconclusive/Not Run/Extra, статусы и время прямо на строках пакета, кликабельный Call Stack, лог NAV Client и кнопка «Повторить упавшие». В Zed проверить вызовы LSP-метода `ripside/testRun` и решить, какие действия вынести в клиент.
- [ ] (`gitlab-mr`) В VS Code добавлена команда `ripside.gitlab.createMr` («ripSide: Create GitLab Merge Request…», кнопка `$(git-pull-request-create)` в панели NAV Sync) поверх LSP-методов `ripside/gitlabMrPreview` и `ripside/gitlabMrCreate` (генерация краткого описания C/AL-изменений с пометками о публичном интерфейсе, заголовок из Jira `feature/<KEY>`, опциональный предпросмотр/редактирование Markdown и публикация через GitLab API). В Zed проверить вызовы LSP или использовать CLI `rs gitlab-mr`, и отразить раздел в `editors/zed/README.md`.

---

## 3. Проверить вживую в Zed (изменения в `internal/lsp/`)

При возобновлении работы над Zed проверьте, как клиент использует возможности общего сервера.

### Форматирование, on-type и сохранение

- [ ] (26.12.2026) При включённом CAL034 ввод новой процедуры на пустой строке между двумя другими и форматирование документа оставляют по одной пустой строке с обеих сторон. Атрибуты остаются рядом с заголовком.
- [ ] (`28444b9`, PR #90) `format_on_save` и `code_actions_on_format` (`source.fixAll.ripside`) с областью «процедуры и триггеры, изменённые с последнего сохранения».
- [ ] (`f9cb3c0`, PR #92) Сохранение сразу после открытия, пока `rs lsp` ещё инициализируется (VS Code: `editors/vscode/src/startupSave.ts`).
- [ ] (`t3/on-type-formatting-engine`) `textDocument/onTypeFormatting` по `" "`, `"("`, `")"`, `"."`, `","`, `":"` (`CAL033`/`CAL012`) и по `";"`, `"\n"` (`CAL032`/`CAL030`/`;;`). Отключение через `lsp.formatOnType: false`.
- [ ] (`t3/partial-wrapper-reindent`) Автоотступ первого токена новой строки с колонки 0 (`if `, `cust.`) и сдвиг обёрнутого блока под новым `IF`/`BEGIN` в `ModePartial` при форматировании и сохранении.
- [ ] (`t3/on-type-followup`) Нет дублирующей keyword-подсказки при точном совпадении (`then` + `Enter`) с включённым `formatOnType`. Апперкейс zero-arg методов `Record`/`RecordRef` без скобок (`findfirst`, `isempty`, `recordid`). `onTypeFormatting` работает внутри встроенного триггера с незакрытым `BEGIN`.
- [ ] (`t3/insert-var-on-enter`) Вставка секции `VAR` по `Enter` между заголовком процедуры и `BEGIN` (`ch: "\n"`) — и с курсора на пустой строке под заголовком, и с начала строки `BEGIN`. Отступы по `CAL030` и отключение через `lsp.formatOnType: false`.
- [ ] (`t3/indent-floor-balanced-format`) Форматирование документа при разбалансированном `BEGIN`/`END`: лишний или недостающий `END` сохраняет структуру тела и не выходит за пределы функции. Минимальный отступ `>= BEGIN + 2` при `format` и `onTypeFormatting`.
- [ ] (`t3/arch-wave3-format-dedup`, `internal/rules/format_core.go`) Согласованность `onTypeFormatting` и форматирования документа после общего ядра: отступы `BEGIN`/`END`/`CASE`/`REPEAT`, пробелы `CAL032`, регистр `CAL033`, неполный код при вводе и `ModePartial`.
- [ ] (`t3/v030-performance-architecture-review`) Форматирование при вводе после смены настроек.

### Диагностики, исправления и группировка

- [ ] (`t3/group-formatting-diagnostics-per-file`) Группировка `CAL030`–`CAL034` в окне Problems при пороге `5`: одна строка на правило на файл, раскрывающийся список мест (`relatedInformation`) и два Quick Fix — на изменённые процедуры (diff) и на весь файл.
- [ ] (`t3/cal013-temp-quick-fix`) Ручной Quick Fix CAL013 «Добавить модификатор TEMPORARY» (Ctrl+.) для не-TEMPORARY записей с префиксом Temp. Fix All его не применяет (`ManualOnly`).
- [ ] (`t3/fix-trailing-comma-call-args`) CAL081 при вводе запятой в `Proc(A,)` для процедуры с двумя параметрами: подчёркивается запятая, сообщение указывает номер и имя пропущенного параметра. После ввода корректного аргумента ошибка исчезает.
- [ ] (`t3/fix-finsql-code-actions`) Сводные `CAL030`–`CAL034` привязаны к первому нарушению, а не к строке `OBJECT`. Quick Fix не появляется на диагностике `finsql` без строки (фильтрация по `context.diagnostics`). Сообщения `finsql` начинаются с `Compilation error: ` или `Compilation warning: `.
- [ ] (`t3/document-precompiler-rules`) Новые диагностики пред-компилятора: `CAL083` в Tier-1; `CAL072`, `CAL080`–`CAL082`, `CAL084` в Tier-2 (после debounce или сохранения, с рабочей областью и `symbolsDir`, без ложных срабатываний на неполной рабочей области). `CAL085` в LSP отключён (`internal/lsp/diagnostics.go`, без дублей с `SYNTAX`) и работает только в CLI (`check`, `gitlab-review`).
- [ ] (`t3/arch-wave0-safety-benchmarks`) Предупреждение `CAL074` при редактировании `OnAction=BEGIN EXIT; END;` ↔ `BEGIN END;` на странице появляется и исчезает при инкрементальном анализе без повторного открытия файла.
- [ ] (`t3/arch-wave2-caches-profile`) Единый кэш документа (`docCache`) и инкрементальный Tier-2: после редактирования зависимой таблицы межфайловые диагностики (`CAL080`, `CAL060`, `CAL013`) в открытых объектах обновляются без устаревших значений. Hover, navigation, rename, formatting и on-type используют общий разбор документа.

### Навигация, подсказки и автодополнение

- [ ] (`f0f23df`, PR #93) Подсказки первичного ключа `Record.GET` (hover, signature help, inlay hints) в интерфейсе Zed.
- [ ] (`t3/cal063-recordid-get`) На одноаргументном `Record.GET(RecordID)` не показывается ложная inlay-подсказка первого поля первичного ключа.
- [ ] (`0088230`, `t3/signature-help-edge-cases`) `textDocument/signatureHelp` для собственных и внешних процедур, вызовов через `Rec` и `WITH`, системных методов (`CODEUNIT.RUN`, `PAGE.RUN`, `DIALOG.OPEN`) и встроенных функций или методов `Record`. Подсказка только внутри скобок вызова, активный параметр после `,` и во вложенных вызовах, `Record.GET` без изменений.
- [ ] (`t3/lsp-property-object-references`) Hover и `Go to Definition` (`F12`) для ссылок на объекты в метаданных: `TableNo`, `SourceTable`, `DataItemTable`, многострочный `Permissions=TableData ...` (включая строки продолжения), `LookupPageID`, `CardPageID`, `DrillDownPageID`, `PagePartID` и `RunObject`.
- [ ] (`t3/scope-reference-search-workspace-folder`) Multi-root `workspaceFolders`: изоляция папок, граница `.ripside.json` и `symbolsDir`, пропуск скрытых каталогов (`.cline`, `.git`, `.ripside`).
- [ ] (`t3/var-section-completion`) Умное автодополнение в секциях `VAR` до `BEGIN`: ввод типа (`rec` → `Record` / `RecordRef`), каскадный выбор объекта (`37` / `Sal`) с автогенерацией имени и `@ID`, ввод после `:` и подсказка `TEMPORARY` при вводе `T` между `:` и `Record` (с префиксом `Temp` через `additionalTextEdits`). Проверить `editor.action.triggerSuggest` в `CompletionItem.command`: в Zed может потребоваться ручной вызов completion после выбора `Record`.
- [ ] (`t3/procedure-parameter-completion`) Автодополнение параметров процедур (`PROCEDURE` / `LOCAL PROCEDURE` / `EVENT`) и возвращаемого значения после `)`: `;` внутри списка параметров, модификаторы `VAR` и `TEMPORARY` (включая `additionalTextEdits` для `Temp`), суффиксы `CAL010`/`CAL011` в автогенерируемых именах. `;` вне заголовков процедур не открывает completion.
- [ ] (`t3/procedure-autocomplete-plan`) Автодополнение новых процедур и атрибутов на верхнем уровне `CODE`: триггер `[` без ложных срабатываний в `Arr[` и `Code[20]`, граница с глобальным `VAR`, приоритет `LOCAL PROCEDURE` после `[EventSubscriber]` или `[*Handler]`, стандартные сигнатуры обработчиков. Автовставка `BEGIN ... END;` по `Enter` после заголовка процедуры с сохранением позиции курсора внутри тела.

### NAV, finsql и файлы

- [ ] (`t3/v030-performance-architecture-review`) Обновление статусов NAV для нескольких открытых объектов одной базы при перезагрузке конфигурации.
- [ ] (`t3/nav-demo-vscode-background-build`) Диагностики `finsql` при ошибках компиляции и импорта NAV 2017 (`[<code>] ... -- Object: ...`, fallback на `LogText` без ссылок на удалённый временный `compile.log`).
- [ ] (`t3/nav-ui-cleanup`) CodeLens (`NAV: Compiled | Compile in NAV`) полностью удалён из `internal/lsp/`, `textDocument/codeLens` не объявлен (`MethodNotFound`). Остался статус-бар и уведомления `ripside/navObjectStatus`. В VS Code меню `NAV Object Actions` скрывает `Diff with NAV DB`, когда `syncState === "match"` или `state === "not_in_db"`. Проверить, что отсутствие CodeLens не мешает компиляции через действие на строке `OBJECT`.
- [ ] (`t3/finsql-auto-export-on-compile-save`) При `finsql.compileOnSave` после успешной компиляции сервер выполняет `exportobjects` и, если нормализованный текст из NAV отличается от сохранённого, атомарно перезаписывает файл экспортом. Ручная компиляция и внешние результаты файл не трогают. Проверить: после сохранения файл перечитывается без цикла повторных сохранений, статус NAV сразу `match`, а `fixScope: diff` не принимает перезагруженный текст за правки.

---

## Ссылки

- Запуск finsql из редактора: [docs/EDITOR_TASKS.md](EDITOR_TASKS.md).
- Ручной чек-лист VS Code и Zed: [docs/EDITOR_MANUAL_CHECKLIST.md](EDITOR_MANUAL_CHECKLIST.md).
