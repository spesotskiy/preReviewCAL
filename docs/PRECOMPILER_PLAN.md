# План реализации «быстрого пред-компилятора» C/AL (PreReviewCAL)

Документ описывает архитектуру, набор правил, инварианты и волновой план реализации статического пред-компилятора C/AL для **Microsoft Dynamics NAV 2017** с учётом распараллеливания через `$delegate` в изолированных `worktree`.

---

## 1. Цель и границы (Scope)

**Цель:** ловить **70–80% типовых ошибок компиляции и импорта `finsql.exe`** локально за миллисекунды — как в **VS Code (LSP Tier-1 / Tier-2)**, так и в **CLI (`check`, `gitlab-review`)**, без запуска C/SIDE.

### Что входит (In Scope)

| Код | Имя (`RuleMeta.Name`) | Scope | Уровень | Суть проверки |
|---|---|---|---|---|
| `CAL085` | `syntax-errors` | `unit` | `error` | Подключение уже готового CST-парсера `internal/syntax` в CLI (`check` / `gitlab-review`) без дублирования с LSP `SYNTAX` |
| `CAL080` | `unresolved-identifier` | `workspace` | `error` | Необъявленные переменные, несуществующие поля/процедуры у известных объектов (`Recv.Member`), вызов `LOCAL PROCEDURE` снаружи, неизвестные значения `Option::Val` |
| `CAL081` | `call-signature` | `workspace` | `error` | Неверное число аргументов пользовательской процедуры, передача не-lvalue в `VAR`-параметр, несовместимый тип аргумента, использование `void`-процедуры в выражении |
| `CAL082` | `type-mismatch` | `workspace` | `error` | Несовместимые типы в `:=` / `+=` / `-=` / `*=` / `/=`, не-`Boolean` в `IF` / `WHILE` / `UNTIL`, несовместимый `EXIT(expr)`, недопустимые типы в `FOR` |
| `CAL083` | `decl-integrity` | `object` | `error` | Проверки целостности объявлений **на всём файле** (вне diff): дубли имён переменных/параметров/процедур, дубли `@ID`, дубли ID/имён полей в `FIELDS`, лимиты длины NAV 2017 (имена и `Code`/`Text` в таблицах) |
| `CAL072` | `event-contract` | `workspace` | `error` | Закрывает задачу №09 из `rules-roadmap.md`: существование издателя `[EventSubscriber]` (для известных объектов и несистемных событий), совпадение имён, типов и `VAR` параметров подписчика и издателя |
| `CAL084` | `metadata-refs` | `workspace` | `error` | Проверка ссылок в метаданных: несуществующие поля в `KEYS`, несуществующие поля в `TableRelation` и `CalcFormula` (для известных таблиц) |

В связке с уже существующими правилами (`CAL040`, `CAL041`, `CAL060`, `CAL062`, `CAL063`) это покрывает основную массу повседневных ошибок, на которых падает `finsql.exe`.

### Что осознанно НЕ входит (Out of Scope)

- Рефлексия `.NET` (`DotNet`), `Automation`, `OCX` (типы, перегрузки, свойства сборок).
- Полный справочник перегруженных сигнатур всех встроенных системных функций NAV (в первой итерации проверяются сигнатуры пользовательских процедур + уже работающие `Record.GET`, `CALCFIELDS`, `STRSUBSTNO`).
- Полный разбор выражений внутри `SourceExpr`, `CaptionClass` и сложных `WHERE`-фильтров `CalcFormula` (только существование таблицы/поля).
- Проверки лицензии NAV, прав доступа и синхронизации SQL-схемы — остаются за `finsql.exe`.

---

## 2. Ключевые инварианты и политика «0 ложных срабатываний»

1. **Все новые правила строго read-only (`Fixable: false`, `Fixed: false`).** Они никогда не меняют байты файла и не ломают существующие golden-тесты `testdata/cases` и `fix`.
2. **Принцип консервативности (Zero False Positives by design):**
   - Нет схемы объекта в `WorkspaceIndex` (`Schema == nil`) → проверка пропускается молча.
   - Активный `WITH` с неизвестной схемой (`unknownWith`) → неквалифицированные идентификаторы в области этого `WITH` не помечаются как неизвестные.
   - Типы `DotNet`, `Automation`, `OCX`, `Variant`, `RecordRef`, `FieldRef`, `KeyRef` и выражения с неизвестным типом → не флагаются.
   - Коллизия имени пользовательской процедуры со встроенной функцией NAV (`EVALUATE`, `ROUND`, `FORMAT`, `COUNT` и т.д.) → пропускается, если вызов может относиться к builtin.
3. **Обязательная поддержка реалий NAV 2017 (источники FP, если их забыть):**
   - Виртуальные/системные таблицы `2000000001..` (`Object`, `Date`, `Integer`, `File`, `AllObj`, `AllObjWithCaption`, `Field`, `Key`, `Session`, `Active Session`, `User`, `Company`, `Event Subscription` и др.).
   - Системные квалификаторы и глобальные объекты: `Rec`, `xRec`, `CurrFieldNo`, `CurrPage`, `CurrReport`, `CurrXMLport`, `RequestOptionsPage`, `DATABASE::`, `CODEUNIT::`, `PAGE::`, `REPORT::`, `XMLPORT::`, `QUERY::`, `TABLE::`, `FORM::`, `TEXTENCODING::`, `TRANSACTIONTYPE::`, `CLIENTTYPE::`, `EXECUTIONMODE::`, `REPORTFORMAT::`, `OBJECTTYPE::`, `DATACLASSIFICATION::`, `TABLECONNECTIONTYPE::`, `SECURITYFILTER::`, `ACTION::`.
   - Методы встроенных системных типов (`File`, `InStream`, `OutStream`, `Dialog`, `BigText`, `RecordRef`, `FieldRef`, `KeyRef`, `TestPage`, `TestRequestPage`, `Query`, `Report`, `Page`, `XMLport`, `Codeunit`, `CurrPage`, `CurrReport`, `CurrXMLport`).
   - Элементы `ELEMENTS` в `XMLport` (`VariableName=...`), метки `LABELS` в `Report`, именованные контролы `CONTROLS` в `Page` (`CurrPage.<Control>.PAGE.<Proc>()`).
   - Точные лимиты NAV 2017: **30 символов** для имён объектов и полей таблиц, **128 символов** для переменных, параметров и процедур; `Code[1..250]` / `Text[1..250]` в секции `FIELDS` (при безлимитном `Text` в `VAR`).
4. **Обратная совместимость CLI и конфига:**
   - Существующие команды (`check`, `fix`, `gitlab-review`) и все тесты `testdata/cases` и `internal/cli` должны оставаться зелёными.
   - `CGO_ENABLED=0`, без добавления внешних Go-зависимостей.
   - Не изменять `editors/zed/` и `editors/tree-sitter-cal/` (согласно `AGENTS.md`); изменения UX в LSP зафиксировать в `docs/ZED_SYNC.md`.
5. **Производительность:**
   - В `internal/rules/engine.go` Pass 10 строить `semantic.Bind(finalObj, ws)` **один раз** (лениво, только если включено хотя бы одно из `CAL080`–`CAL082`) и переиспользовать единый `*semantic.Model`.
   - `CAL083` (`ScopeObject`) и `CAL085` (`ScopeUnit`) работают в LSP Tier-1 мгновенно; `CAL072`, `CAL080`, `CAL081`, `CAL082`, `CAL084` (`ScopeWorkspace`) работают в LSP Tier-2 по debounce и при наличии `WorkspaceIndex`.
6. **Нулевые пересечения файлов внутри каждой параллельной волны:**
   - Каждое правило в Волне 2 создаёт **строго свои 3 файла**: `internal/rules/cal0XX_<name>.go`, `internal/rules/cal0XX_<name>_test.go`, `internal/i18n/catalog_cal0XX.go` (благодаря `init()` + `registerCatalog(...)` в `internal/i18n` не возникает конфликтов в общих файлах).
   - Общие файлы (`config.go`, `registry.go`, `engine.go`, `symbols_dir.go`, `binder.go`, `resolve.go`, `diagnostics.go`) изменяются только в выделенных шагах синхронизации/интеграции.

---

## 3. Граф зависимостей волн

```mermaid
flowchart TD
    subgraph W1["Волна 1: Фундамент справочников и метаданных (параллельно, 3 worktree)"]
        W1_1["W1.1 Виртуальные таблицы NAV\ninternal/objectfile/virtual_tables.go"]
        W1_2["W1.2 Системные типы, методы и enum\ninternal/cal/system_types.go"]
        W1_3["W1.3 Экстракторы метаданных\ninternal/objectfile/precompile_meta.go"]
    end

    SYNC1["Синхронизация 1 (оркестратор)\nИнтеграция W1 в semantic/objectfile +\nрегистрация CAL072, CAL080–CAL085 в config/registry"]

    subgraph W2["Волна 2: Правила пред-компилятора (параллельно, 6 worktree)"]
        W2_1["W2.1 CAL080\nunresolved-identifier"]
        W2_2["W2.2 CAL081\ncall-signature"]
        W2_3["W2.3 CAL082\ntype-mismatch"]
        W2_4["W2.4 CAL083\ndecl-integrity"]
        W2_5["W2.5 CAL072\nevent-contract"]
        W2_6["W2.6 CAL084\nmetadata-refs"]
    end

    subgraph W3["Волна 3: CLI SYNTAX, связывание и документация"]
        W3_1["W3.1 CAL085\nsyntax-errors в CLI + дедуп в LSP"]
        W3_2["W3.2 Интеграция в engine.go,\nLSP Tier-1/2, .prereviewcal.json"]
        W3_3["W3.3 Документация\nRULES_EXAMPLES.md, rules-roadmap.md, ZED_SYNC.md"]
    end

    W4["Волна 4: Калибровка Zero-FP на базе NAV 2017,\nперформанс, финальные проверки и PR"]

    W1_1 --> SYNC1
    W1_2 --> SYNC1
    W1_3 --> SYNC1

    SYNC1 --> W2_1
    SYNC1 --> W2_2
    SYNC1 --> W2_3
    SYNC1 --> W2_4
    SYNC1 --> W2_5
    SYNC1 --> W2_6

    W2_1 --> W3_2
    W2_2 --> W3_2
    W2_3 --> W3_2
    W2_4 --> W3_2
    W2_5 --> W3_2
    W2_6 --> W3_2
    SYNC1 --> W3_1
    W3_1 --> W3_2
    W3_2 --> W3_3
    W3_3 --> W4
```

*(Примечание: `W3.1` не зависит от Волны 2 и может выполняться **параллельно с Волной 2** как 7-я независимая подзадача, либо сразу после `SYNC1`.)*

---

## 4. Детальный план по волнам и распределение моделей (`$delegate`)

### Волна 1 — Фундамент справочников и метаданных (3 параллельные подзадачи)

| ID | Подзадача | Модель (`variant`) | Почему эта модель | Разрешённые файлы |
|---|---|---|---|---|
| **W1.1** | Реестр виртуальных и системных таблиц NAV 2017 (`2000000001..`) | `ember` (`high`) | Однотипный декларативный справочник структур `*TableSchema` с полями, типами, `OptionString` и PK; оптимально по цене и скорости | `internal/objectfile/virtual_tables.go`, `internal/objectfile/virtual_tables_test.go` |
| **W1.2** | Справочник методов системных типов, глобалов и триггерных событий NAV 2017 | `ember` (`high`) | Структурированный каталог по шаблону `internal/cal/builtins.go` без сложной алгоритмики | `internal/cal/system_types.go`, `internal/cal/system_types_test.go` |
| **W1.3** | Экстракторы расширенных метаданных (`XMLport` elements, `Report` labels, `Page` controls, `LocalProcs`, `EventPublishers`) | `deepseek` (`high`) | Парсинг нетривиальных текстовых секций NAV 2017 с учётом кавычек, многострочных свойств и краевых случаев | `internal/objectfile/precompile_meta.go`, `internal/objectfile/precompile_meta_test.go` |

#### Контракты Волны 1

* **W1.1 (`internal/objectfile/virtual_tables.go`):**
  - Экспортировать `IsVirtualTableID(id int) bool` (`id >= 2000000000`) и `LookupVirtualTable(id int) *TableSchema`.
  - Включить ключевые виртуальные/системные таблицы NAV 2017: `2000000001` (Object), `2000000004` (Permission Set), `2000000005` (Permission), `2000000006` (Company), `2000000007` (Date), `2000000009` (Session), `2000000022` (File), `2000000026` (Integer), `2000000028` (Table Information), `2000000029` (System Object), `2000000038` (AllObj), `2000000041` (Field), `2000000053` (Access Control), `2000000058` (AllObjWithCaption), `2000000063` (Key), `2000000071` (Object Metadata), `2000000110` (Active Session), `2000000120` (User), `2000000121` (User Property), `2000000136` (Table Metadata), `2000000138` (Page Metadata), `2000000140` (Event Subscription).
  - Возвращаемые `*TableSchema` неизменяемы и потокобезопасны (инициализация один раз через `sync.Once`).
  - Тесты: проверка полей, типов, `OptionValues` и PK для `Integer`, `Date`, `Object`, `AllObjWithCaption`, `Field`, `User`; негативные кейсы (несуществующий ID, обычный ID `18` → `nil`).

* **W1.2 (`internal/cal/system_types.go`):**
  - Экспортировать:
    - `IsSystemTypeMethod(baseType, method string) bool` — методы `File`, `InStream`, `OutStream`, `Dialog`, `BigText`, `RecordRef`, `FieldRef`, `KeyRef`, `Variant`, `CurrPage`, `CurrReport`, `CurrXMLport`, `Query`, `Report`, `Page`, `XMLport`, `Codeunit`, `TestPage`, `TestRequestPage`, `FilterPageBuilder`, `Text`, `Code`, `Date`, `Time`, `DateTime`, `Duration`, `GUID`.
    - `SystemMethodReturnType(baseType, method string) string` — известные типы возврата для методов системных типов (для `CAL081`/`CAL082`).
    - `IsSystemQualifier(name string) bool` — `DATABASE`, `CODEUNIT`, `PAGE`, `FORM`, `REPORT`, `XMLPORT`, `QUERY`, `TABLE`, `TEXTENCODING`, `TRANSACTIONTYPE`, `CLIENTTYPE`, `EXECUTIONMODE`, `REPORTFORMAT`, `OBJECTTYPE`, `DATACLASSIFICATION`, `TABLECONNECTIONTYPE`, `SECURITYFILTER`, `ACTION`, `TESTPERMISSIONS`, `FIELDCLASS`, `FIELDTYPE`.
    - `IsImplicitGlobalVar(objectType, unitName, ident string) (baseType string, ok bool)` — `CurrFieldNo` (`Integer` в таблицах и их триггерах), `RequestOptionsPage` (`Page` в `Report`/`XMLport`).
    - `IsStandardTriggerEvent(objectType, eventName string) bool` — системные платформенные события таблиц (`OnBeforeInsertEvent`, `OnAfterInsertEvent`, `OnBeforeModifyEvent`, `OnAfterModifyEvent`, `OnBeforeDeleteEvent`, `OnAfterDeleteEvent`, `OnBeforeRenameEvent`, `OnAfterRenameEvent`, `OnBeforeValidateEvent`, `OnAfterValidateEvent`) и страниц (`OnOpenPageEvent`, `OnClosePageEvent`, `OnAfterGetRecordEvent`, `OnAfterGetCurrRecordEvent`, `OnNewRecordEvent`, `OnInsertRecordEvent`, `OnModifyRecordEvent`, `OnDeleteRecordEvent`, `OnQueryClosePageEvent`, `OnBeforeActionEvent`, `OnAfterActionEvent`, `OnBeforeValidateEvent`, `OnAfterValidateEvent`).
  - Тесты: позитивные + негативные (невалидные методы на типе, регистронезависимость, `CurrFieldNo` в Table vs Codeunit).

* **W1.3 (`internal/objectfile/precompile_meta.go`):**
  - Экспортировать структуры и функции:
    - `XMLportElementDecl { Name string; SourceType string; TableID int }` и `ExtractXMLportElements(obj *ObjectFile) []XMLportElementDecl`.
    - `ExtractReportLabels(obj *ObjectFile) []string`.
    - `PageControlDecl { Name string; PagePartID int }` и `ExtractPageControls(obj *ObjectFile) []PageControlDecl`.
    - `ExtractLocalProcNames(obj *ObjectFile) map[string]bool`.
    - `ExtractEventPublishersMap(obj *ObjectFile) map[string]EventPublisherInfo` (включает и `LOCAL` издателей, ключ — `strings.ToLower(name)`).
  - Тесты на реальных форматах экспорта NAV 2017 (`XMLport` с `SourceType=Table`/`Text`/`Field` и `VariableName`, `Report` с `LABELS`, `Page` с `PagePartID` и `Name`, `Codeunit` с `LOCAL [Integration] PROCEDURE` и обычной `LOCAL PROCEDURE`, негативные/пустые секции).

---

### Синхронизация 1 (оркестратор, без субагента)

После приёмки W1.1–W1.3 оркестратор интегрирует фундамент единым чистым коммитом:
1. В `internal/objectfile/symbols_dir.go`:
   - Добавить в `TableSchema`: `LocalProcs map[string]bool`, `EventPublishers map[string]EventPublisherInfo`, `IsVirtual bool`.
   - Заполнять их в `SchemaFromObject` через `ExtractLocalProcNames` и `ExtractEventPublishersMap`.
   - В `WorkspaceIndex.LookupObject`: при отсутствии таблицы в индексе и `indexType == "Table"` — возвращать `LookupVirtualTable(id)`.
2. В `internal/semantic/` (`types.go`, `symbols.go`, `resolve.go`, `binder.go`, `expr.go`):
   - Добавить в `ObjectSymbols`: `XMLportElements`, `ReportLabels`, `PageControls`.
   - В `resolveIdentifier`: учитывать `CurrFieldNo`/`RequestOptionsPage`, `XMLportElements`, `ReportLabels`, системные квалификаторы (`cal.IsSystemQualifier`), и сохранять `UnknownWith bool` на `Reference` (чтобы `CAL080` точно знал, когда неквалифицированный идентификатор находится внутри неразрешённого `WITH`).
   - В `resolveMemberValue`: учитывать `cal.IsSystemTypeMethod(recv.BaseType, name)`, `CurrPage.<Control>` (и `.PAGE`), возвращать флаг/ссылку на `LocalProcs` или метод `IsLocalMember(schema, name)` для `CAL080`.
   - Добавить на `semantic.Model` удобный read-only хелпер `UnitByBodyStart` / `ResolvedUnit` (уже есть `Units` + `References`).
3. В `internal/config/config.go` и `internal/config/registry.go`:
   - Добавить константы и `RuleMeta` для `CAL072`, `CAL080`, `CAL081`, `CAL082`, `CAL083`, `CAL084`, `CAL085`.
   - **Контракт по умолчанию (`enabled`):** до завершения калибровки на стандартной базе NAV 2017 (Волна 4) включить правила в `config.Default()` с проверкой отсутствия регрессий в существующих тестах `internal/cli` и `internal/rules`; если какой-либо synthetic-тест в `internal/cli` ломается на игрушечном фрагменте, зафиксировать это явно (либо исправить политику включения, либо актуализировать только тестовый конфиг — не меняя `testdata/cases`).
4. Прогнать `go build ./...`, `go vet ./...`, `go test ./... -count=1` и закоммитить базу для Волны 2.

---

### Волна 2 — Правила пред-компилятора (6–7 параллельных подзадач, 0 пересечений файлов!)

Каждая подзадача экспортирует чистую точку входа для `engine.go` (не редактируя сам `engine.go`), собственный i18n-каталог и исчерпывающий набор позитивных + негативных тестов.

| ID | Правило | Модель (`variant`) | Почему эта модель | Разрешённые файлы |
|---|---|---|---|---|
| **W2.1** | `CAL080` (`unresolved-identifier`) | `deepseek` (`high`) | Сложная семантическая логика (`semantic.Model`, `WITH`, поля, `LOCAL`, `Option::`, системные объекты) и большой набор анти-FP сценариев | `internal/rules/cal080_unresolved.go`, `internal/rules/cal080_unresolved_test.go`, `internal/i18n/catalog_cal080.go` |
| **W2.2** | `CAL081` (`call-signature`) | `haiku` (`high`) | Жёсткий контракт совместимости типов и `VAR`-аргументов, чистота диффа, сильные негативные тесты на коллизии с builtin и перегрузки | `internal/rules/cal081_call_signature.go`, `internal/rules/cal081_call_signature_test.go`, `internal/i18n/catalog_cal081.go` |
| **W2.3** | `CAL082` (`type-mismatch`) | `deepseek` (`high`) | Анализ границ выражений в `:=`, `IF`/`WHILE`/`UNTIL`, `EXIT`, `FOR` и полная матрица неявных преобразований типов C/AL NAV 2017 | `internal/rules/cal082_type_mismatch.go`, `internal/rules/cal082_type_mismatch_test.go`, `internal/i18n/catalog_cal082.go` |
| **W2.4** | `CAL083` (`decl-integrity`) | `haiku` (`high`) | Строгие лимиты NAV 2017, аккуратная дедупликация с `CAL041`, точные спаны на объявлениях | `internal/rules/cal083_decl_integrity.go`, `internal/rules/cal083_decl_integrity_test.go`, `internal/i18n/catalog_cal083.go` |
| **W2.5** | `CAL072` (`event-contract`) | `haiku` (`high`) | Жёсткий контракт сверки `[EventSubscriber]` с издателем, обработка `VAR`, типов, служебных параметров и системных триггерных событий | `internal/rules/cal072_event_contract.go`, `internal/rules/cal072_event_contract_test.go`, `internal/i18n/catalog_cal072.go` |
| **W2.6** | `CAL084` (`metadata-refs`) | `ember` (`high`) | Шаблонная валидация `Keys`, `TableRelation` и `CalcFormula` поверх уже существующих структур `objectfile` | `internal/rules/cal084_metadata_refs.go`, `internal/rules/cal084_metadata_refs_test.go`, `internal/i18n/catalog_cal084.go` |
| **W2.7** *(может идти в Волне 2 параллельно!)* | `CAL085` (`syntax-errors`) | `haiku` (`high`) | Контракт адаптера `syntax.Parse` → `rules.Diagnostic` с поддержкой `diffscope`, `Line`, `Start`/`End` и чистых i18n-сообщений | `internal/rules/cal085_syntax.go`, `internal/rules/cal085_syntax_test.go`, `internal/i18n/catalog_cal085.go` |

#### Сигнатуры и контракты правил Волны 2

1. **`CAL080` (`runUnresolvedIdentCheck(model *semantic.Model, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic`):**
   - `RefUnqualified` с `ref.Symbol == nil && !ref.Builtin && !ref.UnknownWith`:
     - Пропустить, если `obj` имеет `SourceTable > 0`, но его схема не загружена (`LookupTableSchema == nil`), т.к. идентификатор может быть неявным полем `Rec`.
     - Пропустить системные квалификаторы перед `::` (`DATABASE::`, `CODEUNIT::`, `TEXTENCODING::` и т.д.).
     - Иначе → ошибка `unknown identifier '%s'`.
   - `RefMember` (`Recv.Member`):
     - Проверять только если `ref.Receiver != nil && ref.Receiver.Schema != nil` (схема получателя точно известна!) и базовый тип не `DotNet`/`Automation`/`OCX`/`Variant`.
     - Если `ref.Symbol == nil && !ref.Builtin`:
       - Если `ref.Receiver.Schema.LocalProcs[ref.Lower]` → ошибка `procedure '%s' is LOCAL in %s %d and cannot be called externally`.
       - Иначе → ошибка `unknown member '%s' on %s %d (%s)`.
   - `RefOptionMember` (`X::Val`):
     - Если `ref.Receiver != nil && EqualFold(ref.Receiver.BaseType, "Option") && len(ref.Receiver.OptionValues) > 0 && ref.Symbol == nil` → ошибка `unknown option value '%s'`.
   - Учитывать `fscope` (`ModeSkip`, `ModePartial` по изменённым строкам тела).
   - Негативные тесты (обязательно): `Integer.Number`, `Date."Period Start"`, `CurrFieldNo`, `DotNetVar.AnyMethod()`, `WITH UnknownRec DO Field := 1`, `XMLport` element variable, `Report` label, `CurrPage.SubPage.PAGE.Refresh()`, `Rec.FINDSET()`.

2. **`CAL081` (`runCallSignatureCheck(model *semantic.Model, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic`):**
   - Для каждого вызова (`RefCall`), разрешившегося в `SymProcedure` с известной сигнатурой (своя процедура из `model.Symbols.ProcSignatures` или внешняя из `Receiver.Schema.ProcSignatures`):
     - Если имя совпадает с builtin (`cal.IsGlobalBuiltin`/`cal.IsRecordMethod`) и процедура локальная/своя, использовать осторожную проверку (не ругаться на валидный вызов системной функции, например `EVALUATE(x, s)` при наличии своей 4-аргументной `Evaluate`).
     - Проверить число аргументов (`len(args) != len(sig.Params)`).
     - Для каждого аргумента `k`:
       - Если `param.IsVar && !semantic.IsVarArgAssignable(argToks)` → ошибка передачи не-lvalue в `VAR`-параметр.
       - Вывести тип аргумента через `model.TypeOfExpression`; если оба типа известны и `!semantic.TypesCompatibleForParam(argType, paramType)` → ошибка несовместимого типа аргумента.
   - `void`-процедура в контексте значения: если у вызываемой `SymProcedure` пустой `ReturnType` (и `ReturnText == ""`), а вызов стоит справа от `:=`, в условии `IF`/`WHILE`/`UNTIL`, в `EXIT(...)`, в аргументе другого вызова или в бинарном выражении → ошибка `procedure '%s' does not return a value`.
   - Негативные тесты: `Code`↔`Text`, `Integer`↔`Decimal`↔`Option`, `Variant`/`DotNet` аргументы, `ARRAY`-элемент `Arr[i]` и `Rec.Field` как валидные `VAR`-аргументы, процедура с возвращаемым значением, вызов без возврата как отдельный оператор.

3. **`CAL082` (`runTypeMismatchCheck(model *semantic.Model, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic`):**
   - Единая таблица совместимости типов C/AL NAV 2017 (`typesAssignable(lhs, rhs Type) bool` — строже, чем `TypesCompatibleForParam`, или на её основе с учётом: `Boolean` несовместим с `Integer`; `Record X` совместим только с `Record X`, `RecordRef` несовместим с `Record`; `Date` несовместим с `Integer`/`Text`; `Date + Integer` → `Date`, `Date - Date` → `Integer`, `Time + Integer` → `Time`, `DateTime + Duration` → `DateTime`).
   - Проверить 4 конструкции:
     1. Присваивания `:=`, `+=`, `-=`, `*=`, `/=`.
     2. Условия `IF <expr> THEN`, `WHILE <expr> DO`, `UNTIL <expr>`: корень выражения статически известен и не `Boolean` (и не `Variant`/`DotNet`).
     3. `EXIT(expr)`: процедура не имеет return-типа (ошибка «процедура не возвращает значение»), либо тип `expr` несовместим с return-типом.
     4. `FOR <var> := <from> TO/DOWNTO <to> DO`: тип `<var>` не в `{Integer, BigInteger, Option, Char, Byte, Date, Time, Boolean}` или `<from>`/`<to>` несовместимы с `<var>`.
   - Негативные тесты: `DecVar := IntVar`, `CodeVar := TextVar`, `OptVar := 0`, `DateVar := TODAY() + 1`, `IntVar := Date2 - Date1`, `IF Rec.FINDSET() THEN`, `FOR Rec.Type := Rec.Type::A TO Rec.Type::B DO`, пустой `EXIT;` в функции с именованной return-переменной.

4. **`CAL083` (`runDeclIntegrityCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic`):**
   - Работает в **любом режиме** (полный файл, LSP Tier-1, diff).
   - Проверяет:
     1. Дубли имён (без учёта регистра) в глобальных `VAR`, локальных `VAR` каждой процедуры/триггера, параметрах каждой процедуры, именах не-EVENT процедур в `CODE`.
        - *Анти-дубль с `CAL041`:* если `fscope.HasDiff() && cfg.IsRuleEnabled(config.RuleDuplicateName)`, дубли, уже покрытые `CAL041`, пропускаются (чтобы пользователь не получал 2 одинаковые ошибки на одной строке).
     2. Дубли числовых `@ID` переменных/параметров внутри одной процедуры/триггера и глобальных `VAR`/процедур.
     3. Дубли ID или имён полей в секции `FIELDS`.
     4. Лимиты NAV 2017: имя объекта > 30 символов; имя поля в `FIELDS` > 30 символов; имя переменной/параметра/процедуры > 128 символов; поле `Code`/`Text` в `FIELDS` с длиной `<= 0` или `> 250`.
   - Негативные тесты: одноимённые локальные переменные в *разных* процедурах (допустимо), локальная переменная с именем поля таблицы или глобальной (shadowing — не ошибка компиляции), `Text` без длины в `VAR` (валидно в NAV 2017!), переменная длиной 45 символов (валидно в NAV 2017!), `[EventSubscriber]` с одинаковым именем в разных объектах.

5. **`CAL072` (`runEventContractCheck(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic`):**
   - Для каждого `[EventSubscriber(ObjectType, ObjectID, EventName, ElementName, ...)]` в `obj`:
     - Найти целевой объект в `obj` (если подписка на самого себя) или в `ws.LookupObject(...)`. Если целевой объект не найден в индексе → пропустить.
     - Если `cal.IsStandardTriggerEvent(targetType, eventName)` → не требовать объявленного издателя (платформенное событие); при известной схеме таблицы проверить `ElementName` (для `OnBeforeValidateEvent`/`OnAfterValidateEvent` — что такое поле существует в таблице).
     - Иначе искать `eventName` в `targetSchema.EventPublishers`:
       - Если не найден → ошибка «издатель события не найден в целевом объекте».
       - Если найден → сверить каждый параметр подписчика (кроме `Sender` и служебных):
         - параметр с таким именем существует у издателя;
         - `IsVar` совпадает с `IsVar` издателя (при `IsVar` у подписчика без `VAR` у издателя или наоборот — ошибка);
         - базовый тип и `SubtypeID` совместимы.
   - Негативные тесты: подписка на стандартное `OnAfterInsertEvent` с `VAR Rec`, `RunTrigger`; подписка на локального издателя `[Integration]` в том же объекте; подписка с `Sender`; отсутствующий объект в `ws` (молчим); корректное совпадение `VAR` и подмножества параметров (в NAV подписчик имеет право принимать **подмножество** параметров издателя!).

6. **`CAL084` (`runMetadataRefsCheck(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic`):**
   - В `Table`:
     - Каждый ключ в `KEYS`: проверить, что каждое поле ключа существует в `FIELDS` этой таблицы.
     - `TableRelation` (использовать уже распарсенный `TableField.TableRelation`): если целевая таблица разрешена через `ws` (или виртуальная) и указано имя поля — проверить, что это поле существует в целевой таблице.
     - `CalcFormula` (`Lookup(...)`, `Sum(...)`, `Count(...)`, `Min(...)`, `Max(...)`, `Average(...)`, `Exist(...)`): извлечь целевую таблицу и поле (если указано) и при наличии схемы таблицы в `ws` проверить существование поля.
   - Негативные тесты: составной ключ из валидных полей, `TableRelation` без явного поля (по PK), `Count("Sales Line" WHERE (...))` без имени поля, таблица вне `ws` (пропуск), виртуальная таблица в `TableRelation`.

7. **`CAL085` (`runSyntaxCheck(obj *objectfile.ObjectFile, raw []byte, fscope *diffscope.FileScope) []Diagnostic`):**
   - Запускает `syntax.Parse(raw)` (или переиспользует уже переданный `*syntax.Tree`, если есть) и конвертирует `tree.Diagnostics` в `rules.Diagnostic` с кодом `CAL085`, `SeverityError`, точными `Line`, `Start`, `End`.
   - В `diffscope`: если `fscope.HasDiff()`, фильтрует диагностики по `fscope.LineChanged(d.Line)` (либо по затронутым юнитам), чтобы не шуметь на нетронутых строках.
   - Негативные тесты: валидный объект всех 6 типов (`Table`, `Page`, `Codeunit`, `Report`, `XMLport`, `Query`), пустая секция `RDLDATA`, многомерный массив, `Export::OnAfterGetRecord`.

---

### Волна 3 — Интеграция, LSP и документация

| ID | Подзадача | Исполнитель / Модель | Почему | Разрешённые файлы |
|---|---|---|---|---|
| **W3.1** | Интеграция правил в `engine.go` (единый `semantic.Model` на Pass 10), дедупликация `CAL085`/`SYNTAX` в LSP, Tier-1/Tier-2 в `internal/lsp/`, конфиг `.prereviewcal.json`, тесты реестра и сквозные тесты CLI/LSP | Оркестратор или `deepseek` (`high`) | Многофайловая связка общих узлов (`engine.go`, `diagnostics.go`, `workspace_tier2.go`, `registry_test.go`, `cli`), критична производительность и отсутствие дублей | `internal/rules/engine.go`, `internal/rules/registry_test.go`, `internal/lsp/diagnostics.go`, `internal/lsp/workspace_tier2.go`, `.prereviewcal.json`, `internal/rules/precompiler_integration_test.go` |
| **W3.2** | Документация и синхронизация Zed | `ember` (`high`) | Однотипное наполнение документации по шаблонам проекта | `RULES_EXAMPLES.md`, `rules-roadmap.md`, `docs/ZED_SYNC.md` |

Ключевые технические детали интеграции в **W3.1**:
1. В `internal/rules/engine.go` (и для `ModeFix`, и для `ModeAnalyze`):
   - Ленивый `ensureSemantic := func() *semantic.Model` на Pass 10: строится ровно 1 раз, если включено хотя бы одно из `CAL080`, `CAL081`, `CAL082`.
   - Подключить вызовы: `CAL085`, `CAL083`, `CAL084`, `CAL072`, `CAL080`, `CAL081`, `CAL082`.
2. В `internal/lsp/diagnostics.go`:
   - LSP уже публикует мгновенные `SYNTAX`-диагностики через `incSyntaxDiagnostics` (работает даже при битом буфере, когда `objectfile.Parse` падает). Чтобы не было дублей: в `EffectiveConfig` для LSP отключать `CAL085` (оставляя инкрементальный `SYNTAX` источником истины в редакторе), тогда как в CLI `check`/`gitlab-review` работает `CAL085`.
   - `CAL083` (`ScopeObject`) автоматически попадёт в Tier-1; `CAL072`, `CAL080`, `CAL081`, `CAL082`, `CAL084` (`ScopeWorkspace`) автоматически попадут в Tier-2.
3. Сквозной тест `internal/rules/precompiler_integration_test.go`:
   - Проверяет совместную работу всех 7 правил на многофайловом `WorkspaceIndex` (Table + Codeunit + Page + EventSubscriber) в режимах `ModeFix`, `ModeAnalyze`, `ProcessDiff` и CLI `check`.

---

### Волна 4 — Калибровка «0 ложных срабатываний», бенчмарки и PR

Выполняется оркестратором после сборки Волны 3 (при обнаружении крупных кластеров FP — точечная доработка через новый `delegate_task` на `deepseek`/`haiku`):

1. **Полный локальный прогон Go:**
   ```powershell
   go build ./...
   go vet ./...
   go test ./... -count=1
   go test -race ./...
   ```
2. **Прогон по реальной базе NAV 2017 (если доступна локально, по аналогии с `docs/SYNTAX_PARSER_DEBT.md`):**
   ```powershell
   .\prereviewcal.exe check --symbols-dir "<путь_к_objects>" --only CAL072,CAL080,CAL081,CAL082,CAL083,CAL084,CAL085 "<путь_к_objects>"
   ```
   - Зафиксировать сводку по каждому правилу (`количество файлов`, `количество срабатываний`, `топ сообщений`).
   - Все ложные срабатывания на стандартном валидном C/AL NAV 2017 довести до **0** (либо задокументировать единичные реально битые места стандартной базы, если они есть).
3. **Проверка производительности:**
   - Прогнать `go test -bench . ./internal/rules ./internal/semantic ./internal/lsp` (сравнить время `ModeAnalyze` и Tier-2 до/после включения пред-компилятора).
4. **Проверка VS Code расширения** (если затрагивались LSP-контракты): `npm test` в `editors/vscode/`.
5. **Оформление PR, зелёный CI и остановка перед мержем** с отчётом и 10-балльной оценкой подзадач согласно регламенту `delegate`.

---

## 5. Риски и меры снижения

| Риск | Вероятность | Как снижаем |
|---|---|---|
| Ложные срабатывания `CAL080` на редких системных методах, виртуальных таблицах или конструкциях `Page`/`Report`/`XMLport` | Высокая | Вынесенный фундамент (Волна 1), консервативное правило «неизвестная схема = пропуск», обязательная калибровка на 1 002 объектах NAV 2017 в Волне 4 |
| Падение старых тестов `internal/cli` / `internal/rules` из-за мини-фикстур с необъявленными переменными | Средняя | В Синхронизации 1 и W3.1 сразу прогоняем весь `go test ./...`; при необходимости делаем `CAL080`–`CAL082` аккуратно пропускающими неполный контекст или выносим решение по `default enabled` на согласование перед мержем |
| Дублирование диагностик (`CAL041` vs `CAL083` в diff-режиме; LSP `SYNTAX` vs `CAL085`) | Средняя | Явная дедупликация в контрактах W2.4 и W3.1 + отдельные регрессионные тесты |
| Рост времени анализа в LSP Tier-2 и CLI на больших объектах | Средняя | Единый ленивый `semantic.Bind` в Pass 10 + бенчмарки в Волне 4 |

---

## 6. Чек-лист готовности к запуску `$delegate`

- [ ] Согласованы коды правил (`CAL072`, `CAL080`–`CAL085`) и политика включения по умолчанию (`enabled: true` vs опционально).
- [ ] Определён локальный путь к стандартной базе NAV 2017 (если планируется калибровка Zero-FP в Волне 4).
- [ ] Вызван `orchestrator_capabilities` перед первым `delegate_task`, зафиксирована чистая ветка и базовый прогон `go test ./...`.
