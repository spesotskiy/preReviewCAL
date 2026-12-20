# Технический долг парсера синтаксиса: ложные `SYNTAX` на стандартной базе NAV 2017

Документ фиксирует ложные синтаксические диагностики (`SYNTAX`) в `internal/syntax/parser.go`, выявленные при ручной проверке расширения PreReviewCAL в VS Code на стандартной базе Microsoft Dynamics NAV 2017.

> **Статус: все пункты D1–D8 (и 3 дополнительных случая, проявившихся после Волны 1: `FOREACH`, секция `EVENTS`, `IF ... ; ELSE` в `CASE`) закрыты.** Повторный прогон `internal/syntax.Parse` по всем **1 002** объектам `NAVRU2017CU61\objects`: **0 файлов с `SYNTAX`-диагностиками, 0 диагностик, 0 расхождений lossless `Render()`**.

---

## 1. Краткий контекст

- Источник данных: прогон `internal/syntax.Parse` по 1 002 стандартным объектам NAV 2017 из `NAVRU2017CU61\objects`. Результат: **433 файла** с ложными `SYNTAX`-диагностиками, всего **68 002 диагностик**.
- **Исключение (не входит в этот документ):** пустой оператор `;` после `THEN` / `ELSE` / `DO` — 471 срабатывание `expected expression`, например `IF PrinterSelection.GET('',0) THEN;` в `c1 - ApplicationManagement.txt:61`. Эта проблема исправляется отдельным точечным фиксом и в список D1–D8 ниже не включена.
- Все пункты D1–D8 — ложные срабатывания на валидном C/AL из стандартных объектов NAV, а не на пользовательском коде. Количество диагностик по категориям оценено по тексту сообщений прогона; из-за каскадных ошибок после первого ложного срабатывания суммы категорий не обязаны сходиться с итогом 68 002 в точности.

## 2. Сводная таблица приоритетов

| Приоритет | Пункт | Статус | Масштаб (диагностик) | Суть |
|---|---|---|---|---|
| P0 | D1 | ✅ Закрыт | >65 500 (каскад) | Идентификаторы `Code`, `Object` и имена секций в начале строки внутри тела кода/триггеров принимаются за заголовки секций/объектов |
| P0 | D2 | ✅ Закрыт | ~490+ | Многомерные массивы в индексных выражениях `Arr[a, b, c]` не разбираются |
| P1 | D3 | ✅ Закрыт | ~626 | Триггеры XMLport с префиксом направления `Export::` / `Import::` не распознаются как триггеры |
| P1 | D4 | ✅ Закрыт | ~53 800 (с каскадом) | Свойство `ActionList=ACTIONS { ... }` на страницах и многострочные свойства (`DataItemLink`, `RunPageLink`, `WHERE (...)`) с пробелами в именах полей |
| P1 | D5 | ✅ Закрыт | 69 (23 файла × 3) | Отчёты с пустой секцией `RDLDATA` без маркера `END_OF_RDLDATA` |
| P2 | D6 | ✅ Закрыт | 17 (+1 каскадная) | Апостроф в неэкранированном тексте свойства `Description=...` открывает «строку» в лексере |
| P2 | D7 | ✅ Закрыт | 12 (3 файла × 4) | Составная переменная цикла `FOR` вида `Rec.Field` |
| P2 | D8 | ✅ Закрыт | ~20 | Многооператорная ветка `CASE ... ELSE`, `IF ... ; ELSE` внутри `CASE`, и пустые значения свойств (`Permissions=;`, `ToolTipML=;`) |
| P1 | Доп. | ✅ Закрыт | 96 | Цикл `FOREACH <var> IN <expr> DO <stmt>` (72) и секция `EVENTS { }` в XMLport (24), проявившиеся после закрытия D1 |

---

## 3. Подробное описание пунктов технического долга

### D1 (P0). Идентификаторы `Code`, `Object` и имена секций в начале строки внутри тела кода/триггеров

**Масштаб:** >65 500 каскадных диагностик, из них `expected 'OBJECT' at top level` — 65 577, `unexpected token in object` — 171, `unexpected token in CODE section` — 157, `missing 'END'` — 59, `missing '}' to close section PROPERTIES` — 40, `expected '{' after section CODE` — 40, `missing ';' after trigger OnRun` — 35, `missing 'UNTIL' in REPEAT statement` — 2, плюс `Object.GET` / `Object.TESTFIELD` в `t472`.

**Реальные примеры (NAV 2017):**

- `c1016 - Jobs-Send.txt:14` — `Code;` внутри `OnRun`
- `c12 - Gen. Jnl.-Post Line.txt:134` — `Code(GenJnlLine, TRUE);`
- `t1304 - Sales Price and Line Disc Buff.txt:451` — `Code := SalesLineDiscount.Code;`
- `t472 - Job Queue Entry.txt:99-100` — `IF Object.GET("Object Type to Run",'',"Object ID to Run") THEN` / `Object.TESTFIELD(Compiled);`

**Причина в `internal/syntax/parser.go`:** `isSectionNameToken()` (строки 782–787, список `sectionNameSet` — строки 764–780) считает идентификатор именем секции без проверки контекста, а `curAtLineStart()` (строки 673–684) определяет начало строки только по наличию перевода строки в trivia, без учёта отступа. Комбинация этих двух проверок используется как маркер «началась новая секция/объект» в `parseBlock()` (строки 2018–2022), `parseRepeatStmt()` (строки 2204–2208), `parseCaseStmt()` (строки 2409–2413), `parseCodeContents()` (строки 1443–1445), `parseMetadataContents()` (строки 1099–1112), `parseEntry()` (строки 1334–1338), `parseEntryColumn()` (строки 1410–1412) и `parsePropertyValue()` (строки 1265–1267). Поэтому вызов `Code(...)`, присваивание `Code := ...` или доступ `Object.GET(...)` в начале (с отступом) строки внутри `BEGIN…END` ошибочно завершает блок («missing 'END'»), далее `parseObject()` (строки 900–911) и `parseTopLevelError()` (строки 801–817) порождают каскад `expected 'OBJECT' at top level` до конца файла.

**Ожидаемое исправление:** не трактовать слово как заголовок секции/объекта, когда оно является вызовом, присваиванием или доступом к полю. Например, дополнительно проверять следующий значимый токен (`{` для заголовка секции, тип/ID для `OBJECT`), либо не применять проверку начала строки там, где по грамматике вложенность ещё не закрыта (`BEGIN…END`, `REPEAT…UNTIL`, `CASE…END`).

**Критерий проверки:** примеры выше (и весь `NAVRU2017CU61\objects`) разбираются без `SYNTAX`; сохранение диагностик на реально незакрытых `BEGIN`/`END` и на заголовках секций вне тела кода.

---

### D2 (P0). Многомерные массивы в индексных выражениях (`Arr[a, b, c]`)

**Масштаб:** ~490+ диагностик — `missing ';' after statement` — 222, `unexpected token in block` — 197, `missing ']' to close index expression` — 72, `unexpected token in REPEAT` — 6, `missing ')' to close argument list` — 3, плюс часть `expected expression`.

**Реальные примеры:**

- `c1008 - Job Calculate Statistics.txt:214` — `JobLedgAmounts[1 + EntryTypeParm,1 + TypeParm,1 + AmountType::TotalCostLCY] := "Total Cost (LCY)";`
- `c1318 - Trial Balance Mgt..txt:87` — `ValuesArr[Counter,I] := 0;`
- `c5812 - Calculate Standard Cost.txt:837` — `Value[ColIdx::Dev,i] := CalcIndicatorPct(Value[ColIdx::StdCost,i],Value[ColIdx::ActCost,i]);`
- `r82 - Export Budget to Excel.txt:271` — `ExcelBuf.SetCurrent(DimensionRange[1,i],1);`

**Причина в `internal/syntax/parser.go`:** в `parseExprTerm()` разбор постфиксного `[…]` (строки 2603–2614) читает ровно одно выражение через `parseExpr()` и затем ожидает `]`. Запятая при этом является граничным токеном (`isExprBoundaryToken()`, строки 2749–2755), поэтому после первого индекса парсер сообщает `missing ']' to close index expression` и теряет синхронизацию. Для справки: разбор массива как первичного выражения в `parsePrimary()` (строки 2655–2675) список через запятую уже поддерживает — не хватает того же в постфиксном индексе.

**Ожидаемое исправление:** в постфиксном `[…]` читать список выражений через запятую до `]` (как в `parsePrimary()`), сохраняя диагностику `missing ']' …` только при реальном отсутствии закрывающей скобки.

**Критерий проверки:** примеры выше и вложенные многомерные индексы внутри аргументов вызовов разбираются без `SYNTAX`; тесты на `missing ']' to close index expression` для действительно незакрытого индекса сохранены.

---

### D3 (P1). Триггеры XMLport с префиксом направления (`Export::` / `Import::`)

**Масштаб:** ~626 диагностик — `missing ';' before OnBeforePassVariable` — 449, `OnAfterGetRecord` — 60, `OnBeforePassField` — 54, `OnPreXMLItem` — 34, `OnAfterAssignVariable` — 10, `OnAfterAssignField` — 8, `OnBeforeInsertRecord` — 5, `OnAfterInsertRecord` — 4, `OnAfterInitRecord` — 1.

**Реальные примеры:**

- `x1010 - SEPA DD pain.008.001.02.txt:32,64,160` — `Export::OnAfterGetRecord=BEGIN`, `Export::OnBeforePassField=BEGIN`, `Export::OnBeforePassVariable=BEGIN`
- `x1225 - Imp _ Exp Data Exch Def & Map.txt:22,480` — `Import::OnBeforeInsertRecord=BEGIN`, `Import::OnAfterAssignVariable=VAR`
- `x1501 - Import _ Export Workflow.txt:151` — `Import::OnAfterAssignField=VAR`

**Причина в `internal/syntax/parser.go`:** `isTriggerName()` (строки 1078–1081) и `isKnownPropertyName()` (строки 1067–1076) определяют триггер по префиксу `on` у *всего* имени. В `parseMetaItem()` (строки 1154–1191) имя собирается из всех токенов до `=` (строки 1167–1184), поэтому для `Export::OnAfterGetRecord` проверка `isTriggerName(name)` на строке 1185 не срабатывает, и триггер уходит в `parsePropertyValue()`. В `parseEntryColumn()` (строки 1367–1429) быстрый путь свойства требует `=` сразу после первого идентификатора (строки 1369–1373), а с `::` срабатывает только общий путь с диагностикой `missing ';' before …` (строки 1413–1420). Секция `ELEMENTS` целиком разбирается общим механизмом метаданных: `parseSection()` → `parseMetadataContents()` (строки 967–972, 1083–1123), поэтому оба пути (`parseMetaItem` / `parseEntryColumn`) затрагиваются. В итоге тело триггера (`VAR` / `BEGIN…END`) не разбирается как `parseTriggerNode()` (строки 1201–1235).

**Ожидаемое исправление:** при разборе имени свойства/триггера отрезать префикс `Export::` / `Import::` перед проверкой `isTriggerName()` в `parseMetaItem()` и в `parseEntryColumn()` (включая условие быстрого пути на строках 1369–1373), при этом в узле сохранять полное имя с префиксом.

**Критерий проверки:** примеры из XMLport выше разбираются как триггеры (`VAR`-секция и тело `BEGIN…END` — внутри узла триггера) без `SYNTAX`; обычные триггеры без префикса и обычные свойства не затронуты.

---

### D4 (P1). Секции `ACTIONS` / `ActionContainer` на страницах и многострочные свойства `WHERE (...)` с пробелами в именах полей

**Масштаб:** ~200 диагностик — `missing '}' to close entry` — 192 (на `ActionContainer`), `missing ';' before property Date` — 6, `missing ';' before property Subtype` — 2, плюс случай `CalcFormula=Lookup(… WHERE (Object Type=FIELD(…)))` в `t472`.

**Реальные примеры:**

- `p1 - Company Information.txt:52` — `{ 1900000003;0 ;ActionContainer;`
- `r104 - Customer - Detail Trial Bal..txt:198` — `Posting Date=FIELD(Date Filter),`
- `p42 - Sales Order.txt:272` — `Source Subtype=FIELD(Document Type),`
- `t472 - Job Queue Entry.txt:127` — `CalcFormula=Lookup(AllObjWithCaption."Object Caption" WHERE (Object Type=FIELD(Object Type to Run),`

**Причина в `internal/syntax/parser.go`:** две связанные проблемы.

1. Имени `ACTIONS` нет в `sectionNameSet` (строки 764–780), поэтому вложенный блок действий внутри записи страницы не распознаётся как секция. Вместо этого `parseEntry()` (строки 1312–1365) встречает вложенное `{` в начале строки и завершает запись с диагностикой `missing '}' to close entry` (строки 1334–1338); тот же приём в `parseEntryColumn()` (строки 1410–1412) и `parsePropertyValue()` (строки 1257–1264) обрывает значение свойства на открывающей скобке вложенного блока.
2. Многословные имена свойств и многострочные значения: в общем пути `parseEntryColumn()` (строки 1413–1420) и в `parsePropertyValue()` (строки 1268–1275) идентификатор, входящий в `isKnownPropertyName()` (например `Date` — строка 1063 и `Subtype` — строка 1060 в `knownPropertyNames`), после которого следует `=`, трактуется как начало следующего свойства с диагностикой `missing ';' before property …`. Для продолжения многострочного значения `WHERE (…)` на следующей строке и для второго слова имени (`Posting Date=…`, `Source Subtype=…`) это даёт ложное срабатывание.

**Ожидаемое исправление:** поддержать вложенные `ACTIONS` внутри `CONTROLS`/`ActionContainer` (имя секции и разбор вложенных записей вместо обрыва `parseEntry`), а эвристику «следующее свойство» в `parseEntryColumn()`/`parsePropertyValue()` не применять внутри незакрытых скобок многострочного значения и к словам составного имени свойства.

**Критерий проверки:** примеры выше разбираются без `SYNTAX`, дерево страницы содержит вложенные действия; реальные отсутствующие `}` и `;` между свойствами по-прежнему диагностируются.

---

### D5 (P1). Отчёты с пустой секцией `RDLDATA` без маркера `END_OF_RDLDATA`

**Масштаб:** 23 файла × 3 диагностики = 69 — `missing END_OF_RDLDATA`, `missing '}' to close section RDLDATA`, `missing '}' to close object`.

**Реальные примеры:** `r188 - Create Reminders.txt:201`, `r189 - Suggest Reminder Lines.txt:146`, `r190 - Issue Reminders.txt:172`.

**Причина в `internal/syntax/parser.go`:** `parseSection()` для `RDLDATA`/`WORDLAYOUT` вызывает `parseRawLayout()` (строки 951–959), а `parseRawLayout()` (строки 992–1023) ищет маркер конца отдельной строкой через `findRawSentinelEnd()` (строки 1025–1046): строка, целиком равная `END_OF_RDLDATA` после `TrimSpace`. Если секция пустая и маркера нет, поиск доходит до конца файла, диагностика `missing END_OF_RDLDATA` формируется на строке 1001, а `closeSection()` (строки 977–990) добавляет ещё две каскадные диагностики.

**Ожидаемое исправление:** считать пустую секцию `RDLDATA` (только пробельные символы и сразу закрывающая `}`) валидной без маркера, либо останавливать поиск маркера на закрывающей скобке секции.

**Критерий проверки:** три примера выше (и все 23 файла) разбираются без `SYNTAX`; отчёт с непустым `RDLDATA` без `END_OF_RDLDATA` по-прежнему диагностируется.

---

### D6 (P2). Апостроф в неэкранированном тексте свойства `Description=...`

**Масштаб:** 17 диагностик `unclosed string literal` (плюс 1 каскадная `missing ';' before property SubType` в `t5341`).

**Реальные примеры:**

- `t5340 - CRM Systemuser.txt:683` — `Description=User's Yammer login email address }`
- `t5341 - CRM Account.txt:90,197` — `Description=Select the account's primary industry... }`, `Description=... company's website.;`

**Причина в `internal/syntax/parser.go`:** лексер `scanTokenAt()` трактует `'` как начало строки C/AL (строки 274–298) и в мета-режиме без `allowMultiline` закрывает её на конце строки, помечая токен `Unclosed`; диагностика `unclosed string literal` возникает при потреблении такого токена (`unclosedMessage()`, строки 139–152; вызов в `consume()`, строки 597–600). Значение свойства `Description` разбирается обычным `parsePropertyValue()` (строки 1237–1298) без специального режима, поэтому апостроф внутри обычного английского текста (`User's`, `account's`, `company's`) открывает «строку».

**Ожидаемое исправление:** для свободного текста свойства `Description` не начинать строковый токен на апострофе внутри слова/текста значения — сканировать значение до завершающего `;` или `}` на уровне свойства, не передавая `'` лексеру строк.

**Критерий проверки:** примеры выше разбираются без `unclosed string literal`; настоящие незакрытые строки в коде по-прежнему диагностируются.

---

### D7 (P2). Составная переменная цикла `FOR` (`Rec.Field`)

**Масштаб:** 3 файла × 4 диагностики = 12 — `expected ':='`, `expected TO or DOWNTO`, `expected DO`, `expected statement after DO`.

**Реальные примеры:**

- `c230 - GenJnlManagement.txt:123` — `FOR GenJnlTemplate.Type := GenJnlTemplate.Type::General TO GenJnlTemplate.Type::Jobs DO BEGIN`
- `c240 - ItemJnlManagement.txt:126` — `FOR ItemJnlTemplate.Type := ItemJnlTemplate.Type::Item TO ItemJnlTemplate.Type::"Prod. Order" DO BEGIN`
- `c330 - ReqJnlManagement.txt:115` — `FOR ReqWkshTmpl.Type := ReqWkshTmpl.Type::"Req." TO ReqWkshTmpl.Type::Planning DO BEGIN`

**Причина в `internal/syntax/parser.go`:** `parseForStmt()` (строки 2266–2314) читает ровно один `TokIdent`/`TokQuotedIdent` как переменную цикла (строки 2271–2276) и далее ожидает `:=` (строки 2277–2283). Для `GenJnlTemplate.Type` следующим токеном оказывается `.`, что запускает каскад из четырёх диагностик до конца оператора.

**Ожидаемое исправление:** читать левую часть `FOR` как lvalue-цепочку: идентификатор (или кавычечный идентификатор), далее повторяющиеся `.поле` (и при необходимости индекс `[…]`), и только после этого ожидать `:=`.

**Критерий проверки:** три примера выше разбираются без `SYNTAX`; обычный `FOR I := … TO … DO` и ошибочный `FOR` без `:=` по-прежнему разбираются/диагностируются как раньше.

---

### D8 (P2). Краевые случаи `CASE`-веток и значений свойств (`#All`, `DataCaptionFields`)

**Масштаб:** ~20 диагностик — `expected ':' after CASE label` — 15, `missing ';' after CASE arm` — 2, `expected property value after '='` — 3.

**Реальные примеры:**

- Ветки `CASE`: `c5830 - Calc. Availability Overview.txt:1052`, `t130 - Incoming Document.txt:719-721`, `t246 - Requisition Line.txt:2480-2482` (формы меток/веток в этих местах не укладываются в текущий разбор `parseCaseStmt()`)
- `p7 - Customer Price Groups.txt:54` — `ApplicationArea=#All;`
- `t27 - Item.txt:12` — `DataCaptionFields=No.,Description;`

**Причина в `internal/syntax/parser.go`:** две точки.

1. `parseCaseStmt()` (строки 2382–2483) разбирает ветки как список меток-выражений через запятую с обязательным `:` (строки 2431–2453) и требует `;` после тела ветки (строки 2470–2479). Формы в указанных файлах не проходят эту схему и получают `expected ':' after CASE label` / `missing ';' after CASE arm`.
2. Диагностика `expected property value after '='` формируется только в `parsePropertyValue()` (строки 1288–1296) при `!consumedValue`. Отдельной обработки значений с префиксом `#` и списков полей через запятую (`DataCaptionFields=No.,Description;`) в разборе свойств нет, поэтому такие значения требуют отдельной проверки по трём указанным местам.

**Ожидаемое исправление:** уточнить формы меток/веток по трём файлам `CASE` и поддержать их в `parseCaseStmt()`; в `parsePropertyValue()` явно поддержать значения свойств вида `#All` и списки через запятую, не меняя поведение для пустого значения после `=`.

**Критерий проверки:** все указанные файлы и строки разбираются без `SYNTAX`; отсутствующие `:`/`;` в `CASE` и пустое значение свойства по-прежнему диагностируются.

---

## 4. Как перепроверить после закрытия долга

Критерий закрытия — все три условия одновременно:

1. **0 ложных `SYNTAX`-диагностик на полном прогоне `Parse` по `NAVRU2017CU61\objects`** (1 002 объекта). Перепроверка выполняется тем же способом, что и исходный прогон: `internal/syntax.Parse` по каждому файлу, подсчёт диагностик с кодом `SYNTAX` по файлам и сообщениям. Любой остаточный случай должен быть либо классифицирован новой записью в этом документе, либо признан реально битым синтаксисом стандартной базы (с отдельным обоснованием).
2. **Unit-тесты на каждую категорию D1–D8** — минимум один позитивный тест на каждый приведённый реальный пример (валидный C/AL из NAV 2017 не даёт `SYNTAX`) в дополнение к существующим тестам `internal/syntax`.
3. **Негативные тесты сохранены:** реально сломанный синтаксис (незакрытые `BEGIN`/`END`, `}` секций и записей, `]` индекса, `:`/`;` в `CASE`, пустые значения свойств, отсутствующие `END_OF_RDLDATA` в непустом `RDLDATA`, незакрытые строки в коде) по-прежнему даёт `SYNTAX`-диагностики.

Отдельно перепроверяется, что точечный фикс пустого оператора `;` после `THEN`/`ELSE`/`DO` (см. раздел 1) не включён в счёт ложных диагностик этого документа и что его регрессия не возвращает 471 срабатывание `expected expression`.

---

## 5. Итог закрытия

- **Волна 1 (`internal/syntax/parser_code_debt_test.go`):** закрыты `D1`, `D2`, `D7` и многооператорный `CASE ... ELSE` (`D8`).
- **Волна 2 (`internal/syntax/parser_meta_debt_test.go`):** закрыты `D3` (`Export::`/`Import::` триггеры XMLport), `D4` (`ActionList=ACTIONS { ... }` и многострочные `DataItemLink`/`RunPageLink`), `D5` (пустые `RDLDATA`/`WORDLAYOUT`), `D6` (апострофы в `Description=...`), `D8` (`IF ... ; ELSE` в `CASE` и пустые значения свойств `Permissions=;`/`ToolTipML=;` — при разборе выяснилось, что `expected property value after '='` относилась именно к пустой строке перед `ApplicationArea`/`DataCaptionFields`), а также `FOREACH` и секция `EVENTS`.
- **Полный прогон `NAVRU2017CU61\objects`:** `total=1002, files_with_diags=0, total_diags=0, render_mismatches=0`.
