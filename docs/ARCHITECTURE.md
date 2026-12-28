# Архитектура PreReviewCAL

PreReviewCAL анализирует и исправляет текстовые экспорты объектов Microsoft Dynamics NAV 2017 на C/AL. Один исполняемый файл обслуживает CLI, ревью в GitLab, языковой сервер и синхронизацию объектов с базой NAV. Для статического анализа достаточно исходников и схем объектов. Импорт и компиляцию в базе NAV выполняет отдельный процесс `finsql.exe`.

В [Go-модуле](../go.mod) `prereviewcal` (Go 1.24) одна команда и 22 пакета в `internal/`. В таблицах короткое имя Go-пакета означает `internal/<имя>`, кроме явно указанного `cmd/prereviewcal`. Пути в ссылках отсчитываются от этого документа.

## С чего начать ревью

- **Изменение правила.** Найдите идентификатор в [реестре](../internal/config/registry.go), затем проверьте [порядок проходов](../internal/rules/passes.go), [режимы движка](../internal/rules/engine.go) и реализацию правила в `internal/rules/`. Сверьте поведение CLI и LSP. [Каталог правил](../RULES_EXAMPLES.md) содержит примеры входа и ожидаемого результата.
- **Расхождение между CLI и редактором.** Сравните исходный текст, настройки для пути, источник схем и режим движка. CLI собирает `objectfile.WorkspaceIndex` для одного запуска из выбранных файлов и источников схем. LSP получает такой же индекс из снимка рабочей области с учётом несохранённых буферов.
- **Неверная строка в ревью.** Проследите путь от `Diagnostic.SourceLine()` через `report.Builder.AddFile` до `gitlab.DiffMap.Lookup`. Для ошибки в редакторе проверьте байтовый диапазон, преобразование в позицию LSP и версию документа.
- **Расхождение версий объекта NAV.** Сравните ключ объекта (тип и ID), рабочий файл, выбранную ветку и базу данных. [NAV Sync](#синхронизация-объектов-nav) использует разные версии Git для отбора изменений и восстановления объекта.

## 1. Модули и ключевые элементы

Основной путь анализа проходит через `objectfile.Parse` и разбор C/AL в `cal`. Когда правилу нужны типы и ссылки, `semantic.Bind` строит модель по объекту и доступным схемам. У `syntax.Parse` отдельная задача — сохранить весь текст и найти синтаксические ошибки даже в незавершённом объекте. Крупные пакеты в таблице разбиты на несколько строк по задачам.

| Модуль | Важные элементы | Ключевой функционал |
|---|---|---|
| [`cmd/prereviewcal`](../cmd/prereviewcal/main.go) | `main` | Передаёт аргументы и потоки вывода в `cli.Run`, завершает процесс с возвращённым кодом. |
| [`cli`](../internal/cli/cli.go) · команды | `Run`, `runCommand`, `runFullFileMode`, `runGitDiffMode`, `processParallel`, подкоманда `rule-stats` в [rule_stats.go](../internal/cli/rule_stats.go), флаг `--profile` в [profile.go](../internal/cli/profile.go) | Выбирает команду, загружает конфигурацию, применяет флаги, собирает файлы и распределяет обработку по рабочим горутинам. `rule-stats` агрегирует статистику полезности правил по истории JSON-отчётов GitLab MR; `--profile` (команды `check`/`fix`) печатает в `stderr` сводку по проходам из `PipelineProfile` (агрегация — после завершения воркеров, см. раздел 4). |
| [`cli`](../internal/cli/analysis.go) · подготовка анализа | `analyzeGit`, `gitAnalysis.buildReport`, [workspace.go](../internal/cli/workspace.go) → `prepareGitWorkspace`, `prepareDiskWorkspace` | Подготавливает схемы до параллельного запуска правил. В режиме Git связывает версии файлов, решения CAL040 и результаты по индексам входного списка. |
| [`cli`](../internal/cli/fix_write.go) · запись и вывод | `writeFileSafely`, `applyGitFix`, [diff.go](../internal/cli/diff.go) → `UnifiedDiff`, [check_output.go](../internal/cli/check_output.go) → `checkOutput` | Разделяет запись исправлений, вывод патча и сохранение отчёта. Проверяет рабочий файл перед записью в Git-режиме и защищает входные пути от перезаписи отчётом. |
| [`cli`](../internal/cli/gitlab_review.go) · интеграции | `runGitLabReview`, [lsp.go](../internal/cli/lsp.go) → `runLSPCommand`, [finsql.go](../internal/cli/finsql.go) → `runFinsqlCommand`, [zed.go](../internal/cli/zed.go) → `runZedCommand` | Запускает синхронизацию MR, сервер или операции NAV. Команда `zed` формирует ассоциации файлов C/AL, с `--write` обновляет `.zed/settings.json`. |
| [`config`](../internal/config/config.go) | `Default`, `Load`, `Parse`, `Config.ForFile`, `ApplyRuleFilter`, `FileNamingConfig`, [lsp.go](../internal/config/lsp.go), [finsql.go](../internal/config/finsql.go) | Задаёт значения по умолчанию, разбирает [`.prereviewcal.json`](../.prereviewcal.json), определяет расширение и шаблон имени файла, учитывает исключения правил для конкретного пути. |
| [`config`](../internal/config/local.go) · личные настройки | `LoadWithLocal`, `Config.WithLocal`, [navsync.go](../internal/config/navsync.go) | Загружает `.prereviewcal.local.json` из каталога выбранного проекта. Накладывает только `finsql`, `navSync` и `lsp`. При ошибке возвращает исходную конфигурацию и ошибку. |
| [`config`](../internal/config/registry.go) · реестр | `RuleMeta`, `AllRuleMeta`, `LookupRuleMeta`, [rules/registry.go](../internal/rules/registry.go) | Хранит категорию, область анализа, фазу, исправимость, важность и место публикации правила. Пакет `rules` переэкспортирует метаданные. `RuleMeta.Phase` — 0-based индекс первого прохода правила в декларативной таблице `pipelinePasses` ([passes.go](../internal/rules/passes.go)); согласованность проверяет тест `TestPhaseOrderMatchesEngine` в [registry_test.go](../internal/rules/registry_test.go). |
| [`cal`](../internal/cal/) | [lexer.go](../internal/cal/lexer.go) → `Lex`, [parser.go](../internal/cal/parser.go) → `ParseCodeSection`, `ParseTrigger`, `ProcDecl`, `VarDecl`, `builtins.go`, `system_types.go` | Разбирает код процедур и триггеров, объявления и атрибуты. Определяет встроенные функции, методы типов и системные имена C/AL. |
| [`objectfile`](../internal/objectfile/parser.go) · объект NAV | `Parse`, `ObjectFile`, `CodeSection`, `ParseTrigger`, `SplitRawLayoutTail`, `ApplyEdits` | Разбирает заголовок `OBJECT`, секции, поля и встроенные триггеры. Хранит исходный текст и диапазоны правок. Отделяет хвост отчёта с `RDLDATA` и `WORDLAYOUT`. Все ленивые кэши потокобезопасны для конкурентных читателей: `sync.Once` для `CodeSection`/`LineOfOffset`/`SchemaFromObject`/`AllElementIDs`, `sync.RWMutex` с double-checked locking для `ParseTrigger`, `atomic.Pointer` для `CachedSymbols` (см. раздел 4). |
| [`objectfile`](../internal/objectfile/schema_snapshot.go) · схемы | `PrepareWorkspaceIndex`, `SchemaSource`, [symbols_dir.go](../internal/objectfile/symbols_dir.go) → `WorkspaceIndex`, `TableSchema`, [symbols_ext.go](../internal/objectfile/symbols_ext.go) → `ExtractObjectSymbols`, `virtual_tables.go` | Индексирует объекты по типу и ID, извлекает ключи, поля, процедуры и события. Учитывает неоднозначные ID, виртуальные таблицы и приоритет анализируемых текстов над запасными источниками. |
| [`syntax`](../internal/syntax/parser.go) | `Parse`, `Tree`, `SyntaxDiagnostic`, [views.go](../internal/syntax/views.go) → `ObjectFile`, `FastOutline`, `render.go`, `snippet.go` | Строит конкретное синтаксическое дерево (CST) с сохранением исходных байтов, включая комментарии и пробелы. Восстанавливается после ошибок и даёт диагностику для недописанного кода. |
| [`semantic`](../internal/semantic/binder.go) | `Bind`, `BindTree`, `Model`, `ReferenceAt`, `TypeAt`, [symbols.go](../internal/semantic/symbols.go), `resolve.go`, `expr.go`, `uses.go`, `call_match.go` | Связывает объявления и ссылки, определяет области видимости, контекст `WITH`, типы выражений и совместимость аргументов. `Bind` принимает разобранный объект и необязательный индекс. `BindTree` может повторно использовать токены CST. |
| [`rules`](../internal/rules/engine.go) · движок | `ProcessWithOptions`, `ProcessDiffWithOptions`, `processFile`, `processAnalyzeParsed`, `Result`, `Diagnostic`, `Fix`, `TextEdit`, декларативная таблица проходов [passes.go](../internal/rules/passes.go) (`pipelinePasses`, 51 проход; единый исполнитель для `ModeFix`/`ModeAnalyze`) | Запускает последовательные преобразования либо анализ исходного текста. Возвращает байты результата, признак изменения и диагностики. Управление записью остаётся у вызывающего кода. `passes.go` задаёт порядок и метаданные проходов (`Kind`, `Needs`, `PerUnitBody`, инкрементальную политику), профиль `PipelineProfile`/`PassProfile` и индивидуальный `lineMapperWithBody` для `CAL005`. |
| [`rules`](../internal/rules/) · преобразования | [cal040.go](../internal/rules/cal040.go) → `runCAL040Rule`, `cal040_references.go`, `duplicate_name_rule.go`, `with_rule.go`, `vars_rules.go`, `textconst_rule.go`, `naming_rules.go`, `format_rules.go`, `on_type.go`, общее ядро форматирования [format_core.go](../internal/rules/format_core.go) (единая логика `format_rules.go`, `on_type.go`, `line_wrap.go`; прямых `cal.Lex` в `on_type.go` не осталось) | Обрабатывает конфликты ID и имён, раскрывает `WITH`, изменяет переменные, `TextConst` и форматирование. В режиме исправления последующие проходы видят результат предыдущих. |
| [`rules`](../internal/rules/body_cache.go) · кэш тел | `unitBodyCache` (обобщение `recordBodyCache`) | Хранит на время одного запуска токены и локальные области тел единиц (процедур/триггеров), разделяя их между правилами вместо повторных `cal.Lex`; в `ModeFix` инвалидирует только затронутые единицы. |
| [`rules`](../internal/rules/cal080_unresolved.go) · проверки | `cal063_record_get.go`, `cal072_event_contract.go`, `cal080_unresolved.go`, `cal081_call_signature.go`, `cal082_type_mismatch.go`, `cal083_decl_integrity.go`, `cal084_metadata_refs.go`, [cal085_syntax.go](../internal/rules/cal085_syntax.go) | Проверяет ключи `Record.GET`, контракты событий, разрешение имён, вызовы, типы, объявления, ссылки в метаданных и синтаксис. |
| [`rules`](../internal/rules/unit_cache.go) · повторный анализ и координаты | `AnalyzeCache`, `processAnalyzeFileCached`, [linemap.go](../internal/rules/linemap.go), `with_linemap.go`, `CollectFixAllEdits` в `engine.go` | Переиспользует результаты для процедур и триггеров, сопоставляет строки после преобразований с исходником, отбирает непересекающиеся наборы правок для Fix All. Ранги диагностик (`diagGroupRank`), признак `PerUnitBody` и синтетическая конфигурация быстрого пути (`syntheticAnalyzeConfig`, включая пересчёт `CAL074` на странице) выводятся из `pipelinePasses` в `passes.go`, а не дублируются вручную в этом файле. |
| [`linediff`](../internal/linediff/linediff.go) | `Diff`, `Edit` | Строит последовательность совпадений, вставок и удалений по алгоритму Майерса. Используется для сравнения строк, построения патчей и пересчёта позиций. |
| [`diffscope`](../internal/diffscope/diffscope.go) | `Build`, `FileScope`, `UnitScope`, `ProcScope`, `TriggerScope`, `ChangedLineNumbers` | Сравнивает два текста. Для процедуры или триггера выбирает полную обработку, пропуск или обработку изменённых частей с учётом `diff.maxOldFunctionLines`. |
| [`gitdiff`](../internal/gitdiff/gitdiff.go) | `CollectTargets`, `TargetFile`, `ValidateStagedWorktree`, [snapshot.go](../internal/gitdiff/snapshot.go) → `Snapshot`, `batch.go` → `BlobReader`, `symbols.go` | Читает рабочее дерево, индекс Git или диапазон коммитов. Подготавливает пары `Base` / `Current` и источники схем. Для диапазона фиксирует SHA общего предка и конечного коммита. |
| [`uniqueness`](../internal/uniqueness/uniqueness.go) | `BaselineFromGitRef`, `BaselineFromWorktree`, `BuildPlan`, `Plan.ActionFor`, `Conflict` | Сопоставляет входящие объекты с занятыми ID, рассчитывает межфайловые решения CAL040 и сообщает о конфликтах. Текст объекта меняет движок, имя файла меняет CLI. |
| [`report`](../internal/report/report.go) | `Builder.AddFile`, `AddConflict`, `SetSnapshot`, `Finding`, `ComputeFingerprint`, `WriteJSON`, `ParseJSON`, `ToCodeQuality`, статистика MR в [mr_stats.go](../internal/report/mr_stats.go) (`AggregateMRStats`, `FormatMRStatsMarkdown`, `WriteMRStatsJSON`) | Превращает диагностики и конфликты в отчёт, вычисляет идентификаторы замечаний, хранит исходные позиции и SHA. Поддерживает собственный JSON и экспорт GitLab Code Quality. `mr_stats.go` по истории JSON-отчётов одного MR классифицирует исчезновение замечаний с учётом сдвигов строк, переименований файлов и выхода за diff (без автоматического отключения правил) — вход команды `rule-stats`. |
| [`gitlab`](../internal/gitlab/sync.go) | `SyncMR`, [client.go](../internal/gitlab/client.go) → `Client`, `diffmap.go` → `BuildDiffMap`, `pipeline_summary.go` → `ReviewExitCode` | Сверяет отчёт с merge request (MR), привязывает замечания к строкам diff, синхронизирует обсуждения и сводку. Рассчитывает код завершения с учётом политики ревью. |
| [`workspace`](../internal/workspace/store.go) | `Store`, `SetOverlay`, `RemoveOverlay`, [snapshot.go](../internal/workspace/snapshot.go) → `Snapshot.WorkspaceIndex`, `cache.go` → `LoadDirsCached`, `deps.go` → `DependentOpenURIs`, `search.go` | Хранит тексты с диска и версии из открытых буферов. Публикует неизменяемые снимки, строит индекс по требованию, находит символы и зависимые открытые документы. |
| [`lsp`](../internal/lsp/server.go) · протокол | `NewServer`, `Server.Serve`, `initialize`, `dispatch`, [transport.go](../internal/lsp/transport.go), `protocol.go`, `uri.go`, `position.go` | Обслуживает JSON-RPC поверх стандартных потоков, регистрирует обработчики, согласует кодировку позиций и обрабатывает отмену запросов. |
| [`lsp`](../internal/lsp/documents.go) · состояние | `DocumentStore`, `DocumentSnapshot`, `savedText`, [config_loader.go](../internal/lsp/config_loader.go) → `LoadConfigFile`, `config_reload.go`, `workspace_tier2.go`, единый кэш документа [doc_cache.go](../internal/lsp/doc_cache.go) (`docCache` внутри `Server`, без глобальных карт) | Синхронизирует открытие, правку, сохранение и закрытие. Выбирает проект и настройки для пути, реагирует на изменения конфигурации и файлов в рабочей области. `docCache` объединяет слой 1 `parsedDoc` (единственный `objectfile.Parse` в рабочем коде `internal/lsp/`), слой 2 `semCache` и раздельные Tier-1 `incDocEntry` и Tier-2 `tier2DocEntry` с инвалидацией по `wsSnap`/`SchemaVersion`. |
| [`lsp`](../internal/lsp/diagnostics.go) · диагностика | `analyzeSnapshot`, `EffectiveConfig`, [scheduler.go](../internal/lsp/scheduler.go) → `runTier1`, `commitTier1`, [workspace_tier2.go](../internal/lsp/workspace_tier2.go) → `WorkspaceOnlyConfig`, `runTier2`, `incremental_cache.go` | Планирует локальные и межфайловые проверки, отменяет устаревшие задачи, объединяет результаты с синтаксической диагностикой и сообщениями компилятора. |
| [`lsp`](../internal/lsp/codeaction.go) · правки | `handleCodeAction`, `fixAllDiffDiagnostics`, [formatting.go](../internal/lsp/formatting.go) → `computeFormatting`, `format_group.go`, `on_type_formatting.go`, `cside_assign_ids.go`, `cside_declare_extract.go` | Готовит Quick Fix, Fix All, форматирование файла, выделения и при вводе. Предлагает назначение ID, объявление переменной и вынос строки в `TextConst`. |
| [`lsp`](../internal/lsp/semantic_ctx.go) · запросы по коду | `semanticForURI`, `navigation.go`, `rename.go`, `hover.go`, `completion.go`, `signature_help.go`, `record_get.go`, `inlay_hints.go`, `semantic_tokens.go`, `symbols.go`, `workspace_symbols.go` | Кэширует семантический контекст документа. Реализует переходы и поиск ссылок, переименование, подсказки, подсветку и поиск символов. Описание ключа `Record.GET` используется в нескольких видах подсказок. |
| [`lsp`](../internal/lsp/finsql.go) · NAV | `FinsqlController`, `CompileURI`, `OnDidSave`, `exportAfterSave`, `LoadResultFile`, [nav_status.go](../internal/lsp/nav_status.go) → `NavStatusController`, `ExportObjectForURI` | Координирует компиляцию, публикацию ошибок, проверку состояния объекта в БД и экспорт. При автоматическом экспорте проверяет, не изменились ли документ и файл после сохранения. |
| [`finsql`](../internal/finsql/runner.go) | `Runner.ImportFile`, `CompileFile`, `ExportObject`, `ExportObjects`, [commands.go](../internal/finsql/commands.go) → `BuildCommandLine`, `properties.go`, `logparse.go` → `BindDiagnostics`, `result.go` → `WriteResult` | Подготавливает временный импорт, запускает NAV с тайм-аутом, разбирает журнал и записывает результат. `CompileFile` сначала импортирует объект в БД. При экспорте очищает служебные свойства. |
| [`finsql`](../internal/finsql/dbstatus.go) · состояние БД | `QueryObjectStatuses`, `NormalizedObjectHash`, [dbstatus_windows.go](../internal/finsql/dbstatus_windows.go) | Читает признаки компиляции, блокировки и версию строки объекта. Нормализует текст перед сравнением содержимого репозитория и экспорта. |
| [`navsync`](../internal/navsync/service.go) | `New`, `ListBaseRefs`, `Status`, `Summary`, `List`, `DiffObject`, [`Run`](../internal/navsync/run.go), [files.go](../internal/navsync/files.go) | Сопоставляет объекты Git и базы по типу и ID, проверяет пути, выполняет операции и возвращает результат по каждому объекту. Общий сервис для [CLI](../internal/cli/nav.go) и [LSP](../internal/lsp/nav_sync.go). |
| [`navlock`](../internal/navlock/lock.go) | `Profile`, `DatabaseID`, `Acquire` | Координирует процессы PreReviewCAL, работающие с одной базой или рабочей копией. |
| [`codec`](../internal/codec/codec.go) | `NormalizeEncoding`, `Encode`, `Decode`, `Unrepresentable`, `tables.go` | Преобразует UTF-8, CP866 и CP1251 на границе с NAV. Возвращает позиции символов, которые нельзя представить в целевой кодировке. |
| [`textpos`](../internal/textpos/lineindex.go) | `LineIndex`, `Line1Based`, `OffsetToBytePos`, `OffsetToRunePos`, `OffsetToUTF16Pos`, `UTF16PosToOffset` | Преобразует смещения в байтах в номера строк и столбцы, измеренные в байтах, символах Unicode или единицах UTF-16. |
| [`i18n`](../internal/i18n/i18n.go) | `Entry`, `Format`, `Message`, `ProblemMessage`, `catalog_*.go` | Хранит шаблоны `rus` / `enu`. Различает описание проблемы до исправления и сообщение о выполненной правке. |
| [`version`](../internal/version/version.go) | `Version`, `Commit`, `Date`, `Info`, `String` | Предоставляет сведения о сборке для CLI и версию сервера для LSP. |
| [`editors/vscode`](../editors/vscode/) · TypeScript | [src/extension.ts](../editors/vscode/src/extension.ts) → `activate`, `registerServer`, `serverOptions.ts`, `initOptions.ts`, `documents.ts`, `startupSave.ts`, `navStatusBar.ts`, `navDbContentProvider.ts`, [navSync.ts](../editors/vscode/src/navSync.ts), `navSyncView.ts`, `navSyncBase.ts`, `syntaxes/cal.tmLanguage.json` | Запускает языковой клиент, отслеживает файлы, передаёт настройки. Показывает статус NAV, сравнение версий и панель NAV Sync с выбором базовой ветки. Базовую подсветку задаёт грамматика TextMate. |
| [`editors/zed`](../editors/zed/) · Rust | [src/lib.rs](../editors/zed/src/lib.rs) → `language_server_command`, `language_server_initialization_options`, `extension.toml`, `languages/cal/` | Находит или загружает сервер, передаёт параметры запуска и подключает грамматику. Доработки Zed отложены, отличия отслеживаются в [ZED_SYNC.md](ZED_SYNC.md). |
| [`editors/tree-sitter-cal`](../editors/tree-sitter-cal/) | [grammar.js](../editors/tree-sitter-cal/grammar.js), `src/scanner.c`, `src/parser.c`, `queries/`, `test/corpus/` | Отдельная грамматика C/AL для Tree-sitter. Используется в Zed. Go-сервер разбирает исходники своими пакетами. |
| [Тестовые данные](../testdata/) и [CI](../.github/workflows/go.yml) | [rules_test.go](../internal/rules/rules_test.go) → `TestGoldenCases`, `testdata/cases/*/input`, `expected`, `testdata/symbols`, `editors/vscode/test/` | Эталонные примеры фиксируют результат преобразований. CI проверяет Go, клиенты и грамматику, собирает исполняемые файлы и расширения. |

## 2. Связи между модулями

Каждая строка читается слева направо. В строках **Go** слева указан импортирующий пакет, справа перечислены его прямые зависимости внутри репозитория. Группировка по задачам покрывает все 80 таких импортов для Windows amd64 с `CGO_ENABLED=0`, без стандартной библиотеки и тестов. Остальные строки описывают обмен между процессами, через файлы или интерфейс редактора.

| Источник | Получатель или зависимость | Связь | Что передаётся или вызывается |
|---|---|---|---|
| `cmd/prereviewcal` | `cli` | Go | `Run(args, stdout, stderr)` возвращает код процесса. |
| `cli` | `config`, `i18n`, `version` | Go | Настройки команды, выбор языка, сообщения и данные сборки. |
| `cli` | `gitdiff`, `objectfile`, `uniqueness` | Go | Из версий файлов, схем и занятых ID формирует вход анализа и план CAL040. |
| `cli` | `rules`, `linediff`, `report` | Go | Передаёт текст и параметры проверки, получает `Result`, строит патч или отчёт. |
| `cli` | `gitlab`, `lsp`, `finsql` | Go | Вызывает `SyncMR`, `NewServer(...).Serve(...)` или операции `Runner` в зависимости от подкоманды. |
| `cli`, `lsp` | `navsync`, `navlock` | Go | Передают запросы NAV Sync общему сервису. Для отдельных операций `finsql` берут блокировки напрямую. |
| `config` | `codec` | Go | Проверяет имя кодировки в настройках `finsql`. |
| `objectfile` | `cal`, `config`, `textpos` | Go | Разбирает код секций и триггеров, выбирает файлы по шаблону и определяет строки по смещениям. |
| `syntax` | `cal`, `objectfile`, `textpos` | Go | Предоставляет представления дерева в виде объекта или секции кода, вычисляет позиции синтаксических ошибок. |
| `semantic` | `cal`, `objectfile`, `syntax` | Go | Получает объявления, схемы и при наличии CST строит модель с повторным использованием токенов. |
| `rules` | `config`, `i18n` | Go | Применяет настройки к пути файла, связывает диагностику с ключом сообщения и аргументами. |
| `rules` | `objectfile`, `cal`, `semantic`, `syntax` | Go | Разбирает и редактирует объект, запрашивает символы и типы, вызывает `syntax.Parse` для CAL085. |
| `rules` | `diffscope`, `uniqueness` | Go | Ограничивает правки по `FileScope` и принимает готовое решение `Action` для смены ID объекта. |
| `rules` | `linediff`, `textpos` | Go | Восстанавливает номера исходных строк и пересчитывает координаты при повторном анализе. |
| `diffscope` | `cal`, `objectfile`, `linediff` | Go | Сопоставляет объявления и тела между версиями, вычисляет набор изменённых строк. |
| `gitdiff` | `config`, `objectfile` | Go | Отбирает объекты по `FileNamingConfig`, читает заголовки и формирует `SchemaSource` для Git-версии. |
| `uniqueness` | `config`, `gitdiff`, `objectfile`, `i18n` | Go | Получает диапазоны ID, список файлов и заголовки объектов для базового набора, локализует конфликты. |
| `report` | `rules`, `uniqueness`, `config`, `i18n` | Go | Сводит `Result`, `Action` и `Conflict` в `Report` с учётом важности, места публикации и языка. |
| `gitlab` | `report`, `config`, `rules`, `i18n` | Go | Читает замечания и политику ревью, использует константы важности из `rules` и формирует текст обсуждений. |
| `workspace` | `objectfile`, `config` | Go | Индексирует файлы проекта по шаблону, хранит `ObjectSymbols` и предоставляет `Snapshot.WorkspaceIndex()`. |
| `lsp` | `config`, `version`, `i18n` | Go | Загружает настройки проекта, сообщает версию при инициализации и локализует ответы. |
| `lsp` | `workspace`, `objectfile`, `cal`, `semantic`, `syntax` | Go | Обновляет снимки, получает схемы, разбирает буфер, строит контекст запросов и синтаксическую диагностику. |
| `lsp` | `rules`, `textpos`, `linediff` | Go | Запрашивает диагностики и исправления, строит построчные правки форматирования и переводит смещения в позиции клиента. |
| `lsp` | `finsql` | Go | Запускает компиляцию и экспорт, запрашивает статус объектов, получает результаты и сравнивает нормализованные тексты. |
| `finsql` | `config`, `codec`, `objectfile`, `textpos`, `i18n` | Go | Читает параметры NAV, перекодирует файлы и связывает сообщения журнала с позициями в исходнике. |
| `navsync` | `gitdiff`, `objectfile`, `finsql` | Go | Читает версии объектов из Git, разбирает заголовки, запрашивает метаданные SQL и запускает операции NAV. |
| `navsync` | `config`, `navlock`, `i18n` | Go | Применяет настройки проекта и подключения, блокирует ресурсы и локализует сообщения. |
| `navlock` | `config` | Go | Получает параметры подключения, псевдоним сервера и тайм-аут. |
| `editors/vscode`, `editors/zed` | `prereviewcal lsp` | JSON-RPC / stdio | Инициализация, синхронизация текста, запросы функций редактора. Сервер возвращает результаты, правки и уведомления `textDocument/publishDiagnostics`. |
| `editors/vscode` | `lsp` | Расширения протокола | `prereviewcal/navFocus` сообщает о фокусе, `prereviewcal/navExportObject` запрашивает текст из БД для сравнения. Компиляция и экспорт в файл идут через `workspace/executeCommand`. |
| `editors/vscode` | `lsp` | Запросы NAV Sync | [`prereviewcal/navSync…`](../internal/lsp/nav_sync.go) с окончаниями `Status`, `BaseRefs`, `Summary`, `List`, `Diff`, `Check` и `Run`. Сервер определяет подключение по рабочей области. |
| `lsp` | `editors/vscode` | Уведомление | `prereviewcal/navObjectStatus` обновляет статус объекта в строке состояния. |
| `editors/zed` | `editors/tree-sitter-cal` | Грамматика | [extension.toml](../editors/zed/extension.toml) фиксирует источник и ревизию грамматики. Запросы Zed лежат в `languages/cal/`. |
| `gitdiff` | Git | Подпроцесс | Запускает `git` для получения версий, путей и содержимого объектов. `BlobReader` переиспользует `git cat-file --batch`. |
| `gitlab` | GitLab | HTTP API v4 | Читает MR, diff и обсуждения. При публикации создаёт или обновляет комментарии. В режиме `--dry-run` читает состояние без публикации. |
| `finsql` | NAV 2017 | Подпроцесс | Через файлы импорта, экспорта и журналы обменивается данными с `finsql.exe` для `importobjects`, `compileobjects` и `exportobjects`. |
| `finsql` | SQL Server | PowerShell на Windows | Отдельный запрос `SELECT` к `dbo.[Object]` получает метаданные статуса. Для сравнения текста нужен экспорт объекта. |
| `finsql` | `lsp` | Файлы результатов | Сервер может загрузить `.prereviewcal/compile/*.json` после запуска CLI и опубликовать диагностики с источником `finsql`. |

Пакеты `cal`, `codec`, `i18n`, `linediff`, `textpos` и `version` не импортируют другие пакеты проекта. Для повторной сверки прямых зависимостей используйте `go list -f '{{.ImportPath}} {{join .Imports " "}}' ./...` из корня и учитывайте только пути с префиксом `prereviewcal/`.

## 3. Что проверять на стыках модулей

### CLI и движок правил

- **Что означает «исправлено».** `check`, `fix` и встроенный анализ `gitlab-review` используют `ModeFix`. В этом режиме `Diagnostic.Fixed` означает, что движок применил правку в памяти. Из этих сценариев только `fix` без `--diff` записывает исправленный исходник. В `ModeAnalyze` движок оставляет вход неизменным, а предложения помещает в `Diagnostic.Fixes`. См. [проверки режима анализа](../internal/rules/analyze_mode_test.go) и [эталонные примеры](../testdata/cases/).
- **Координаты.** Диапазон `[Start, End)` в `rules.TextEdit` и диагностике измеряется в байтах исходного UTF-8 с учётом BOM. У диагностики без точного диапазона возможны значения `-1`. В `ObjectFile.Raw` начальный BOM уже снят. `SourceLine()` возвращает строку исходника с единицы, позиции LSP отсчитываются с нуля в согласованной кодировке UTF-8 или UTF-16. См. [диапазоны диагностик](../internal/rules/diagnostic_range_test.go) и [позиции LSP](../internal/lsp/position_test.go).

### Git и публикация в GitLab

- **Выбор версии.** В режиме `--staged` текущий текст берётся из индекса. `fix --staged` проверяет отсутствие конфликтующих правок и пишет в рабочее дерево, сохраняя индекс. Для диапазона коммитов сравниваются общий предок и конечный коммит. Схемы внутри репозитория берутся из индекса или конечного коммита соответственно. Внешний `symbolsDir` читается с диска. См. [сценарии Git](../internal/cli/git_workflow_test.go) и [выбор схем](../internal/gitdiff/symbols_test.go).
- **Конфликты ID.** Базовый набор для CAL040 выбирает `cli.buildUniquenessPlan`. Приоритет имеет `--priority-ref` или `uniqueness.prioritySource`. Без них CLI исключает изменённые пути из конечного коммита для сравнения двух коммитов, а в остальных Git-режимах — из рабочего дерева. В частности, при `--staged` источник занятых ID может отличаться от источника схем. См. [проверки CAL040 в CLI](../internal/cli/cal040_test.go).
- **Актуальность отчёта.** `gitlab-review` запускает `analyzeGit` либо получает через `--report` собственный JSON команды `check --format json`. Для публикации `SyncMR` сверяет `BaseSHA` и `HeadSHA` с версией diff в GitLab. При проверке дублей и неверных позиций учитывайте и идентификатор замечания, и доступность строки в diff. См. [проверки снимка MR](../internal/gitlab/snapshot_test.go) и [позиционирования](../internal/gitlab/diagnostic_position_test.go).

### Границы конфигурации

`check`, `fix` и `gitlab-review` читают проектный файл. При его разборе `finsql` и `navSync.databaseAlias` игнорируются. Команды `finsql` и `nav` дополнительно читают соседний личный файл. В LSP его значения имеют приоритет над явными настройками клиента, затем идут проектные и встроенные значения. Ошибка личного файла отключает операции NAV в редакторе, но сохраняет анализ проекта. См. [пример настройки](../README.md#настройки-проекта-и-разработчика) и [загрузчик LSP](../internal/lsp/config_loader.go).

### Языковой сервер и NAV

- **Два уровня диагностики.** Tier-1 анализирует текущий документ без индекса. Вместо CAL085 сервер выдаёт `SYNTAX` по CST, в том числе при неполном объекте. Tier-2 запускает правила `ScopeWorkspace` на снимке с открытыми буферами. CAL013 переносится во второй уровень, когда для него нужны внешние схемы и доступно рабочее пространство. См. [планировщик](../internal/lsp/scheduler_test.go) и [межфайловые проверки](../internal/lsp/workspace_tier2_test.go).
- **Актуальность диагностики.** `onWorkspaceOverlayChanged` обновляет текст в `Store` и планирует Tier-2 для самого документа и зависимых открытых файлов. `DependentOpenURIs` учитывает свой ключ объекта, `SourceTable` и `ReferencedTables`. Перед публикацией сервер проверяет поколение задачи и версию документа. См. [проверки снимков](../internal/workspace/snapshot_test.go).
- **Правки при сохранении.** По умолчанию `lsp.fixScope = "diff"` сравнивает буфер с текстом при открытии или последнем сохранении. При отсутствии сопоставимой базы Fix All и форматирование документа пропускают правки. Fix All отбирает целые предложения из `ModeAnalyze`, пропуская `ManualOnly`, CAL002, `CategoryFormat` и `CategoryRefactor`. Форматирование запускает `ModeFix` только для `CategoryFormat`. См. [область правок](../internal/lsp/save_scope_test.go) и [действия редактора](../internal/lsp/codeaction_test.go).
- **Побочные эффекты NAV.** При успешной компиляции по сохранению сервер может записать экспорт из БД поверх файла. Перед записью сервер сверяет снимок с буфером и содержимым файла. После записи он обновляет базу сравнения и подавляет повторный запуск от собственной правки. См. [операции NAV](../internal/finsql/pipeline_test.go) и [интеграцию с LSP](../internal/lsp/finsql_test.go). Полный протокол защиты и остаточное окно гонки описаны в разделе 4.

### Синхронизация объектов NAV

**Проверка изменений без подключения к NAV.** Запрос [`prereviewcal/navSyncCheck`](../internal/lsp/nav_check.go) получает от [`SelectForCheck`](../internal/navsync/check.go) текущие пути и содержимое затронутых файлов из общего предка веток. В проверку входят оба пути при совпадении ID. Удалённые файлы служат только источником прежних объявлений.

Пакет [`impact`](../internal/impact/dependencies.go) сопоставляет версии объектов по типу и ID, сравнивает процедуры, поля и события. Поиск по имени отбирает кандидатов в снимке проекта. Семантический анализ и разбор свойств проверяют владельца и конкретный элемент, включая ссылки на удалённые объявления по старой схеме. LSP анализирует изменённые и непосредственно зависимые файлы целиком по текущей схеме, для открытых файлов берёт текст буфера. Перед публикацией сервер сверяет снимки рабочей области и версии документов. Следующая успешная проверка очищает устаревшие сообщения закрытых файлов в той же папке. Операции `finsql` и блокировки NAV для этого не нужны.

**Обмен объектами с базой NAV**

1. **Выбор версий.** [`ReadNavIdentity`](../internal/gitdiff/nav.go) определяет `HEAD`, вершину базовой ветки и общего предка. Для `importBranch` сервис отбирает изменения от общего предка до рабочей копии, включая индекс и новые неигнорируемые файлы. `restoreBase` берёт текст с вершины базовой ветки и загружает его в БД. Рабочий файл при этом сохраняется.
2. **Предпросмотр.** `nav … --dry-run` вызывает `List`. При запуске `Run` заново читает состояние Git и БД под блокировками. Сервис не хранит план между запросами. LSP передаёт [проверку несохранённых буферов](../internal/lsp/nav_sync.go), у CLI доступа к ним нет.
3. **Выполнение.** Для импорта и восстановления [адаптер NAV](../internal/finsql/sync.go) проверяет заголовок, ключ и кодировку текста. После импорта сервис по умолчанию компилирует загруженные объекты. `compileExisting` компилирует уже имеющиеся в БД объекты без импорта. `exportModified` и `exportById` записывают объекты из БД в рабочую копию.
4. **Результат.** Операция может завершиться частично. [`RunResult`](../internal/navsync/types.go) содержит статус и шаги по объектам. Автоматического отката нет. LSP обновляет диагностики `finsql` для открытых файлов и после успешных шагов запрашивает статус NAV заново.

См. [тесты сервиса](../internal/navsync/navsync_test.go) и [запросов LSP](../internal/lsp/nav_sync_test.go).

## 4. Модель конкурентности

### CLI: параллельная обработка файлов

`processParallel` в [cli.go](../internal/cli/cli.go) распределяет файлы по воркерам (не более `runtime.NumCPU()` и не более числа файлов) через атомарный счётчик следующего индекса и `sync.WaitGroup`. Воркеры работают поверх неизменяемого `WorkspaceIndex` и предрасчитанного `uniqueness.Plan` (решения CAL040), поэтому общий разделяемый вход не требует мьютексов. Агрегация `--profile` ([profile.go](../internal/cli/profile.go)) выполняется последовательно на горутине, объединившей пул, после завершения всех воркеров — общих мьютексов для профиля нет.

### `objectfile.ObjectFile`: потокобезопасные ленивые кэши

Один `*ObjectFile` может разделяться между конкурентными читателями (CLI-воркеры, Tier-1/Tier-2 и запросы LSP). Ленивая инициализация в [parser.go](../internal/objectfile/parser.go) защищена независимыми примитивами, которые никогда не вкладываются друг в друга:

- `codeOnce`, `lineOnce`, `schemaOnce`, `anchorsOnce` — `sync.Once` для `CodeSection`, `LineOfOffset`, `SchemaFromObject` и `AllElementIDs` соответственно;
- `triggerMu` — `sync.RWMutex` для `ParseTrigger` с double-checked locking: чтение под `RLock`, парсинг вне write-lock, повторная проверка под `Lock`;
- `cachedSymbols` — `atomic.Pointer` для запоминания результата по `CodeSection`.

Независимость примитивов исключает вложенные захваты и дедлоки.

### LSP: владение состоянием, блокировки, отмена и инвалидация

**Владение состоянием.** Все кэши принадлежат экземпляру `Server` ([doc_cache.go](../internal/lsp/doc_cache.go)): `docCache` внутри `Server`, глобальных карт нет. Слой 1 `parsedDoc` — неизменяемый результат разбора одной версии документа (единственный `objectfile.Parse` в рабочем коде `internal/lsp/`); слой 2 `semCache` — семантическая модель поверх того же разбора. Tier-1 (`incDocEntry`, без `WorkspaceIndex`) и Tier-2 (`tier2DocEntry`, со снимком рабочей области) хранятся раздельно: неполная модель Tier-1 никогда не пробрасывается в Tier-2.

**Порядок блокировок** (дословно из комментариев в [doc_cache.go](../internal/lsp/doc_cache.go) и [server.go](../internal/lsp/server.go)):

- `analysisMu -> scheduler.mu -> documents.mu`;
- `docMu` — строго листовой мьютекс: никогда не удерживается при `documents.Get`, `analysisMu.Lock`, `objectfile.Parse`, `semantic.Bind`, `rules.ProcessWithOptions` и не берётся под `semMu`;
- `incDocEntry.mu` и `tier2DocEntry.mu` сериализуют анализ одного URI и не держатся при захвате `analysisMu`.

**Отмена устаревших задач и инвалидация.** Планировщики Tier-1/Tier-2 используют поколения (`gen`): задача с устаревшим поколением отменяется, а перед публикацией результат сверяется по паре `(version, text)`. Защита `epoch` в `docCache` закрывает гонку `parse ↔ didClose`/`clearIncrementalCaches`: запись, начатая до сброса эпохи, не публикуется после него. Tier-2 инвалидируется раздельно по `(wsSnap, wsVersion, schemaVersion)`, поэтому правка зависимого файла обновляет межфайловые диагностики открытых документов. При `didClose` сервер удаляет данные закрытого документа, при перезагрузке настроек сбрасывает кэши открытых документов, а при выходе из `Serve` очищает весь кэш.

**Побочные эффекты NAV.** Протокол защиты в `exportAfterSave` ([finsql.go](../internal/lsp/finsql.go)): снимок документа сверяется с буфером до и после экспорта, содержимое файла на диске сверяется с сохранённым текстом непосредственно перед записью, совпадение нормализованных хэшей репозитория и экспорта пропускает запись, защита от осцилляций подавляет цикл повторного сохранения от собственной правки, а сама замена файла атомарна (`writeFileAtomic`). Остаточное узкое окно гонки честно фиксируется: между последней проверкой файла на диске и атомарной заменой внешний процесс может изменить файл, и эта последняя проверка не может быть сделана атомарно вместе с записью средствами файловой системы.

### Межпроцессные блокировки NAV

[`navlock.Acquire`](../internal/navlock/lock.go) сначала блокирует базу, затем, если передан путь, рабочую копию. Освобождение идёт в обратном порядке. Ожидание ограничено тайм-аутом и отменой контекста. Ключ базы учитывает нормализованные имена сервера и БД. `navSync.databaseAlias` заменяет имя сервера только в ключе блокировки. Файлы блокировок по умолчанию находятся в профиле пользователя на этом компьютере. Другие компьютеры и сторонние программы эти блокировки не учитывают.

## 5. Производительность и технический долг

### Воспроизводимые контрольные замеры

Условия: Windows amd64, AMD Ryzen 9 5950X, Go 1.24, `CGO_ENABLED=0`, ревизия `ba910f2`. Команды: `go test -run=^$ -bench="BenchmarkPipeline(Codeunit400|IncrementalSingleProc)" -benchtime=5x ./internal/rules` и `go test -run=^$ -bench="BenchmarkCAL040" -benchtime=3x ./internal/uniqueness`.

| Бенчмарк | `ba910f2` | База `29b8485` | Изменение |
|---|---|---|---|
| `BenchmarkPipelineCodeunit400Fix` (387 612 байт, 400 процедур) | 171,2 мс/op · 237,5 MB/op · 1 056 317 allocs/op | 202,6 мс · 278,7 MB · 1 132 276 allocs | −15,5% время, −14,8% память, −6,7% аллокаций |
| `BenchmarkPipelineCodeunit400Analyze` (холодный путь) | 137,0 мс/op · 197,4 MB/op · 966 042 allocs/op | 197,9 мс · 253,0 MB · 1 075 370 allocs | −30,8% время, −22,0% память, −10,2% аллокаций |
| `BenchmarkPipelineIncrementalSingleProc` (быстрый путь `AnalyzeCache`) | 21,3 мс/op · 27,6 MB/op · 104 441 allocs/op | 20,4 мс · 27,7 MB · 104 675 allocs | на уровне шума (в пределах погрешности) |
| `BenchmarkCAL040BaselineWorktree` / `BaselineGitRef` (200 объектов) | 47,1 мс / 50,5 мс | 47,1 мс / 47,8 мс | `BuildPlan`: 0,14 мс (без регрессии) |

### Осознанный технический долг: двойной парсер и две модели токенов

В рабочем коде сосуществуют две модели разбора с пересекающейся ответственностью:

- `objectfile.Parse` + `cal.Lex` / `cal.ParseCodeSection` обслуживают правила конвейера и семантику (`rules`, `semantic.Bind`);
- `syntax.Parse` строит CST с сохранением исходных байтов и обслуживает диагностику `SYNTAX` в LSP и проверку `CAL085` в CLI.

При этом `syntax/views.go` сейчас делегирует в старый парсер (`objectfile.Parse` / `cal.ParseCodeSection`), а мост `semantic.BindTree` и маппинг токенов `syntax.Token` → `cal.Token` в `semantic/lexer.go` (270 строк, за вычетом однострочной обёртки `TokenizeCode` над `cal.Lex`) в рабочем коде не вызываются (только тесты). Цена — двойная поддержка лексики, синтаксиса, координат и восстановления после ошибок в двух моделях.

Для перехода на единый CST и форматтер на его основе нужен паритет с текущим разбором [эталонных примеров](../testdata/cases/) и с `format_core.go` на недописанном коде. Особого внимания требуют `ModePartial`, якорный отступ, BOM, байтовые координаты, метаданные и хвосты `RDLDATA`/`WORDLAYOUT`. Регрессии разбора NAV 2017 покрыты тестами [кода](../internal/syntax/parser_code_debt_test.go) и [метаданных](../internal/syntax/parser_meta_debt_test.go).

### Другие открытые вопросы

- Определить по `--profile`, окупится ли группировка независимых правок `ModeFix`. Для зависимых проходов, например CAL004 и CAL014, сохранить видимость результатов предыдущего прохода.
- [Ошибки привязки строк](../TASKS.md) после удалений внутри прохода проверять отдельно от пересчёта позиций между проходами. Полную карту смещений для `fix` рассматривать, если потребуются точные байтовые диапазоны после цепочки правок.
- При дальнейшем разделении пакетов оценить вынос общих типов диагностик в `internal/diag` и отделение обработчиков NAV от остального `lsp`.
- Оценить полезность правил на истории реальных MR с помощью [`rule-stats`](../README.md#профиль-проверки-и-статистика-правил). Отдельно учитывать сдвиги строк, переименования и выход файла за пределы diff.
