# Задание: трансформация PreReviewCAL в среду редактирования C/AL (Zed / VS Code + finsql)

Цель — превратить batch-линтер `prereviewcal` в языковой сервер C/AL (LSP), с которым можно работать в **Zed** (основной редактор) и **VS Code** (дополнительный) вне C/SIDE. Компиляция и импорт объектов выполняются только через `finsql.exe`.

Документ разбит на фазы и задачи, каждую из которых выполняет отдельный агент. У каждой задачи указаны зависимости, файлы, шаги и критерии приёмки.

---

## 0. Правила для агентов (обязательны для всех задач)

1. **Одна задача — одна ветка и один MR.** Имя ветки: `editor/<ID>-<кратко>`, например `editor/E1.1-format-span-edits`.
2. **Существующее поведение CLI не меняется**, если в задаче явно не сказано обратное. Команды `check`, `fix`, `gitlab-review` и golden-тесты в `testdata/cases` должны давать тот же результат байт в байт.
3. Перед MR должны проходить: `go build ./...`, `go vet ./...`, `go test ./... -count=1`.
4. **Без cgo.** Сервер — один статический `prereviewcal.exe` для Windows (`CGO_ENABLED=0`).
5. **Внешние Go-зависимости** добавляются только при необходимости, и это фиксируется в описании MR. Сейчас `go.mod` не содержит зависимостей. Допустимые кандидаты: `golang.org/x/text`, библиотека JSON-RPC/LSP. Предпочтительно писать своё, если это меньше ~300 строк.
6. Новые пакеты создаются в `internal/`. Код расширений для редакторов размещается в `editors/` (`editors/tree-sitter-cal`, `editors/zed`, `editors/vscode`).
7. Позиции внутри ядра — **байтовые смещения в UTF-8**. Перевод в UTF-16 или в строку/колонку делается только на границе LSP или отчёта (см. E3.1).
8. Тексты для пользователя добавляются через каталог `internal/i18n` на двух языках (`rus`/`enu`), как сейчас.
9. Если задача требует решения, которого нет в документе, агент останавливается и описывает варианты в MR, а не выбирает сам (см. раздел «Открытые решения»).
10. Комментарии в коде пишутся на английском, документация — на русском, как сейчас в проекте.

---

## Граф зависимостей

```mermaid
flowchart LR
  E0["E0 Базовые замеры ✅"] --> E1["E1 Быстрая оптимизация ✅"]
  E1 --> E2["E2 Реестр правил, Diagnostic, ModeAnalyze"]
  E2 --> E4["E4 Минимальный LSP"]
  E3["E3 Позиции и кодировки (независимый трек)"] --> E4
  E5["E5 Tree-sitter (независимый трек)"] --> E6["E6 Расширение Zed"]
  E4 -.->|"LSP-адаптер"| E6
  E4 --> E7["E7 Расширение VS Code"]
  E4 --> E8["E8 Рабочее пространство"]
  E8 --> E10["E10 CST и семантика"]
  E10 --> E11["E11 Навигация, рефакторинг и C/SIDE-действия"]
  E10 -.->|"если ModeAnalyze > 50–80 мс"| E9["E9 Инкрементальный кэш (опционально)"]
  E3 --> E12["E12 Адаптер finsql"]
  E4 --> E12
```

Задачи, которые можно делать параллельно:
- **Волна 4 (сразу от `master` `327ac33`, 4 независимых трека без merge-конфликтов):** `E2.1` (реестр правил), `E3.1` (`internal/textpos`), `E3.2` (`internal/codec`, без касания `config.go`) и `E5.1` (`editors/tree-sitter-cal`).
- **Волна 5:** `E2.2` (после `E2.1`), `E4.1` (после `E3.1`), базовая часть `E6.1` — подсветка, outline, фолдинг, отступы, XML в `RDLDATA` (после `E5.1`), и `E12.1` (после `E3.2`).
- **Волна 6+:** `E2.4` (`ModeAnalyze` + `Fixes`, без ожидания `E2.3`) → `E4.2`–`E4.5` → LSP-адаптер в `E6.1`, параллельно `E7`, `E8` и `E12.2`. `E9` выполняется после `E10` только если замер `ModeAnalyze` на крупном файле превышает бюджет ~50–80 мс.

---

## Фаза E0. Базовые замеры

### E0.1. Постоянный бенчмарк на крупных объектах — ✅ выполнено (`803a27d`)
- **Зависит от:** —
- **Файлы:** `internal/rules/scale_bench_test.go` (новый)
- **Контекст:** тестовые объекты в `testdata/cases` весят около 1 КБ, а реальные объекты NAV (T36/T37, CU80) — сотни КБ. На синтетическом codeunit замерено: 50 процедур / 44 КБ → 42 мс, 400 процедур / 347 КБ → 437 мс. Рост сверхлинейный.
- **Шаги:**
  1. Добавить генератор синтетического codeunit на N процедур. Каждая процедура содержит локальные переменные, `WITH … DO`, TextConst с кириллицей, лишние скобки, `;;`, пустые строки и нарушения регистра (шаблон — `testdata/cases/all_rules_codeunit/input`).
  2. Добавить `BenchmarkProcessLargeCodeunit` и **`BenchmarkProcessDiffLargeCodeunit`** (имитация реального GitLab MR: в codeunit на N процедур изменены 2 процедуры) с под-бенчмарками для N = 50, 100, 200, 400 и `b.ReportAllocs()`.
  3. Добавить аналогичный генератор таблицы (FIELDS с триггерами `OnValidate`, KEYS, CODE) и бенчмарки `BenchmarkProcessLargeTable` / `BenchmarkProcessDiffLargeTable`.
- **Критерии приёмки:** `go test ./internal/rules -bench "Large(Codeunit|Table)" -run ^$ -benchmem` работает; результаты сохранены в описании MR как baseline.
- **Фактический baseline (Windows, Ryzen 9 5950X):** `ProcessLargeCodeunit/N=400` (388 КБ) — 415,0 мс / 403,8 МБ / 1 082 335 allocs; `ProcessDiffLargeCodeunit/N=400` — 95,7 мс / 197,4 МБ / 534 105 allocs; `ProcessLargeTable/N=200` (377 КБ) — 125,8 мс / 226,5 МБ / 548 635 allocs; `ProcessDiffLargeTable/N=200` — 51,5 мс / 100,0 МБ / 221 006 allocs.

---

## Фаза E1. Быстрая оптимизация

### E1.1. Правки форматирования по процедурам, а не всей секцией CODE — ✅ выполнено (`e70b869`)
- **Зависит от:** E0.1
- **Файлы:** `internal/rules/format_rules.go` (`runFormatRules`, `formatCodeSection`, `formatTrigger`), `internal/rules/format_span_edits_test.go`
- **Контекст:** `formatCodeSection` уже собирает `[]textEdit` по каждой процедуре, но потом склеивает их в одну строку, и `runFormatRules` отдаёт **один** `SpanEdit` на всю секцию CODE. Из-за этого `remapLines → alignSpanLines → linediff` считает Myers diff по всей секции.
- **Шаги:**
  1. Изменить `formatCodeSection`, чтобы она возвращала `[]textEdit` (относительно `cb.Raw`), а не готовую строку.
  2. В `runFormatRules` перевести каждую правку в `objectfile.SpanEdit` со сдвигом `obj.Code.StartOffset`. То же сделать для триггеров (правки VAR-секции и тела отдельно).
  3. Убедиться, что `remapLines` корректно работает с несколькими непересекающимися правками (функция уже их поддерживает).
- **Критерии приёмки:** все тесты зелёные без изменения ожидаемых результатов; номера строк в диагностиках не изменились.
- **Заметка по профилю (волна 1):** `format_rules.go` переведён на точечные `SpanEdit`, однако `pprof` показал, что `remapLines` всё ещё занимает 54,6% CPU в `ProcessLargeCodeunit/N=400` (и 19% в `ProcessDiff`), потому что аналогичные монолитные `SpanEdit` на всю секцию `CODE` остаются в `vars_rules.go`, `textconst_rule.go`, `naming_rules.go` и `parens_rules.go` — вынесено в E1.3.

### E1.2. Fast-path и меньше аллокаций при пересчёте строк — ✅ выполнено (`373d438`)
- **Зависит от:** E1.1
- **Файлы:** `internal/rules/linemap.go`, `internal/rules/linemap_test.go`
- **Контекст:** сейчас `remapLines` на каждом мутирующем проходе безусловно режет весь файл (`splitRawLines(oldRaw)` / `splitRawLines(newRaw)`), даже когда правки однострочные (например `CAL012`, `CAL020`, `CAL021`). Быстрая оптимизация здесь сразу ускоряет CLI и GitLab CI; полный переход на `offsetMap` (E2.3) можно отложить до этапа LSP или выполнять только если `linemap` остаётся заметен в профиле.
- **Шаги:**
  1. Добавить O(1) zero-allocation fast-path в `remapLines`: если ни одна правка не затрагивает `\n` (`oldSpanNL == 0 && newSpanNL == 0`), сразу возвращать `oldMap` без разбиения строк и аллокаций.
  2. При наличии многострочных правок не вызывать `splitRawLines` для всего файла — резать на строки только участки, затронутые многострочными правками (`oldRaw[ed.Start:ed.End]` и соответствующий участок `newRaw`, расширенные до границ строк).
  3. Убрать лишнюю аллокацию `strings.ReplaceAll(b.String(), "()", "")` в `normLineForAlign` (пропускать `()` в одном проходе `strings.Builder` с сохранением точной семантики).
- **Критерии приёмки:** `testing.AllocsPerRun == 0` для однострочного fast-path; parity-тесты с эталонной реализацией на CRLF и многострочных спанах зелёные; все тесты зелёные.

### E1.3. Точечные `SpanEdit` в остальных правилах и потоковый `ParseCodeSection` (волны 2–3, по данным `pprof`) — ✅ выполнено (`e663c1f`..`cb2447d`)
- **Зависит от:** E1.1, E1.2
- **Файлы:** `internal/rules/engine.go`, `internal/rules/format_rules.go`, `internal/rules/naming_rules.go`, `internal/rules/parens_rules.go`, `internal/rules/vars_rules.go`, `internal/rules/textconst_rule.go`, `internal/rules/duplicate_name_rule.go`, `internal/rules/linemap.go`, `internal/cal/lexer.go`, `internal/cal/parser.go`
- **Контекст:** CPU-профиль после волны 1 выявил два реальных узких места: (1) монолитные `SpanEdit` на всю секцию `CODE` в `vars_rules.go`, `textconst_rule.go`, `naming_rules.go` и `parens_rules.go` (54,6% CPU в `Process`, 19% в `ProcessDiff`, причём `CAL010–CAL021` — однострочные правки, которые после дробления попадут в 0-alloc fast-path E1.2); (2) `cal.ParseCodeSection` целиком вызывает `cal.Lex(raw)` по всем процедурам на каждом мутирующем проходе (~50% CPU в `ProcessDiff`, даже когда изменены 2 из 400 процедур).
- **Шаги:**
  1. Перевести `naming_rules.go` (`CAL010`–`CAL012`) и `parens_rules.go` (`CAL020`, `CAL021`, с точным композитором `composeTextEdits` для 3+ вложенных скобок и вставок `" "`) на точечные `SpanEdit` + вынести единый `textEditsToSpanEdits`/`sortAndFilterSpanEdits` в `engine.go`.
  2. Перевести `vars_rules.go` (`CAL001`, `CAL002`, `CAL004`, Pass 9) и `textconst_rule.go` (`CAL006`) на точечные `SpanEdit` по затронутым `VAR`/процедурам; исправить пересчёт `OriginalLine` в `linemap.go` при точечном удалении целых строк.
  3. В `internal/cal/parser.go` и `lexer.go` заменить полный `Lex(raw)` внутри `ParseCodeSection`/`ParseTrigger` на потоковое сканирование тел процедур `BEGIN … END;` поверх общего `scanTokenAt` в `lexer.go` + полный parity-тест по всем `testdata`.
  4. Сократить лишнее сканирование нетронутых процедур в diff-режиме для `runDuplicateNameRule` (`CAL041`, 16,6% в `ProcessDiff`) и `runEmptyTriggersAndProcsRule` (Pass 9, 12,3%).
- **Критерии приёмки:** все тесты и golden-тесты байт-в-байт зелёные; `ProcessLargeCodeunit/N=400` ускорен минимум в 2 раза, `ProcessDiffLargeCodeunit/N=400` ускорен ощутимо по времени и аллокациям (подтверждено E0.1 и `pprof`).
- **Фактический результат (vs baseline `4cdf7d9`):** `ProcessLargeCodeunit/N=400` — 415,0 → **187,4 мс** (×2,22, строго линейный рост `400/200 = 1,84×`); `ProcessDiffLargeCodeunit/N=400` — 95,7 → **46,5 мс** (×2,06), память 197,4 → **51,6 МБ** (×3,82 меньше), аллокации 534k → **177k** (×3,01 меньше); `BenchmarkParseCodeSectionLarge` — **1,64 мс** (235,6 МБ/с); доля `remapLines` упала с 54,6% → 3,4% (`Process`) и 19,0% → 1,05% (`ProcessDiff`).

---

## Фаза E2. Реестр правил и модель диагностики

### E2.1. Единый реестр метаданных правил — ✅ выполнено (`db0bf7c`)
- **Зависит от:** E1.1
- **Файлы:** `internal/config/registry.go`, `internal/config/config.go`, `internal/rules/registry.go`, `internal/rules/registry_test.go`
- **Контекст:** метаданные правил разбросаны по пяти местам: константы в `config.go`, каталог i18n, порядок проходов в `engine.go`, `gitlab_review.go` и `RULES_EXAMPLES.md`.
- **Шаги:**
  1. Ввести тип `RuleMeta{ID, Name, Category, DefaultSeverity, DefaultPlacement, Fixable, Unnecessary, Phase, Scope}`:
     - `Category` принимает значения `format | lint | refactor | cleanup`; `CAL030–CAL034` относятся к `format`, а `CAL035` (`RuleCommentedCode`) — к `cleanup`/`lint` (должно отображаться диагностикой в редакторе, а не скрываться за `format`);
     - `Unnecessary = true` для правил мёртвого/недостижимого кода (`CAL001`, `CAL002`, `CAL003`, `CAL057`, `CAL058`) — в LSP им выставляется стандартный `DiagnosticTag.Unnecessary` (Zed и VS Code автоматически приглушают такой код);
     - `Scope` принимает значения `unit` (процедура или триггер), `object` или `workspace`. Это основа для двухуровневого анализа в E8.1.
  2. Заполнить реестр для всех 33 встроенных правил (`CAL001`–`CAL063`). Константы `config.Rule*` оставить как алиасы.
  3. Перевести `AllRuleCodes`, `IsKnownRuleCode`, `DefaultRulePlacement` на чтение из реестра *(значок 🔧 в отчётах/GitLab уже вычисляется динамически по флагу `Diagnostic.Fixed`)*.
  4. Добавить тест: каждое правило из реестра описано в `RULES_EXAMPLES.md`, имеет ключи i18n и согласуется с `config.Default()` и golden-корпусом.
- **Критерии приёмки:** нет дублирования списков правил; поведение CLI и GitLab не изменилось. *(Уточнено по коду: `CAL005` — `ScopeWorkspace`, `CAL041` — `ScopeObject`.)*

### E2.2. Диапазон в `Diagnostic`
- **Зависит от:** E2.1
- **Файлы:** `internal/rules/engine.go` (`Diagnostic`), все `internal/rules/*.go`, где вызывается `newDiag`
- **Шаги:**
  1. Добавить в `Diagnostic` поля `Start, End int` — байтовые смещения в **исходном** входе. Значение `-1` означает «неизвестно», тогда используется `Line`.
  2. Для lint-правил (CAL001–CAL006, CAL010–CAL012, CAL020, CAL021, CAL040–CAL063) заполнять точный диапазон: идентификатор, вызов, выражение.
  3. Поля `Line` и `OriginalLine` сохранить: от них зависят отчёты, GitLab и тесты.
- **Критерии приёмки:** не менее 90% lint-диагностик в golden-тестах имеют `Start >= 0`; добавлен тест на корректность диапазонов для 5 правил.

### E2.3. Пересчёт позиций композицией правок вместо diff *(опционально, вне критического пути LSP)*
- **Зависит от:** E2.2
- **Условие запуска:** после E1.2, E1.3 и фикса `1958313` доля `remapLines` упала до 1–3% CPU, а масштабирование стало строго линейным (`400/200 ≈ 2,0×`); в режиме `ModeAnalyze` (E2.4) текст вообще не пересобирается, поэтому `E2.3` **не блокирует** `E2.4` и `E4`. Выполнять только если понадобятся точные байтовые `Start/End` после многопроходного CLI `fix` или полное удаление `internal/linediff` из `rules`.
- **Файлы:** `internal/rules/linemap.go`, `internal/rules/engine.go`, `internal/rules/with_linemap.go`
- **Шаги:**
  1. Ввести тип `offsetMap`, который хранит упорядоченный список применённых правок и умеет переводить `currentOffset → originalOffset` (в том числе для позиций внутри вставленного текста — на начало правки).
  2. В `processFile` вести `offsetMap` вместо `lineMap`. `OriginalLine` вычислять через `offsetMap` и индекс строк исходного файла.
  3. Удалить `alignSpanLines`, `normLineForAlign` и зависимость от `internal/linediff` в движке, если тесты это позволяют. Иначе оставить как запасной путь для `formatCodeBody` и описать причину.
- **Критерии приёмки:** все тесты на номера строк зелёные; линейное время обработки в E0.1 (N = 400 не более чем в 2,3 раза медленнее N = 200).

### E2.4. Исправления как данные (code actions) и режим `ModeAnalyze`
- **Зависит от:** E2.2 *(не требует `E2.3`)*
- **Файлы:** `internal/rules/engine.go`, `internal/rules/*` (поэтапно)
- **Контекст:** в `internal/config/config.go` правила `CAL050–CAL063` уже полностью read-only (не меняют байты и не конфликтуют с правками). По профилю `pprof` после E1.3 основную часть времени в `ProcessDiff` занимают ~8 повторных перепарсов файла после мутирующих проходов — отказ от пересборки в `ModeAnalyze` одновременно даёт быстрый отклик в редакторе (~15–40 мс на 388 КБ) и избавляет от пересчёта смещений. Для мутирующих правил (`CAL001–CAL041`) без пересборки возможны каскадные зависимости (например `CAL005` до `CAL001`/`CAL012`/`CAL020`) и пересекающиеся `TextEdit` (запрещены в одном LSP `WorkspaceEdit`).
- **Шаги:**
  1. Добавить в `Diagnostic` поле `Fixes []Fix`, где `Fix{Title string; Edits []TextEdit}`, а `TextEdit{Start, End int; NewText string}` задаёт смещения во **входном** тексте.
  2. Ввести режим `ProcessOptions.Mode = ModeAnalyze`: правила работают поверх одного неизменяемого `ObjectFile` без пересборки текста и прикладывают правки к диагностикам. Зафиксировать контракт:
     - при сборке `source.fixAll` проверять и отфильтровывать пересекающиеся `TextEdit`;
     - паритет набора диагностик `ModeAnalyze` с CLI `check` гарантируется и тестируется на кейсах **без каскадного эффекта от `CAL005` (`WITH`)**; каскадные диагностики после раскрытия `WITH` появляются либо после применения quickfix `CAL005`, либо семантически в E10.2.
  3. Реализовать `Fixes` для lint/cleanup правил `CAL001`, `CAL002`, `CAL003`, `CAL012`, `CAL020`, `CAL021`, `CAL035` (`CAL034` относится к `format` и уходит в `textDocument/formatting` в E4.3, иначе quickfix был бы невидим при скрытых `format`-диагностиках в E4.2). Остальные правила оставить с `Fixes = nil`.
  4. Проверка консистентности: применение всех `Fixes` одного правила к входу даёт тот же результат, что и режим `fix` с `--only <rule>`, а набор диагностик `ModeAnalyze` совпадает с `check` на контрольных кейсах без `CAL005`-каскада.
  5. Добавить бенчмарк `BenchmarkAnalyzeLargeCodeunit` в `scale_bench_test.go` (замер `ModeAnalyze` на `N=400`, используется как критерий запуска `E9`).
- **Критерии приёмки:** тест консистентности для перечисленных правил + тест на отсутствие пересекающихся `TextEdit` в `source.fixAll` + бенчмарк `ModeAnalyze`; режим `fix` не изменился.

### E2.5. Убрать побочный эффект регистрации таблицы — ✅ выполнено (`c153d61`)
- **Зависит от:** E2.1
- **Файлы:** `internal/rules/engine.go` (`getObj` → `ws.RegisterTable`), `internal/rules/workspace_immutability_test.go`
- **Шаги:** перенести регистрацию обрабатываемой таблицы в вызывающий код (CLI). В `rules` передавать схему текущего объекта явно, например через `ProcessOptions.SelfSchema`, или строить её локально без записи в общий индекс.
- **Критерии приёмки:** `processFile` не изменяет `WorkspaceIndex`; тесты CAL052 и CAL059–CAL063 зелёные. *(Выполнено: удалён вызов `ws.RegisterTable(obj)` в `getObj`; все правила уже резолвят self-таблицу локально через `lookupObjectSchema` → `SchemaFromObject(obj)`, CLI использует замороженный `PrepareWorkspaceIndex`.)*

---

## Фаза E3. Позиции и кодировки

### E3.1. Пакет `textpos` — ✅ выполнено (`e92377f`)
- **Зависит от:** —
- **Файлы:** `internal/textpos/` (`lineindex.go`, `lineindex_test.go`), `internal/objectfile/parser.go`
- **Шаги:**
  1. Тип `LineIndex` строится по тексту за O(n) и переводит позиции за O(log n):
     - `Offset → (line, byteCol)`;
     - `Offset → (line, utf16Col)`;
     - `(line, utf16Col) → Offset`;
     - то же для колонок в рунах.
  2. Корректно обрабатывать `\r\n` и символы вне BMP (суррогатные пары).
  3. Перевести `ObjectFile.LineOfOffset` на `LineIndex`.
- **Критерии приёмки:** табличные тесты с кириллицей, `\r\n`, эмодзи и концом файла без перевода строки.

### E3.2. Пакет `codec` (cp866 / cp1251 ↔ UTF-8) — ✅ выполнено (`e567e09`)
- **Зависит от:** —
- **Файлы:** `internal/codec/` (`codec.go`, `tables.go`, `codec_test.go`) *(поле `finsql.encoding` добавляется в E12.1)*
- **Контекст:** параметр `encoding` читается из конфига, но нигде не используется. В репозитории и редакторе хранится UTF-8, а finsql экспортирует и импортирует в OEM-кодировке.
- **Шаги:**
  1. `Decode(data []byte, enc string) (string, error)` и `Encode(s string, enc string) ([]byte, []Unrepresentable, error)` для `utf-8`, `cp866`, `cp1251`. Таблицы на 128 символов встроены без `x/text`.
  2. В `Unrepresentable` возвращать байтовые смещения и руны символов, которых нет в целевой кодировке.
- **Критерии приёмки:** round-trip всех 256 байтов для cp866 и 255 определённых байтов для cp1251 (`0x98 → U+FFFD`); тест на символы, которых нет в кодировке; отсутствие внешних зависимостей.

---

## Фаза E4. Минимальный LSP-сервер

### E4.1. Транспорт JSON-RPC и каркас сервера
- **Зависит от:** E3.1
- **Файлы:** `internal/lsp/` (новый), `internal/cli/cli.go` (подкоманда `lsp`)
- **Шаги:**
  1. Подкоманда `prereviewcal lsp` работает через stdio (заголовки `Content-Length`). Поддержать `initialize`, `initialized`, `shutdown`, `exit`, `$/cancelRequest`.
  2. Согласовать `positionEncoding`: предлагать `utf-8`, если клиент поддерживает, иначе использовать `utf-16`. Перевод позиций делать через `textpos`.
  3. Логирование только в stderr или файл (`--log`).
- **Критерии приёмки:** интеграционный тест в процессе: клиент и сервер соединены через `io.Pipe`, сценарий initialize → shutdown.

### E4.2. Синхронизация документов и диагностики
- **Зависит от:** E4.1, E2.2
- **Шаги:**
  1. Обработать `didOpen`, `didChange` (**инкрементальный** режим, `TextDocumentSyncKind.Incremental`), `didClose`, `didSave`.
  2. Хранить буферы в памяти. Применять инкрементальные правки с учётом `positionEncoding`.
  3. Запускать `rules.Process*` в режиме анализа и публиковать `textDocument/publishDiagnostics` с диапазонами из E2.2. Если диапазона нет — подсвечивать всю строку. Для текстов сообщений переиспользовать готовый `Diagnostic.ProblemMessage(lang)` (уже содержит `rus`/`enu` формулировки в настоящем времени). Для правил с `RuleMeta.Unnecessary == true` (`CAL001–CAL003`, `CAL057`, `CAL058`) выставлять `DiagnosticTag.Unnecessary`.
  4. Конфигурацию брать из `.prereviewcal.json`, найденного от корня workspace folder, через существующий `loadConfig`.
  5. Диагностики категории `format` в редакторе **не публиковать** (они уходят в E4.3), но оставить настройку `lsp.showFormatDiagnostics`. `CAL035` (`cleanup`/`lint`) публикуется.
- **Критерии приёмки:** тест: открыть `testdata/cases/all_rules_codeunit/input/...` → получить диагностики с корректными диапазонами в UTF-16 (в файле есть кириллица).

### E4.3. Форматирование
- **Зависит от:** E4.2
- **Шаги:**
  1. `textDocument/formatting`: прогнать только правила категории `format` (CAL030–CAL034 и перенос строк) и вернуть минимальный набор `TextEdit` (diff по строкам между входом и выходом).
  2. `textDocument/rangeFormatting`: ограничить форматирование процедурами и триггерами, которые пересекаются с диапазоном.
- **Критерии приёмки:** результат форматирования совпадает с `fix --only CAL030,CAL031,CAL032,CAL033,CAL034`.

### E4.4. Code actions, планировщик и прогресс
- **Зависит от:** E4.2, E2.4
- **Шаги:**
  1. `textDocument/codeAction`:
     - `quickfix` из `Diagnostic.Fixes`;
     - `source.fixAll.prereviewcal` — все безопасные исправления (эквивалент `fix` без правил категории `refactor`).
  2. Планировщик анализа документа (уровень 1, `Scope=unit|object`): debounce 75 мс после `didChange`, отмена предыдущего прогона через `context.Context`. *(Уровень 2 для `Scope=workspace` — CAL040, CAL041, CAL059–CAL063 — подключается в E8.1, когда появятся `Snapshot` и overlay открытых буферов.)*
  3. Показывать прогресс долгих операций через `$/progress` (`window/workDoneProgress`).
- **Критерии приёмки:** тест: при быстрой серии `didChange` анализ выполняется один раз; отменённые прогоны не публикуют диагностики.

### E4.5. Символы документа
- **Зависит от:** E4.2
- **Шаги:** `textDocument/documentSymbol` возвращает иерархию: объект → секции (FIELDS, KEYS, CONTROLS, …) → поля и элементы с триггерами → CODE → глобальные переменные и процедуры. Использовать `ObjectFile` и `cal.CodeSection`.
- **Критерии приёмки:** тест на таблицу и codeunit из `testdata`.

---

## Фаза E5. Грамматика Tree-sitter

### E5.1. `tree-sitter-cal` — ✅ выполнено (`ba321fe`, `ce865ee`)
- **Зависит от:** — *(независимый Трек 1, можно начинать сразу параллельно с E0–E4)*
- **Файлы:** `editors/tree-sitter-cal/` (`grammar.js`, `src/scanner.c`, `src/parser.c`, `queries/`, `test/corpus/`, `scripts/test-testdata.mjs`), `.github/workflows/go.yml` (добавлена CI-джоба `tree-sitter`)
- **Контекст:** в Zed подсветка, outline, сворачивание, скобки и отступы работают **только** через Tree-sitter. Semantic tokens в Zed по умолчанию выключены. Грамматика должна быть структурной, точный анализ остаётся за Go-сервером. Словари ключевых слов, встроенных функций и триггеров синхронизируются с `internal/cal/builtins.go`, а лексические правила — с `internal/cal/lexer.go`.
- **Шаги:**
  1. Грамматика покрывает:
     - один или **несколько объектов подряд** в одном `.txt`-файле (`OBJECT <Type> <ID> <Name>`);
     - секции `OBJECT-PROPERTIES`, `PROPERTIES`, `FIELDS`, `KEYS`, `FIELDGROUPS`, `CONTROLS`, `DATASET`, `ELEMENTS`, `REQUESTPAGE`, `LABELS`, `MENUNODES`, `CODE`;
     - записи `{ … }` с колоночным форматом;
     - свойства `Name=Value;` (включая многострочные `CaptionML`, `TableRelation`, `CalcFormula`, `Permissions`, `OptionString`);
     - **свойства-триггеры** `OnXxx=[VAR …] BEGIN … END;`;
     - процедуры (`[Attr]`, `LOCAL PROCEDURE Name@ID(...)`, `EVENT`);
     - блоки `VAR` и операторы: `BEGIN/END`, `IF/THEN/ELSE`, `CASE`, `REPEAT/UNTIL`, `WHILE`, `FOR`, `WITH`, `EXIT`;
     - выражения на уровне, достаточном для скобок и подсветки, включая литералы дат/времени (`0D`, `010117D`, `120000T`, `0DT`, `100L`) без конфликта с оператором диапазона `..`;
     - строки `'…'` с экранированием `''`, идентификаторы в кавычках `"…"` с `""`, Unicode-идентификаторы, комментарии **только `//` и вложенные `{ }`** *(комментариев `/* */` в NAV 2017 C/AL нет — они появились только в AL)*;
     - Documentation-триггер `BEGIN { … } END.`;
     - хвост `RDLDATA`..`END_OF_RDLDATA` и `WORDLAYOUT`..`END_OF_WORDLAYOUT` — как непрозрачный блок.
  2. Реализовать внешний сканер **`src/scanner.c`** для контекстно-зависимых токенов:
     - непрозрачные блоки `RDLDATA` (`END_OF_RDLDATA`) и `WORDLAYOUT` (`END_OF_WORDLAYOUT`);
     - корректное разведение вложенных `{ ... }` комментариев внутри C/AL-кода и структурных `{ ... }` в декларативных секциях.
  3. Ключевые слова без учёта регистра.
  4. **Error recovery при живом наборе кода:** якоря восстановления по секциям, `PROCEDURE`, `;` и `END;`, чтобы незакрытый `BEGIN`, недописанный `Rec.`, незакрытая строка `'abc` или незакрытый `{` не ломали подсветку остального файла.
  5. Запросы: `highlights.scm`, `outline.scm`, `brackets.scm`, `indents.scm`, `folds.scm`, `textobjects.scm` (функция = процедура или триггер) и **`injections.scm`** (подсветка встроенного XML внутри `RDLDATA`).
  6. Корпус тестов:
     - сгенерировать прогон по всем `testdata/cases/*/input`, `expected` и `testdata/symbols/*.txt` (0 узлов `ERROR`);
     - добавить отдельный набор тестов на **error recovery** (недописанные выражения/блоки не обваливают парсинг последующих процедур).
- **Критерии приёмки:** `tree-sitter test` зелёный (включая error recovery и мультиобъектные файлы); все файлы из `testdata` парсятся без `ERROR`; парсинг синтетического файла на 347 КБ из E0.1 занимает меньше 100 мс; прогон добавлен в CI (`.github/workflows/go.yml`).
- **Фактический результат:** ABI 14, `tree-sitter test` — **21/21 (100%)**, `testdata` — **59/59 файлов (0 `ERROR`, 0 `MISSING`)**, 388 КБ (400 процедур) парсятся за **47,9 мс**, все 7 `.scm`-запросов валидированы. *(Для E6.1: адаптировать `brackets.scm` и `injections.scm` под схему захватов Zed.)*

---

## Фаза E6. Расширение для Zed

### E6.1. Расширение `editors/zed`
- **Зависит от:** E5.1 (базовая подсветка/outline/фолдинг — сразу), E4.2 (подключение LSP-адаптера)
- **Файлы:** `editors/zed/extension.toml`, `editors/zed/Cargo.toml`, `editors/zed/src/lib.rs`, `editors/zed/languages/cal/{config.toml,*.scm}`, `editors/zed/scripts/install-dev.ps1`
- **Шаги:**
  1. Язык `C/AL`:
     - **не** указывать `path_suffixes = ["txt"]`, чтобы не захватывать все `.txt`; допустимо `path_suffixes = ["cal"]`;
     - задать `first_line_pattern = '^OBJECT\s+(Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query)\s+\d+'` (едино с `objectHeaderRe` в `internal/objectfile/parser.go`);
     - в README описать настройку проекта `file_types` в Zed (глоб на каталог объектов) как альтернативу.
  2. Подключить грамматику из E5.1 и скопировать запросы (`highlights`, `outline`, `brackets`, `indents`, `folds`, `textobjects`, `injections`):
     - в `extension.toml` указать `[grammars.cal]` с `repository = "https://github.com/spesotskiy/preReviewCAL"`, `path = "editors/tree-sitter-cal"` и `rev = "<sha>"`;
     - добавить скрипт `editors/zed/scripts/install-dev.ps1` для локальной разработки (собирает локальный `grammars/cal.wasm` или подставляет локальный путь без проблемы «курица-яйцо» с `rev` в монорепозитории).
  3. Реализовать `language_server_command` (Rust, `zed_extension_api`, подключается после E4.2). Порядок поиска бинарника:
     1. путь из настроек `lsp.prereviewcal.binary.path`;
     2. `prereviewcal` в `PATH`;
     3. штатный `zed::latest_github_release("spesotskiy/preReviewCAL", ...)` — сейчас `.github/workflows/go.yml` публикует **несжатые** бинарники `prereviewcal.exe` (Windows) и `prereviewcal-linux-amd64` (Linux), поэтому в `zed::download_file` использовать `DownloadedFileType::Uncompressed` с этими именами (либо добавить упаковку `.zip` в `.github/workflows/go.yml`, если нужен `DownloadedFileType::Zip`); опционально — прямой URL без авторизации из настроек для закрытого контура *(учитывать ограничение WASM-песочницы Zed: `zed::download_file` не передаёт произвольные заголовки вроде `PRIVATE-TOKEN` для приватного GitLab)*.
  4. README: установка как dev extension (`zed: install dev extension`), пример `settings.json`:
     - `format_on_save`;
     - `code_actions_on_format: { "source.fixAll.prereviewcal": true }`;
     - `semantic_tokens: "combined"` после E11.
- **Критерии приёмки:** этап 1 (после E5.1) — подсветка, outline, фолдинг, отступы и XML в `RDLDATA` работают в Zed на Windows; этап 2 (после E4.2) — ручной сценарий из README с диагностиками, форматированием и quick fix проходит полностью.

---

## Фаза E7. Расширение для VS Code

### E7.1. Тонкий клиент `editors/vscode`
- **Зависит от:** E4.2
- **Файлы:** `editors/vscode/` (`package.json`, `src/extension.ts`, `syntaxes/cal.tmLanguage.json`)
- **Шаги:**
  1. Язык `cal` с `firstLine` (тот же regex, что в E6.1).
  2. Минимальная TextMate-грамматика: ключевые слова, строки, комментарии, числа, `@ID`. VS Code не использует Tree-sitter, остальное придёт через semantic tokens (E11).
  3. `vscode-languageclient`: запуск `prereviewcal lsp`, путь задаётся в настройке `prereviewcal.serverPath`.
  4. Сборка `.vsix` в CI.
- **Критерии приёмки:** ручной сценарий из README проходит; `npm run compile` и `vsce package` работают.

---

## Фаза E8. Модель рабочего пространства

### E8.1. Снимок проекта и слой открытых буферов
- **Зависит от:** E4.2, E2.5
- **Файлы:** `internal/workspace/` (новый), `internal/objectfile/symbols_dir.go`
- **Шаги:**
  1. `Snapshot` — неизменяемое состояние: файлы с диска плюс открытые буферы (overlay). Каждое изменение создаёт новый снимок, а неизменённые данные переиспользуются.
  2. `WorkspaceIndex` научить сбрасывать отдельные записи (`Invalidate(key)`) при `didChange` буфера и при `workspace/didChangeWatchedFiles`.
  3. Расширить `TableSchema` или ввести `ObjectSymbols`:
     - сигнатуры публичных процедур (параметры, VAR, типы, возвращаемый тип);
     - `OptionString` полей;
     - ключи;
     - издатели и подписчики событий.
  4. Подключить двухуровневый планировщик анализа в LSP: уровень 2 (`Scope=workspace`: CAL040, CAL041, CAL059–CAL063) запускается по `didSave` или после 1,5 с простоя на актуальном `Snapshot` с учётом открытых буферов.
  5. CLI продолжает работать через тот же пакет: снимок без overlay.
- **Критерии приёмки:** гонки отсутствуют (`go test -race ./internal/workspace/...`); изменение поля в открытой несохранённой таблице сразу влияет на CAL059 в другом открытом объекте.

### E8.2. Поиск символов по проекту и кэш индекса
- **Зависит от:** E8.1
- **Шаги:**
  1. `workspace/symbol`: поиск объектов по типу, ID и имени (`t36`, `Sales Header`, `cu80`), а также по публичным процедурам. Это замена списка объектов Object Designer.
  2. Кэш индекса на диске в `.prereviewcal/cache/` (gob), ключ — путь, размер, mtime и хэш. Холодный старт на 5000 объектов — не дольше 5 с, тёплый — не дольше 1 с.
- **Критерии приёмки:** бенчмарк холодного и тёплого старта на синтетическом каталоге.

---

## Фаза E9. Инкрементальный анализ (опционально, после E10)

### E9.1. Кэш анализа по процедурам и триггерам
- **Зависит от:** E10.1, E8.1, E2.4
- **Условие запуска:** выполнять только если по бенчмарку `BenchmarkAnalyzeLargeCodeunit` (`ModeAnalyze` из E2.4) и замерам после E4.2 / E10.1 задержка от `didChange` до `publishDiagnostics` на синтетическом файле 388 КБ (`N=400`) всё ещё превышает ~50–80 мс *(после E1.3 даже полный `ProcessDiff` уже 43–48 мс, так что `E9` может не понадобиться вовсе)*.
- **Шаги:**
  1. Единица анализа — процедура или триггер (узел CST из E10.1), ключ кэша — хэш текста единицы, хэш глобальных объявлений объекта и версия зависимых схем.
  2. При `didChange` перепарсить только изменённую единицу; объявления перепарсивать только при изменении секции глобальных `VAR`.
  3. Правила с `Scope=unit` запускать только для изменённых единиц, `Scope=object` — для объекта целиком, по возможности на кэшированных частях.
- **Критерии приёмки:** правка внутри одной процедуры синтетического codeunit на 347 КБ даёт задержку от `didChange` до `publishDiagnostics` меньше 50 мс (без учёта debounce), что подтверждено бенчмарком.

---

## Фаза E10. Синтаксическое дерево и семантика

### E10.1. Синтаксическое дерево без потерь (`internal/syntax`)
- **Зависит от:** E8.1
- **Шаги:**
  1. Дерево для всего объекта, включая секции, записи, свойства, свойства-триггеры, процедуры, операторы и выражения. Пробелы и комментарии хранятся как trivia; `Render(tree) == input` байт в байт.
  2. Восстановление после ошибок: недописанный код даёт узлы `Error/Missing`, а не ошибку на весь файл (сейчас `objectfile.Parse` возвращает `error`).
  3. **Публикация синтаксических диагностик в LSP:** узлы `Error/Missing` (например пропущенная `;` в `FIELDS`/`CONTROLS`, незакрытый `BEGIN`/`}`) сразу публикуются как ошибки в редакторе до запуска `finsql.exe`.
  4. `objectfile.ObjectFile` и `cal.CodeSection` строить как представления поверх дерева, чтобы не переписывать правила сразу.
  5. Удалить временный ручной C/AL-сканер (`elideBodies`, `plainProcHeader`, `nextWord`, `skipTrivia`, `numberEnd`, ~450 строк из `fd0fd06`) из `internal/rules/duplicate_name_rule.go`, переведя fast-path `CAL041` на CST / кэшированный `CodeSection`.
- **Критерии приёмки:** round-trip на всех `testdata` и синтетике; fuzz-тест (`go test -fuzz`) на отсутствие паник; общие тестовые файлы с E5.1; LSP-тест на мгновенную синтаксическую диагностику при сломанной строке в `FIELDS`/`CODE`; дублирующий сканер в `duplicate_name_rule.go` удалён без деградации `ProcessDiffLargeCodeunit`.

### E10.2. Семантическая модель (`internal/semantic`)
- **Зависит от:** E10.1
- **Шаги:**
  1. Binder: области видимости (глобальные, локальные, параметры, Return Value, `Rec`/`xRec`, `CurrPage`, DataItems), разрешение идентификаторов с учётом `WITH`, типы выражений там, где они выводимы (Record n, поля, Option, вызовы процедур по сигнатурам из E8.1).
  2. Перенести `localScope`, `objectSymbols`, `chainRootVar` и `directReceiverInfo` из `internal/rules` в `semantic` с адаптерами.
  3. Перевести на семантическую модель правила CAL001, CAL002, CAL005 и CAL052 (остальные — отдельными задачами).
- **Критерии приёмки:** результаты golden-тестов не изменились; правила больше не вызывают `cal.Lex` сами.

---

## Фаза E11. Навигация и рефакторинг в LSP

### E11.1. Навигация, подсказки, переименование
- **Зависит от:** E10.2
- **Шаги** (каждый пункт можно отдать отдельному агенту):
  1. `textDocument/definition` и `references`: переменные, процедуры (включая `Codeunit.Proc` и `Rec.Proc`), поля таблиц, объекты.
  2. `textDocument/hover`: тип, длина, `OptionString`, `TableRelation`, сигнатура процедуры, текст TextConst.
  3. `textDocument/rename` с проверками: лимит 30 символов, коллизии, конфликт со встроенными функциями (переиспользовать логику CAL010/CAL011/CAL041).
  4. `textDocument/completion`: переменные в области видимости, поля Record, методы встроенных типов (`internal/cal/builtins.go`), имена свойств в FIELDS и CONTROLS.
  5. `textDocument/inlayHint`: имена параметров, числовое значение Option (`Status::Released (1)`).
  6. `textDocument/semanticTokens/full` и `range`: параметры, локальные и глобальные переменные, поля, процедуры, системные функции.
- **Критерии приёмки:** LSP-тесты на каждый метод; ручная проверка в Zed и VS Code.

### E11.2. Редактирующие действия вместо диалогов C/SIDE
- **Зависит от:** E10.2, E4.4
- **Контекст:** при полноценной разработке вне C/SIDE главная рутина — присвоение уникальных `@ID` / `ElementID`, объявление новых переменных/`TextConst` и создание шаблонов объектов/триггеров.
- **Шаги:**
  1. Code Action / автофикс **«Назначить свободные `@ID` / `ElementID`»** для новых переменных, параметров, процедур и `TextConst` (переиспользовать `internal/objectfile/elementids.go` и правила диапазонов ID).
  2. Code Action **«Объявить локальную / глобальную переменную»** (из неразрешённого идентификатора в выражении) и **«Вынести строку в глобальный `TextConst`»** (на базе логики `CAL006`).
  3. Базовые сниппеты / completion-шаблоны для нового объекта (`OBJECT Table|Page|Codeunit|Report ...`) и стандартных триггеров (`OnRun`, `OnValidate`, `OnInsert`, `OnAfterGetRecord`).
- **Критерии приёмки:** LSP-тесты на каждый Code Action, включая проверку отсутствия коллизий `@ID` и идемпотентность.

---

## Фаза E12. Адаптер finsql

### E12.1. Пакет `finsql` и подкоманды CLI
- **Зависит от:** E3.2
- **Файлы:** `internal/finsql/` (новый), `internal/cli/cli.go`, `internal/config/config.go` (раздел `finsql`)
- **Шаги:**
  1. Конфигурация: `finsql.path`, `servername`, `database`, `ntauthentication`, `username` (без пароля в конфиге; пароль берётся из переменной окружения), `navservername`, `navserverinstance`, `navservermanagementport`, `synchronizeschemachanges`, `encoding` (по умолчанию `cp866`; задокументировать различие с существующим корневым `encoding` — кодировкой файлов в репозитории), `compileOnSave`.
  2. Команды finsql: `importobjects` (`file`, `importaction`, `synchronizeschemachanges`), `compileobjects` (`filter`), `exportobjects` (`file`, `filter`), обязательно с `logfile`. **Параметры сверить с документацией NAV 2017** и зафиксировать ссылку в коде.
  3. Конвейер импорта:
     1. Прочитать файл в UTF-8.
     2. (опционально) Обновить `Date`, `Time`, `Modified=Yes` в `OBJECT-PROPERTIES` **только во временном файле** перед импортом (не засорять рабочий файл в Git лишними diff-ами при каждой компиляции).
     3. Проверить символы, которых нет в целевой кодировке (`codec.Encode`); при ошибке — диагностика с позицией.
     4. Записать временный файл строго в `cp866` (или `finsql.encoding`), с окончаниями строк **`\r\n` и без UTF-8 BOM**.
     5. Перед запуском удалить старые `logfile` и `navcommandresult.txt`; выполнить `importobjects` (`importaction=overwrite`) и затем `compileobjects` с фильтром `Type=…;ID=…`.
     6. Определять статус **строго по `navcommandresult.txt` и `logfile`** (exit code `finsql.exe` ненадёжен и часто равен `0` даже при ошибках компиляции). Парсер логов должен поддерживать **обе локали клиента NAV (`rus`/`enu`)** и привязывать ошибки к процедуре/триггеру по имени, если точный номер строки в `.txt` не указан.
  4. Экспорт: `exportobjects` → декодирование из `cp866` → UTF-8 с нормализацией `\r\n` (без порчи Git-истории) → запись по шаблону `fileNaming`.
  5. Подкоманды CLI: `prereviewcal finsql import|compile|export <files|filter>`. Результат записывается в `.prereviewcal/compile/<Type><ID>.json` (сообщения, объект, процедура или строка, если удалось определить; время; код возврата).
  6. Выполнение строго по одной операции (finsql блокирует БД), с таймаутом и отменой (завершение процесса).
- **Критерии приёмки:** unit-тесты разбора логов на сохранённых примерах (добавить в `testdata/finsql/`); тест конвейера с подменой бинарника finsql (фейковый exe или скрипт через переменную `PREREVIEWCAL_FINSQL`).

### E12.2. Интеграция finsql в LSP
- **Зависит от:** E12.1, E4.4
- **Шаги:**
  1. Code action `Compile in NAV` на заголовке `OBJECT` (code actions работают в Zed; `workspace/executeCommand` там поддержан ограниченно, поэтому не полагаться только на него).
  2. `compileOnSave`: ставить в очередь компиляцию сохранённого объекта.
  3. Сервер следит за `.prereviewcal/compile/*.json`, поэтому результаты запуска из tasks Zed или VS Code тоже попадают в редактор. Публиковать их как диагностики с `source = "finsql"`.
  4. Прогресс показывать через `$/progress`, при новой компиляции того же объекта отменять предыдущую.
  5. Документация: пример `tasks.json` для Zed и VS Code с вызовом `prereviewcal finsql compile $ZED_FILE` / `${file}`.
- **Критерии приёмки:** LSP-тест с фейковым finsql: code action → диагностики `finsql` появились; повторная компиляция без ошибок их очищает.

---

## Открытые решения (требуют подтверждения владельца проекта)

| # | Вопрос | Решение / предложение по умолчанию |
|---|---|---|
| 1 | Где публиковать бинарник сервера для автоскачивания в Zed и VS Code | **GitHub Releases** (`spesotskiy/preReviewCAL`, уже собирается в `.github/workflows/go.yml`); для закрытого контура — открытый внутренний HTTP-URL без авторизации (WASM-песочница Zed не передаёт `PRIVATE-TOKEN`) |
| 2 | Разрешены ли внешние Go-зависимости (`x/text`, LSP-библиотека) | Нет; свои реализации, пока они меньше ~300 строк |
| 3 | Кодировка файлов в репозитории | UTF-8 без BOM (как сейчас), `cp866` + `\r\n` без BOM только на границе с `finsql` |
| 4 | Обновлять ли `Date/Time/Modified` в `OBJECT-PROPERTIES` | Только во временном файле при импорте через `finsql` (не засорять Git-diff рабочего файла); обновление в рабочем файле — опционально |
| 5 | Хранить ли `editors/` в этом репозитории | **Принято:** да, монорепозиторий `preReviewCAL/editors/` (общий корпус тестов + локальный `install-dev.ps1` для обхода `rev` при разработке в Zed) |
| 6 | Публиковать ли расширение Zed в общем каталоге | Нет, внутренняя установка как dev extension |

---

## Справка: факты о редакторах, на которые опирается план

Факты проверены на декабрь 2026 г.; при расхождении с вашей версией редактора приоритет у документации редактора.

- **Zed:**
  - подсветка, outline, отступы и сворачивание — только Tree-sitter;
  - LSP semantic tokens поддерживаются, но по умолчанию выключены (`semantic_tokens: "off" | "combined" | "full"`);
  - у расширений нет своего UI и webview; расширения пишутся на Rust и компилируются в WASM через `zed_extension_api`;
  - `tasks.json` не превращает вывод в диагностики (нет problem matchers), поэтому все ошибки должны приходить по LSP;
  - поддержка не-UTF-8 кодировок (включая cp866/cp1251) появилась в декабре 2025.
- **VS Code:**
  - подсветка через TextMate плюс semantic tokens (включены по умолчанию);
  - есть webview, problem matchers и `files.encoding` для каждого языка.
- **LSP:** позиции по умолчанию в UTF-16, `positionEncoding` можно согласовать начиная с LSP 3.17.
