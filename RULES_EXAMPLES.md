# Примеры исполнения правил PreReviewCAL

Правила с пометкой «только warning» не изменяют код. В примерах комментарии `//` обозначают:
- **НАРУШЕНИЕ** — что нарушает правило;
- **Исправлено** — результат автоисправления;
- **НЕ трогать** — корректный код или исключение.

## Сводная таблица

| Правило | Что делает | Тесты |
|---|---|---|
| [CAL001](#cal001) | Удаляет неиспользуемые локальные переменные, пустые `VAR`-блоки, пустые триггеры и неиспользуемые пустые `LOCAL PROCEDURE`; `warning` на comment-only триггеры/процедуры | [rules_test.go](internal/rules/rules_test.go#L24), [empty_trigger_test.go](internal/rules/empty_trigger_test.go), [empty_proc_test.go](internal/rules/empty_proc_test.go) |
| [CAL002](#cal002) | Удаляет неиспользуемые глобальные переменные | [rules_test.go](internal/rules/rules_test.go#L24), [cal002_unused_global](testdata/cases/cal002_unused_global/input/p50002%20-%20Unused%20Global%20Page.txt) |
| [CAL003](#cal003) | Неиспользуемый параметр — только warning; издатели событий исключены | [rules_test.go](internal/rules/rules_test.go#L124), [events_rules_test.go](internal/rules/events_rules_test.go) |
| [CAL004](#cal004) | Переносит локальные `TextConst` в глобальный `VAR` | [rules_test.go](internal/rules/rules_test.go#L24), [textconst_rule_test.go](internal/rules/textconst_rule_test.go) |
| [CAL005](#cal005) | Удаляет `WITH ... DO`, квалифицирует ссылки по схеме из `--symbols-dir` | [rules_test.go](internal/rules/rules_test.go#L24), [with_strict_test.go](internal/rules/with_strict_test.go) |
| [CAL006](#cal006) | Выносит текстовые литералы выражений в глобальные `TextConst<N>Err/Qst/Msg` | [textconst_rule_test.go](internal/rules/textconst_rule_test.go), [hardcoded_textconst](testdata/cases/hardcoded_textconst/input/c50041%20-%20Hardcoded%20TextConst.txt) |
| [CAL010](#cal010) | Суффикс `L` у локальных переменных; >30 символов — только warning; защита от конфликта с builtin; `excludePattern` (`TEST/`) | [rules_test.go](internal/rules/rules_test.go#L159), [builtin_conflict_test.go](internal/rules/builtin_conflict_test.go), [suffix_exclude_test.go](internal/rules/suffix_exclude_test.go) |
| [CAL011](#cal011) | Суффикс `P` у параметров; `[EventSubscriber]` — только warning; издатели событий исключены; `excludePattern` (`TEST/`) | [rules_test.go](internal/rules/rules_test.go#L143), [events_rules_test.go](internal/rules/events_rules_test.go), [suffix_exclude_test.go](internal/rules/suffix_exclude_test.go) |
| [CAL012](#cal012) | Приводит регистр идентификаторов к объявлению | [rules_test.go](internal/rules/rules_test.go#L24), [cal012_identifier_casing](testdata/cases/cal012_identifier_casing/input/c50012%20-%20Identifier%20Casing.txt) |
| [CAL013](#cal013) | Добавляет префикс Temp временным локальным Record | [cal013_temp_test.go](internal/rules/cal013_temp_test.go) |
| [CAL014](#cal014) | Проверяет суффикс глобальной TextConst по её использованию | [cal014_textconst_suffix_test.go](internal/rules/cal014_textconst_suffix_test.go) |
| [CAL015](#cal015) | Опциональный автофикс (AL AA0021): стабильная сортировка локальных объявлений `VAR` по группам типов | [cal015_var_order_test.go](internal/rules/cal015_var_order_test.go) |
| [CAL020](#cal020) | Добавляет `()` к вызовам без аргументов, убирает у `EXIT()`; типобезопасен и не трогает DotNet/Automation/OCX | [rules_test.go](internal/rules/rules_test.go#L24), [dotnet_guard_test.go](internal/rules/dotnet_guard_test.go), [type_safe_methods_test.go](internal/rules/type_safe_methods_test.go) |
| [CAL021](#cal021) | Удаляет избыточные скобки без склейки токенов | [rules_test.go](internal/rules/rules_test.go#L24), [parens_rules_test.go](internal/rules/parens_rules_test.go) |
| [CAL022](#cal022) | Указывает значение RunTrigger при пропущенном аргументе | [record_calls_test.go](internal/rules/record_calls_test.go) |
| [CAL023](#cal023) | Убирает вложенный STRSUBSTNO в простых сообщениях | [cal023_subst_test.go](internal/rules/cal023_subst_test.go) |
| [CAL024](#cal024) | Подставляет имя объекта вместо числового ID в вызовах | [cal024_ids_test.go](internal/rules/cal024_ids_test.go) |
| [CAL025](#cal025) | Опциональный автофикс (AL AA0448): `FIELDNAME`→`FIELDCAPTION` и `TABLENAME`→`TABLECAPTION` в аргументах `ERROR`/`MESSAGE`/`CONFIRM` | [cal025_captions_test.go](internal/rules/cal025_captions_test.go) |
| [CAL030](#cal030) | Отступы блоков (`+2`), выравнивание маркеров `<<`/`>>`, лимит 132 символа и переносы строк | [indentation_rules_test.go](internal/rules/indentation_rules_test.go), [line_wrap_test.go](internal/rules/line_wrap_test.go) |
| [CAL031](#cal031) | Размещение `IF`/`THEN`/`ELSE`, `CASE`, `REPEAT`, разделение `;`, многострочный `IN [...]`, снятие лишних `BEGIN...END` | [control_flow_format_test.go](internal/rules/control_flow_format_test.go), [begin_end_cleanup_test.go](internal/rules/begin_end_cleanup_test.go) |
| [CAL032](#cal032) | Пробелы вокруг операторов, запятых, скобок и inline-комментариев `{...}` | [spacing_rules_test.go](internal/rules/spacing_rules_test.go) |
| [CAL033](#cal033) | Ключевые слова и встроенные функции в UPPERCASE; защита DotNet, полей объекта и конфликтов builtin | [dotnet_guard_test.go](internal/rules/dotnet_guard_test.go), [builtin_conflict_test.go](internal/rules/builtin_conflict_test.go), [type_safe_methods_test.go](internal/rules/type_safe_methods_test.go) |
| [CAL034](#cal034) | Убирает двойные `;;`, лишние пустые строки (в т.ч. у `BEGIN`/`END`) и пустые ветки / пустой `CASE` | [blank_lines_format_test.go](internal/rules/blank_lines_format_test.go), [case_cleanup_test.go](internal/rules/case_cleanup_test.go) |
| [CAL035](#cal035) | Удаляет отдельные `{...}`-блоки, закомментированный `//`-код и пустые пары маркеров `<<`/`>>` | [comments_rules_test.go](internal/rules/comments_rules_test.go) |
| [CAL040](#cal040) | Уникальность числовых ID объектов, секций и `@anchor` после git-слияний (`--priority-ref`) | [cal040_test.go](internal/cli/cal040_test.go), [uniqueness_test.go](internal/uniqueness/uniqueness_test.go) |
| [CAL041](#cal041) | Уникальность имён в области видимости после git-слияний (только diff-режим; опция `renameSuffix`) | [cal041_test.go](internal/rules/cal041_test.go) |
| [CAL050](#cal050) | Только warning (AL AA0131): несовпадение числа плейсхолдеров `%1..%99` (и `#1###` в `STRSUBSTNO`) и аргументов в `STRSUBSTNO`/`ERROR`/`MESSAGE`/`CONFIRM` | [cal050_placeholders_test.go](internal/rules/cal050_placeholders_test.go) |
| [CAL051](#cal051) | Проверяет скобки в `CALCDATE`, опционально исправляет подтверждённые формулы ENU | [cal051_calcdate_test.go](internal/rules/cal051_calcdate_test.go) |
| [CAL052](#cal052) | Диагностика (AL AA0181, AA0233, LC0081) — `FINDSET`/`FIND` без `NEXT`, `GET`/`FINDFIRST`/`FINDLAST` с `NEXT`, сравнения `COUNT()` с нулём и неиспользуемый `FINDFIRST` вместо `ISEMPTY()`; опциональный автофикс — только для сравнений `COUNT()` с нулём | [cal052_record_access_test.go](internal/rules/cal052_record_access_test.go) |
| [CAL053](#cal053) | Только warning (AL LC0008): фильтр-операторы (`..`, `*`, `\|`, `&`, `<`/`>`, ведущий `@`) в `SETRANGE` вместо `SETFILTER` | [cal053_setrange_test.go](internal/rules/cal053_setrange_test.go) |
| [CAL054](#cal054) | Только warning (AL AA0224): число опций в `OptionCaptionML` не совпадает с `OptionString` | [cal054_option_caption_test.go](internal/rules/cal054_option_caption_test.go) |
| [CAL055](#cal055) | AA0207: `[EventSubscriber]` без `LOCAL` автоисправляется (вставка `LOCAL`); LC0073: `Handled`/`IsHandled` издателя — по `VAR`, только warning | [cal055_events_test.go](internal/rules/cal055_events_test.go) |
| [CAL056](#cal056) | Только warning (AL LC0002): `COMMIT()` без поясняющего комментария | [cal056_commit_test.go](internal/rules/cal056_commit_test.go) |
| [CAL057](#cal057) | Только warning (AL AA0228): неиспользуемая `LOCAL PROCEDURE` | [cal057_unused_local_proc_test.go](internal/rules/cal057_unused_local_proc_test.go) |
| [CAL058](#cal058) | Только warning (AL AA0136): недостижимый код после безусловного `EXIT`/`ERROR(...)` | [cal058_unreachable_test.go](internal/rules/cal058_unreachable_test.go) |
| [CAL059](#cal059) | Только warning (AL AA0139): возможное усечение `Text`/`Code` при присваивании или `VALIDATE` | [cal059_string_truncation_test.go](internal/rules/cal059_string_truncation_test.go) |
| [CAL060](#cal060) | Только warning (AL AA0211): `CALCFIELDS`/`SETAUTOCALCFIELDS` только по `FlowField` или `BLOB` | [cal060_calcfields_test.go](internal/rules/cal060_calcfields_test.go) |
| [CAL061](#cal061) | Только warning (AL LC0044): несовместимость типов или длин полей при `TRANSFERFIELDS` | [cal061_transferfields_test.go](internal/rules/cal061_transferfields_test.go) |
| [CAL062](#cal062) | Только warning (AL LC0074): прямая запись (`:=`, `+=`, `VALIDATE`) в `FlowFilter`-поле | [cal062_flowfilter_assign_test.go](internal/rules/cal062_flowfilter_assign_test.go) |
| [CAL063](#cal063) | Только warning (AL LC0075): число, типы и длина аргументов `Record.GET()` против первичного ключа | [cal063_record_get_test.go](internal/rules/cal063_record_get_test.go) |
| [CAL068](#cal068) | Только warning — маски с плейсхолдерами в SETFILTER | [record_calls_test.go](internal/rules/record_calls_test.go) |
| [CAL069](#cal069) | Только warning — поле короче связанного поля TableRelation | [cal069_relation_test.go](internal/rules/cal069_relation_test.go) |
| [CAL070](#cal070) | Только warning (AL LC0017): прямая запись в `FlowField` без поясняющего комментария | [cal070_flowfield_assign_test.go](internal/rules/cal070_flowfield_assign_test.go) |
| [CAL071](#cal071) | Только warning — запуск триггера на временной записи | [record_calls_test.go](internal/rules/record_calls_test.go) |
| [CAL072](#cal072) | Только диагностика (`error`, без автоисправления; AL LC0065): контракт `[EventSubscriber]` против издателя — существование издателя, параметры, `VAR` и типы | [cal072_event_contract_test.go](internal/rules/cal072_event_contract_test.go) |
| [CAL073](#cal073) | Только warning (AL LC0071): сброс `VAR`-параметра `IsHandled` в `[EventSubscriber]` (`:= FALSE` или `CLEAR`) | [cal073_ishandled_reset_test.go](internal/rules/cal073_ishandled_reset_test.go) |
| [CAL074](#cal074) | Действие Page без обработчика и RunObject | [cal074_empty_action_test.go](internal/rules/cal074_empty_action_test.go) |
| [CAL080](#cal080) | Только диагностика (`error`, без автоисправления): неразрешённые идентификаторы, члены известных схем, вызовы `LOCAL`-процедур извне и неизвестные значения `Option` | [cal080_unresolved_test.go](internal/rules/cal080_unresolved_test.go) |
| [CAL081](#cal081) | Только диагностика (`error`, без автоисправления): сигнатуры пользовательских вызовов — число аргументов, `VAR`-аргументы, несовместимые типы и void-процедура как значение | [cal081_call_signature_test.go](internal/rules/cal081_call_signature_test.go) |
| [CAL082](#cal082) | Только диагностика (`error`, без автоисправления): доказуемо несовместимые типы в присваиваниях, условиях, `EXIT` и заголовках `FOR` | [cal082_type_mismatch_test.go](internal/rules/cal082_type_mismatch_test.go) |
| [CAL083](#cal083) | Только диагностика (`error`, без автоисправления): целостность объявлений — дубли имён и `@ID`, дубли полей, лимиты длин имён NAV 2017 и длин `Code`/`Text`-полей | [cal083_decl_integrity_test.go](internal/rules/cal083_decl_integrity_test.go) |
| [CAL084](#cal084) | Только диагностика (`error`, без автоисправления): ссылки на поля в `KEYS`, `TableRelation` и `CalcFormula` таблицы против объявленных `FIELDS` | [cal084_metadata_refs_test.go](internal/rules/cal084_metadata_refs_test.go) |
| [CAL085](#cal085) | Только диагностика (`error`, без автоисправления): синтаксические ошибки CST-парсера `internal/syntax` (CLI-путь `check`/`gitlab-review`) | [cal085_syntax_test.go](internal/rules/cal085_syntax_test.go) |

---

## 1. Переменные, параметры и `WITH` (CAL001–CAL015)

<a id="cal001"></a>
### CAL001 — неиспользуемые локальные переменные, пустые триггеры и процедуры

Удаляет неиспользуемые локальные переменные и опустевшие `VAR`-блоки:

**Исходный код:**

```cal
    OnRun=VAR
            UnusedTrigVarL@1000 : Integer;   // НАРУШЕНИЕ: переменная не используется
          BEGIN
    ...
    VAR
      UsedVarL@1000 : Integer;               // НЕ трогать: используется в теле
      UnusedVarL@1001 : Text[50];            // НАРУШЕНИЕ: не используется
      UnusedLocalTxt@1002 : TextConst 'ENU=Never used';  // НАРУШЕНИЕ: не используется
```

**Исправленный код:**

```cal
    OnRun=BEGIN          // Исправлено: пустой VAR-блок удалён вместе с последней переменной
    ...
    VAR
      UsedVarL@1000 : Integer;
```

<a id="cal001-empty-triggers"></a>
#### Пустые триггеры

Удаляет пустое свойство триггера целиком (`OnValidate=...;`, `OnPostXMLport=...;`) в секциях `FIELDS`, `PROPERTIES` и `ELEMENTS`, если в нём нет кода, комментариев и переменных (изначально или после очистки другими правилами).

- **Исключения:** `OnLookup` (пустой триггер добавляет кнопку `...` в UI) и `OnRun` в Codeunit.
- Инлайн-свойства склеиваются через `;`; лишняя `;` перед `}` удаляется.
- В diff-режиме удаляются только полностью обрабатываемые триггеры.

**Исходный код:**

```cal
  PROPERTIES
  {
    OnDelete=BEGIN                    // НАРУШЕНИЕ: пустой триггер — удалить целиком
             END;

    OnInsert=BEGIN                    // НЕ трогать: есть код
               TotalL := 1;
             END;

    OnRename=BEGIN                    // НЕ трогать: есть комментарий (+ warning)
               // explanatory comment stays
             END;

    OnLookup=BEGIN                    // НЕ трогать: исключение OnLookup
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        ;OnValidate=VAR
                                                                  UnusedL@1000 : Integer;  // удалится -> триггер опустеет
                                                                BEGIN
                                                                END;
                                                    CaptionML=ENU=Entry No. }
```

**Исправленный код:**

```cal
  PROPERTIES
  {
    OnInsert=BEGIN
               TotalL := 1;
             END;

    OnRename=BEGIN
               // explanatory comment stays
             END;

    OnLookup=BEGIN
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        ;CaptionML=ENU=Entry No. }
```

<a id="cal001-empty-procs"></a>
#### Пустые и comment-only процедуры

- **Глобальная `PROCEDURE`** с пустым телом или только комментариями — остаётся + `warning`.
- **`LOCAL PROCEDURE`** без исполняемого кода: если на неё нет ссылок — удаляется целиком (каскадно, с последующей очисткой освободившихся глобалов `CAL002`); если ссылки есть — остаётся + `warning`.
- **Исключения:** издатели и подписчики событий (`[Integration]`/`[Business]`/`[IntegrationEvent]`/`[BusinessEvent]`/`[EventSubscriber]`), `[Test]`, `*Handler`-атрибуты, `EVENT`-процедуры, `OnLookup` и `OnRun` в Codeunit.
- В diff-режиме нетронутые процедуры не удаляются и не предупреждаются.

**Тесты:** [cal001_unused_local](testdata/cases/cal001_unused_local/input/c50001%20-%20Unused%20Local%20Var.txt), [empty_trigger_test.go](internal/rules/empty_trigger_test.go), [empty_proc_test.go](internal/rules/empty_proc_test.go)

---

<a id="cal002"></a>
### CAL002 — неиспользуемые глобальные переменные

В редакторе используйте Quick Fix для удаления глобальной переменной. Fix All пропускает CAL002 даже при `lsp.fixScope: "file"`. Команда `prereviewcal fix` по-прежнему применяет правило.

**Исходный код:**

```cal
    VAR
      UsedInVisibleGlobal@1002 : Boolean INDATASET;  // НЕ трогать: используется
      UnusedGlobal@1003 : Decimal;                   // НАРУШЕНИЕ: не используется
      UnusedGlobal2@1004 : Code[20];                 // НАРУШЕНИЕ: не используется
```

**Исправленный код:**

```cal
    VAR
      UsedInVisibleGlobal@1002 : Boolean INDATASET;  // Исправлено: неиспользуемые удалены
```

**Тесты:** [cal002_unused_global](testdata/cases/cal002_unused_global/input/p50002%20-%20Unused%20Global%20Page.txt), [rules_test.go](internal/rules/rules_test.go#L24)

---

<a id="cal003"></a>
### CAL003 — неиспользуемый параметр (только warning)

Параметры не удаляются автоматически (это меняет сигнатуру) — выдаётся только `warning`.

```cal
    PROCEDURE Calculate@1(AmountP@1000 : Decimal;     // НЕ трогать: используется
                          UnusedParamP@1001 : Integer) Result : Decimal;  // НАРУШЕНИЕ: warning
    BEGIN
      Result := AmountP * 2;
    END;
```

Издатели событий NAV 2017 (`[Integration]`, `[Business]`, `[IntegrationEvent]`, `[BusinessEvent]`) полностью исключены; для `[EventSubscriber]` выдаётся только `warning` (подробнее см. [события NAV 2017](#cal003-cal011-nav2017)).

**Тесты:** [cal003_unused_param](testdata/cases/cal003_unused_param/input/c50003%20-%20Unused%20Param.txt), [rules_test.go](internal/rules/rules_test.go#L124), [events_rules_test.go](internal/rules/events_rules_test.go)

---

<a id="cal004"></a>
### CAL004 — локальные `TextConst` в глобальный `VAR`

**Исходный код (в процедуре):**

```cal
    VAR
      ConfirmMsg@1005 : TextConst 'ENU=Proceed with %1?;RUS=Продолжить для %1?';  // НАРУШЕНИЕ
      TotalQty@1006 : Decimal;                                                    // НЕ трогать
```

**Исправленный код (в глобальном `VAR`, `@ID` перенумерован):**

```cal
    VAR
      UsedGlobal@1001 : Integer;
      ConfirmMsg@1002 : TextConst 'ENU=Proceed with %1?;RUS=Продолжить для %1?';  // Исправлено
```

При переносе суффикс локальных переменных (`CAL010.suffix`, по умолчанию `L`) снимается, если перед ним строчная буква или цифра (`BirthDateErrL` -> `BirthDateErr`, но не `InvalidXML`), а ссылки в теле переименовываются. Идентичная глобальная `TextConst` переиспользуется без дубликата; при конфликте имени выдаётся `warning` без автопереноса.

**Тесты:** [cal004_local_textconst](testdata/cases/cal004_local_textconst/input/c50004%20-%20Local%20TextConst.txt), [textconst_rule_test.go](internal/rules/textconst_rule_test.go)

---

<a id="cal005"></a>
### CAL005 — удаление `WITH ... DO`

<a id="cal005-strict"></a>
При включённом `CAL005` обязателен `--symbols-dir` (или `symbolsDir` в `.prereviewcal.json`, относительный путь резолвится от папки конфига). `WITH` раскрывается **только** если цель резолвится в схему объекта (поля таблиц и публичные процедуры всех объектов) и каждый идентификатор внутри блока классифицирован. При неизвестной схеме или неизвестном идентификаторе блок не трогается и выдаётся `warning`.

- Системные enum-типы NAV 2017 (`ACTION`, `DATATYPE`, `TRANSACTIONTYPE`, `TESTPERMISSIONS` и др.) перед `::` не префиксируются.
- Option-поля цели `WITH` префиксируются и перед `::` (`"Entry Type"::Sale` -> `ItemLedgEntryL."Entry Type"::Sale`).
- Собственные поля текущего объекта внутри `WITH` не блокируют раскрытие и остаются без префикса.

**Исходный код:**

```cal
      WITH ItemLedgEntryL DO BEGIN       // НАРУШЕНИЕ: WITH запрещена
        SETRANGE("Item No.", ItemNoP);
        SETRANGE(Open, TRUE);
        IF FINDSET() THEN
          REPEAT
            TotalQtyL += Quantity;       // TotalQtyL — локальная, НЕ трогать
          UNTIL NEXT() = 0;
      END;

      WITH ItemLedgEntryL DO             // однострочный WITH тоже раскрывается
        TotalQtyL += "Remaining Quantity";

      WITH UnknownRec DO                 // НЕ раскрывать: таблицы нет в --symbols-dir (+ warning)
        TotalQtyL += Quantity;
```

**Исправленный код:**

```cal
      ItemLedgEntryL.SETRANGE("Item No.", ItemNoP);
      ItemLedgEntryL.SETRANGE(Open, TRUE);
      IF ItemLedgEntryL.FINDSET() THEN
        REPEAT
          TotalQtyL += ItemLedgEntryL.Quantity;
        UNTIL ItemLedgEntryL.NEXT() = 0;

      TotalQtyL += ItemLedgEntryL."Remaining Quantity";

      WITH UnknownRec DO
        TotalQtyL += Quantity;
```

**Тесты:** [cal005_no_with](testdata/cases/cal005_no_with/input/c50005%20-%20No%20With.txt), [with_strict_test.go](internal/rules/with_strict_test.go), [review_fixes_test.go](internal/rules/review_fixes_test.go)

---

<a id="cal006"></a>
<a id="cal006-hardcoded-textconst"></a>
### CAL006 — строковые литералы в глобальные `TextConst`

Поднимает текстовые литералы выражений в глобальные `TextConst<N><Suffix>` с суффиксом по контексту вызова:
- `ERROR` / `FIELDERROR` -> `Err`;
- `CONFIRM` -> `Qst`;
- `MESSAGE` / `STRSUBSTNO` / `STRMENU` / `DIALOG.*` и прочие выражения -> `Msg`.

Одинаковые пары `(значение, суффикс)` дедуплицируются, а идентичная существующая глобальная `TextConst` переиспользуется. Экранирование соответствует C/SIDE NAV 2017 (`"..."` только при `;`, `=`, `"` или крайних пробелах; удвоение `'`).

Не выносятся:
- литералы без пробелов (`''`, `'OPEN'`, `'NAV-46640'`, `'GTD_REVERT'`);
- коды без строчных букв (`'SOME CODE 5'`) и чисто шаблонные строки (`'%1 %2 - %3'`);
- метки `CASE`, операнды сравнений (`=`/`<>`/`<`/`>`/`<=`/`>=`), диапазоны `..` и списки `IN [...]`;
- технические контексты: `SETFILTER`, `SETRANGE`, 3-й аргумент `FORMAT`, `CALCDATE`, `DELCHR`, `CONVERTSTR`, `STRPOS` и исключения конфига.

Параметры секции `textConst` в `.prereviewcal.json`: `languages` (по умолчанию `["ENU","RUS"]`), `skipTestCodeunits` (по умолчанию `true`), `excludeFunctions` (в т.ч. префиксные маски вроде `ASSERT.*`), `excludePatterns` (по умолчанию SQL-запросы и строки, начинающиеся с `{`/`[`/`"`).

**Исходный код:**

```cal
      IF DocNoP = '' THEN
        ERROR('Document number is missing');             // НАРУШЕНИЕ -> Err
      MESSAGE('Processed %1 documents for total %2', 5, TotalL);  // НАРУШЕНИЕ -> Msg
      IF CONFIRM('Continue with next batch?', FALSE) THEN         // НАРУШЕНИЕ -> Qst
        MESSAGE('Continuing now %1', DocNoP);
      ERROR('Document number is missing');               // дубликат -> переиспользует Err
      DocNoP := FORMAT(TotalL, 0, '<[ >]');              // НЕ трогать: 3-й аргумент FORMAT
      IF DocNoP IN ['Draft mode', 'Open state'] THEN     // НЕ трогать: список IN
        UsedGlobal := 1;
```

**Исправленный код:**

```cal
    VAR
      UsedGlobal@1000 : Integer;
      TextConst1Err@1001 : TextConst 'ENU=Document number is missing;RUS=Document number is missing';
      TextConst2Msg@1002 : TextConst 'ENU=Processed %1 documents for total %2;RUS=Processed %1 documents for total %2';
      TextConst3Qst@1003 : TextConst 'ENU=Continue with next batch?;RUS=Continue with next batch?';
      TextConst4Msg@1004 : TextConst 'ENU=Continuing now %1;RUS=Continuing now %1';
    ...
      IF DocNoP = '' THEN
        ERROR(TextConst1Err);
      MESSAGE(TextConst2Msg, 5, TotalL);
      IF CONFIRM(TextConst3Qst, FALSE) THEN
        MESSAGE(TextConst4Msg, DocNoP);
      ERROR(TextConst1Err);
      DocNoP := FORMAT(TotalL, 0, '<[ >]');
      IF DocNoP IN ['Draft mode', 'Open state'] THEN
```

**Тесты:** [textconst_rule_test.go](internal/rules/textconst_rule_test.go), [textconst_config_test.go](internal/config/textconst_config_test.go), [hardcoded_textconst](testdata/cases/hardcoded_textconst/input/c50041%20-%20Hardcoded%20TextConst.txt)

---

<a id="cal010"></a>
### CAL010 — суффикс `L` у локальных переменных

Добавляет суффикс `L` к локальным переменным и обновляет все ссылки. Если с суффиксом имя превышает 30 символов — не переименовывает, выдаёт `warning`.

**Исходный код:**

```cal
    VAR
      Counter@1001 : Integer;                        // НАРУШЕНИЕ: нужен суффикс L
      AlreadyHasL@1002 : Decimal;                    // НЕ трогать: суффикс уже есть
      VeryLongLocalVariableName30Chr@1003 : Decimal; // НЕ переименовывать: >30 символов (warning)
    BEGIN
      Counter := 10;
      AlreadyHasL := Counter * FactorP;
```

**Исправленный код:**

```cal
    VAR
      CounterL@1001 : Integer;                       // Исправлено
      AlreadyHasL@1002 : Decimal;
    BEGIN
      CounterL := 10;
      AlreadyHasL := CounterL * FactorP;
```

<a id="cal010-011-033-builtin-conflict"></a>
#### Конфликт имени переменной с системной функцией (CAL010 + CAL011 + CAL033)

Если имя переменной совпадает с системной функцией (например, `Time` / `WorkDate`), оно переименовывается с `warning`: локальная переменная / Return Value -> `+L`, параметр -> `+P`, глобальная переменная -> `+G`. `CAL033` не переводит в UPPERCASE объявленные переменные, поля объекта, процедуры, DataItems и левую часть `:=`. Ссылки на встроенные функции (`WORKDATE`) в правой части не затрагиваются.

Переименование глобальной переменной блокируется (`warning`), если она затенена локальной переменной/параметром, конфликтует с полем/DataItem или используется в не-CODE секциях (`SourceExpr`, `Visible`, `DATASET`, `ELEMENTS`).

**Исходный код:**

```cal
    VAR
      WorkDate@1000 : Date;                     // НАРУШЕНИЕ: коллизия с WORKDATE() -> WorkDateG

    PROCEDURE GetValueAsTime@1(Value@1000 : DateTime) Time : Time;
    BEGIN
      Time := DT2TIME(Value);                   // НЕ превращать в TIME := ...
      WorkDate := WORKDATE;                     // WorkDate -> WorkDateG; WORKDATE() — builtin
      MESSAGE('%1', Time);
    END;
```

**Исправленный код:**

```cal
    VAR
      WorkDateG@1000 : Date;

    PROCEDURE GetValueAsTime@1(ValueP@1000 : DateTime) TimeL : Time;
    BEGIN
      TimeL := DT2TIME(ValueP);
      WorkDateG := WORKDATE();
      MESSAGE('%1', TimeL);
    END;
```

**Исключение по пути (`excludePattern`):** правило отключается для объектов, чей путь совпадает с регулярным выражением (по умолчанию `"(?i)(^|/)TEST/"`, чтобы тестовые объекты в `TEST/` оставались без `L`/`P`). Путь нормализуется (`\` -> `/`, `path.Clean`), в git-режимах берётся путь относительно корня репозитория, в полнофайловом — относительно папки `.prereviewcal.json`. `"excludePattern": ""` снимает исключение; остальные правила к исключённым файлам применяются полностью.

```json
{ "rules": { "CAL010": { "enabled": true, "suffix": "L", "excludePattern": "(?i)(^|/)TEST/" } } }
```

**Тесты:** [cal010_local_suffix](testdata/cases/cal010_local_suffix/input/c50010%20-%20Local%20Suffix.txt), [builtin_conflict_test.go](internal/rules/builtin_conflict_test.go), [suffix_exclude_test.go](internal/rules/suffix_exclude_test.go), [suffix_exclude_cli_test.go](internal/cli/suffix_exclude_cli_test.go)

---

<a id="cal011"></a>
### CAL011 — суффикс `P` у параметров

**Исходный код:**

```cal
    PROCEDURE UpdateDoc@1(DocNo@1000 : Code[20];   // НАРУШЕНИЕ: нужен суффикс P
                          QtyP@1001 : Decimal);    // НЕ трогать
    BEGIN
      MESSAGE('%1 %2', DocNo, QtyP);
    END;
```

**Исправленный код:**

```cal
    PROCEDURE UpdateDoc@1(DocNoP@1000 : Code[20];  // Исправлено
                          QtyP@1001 : Decimal);
    BEGIN
      MESSAGE('%1 %2', DocNoP, QtyP);
    END;
```

<a id="cal003-cal011-nav2017"></a>
#### События NAV 2017 (CAL003 + CAL011)

- Издатели событий (`[Integration]`, `[Business]`, `[IntegrationEvent]`, `[BusinessEvent]`) полностью исключены из `CAL003` и `CAL011`.
- В `[EventSubscriber]` параметры не переименовываются — по отсутствию суффикса `P` и неиспользуемым параметрам выдаётся только `warning`.

```cal
    [Integration]
    LOCAL PROCEDURE OnAfterCalcDiscount@10(DiscountGroup@1000 : Code[20];DiscValue@1001 : Decimal);
                                                     // НЕ трогать: издатель событий исключён
    BEGIN
    END;

    [EventSubscriber(Codeunit,50023,OnAfterCalcDiscount)]
    LOCAL PROCEDURE HandleDiscount@14(UsedDocNo@1000 : Code[20];UnusedSub@1001 : Integer);
                                                     // НЕ переименовывать: только warning CAL003/CAL011
    BEGIN
      MESSAGE('%1', UsedDocNo);
    END;
```

**Исключение по пути (`excludePattern`):** как и `CAL010`, поддерживает регулярное выражение для пути объекта (по умолчанию `"(?i)(^|/)TEST/"`). Для исключённых файлов пропускаются и переименование параметров, и `warning` по `[EventSubscriber]`.

```json
{ "rules": { "CAL011": { "enabled": true, "suffix": "P", "excludePattern": "(?i)(^|/)TEST/" } } }
```

**Тесты:** [cal011_param_suffix](testdata/cases/cal011_param_suffix/input/c50011%20-%20Param%20Suffix%20And%20EventSub.txt), [events_rules_test.go](internal/rules/events_rules_test.go), [suffix_exclude_test.go](internal/rules/suffix_exclude_test.go), [suffix_exclude_cli_test.go](internal/cli/suffix_exclude_cli_test.go)

---

<a id="cal012"></a>
### CAL012 — регистр идентификаторов по объявлению

**Исходный код:**

```cal
      globalcounter := inputvaluep;                        // НАРУШЕНИЕ: не GlobalCounter / InputValueP
      itemledgentryl.SETRANGE("Entry No.", globalcounter); // НАРУШЕНИЕ: не ItemLedgEntryL
      IF itemledgentryl.FINDFIRST() THEN
        helperproc();                                      // НАРУШЕНИЕ: не HelperProc
```

**Исправленный код:**

```cal
      GlobalCounter := InputValueP;
      ItemLedgEntryL.SETRANGE("Entry No.", GlobalCounter);
      IF ItemLedgEntryL.FINDFIRST() THEN
        HelperProc();
```

Если имя поля совпадает с именем параметра без учёта регистра, `CAL012` исправляет только ссылку на параметр. Например, при объявленном параметре `WebSetupId`:

```cal
      Rec.SETRANGE(WebSetupID, websetupid); // до
      Rec.SETRANGE(WebSetupID, WebSetupId); // после CAL012
```

Первый аргумент `SETRANGE` — имя поля. Правила `CAL010` и `CAL011` также не добавляют к нему суффиксы `L` и `P`.

**Тесты:** [cal012_identifier_casing](testdata/cases/cal012_identifier_casing/input/c50012%20-%20Identifier%20Casing.txt), [rules_test.go](internal/rules/rules_test.go#L24), [naming_field_args_test.go](internal/rules/naming_field_args_test.go)

---

<a id="cal013"></a>
### CAL013 — префикс Temp у временных записей (AA0073, AA0237)

В локальной секции `VAR` объявление `ItemL@1 : TEMPORARY Record 27;` становится `TempItemL@1 : TEMPORARY Record 27;`. Ссылки на переменную меняются вместе с объявлением. Числовой идентификатор и суффикс сохраняются. При конфликте имён или превышении лимита в 30 символов правило оставляет предупреждение.

При `autoFix: true` (по умолчанию) переименование доступно в Quick Fix и `source.fixAll.prereviewcal`. Если в редакторе включён Fix All при сохранении, достаточно изменить тело процедуры, чтобы исправить и существующее локальное объявление. При `autoFix: false` остаётся только диагностика.

Для глобальных переменных и параметров правило выдаёт только предупреждение. Переименование также пропускается в частичном diff, в процедурах событий и при риске конфликта с полями неявного `Rec`.

Правило проверяет каждую локальную переменную отдельно. В этом примере обе ссылки на `VATEntry2` находятся до `WITH`, поэтому их и объявление можно переименовать в `TempVATEntry2` даже без схемы таблицы 254.

```cal
    VAR
      NewVATEntry@1001 : Record 254;
      VATEntry2@1210002 : TEMPORARY Record 254;
    BEGIN
      VATEntry2.RESET;
      VATEntry2.DELETEALL;
      WITH NewVATEntry DO BEGIN
        Base := -Base;
      END;
    END;
```

Для ссылки внутри `WITH` правило проверяет, к какой переменной она относится и нет ли конфликта старого или нового имени с полем или процедурой активной записи. Если у объекта задано `TableNo` или `SourceTable`, правило отдельно проверяет схему неявного `Rec`. Если для проверки не хватает схемы или переименование изменит смысл другой ссылки, правило оставляет предупреждение и сохраняет все вхождения имени без изменений.

Префикс `Temp` у обычного Record требует ручной проверки. Возможно, в объявлении пропустили `TEMPORARY`. Автоматически менять тип записи опасно.

---

<a id="cal014"></a>
### CAL014 — суффикс глобальной TextConst (AA0074)

После CAL004 и CAL006 правило собирает все ссылки на константу в процедурах и триггерах. `ERROR` и второй аргумент `FIELDERROR` требуют `Err`, `CONFIRM` — `Qst`, `MESSAGE` и `STRMENU` — `Msg`. Вложенный `STRSUBSTNO` наследует роль внешнего вызова.

При `"CAL014": {"autoFix": true}` объявление и все связанные ссылки переименовываются вместе. В этом примере `Text001` станет `Text001Err` в обеих строках.

```cal
      Text001@1000 : TextConst 'ENU=Missing %1;RUS=Нет %1';
      ERROR(STRSUBSTNO(Text001,No));
```

По умолчанию выдаётся предупреждение. Правило сохраняет идентификаторы `@ID`, кавычки и переводы. Оно пропускает смешанные роли, внешние ссылки, неоднозначные обращения, конфликты имён, имена длиннее 30 символов после правки и неполный diff. Если для проверки конфликта нужна отсутствующая схема таблицы, переименование недоступно. В редакторе это отдельная правка, исключённая из `source.fixAll`.

**Тесты** [классификация](internal/rules/cal014_textconst_suffix_test.go) и [интеграция](internal/rules/wave9_integration_test.go).

---

<a id="cal015"></a>
### CAL015 — порядок локальных переменных по типам (AL AA0021)

Если порядок объявлений в локальном блоке `VAR` процедуры или триггера нарушен, CAL015 выдаёт информационное сообщение (`info`). В конфигурации этого репозитория включён `autoFix: true`. Без этой настройки правило только сообщает о нарушении.

При включённом автофиксе команда `fix`, Quick Fix и `source.fixAll.prereviewcal` переставляют целые строки объявлений с сохранением `@ID`. Для сортировки при сохранении включите Fix All в [VS Code](editors/vscode/README.md#настройки) или [Zed](editors/zed/README.md#настройки-zed-settingsjson). Если другая правка уже затрагивает те же строки, Fix All пропускает сортировку этого блока до следующего запуска.

Сначала идут `Record` (включая `TEMPORARY Record` и `ARRAY OF Record`), `Report`, `Codeunit`, `XMLport`, `Page`, `Query`, `Form`/`Dataport`, затем сложные системные типы NAV (`BigText`, `InStream`, `DotNet` и др.), скаляры и прочие типы. Внутри группы исходный порядок сохраняется. Правило пропускает глобальные `VAR`, параметры, блоки с комментариями, маркерами изменений или пустыми строками между объявлениями, а также процедуры и триггеры в режимах `ModePartial` и `ModeSkip`.

**Исходный код:**

```cal
    VAR
      IntL@1000 : Integer;
      CustL@1001 : Record 18;
      FlagL@1002 : Boolean;
      ItemL@1003 : Record 27;
```

**Исправленный код (при `autoFix: true`):**

```cal
    VAR
      CustL@1001 : Record 18;
      ItemL@1003 : Record 27;
      IntL@1000 : Integer;
      FlagL@1002 : Boolean;
```

**Тесты:** [cal015_var_order_test.go](internal/rules/cal015_var_order_test.go)

---

## 2. Вызовы (CAL020–CAL025)

<a id="cal020"></a>
### CAL020 — `()` для вызовов без аргументов

Добавляет `()` к вызовам встроенных функций, процедур и методов без аргументов; у `EXIT()` пустые скобки удаляет (`EXIT(val)` не меняется).

**Исходный код:**

```cal
      WorkDateL := TODAY;              // НАРУШЕНИЕ
      DoInternal;                      // НАРУШЕНИЕ
      ItemLedgEntryL.RESET;            // НАРУШЕНИЕ
      IF ItemLedgEntryL.ISEMPTY THEN
        EXIT();                        // НАРУШЕНИЕ: у EXIT пустые () лишние
```

**Исправленный код:**

```cal
      WorkDateL := TODAY();
      DoInternal();
      ItemLedgEntryL.RESET();
      IF ItemLedgEntryL.ISEMPTY() THEN
        EXIT;
```

<a id="cal020-cal033-dotnet"></a>
<a id="cal020-cal033-type-aware"></a>
#### Типобезопасность и защита DotNet / Automation / OCX (CAL020 + CAL033)

- Набор встроенных методов определяется по типу непосредственного получателя (`Record`, `Codeunit`, `Page`/`CurrPage`, `Report`, `XMLport`, `Query`, `Dialog`, `File`, `InStream`/`OutStream`, `BigText`, `RecordRef`/`FieldRef`/`KeyRef`, `TestPage`). Если тип неизвестен (цепочка `A.B.C`, результат вызова `Func().Method`, необъявленный идентификатор) или у объекта по `--symbols-dir` есть пользовательская процедура с таким именем — метод не переводится в UPPERCASE и не получает `()`.
- Члены `DotNet` / `Automation` / `OCX` (включая цепочки) регистрозависимы: `CAL033` не меняет их регистр, `CAL020` не добавляет `()` к свойствам.

```cal
      _ServerDocumentFile.delete(_ServerDocumentFileNameP); // НЕ трогать: .NET-метод
      IF _XmlDoc.Count > 0 THEN                             // НЕ трогать: .NET-свойство
        EXIT(TelemetryData.Count());                        // НЕ трогать: Codeunit.Count(), не Record.COUNT
      TELRecordToListen.Update(RecIDL, EnableL);            // НЕ трогать: пользовательская процедура Record
      ItemLedgEntryL.RESET();                               // Исправлено: Record-метод
      CurrPage.UPDATE(FALSE);                               // Исправлено: Page-метод
```

**Тесты:** [cal020_call_parens](testdata/cases/cal020_call_parens/input/c50020%20-%20Call%20Parens.txt), [dotnet_guard_test.go](internal/rules/dotnet_guard_test.go), [type_safe_methods_test.go](internal/rules/type_safe_methods_test.go)

---

<a id="cal021"></a>
<a id="cal021-glue"></a>
### CAL021 — удаление избыточных скобок

Удаляет лишние скобки вокруг условий, атомов и аргументов, сохраняя обязательные скобки для приоритета операторов (`NOT (QtyP = 0)`, `(QtyP > 0) AND (TotalL > 0)`). Если удаление скобки склеило бы два токена (включая кириллицу), вместо скобки вставляется пробел.

**Исходный код:**

```cal
      IF (FlagP) THEN                        // НАРУШЕНИЕ
        TotalL := (QtyP) + (1);              // НАРУШЕНИЕ

      IF ((QtyP > 0) AND (TotalL > 0)) THEN  // НАРУШЕНИЕ: только внешняя пара
        Result := TRUE;

      IF NOT (QtyP = 0) THEN                 // НЕ трогать: скобки обязательны после NOT
        EXIT((Result));                      // НАРУШЕНИЕ: двойные скобки

      IF NOT(_SalesHeaderExt.GET('A')) THEN  // НАРУШЕНИЕ: не склеивать NOT и _SalesHeaderExt
        Result := (1)AND (2);                // НАРУШЕНИЕ: не склеивать 1 и AND
```

**Исправленный код:**

```cal
      IF FlagP THEN
        TotalL := QtyP + 1;

      IF (QtyP > 0) AND (TotalL > 0) THEN
        Result := TRUE;

      IF NOT (QtyP = 0) THEN
        EXIT(Result);

      IF NOT _SalesHeaderExt.GET('A') THEN
        Result := 1 AND 2;
```

**Тесты:** [cal021_redundant_parens](testdata/cases/cal021_redundant_parens/input/c50021%20-%20Redundant%20Parens.txt), [parens_rules_test.go](internal/rules/parens_rules_test.go)

---

<a id="cal022"></a>
### CAL022 — явный RunTrigger (LC0040)

Для методов Record `INSERT`, `MODIFY`, `DELETE`, `DELETEALL` и `MODIFYALL` правило подставляет значение по умолчанию `FALSE`. Явные аргументы, включая переменные и `TRUE`, сохраняются.

```cal
CustomerL.MODIFY();                       // до
CustomerL.MODIFY(FALSE);                  // после
CustomerL.MODIFYALL(Blocked, TRUE);       // до
CustomerL.MODIFYALL(Blocked, TRUE, FALSE); // после
```

<a id="cal023"></a>
### CAL023 — вложенный STRSUBSTNO (AA0231)

Встроенные `ERROR`, `MESSAGE` и `CONFIRM` умеют подставлять аргументы сами. Для простого шаблона с `%1` правило преобразует `ERROR(STRSUBSTNO(ItemErr, NoL))` в `ERROR(ItemErr, NoL)`. В `CONFIRM` ответ по умолчанию остаётся вторым аргументом. Правило пропускает неоднозначные шаблоны и форматирование с `#`.

<a id="cal024"></a>
### CAL024 — символьные ссылки на объекты (LC0012)

Правило проверяет первый аргумент `CODEUNIT.RUN`, `PAGE.RUN`, `PAGE.RUNMODAL`, `REPORT.RUN`, `REPORT.RUNMODAL`, `XMLPORT.RUN` и `RecordRef.OPEN`. Если в `--symbols-dir` объект Codeunit 80 называется Sales-Post, то `CODEUNIT.RUN(80, SalesHeaderL)` становится `CODEUNIT.RUN(CODEUNIT::"Sales-Post", SalesHeaderL)`. Динамические выражения, свойства и типы переменных сохраняются.

<a id="cal025"></a>
### CAL025 — локализованные подписи в сообщениях (AL AA0448)

В непосредственных аргументах подстановки встроенных `ERROR`, `MESSAGE` и `CONFIRM` (в `CONFIRM` пропускается аргумент ответа по умолчанию) предлагает заменить `FIELDNAME` на `FIELDCAPTION` и `TABLENAME` на `TABLECAPTION` у подтверждённой переменной `Record` (или неявного `Rec` в таблице/странице). По умолчанию `autoFix: false` (только предупреждение); при `autoFix: true` заменяется только токен имени метода. Вложенные вызовы, `Dialog.OPEN`, пользовательские методы таблицы, неоднозначный `WITH` и прочие получатели не затрагиваются.

```cal
      ERROR(RequiredErr, CustomerL.FIELDNAME(Name));   // до (autoFix: true -> FIELDCAPTION)
      MESSAGE(InfoMsg, CustomerL.TABLENAME());         // до (autoFix: true -> TABLECAPTION)
```

**Тесты:** [cal025_captions_test.go](internal/rules/cal025_captions_test.go)

---

## 3. Форматирование и очистка (CAL030–CAL035)

<a id="cal030"></a>
### CAL030 — отступы, маркеры `<<`/`>>` и лимит длины строки

- Тело блоков сдвигается на `+2` пробела; `VAR`-секции и вложенные `BEGIN`/`END`, `CASE`/`END`, `REPEAT`/`UNTIL` выравниваются по уровню.
- <a id="cal030-markers"></a>**Маркеры `<<`/`>>`:** закрывающий маркер `>>` всегда выравнивается по отступу открывающего `<<`, даже сразу после `IF ... THEN`.
- <a id="cal030-line-wrap"></a>**Лимит строки (`maxLineLength`, по умолчанию 132):** длина считается в символах от первичного `BEGIN + 2` (поэтому триггеры полей таблиц с большим базовым отступом не переносятся ложно).
  - Длинные вызовы функций переносятся после `(` со сдвигом `+2`.
  - Длинные присваивания сначала разрываются по `:=` (`+2`), а при необходимости RHS далее разрывается после `(` (`+4`).
  - Длинные условия `IF`/`WHILE` переносятся по `AND`/`OR` (или после `(`), `THEN [BEGIN]` / `DO [BEGIN]` выносятся отдельной строкой под `IF`/`WHILE`.
  - Для неразбиваемых строк > 132 (длинный литерал или комментарий) выдаётся `warning` с точным номером строки итогового файла.

**Исходный код:**

```cal
      // LCG NEO STR29268 23.05.2022 <<
      LineSkipL := FALSE;
      IF NOT LineSkipL THEN
        // LCG NEO STR29268 23.05.2022 >>    // НАРУШЕНИЕ: сдвинут в THEN вместо <<
        DoNext();
```

**Исправленный код:**

```cal
      // LCG NEO STR29268 23.05.2022 <<
      LineSkipL := FALSE;
      IF NOT LineSkipL THEN
      // LCG NEO STR29268 23.05.2022 >>      // Исправлено: выровнен по <<
        DoNext();

      CreateMockWebSetupJsonViaSOAP(
        GTDApiMgt.GetGTDSelectionAPI(), GetWebServiceName(), SOAPUrl, 'Selection');

      EnableGTDReselection :=
        (Rec.Функциональность = Rec.Функциональность::МежОфис) OR
        (Rec."Document SubType" = Rec."Document SubType"::External);
```

**Тесты:** [indentation_rules_test.go](internal/rules/indentation_rules_test.go), [line_wrap_test.go](internal/rules/line_wrap_test.go), [config_test.go](internal/config/config_test.go#L136)

---

<a id="cal031"></a>
<a id="cal031-single"></a>
<a id="cal031-in-list"></a>
<a id="cal031-beginend"></a>
### CAL031 — размещение управляющих конструкций

- **Однострочный `IF`/`WHILE`:** `THEN`/`DO` остаётся в той же строке (`THEN BEGIN` / `ELSE BEGIN` в одной строке); оператор после `THEN`/`ELSE` переносится на следующую строку (`+2`). Исключение: пустой оператор `IF ... THEN;` остаётся в одну строку.
- **Многострочный `IF`/`WHILE`:** продолжения условия выравниваются под первым выражением (`IF ` -> `+3`, `WHILE ` -> `+6`), `THEN [BEGIN]` / `DO [BEGIN]` — на отдельной строке под `IF`/`WHILE`.
- **`ELSE IF` / `END ELSE IF`:** `IF` переносится на новую строку (`+2`).
- **`CASE ... OF`:** `ELSE` сдвинут на `+2` от `CASE`; тела веток и `BEGIN` переносятся на новую строку (`+2`).
- **`REPEAT ... UNTIL`:** `REPEAT` на новой строке (`+2`), `UNTIL` под `REPEAT`.
- **Несколько команд через `;`:** разбиваются по строкам.
- **Многострочный или длинный `IN [...]`:** разбивается по элементам (`[` на `+2`, элементы на `+3`, `]` в конце последнего элемента, `THEN` под `IF`).
- **Лишние `BEGIN ... END;` вокруг одного оператора:** снимаются в ветках `CASE`, `CASE ... ELSE`, `IF/ELSE`, `FOR/WHILE` (внешний `BEGIN...END` процедуры, комментарии внутри блока и защита от dangling `ELSE` сохраняются).

**Исходный код:**

```cal
      IF TotalL > 0 THEN
      BEGIN                                     // НАРУШЕНИЕ: BEGIN на отдельной строке
        TotalL := TotalL + 1;
      END;

      IF (QtyP > 0) AND
         (PriceP > 0) THEN BEGIN                // НАРУШЕНИЕ: THEN на строке многострочного условия
        TotalL := TotalL + PriceP;
      END;

      IF SalesLineL.FINDSET() THEN REPEAT       // НАРУШЕНИЕ: REPEAT на строке с THEN
        SalesLineL.MODIFY(FALSE); CheckRules(); // НАРУШЕНИЕ: две команды в одной строке
      UNTIL SalesLineL.NEXT() = 0;

      CASE StatusP OF
        200: EXIT(TRUE);                        // НАРУШЕНИЕ: тело ветки на строке с меткой
      ELSE BEGIN                                // НАРУШЕНИЕ: ELSE без +2 и лишний BEGIN...END вокруг 1 оператора
        Processed := FALSE;
      END;
      END;
```

**Исправленный код:**

```cal
      IF TotalL > 0 THEN BEGIN
        TotalL := TotalL + 1;
      END;

      IF (QtyP > 0) AND
         (PriceP > 0)
      THEN BEGIN
        TotalL := TotalL + PriceP;
      END;

      IF SalesLineL.FINDSET() THEN
        REPEAT
          SalesLineL.MODIFY(FALSE);
          CheckRules();
        UNTIL SalesLineL.NEXT() = 0;

      CASE StatusP OF
        200:
          EXIT(TRUE);
        ELSE
          Processed := FALSE;
      END;
```

Пример многострочного `IN [...]`:

```cal
      IF GetCurrFieldNo IN
        [FIELDNO("Location Code"),
         0,
         FIELDNO("Sell-to Customer No."),
         FIELDNO("Salesperson Code")]
      THEN
```

**Тесты:** [cal030_034_formatting](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt), [control_flow_format_test.go](internal/rules/control_flow_format_test.go), [begin_end_cleanup_test.go](internal/rules/begin_end_cleanup_test.go), [line_wrap_test.go](internal/rules/line_wrap_test.go)

---

<a id="cal032"></a>
### CAL032 — пробелы вокруг операторов, запятых и inline-комментариев `{...}`

**Исходный код:**

```cal
      TotalL:=QtyP*PriceP;
      MESSAGE( '%1, %2' ,TotalL ,IdxL );
      MakeOrder(Rec, FALSE {OzonOnly} );
      IF Kind IN [1 {Amount} , 2 {Percent} ] THEN
```

**Исправленный код:**

```cal
      TotalL := QtyP * PriceP;
      MESSAGE('%1, %2', TotalL, IdxL);
      MakeOrder(Rec, FALSE {OzonOnly});
      IF Kind IN [1 {Amount}, 2 {Percent}] THEN
```

**Тесты:** [cal030_034_formatting](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt), [spacing_rules_test.go](internal/rules/spacing_rules_test.go)

---

<a id="cal033"></a>
### CAL033 — ключевые слова и встроенные функции в UPPERCASE

Приводит ключевые слова и встроенные функции/методы к UPPERCASE, не затрагивая переменные, поля объекта, пользовательские процедуры и регистрозависимые члены `DotNet`/`Automation`/`OCX`.

**Исходный код:**

```cal
    local procedure FormatDemo@1(QtyP@1000 : Decimal;PriceP@1001 : Decimal);
    begin
      if (QtyP > 0) and (PriceP > 0) then
        if confirm(ConfirmMsg, false, companyname) then
```

**Исправленный код:**

```cal
    LOCAL PROCEDURE FormatDemo@1(QtyP@1000 : Decimal;PriceP@1001 : Decimal);
    BEGIN
      IF (QtyP > 0) AND (PriceP > 0) THEN
        IF CONFIRM(ConfirmMsg, FALSE, COMPANYNAME()) THEN
```

**Тесты:** [cal030_034_formatting](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt), [dotnet_guard_test.go](internal/rules/dotnet_guard_test.go), [builtin_conflict_test.go](internal/rules/builtin_conflict_test.go)

---

<a id="cal034"></a>
<a id="cal034-case-cleanup"></a>
### CAL034 — двойные `;;`, лишние пустые строки и пустые ветки `CASE`

- Схлопывает `;;` -> `;` и несколько пустых строк подряд до одной.
- Удаляет пустые строки сразу после `BEGIN` и сразу перед `END`.
- В `CASE`: удаляет пустую секцию `ELSE;`, пустые ветки (`1: ;`) при отсутствии содержательного `ELSE`, а также полностью пустой `CASE ... END;`. Если в селекторе `CASE` есть вызов функции (`CASE Rec.IsProcessed() OF`) — блок не удаляется, выдаётся `warning` о побочных эффектах.

**Исходный код:**

```cal
      UsedGlobal := 1;;


      CASE DocTypeP OF
        1: ;                                   // НАРУШЕНИЕ: пустая ветка
        2:
          TotalL := TotalL + 1;
      ELSE;                                    // НАРУШЕНИЕ: пустой ELSE;
      END;

      CASE 1 OF
      END;                                     // НАРУШЕНИЕ: пустой CASE -> удалить

      CASE SalesHeaderL.IsProcessed() OF       // НЕ трогать: вызов в селекторе (+ warning)
        TRUE: ;
      END;
```

**Исправленный код:**

```cal
      UsedGlobal := 1;

      CASE DocTypeP OF
        2:
          TotalL := TotalL + 1;
      END;

      CASE SalesHeaderL.IsProcessed() OF
        TRUE:
          ;
      END;
```

**Тесты:** [blank_lines_format_test.go](internal/rules/blank_lines_format_test.go), [case_cleanup_test.go](internal/rules/case_cleanup_test.go), [case_empty_cleanup](testdata/cases/case_empty_cleanup/input/c50035%20-%20Case%20Cleanup.txt)

---

<a id="cal035"></a>
<a id="cal035-commented-code"></a>
### CAL035 — очистка комментариев `{...}`, `//`-кода и пустых пар маркеров

По умолчанию CAL035 передаёт парсеру C/AL текст комментариев, которые начинаются с `//` и занимают всю строку. Парсер распознаёт присваивания, вызовы и управляющие конструкции, в том числе разбитые на несколько строк. Хвостовой комментарий в `// OldCall(); // STR13513` не мешает распознать вызов. Пояснение `// Deprecated: OldVal := 1;` сохраняется, поскольку строка начинается с поясняющего текста.

- Префикс `comments.keepCommentPrefix` (по умолчанию `-`) защищает комментарий от удаления. Ссылки с `://` и комментарии после исполняемого кода также сохраняются.
- Маркеры изменений определяет `comments.codeMarkerPattern`. Правило удаляет парные маркеры `<<` и `>>` с одинаковой меткой, если между ними не осталось кода и защищённых комментариев.
- Отдельный комментарий `{...}` удаляется целиком. Если сразу после `{` стоит маркер `// … <<`, после `}` допускается парный маркер `// … >>` с той же меткой. Блок сохраняется, если рядом с ним есть исполняемый код, пояснение или чужой закрывающий маркер. Маркеры внутри блока отдельно не обрабатываются.

В редакторе каждый блок `{...}` и каждая непрерывная группа строк с закомментированным кодом `//` получают отдельную диагностику. Quick Fix удаляет только выбранную группу. Для пустой пары маркеров есть отдельная правка на открывающем маркере, которая удаляет обе строки пары. Fix All применяет все эти правки в пределах [области исправлений](README.md#область-исправлений-при-сохранении).

**Совместимость настроек.** Для обычной работы достаточно пропустить `comments.commentedCodePattern`. Пустая строка и оба стандартных шаблона из прежних версий также включают парсер. Собственное регулярное выражение заменяет синтаксический разбор комментариев `//` построчной проверкой. Например, при `"commentedCodePattern": "^TODO-CODE\\b"` правило удалит `// TODO-CODE OldCall();` и сохранит `// OldCall();`. Ошибка в регулярном выражении прерывает загрузку конфигурации.

**Исходный код**

```cal
      { legacy vendor note from 2008 }
      {// LCG AL CMN2125 30.05.2016 <<
        // LCG MV KP342 22.12.2006 <<
        SetUseSmallDateFormula(TRUE);
        // LCG MV KP342 22.12.2006 >>
      }// LCG AL CMN2125 30.05.2016 >>
      // Deprecated: OldVal := 1;
      // OldVal := 1;
      // - important explanation, keep me
      // LCG PSY NAV-46641 23.11.2026 <<
      // SalesLine.SETFILTER(
      //   "Document No.",
      //   '%1|%2', DocNo1, DocNo2);
      // LCG PSY NAV-46641 23.11.2026 >>
      // LCG AL STR119 17.09.2008
      IF CodeP > 0 { inline } THEN BEGIN
        ActiveCode();
      END;
```

**Исправленный код**

```cal
      // Deprecated: OldVal := 1;
      // - important explanation, keep me
      // LCG AL STR119 17.09.2008
      IF CodeP > 0 { inline } THEN BEGIN
        ActiveCode();
      END;
```

**Тесты:** [comments_rules_test.go](internal/rules/comments_rules_test.go), [comments_test.go](internal/config/comments_test.go), [comments_cleanup](testdata/cases/comments_cleanup/input/c50040%20-%20Comments%20Cleanup.txt)

---

## 4. Уникальность после слияний (CAL040–CAL041)

<a id="cal040"></a>
### CAL040 — уникальность числовых ID после git-слияний

Обеспечивает уникальность числовых ID объектов, секций (`FIELDS`, `CONTROLS`, `DATASET`, `ELEMENTS`, `MENUNODES`) и `@anchor` объявлений после git-merge. Опирается на приоритетный ref (`--priority-ref <ref>` или `uniqueness.prioritySource`), чьи ID неизменяемы.

```jsonc
"uniqueness": {
  "prioritySource": "",
  "objectIDRanges": { "Table": "50000-59999", "Default": "50000-99999" },
  "onConflict": "error"  // error | renumber
}
```

- При слиянии в `TEST` используется `--priority-ref origin/TEST`, при подтягивании `master` — `--priority-ref origin/master`. Без флага базой считаются файлы репозитория за вычетом diff-изменённых.
- Сначала резервируются все исходные ID отдельно для каждого типа объекта. Приоритет у базовых объектов, затем у существующих изменённых и затем у новых. При равном приоритете порядок задаётся путём файла.
- Для дубликата выбирается следующий номер после максимального занятого ID этого типа с учётом настроенного диапазона. Обновляются заголовок `OBJECT` и имя файла с сохранением расширения из `fileNaming.template`.
- В перенумерованном объекте исправляются распознанные статические ссылки того же типа на изменённых строках. На остальных строках для таких ссылок выдаётся предупреждение. Например, смена ID таблицы не затрагивает `PAGE.RUN`, строки, комментарии и `TableRelation`. Ссылки в других объектах проверьте вручную.
- Если в плане остался неразрешимый конфликт ID объектов, `fix` не записывает изменения и `--diff` не выводит частичный патч.
- Внутри объекта дубликаты ID секций и `@anchor` в одной области видимости перенумеровываются в `max(группы) + 1` на изменённых строках.
- Параметры процедуры (включая `VAR`) и её локальные переменные используют общий набор `@ID`. ID самой процедуры в этот набор не входит. В разных процедурах одинаковые `@ID` допустимы.
- При совпадении `@ID` объявление вне diff сохраняет свой номер, даже если оно стоит ниже изменённого. Если все объявления с этим номером изменены, номер сохраняет первое из них.
- Дубликат уже существующего объекта при `onConflict: "error"` завершает `check`/`fix` с ошибкой `CONFLICT, resolve manually`.

**Пример (два новых объекта с Table 50050):**

```
before: t50050 - Incoming Alpha.txt (OBJECT Table 50050)
        t50050 - Incoming Beta.txt  (OBJECT Table 50050)   <- дубликат
after:  t50050 - Incoming Alpha.txt (без изменений)
        t50051 - Incoming Beta.txt  (OBJECT Table 50051, файл переименован)
```

**Пример исправления (локальной переменной присвоили ID параметра):**

```diff
     PROCEDURE CheckSetupDetail@2(OSynchUserSetup1@1002 : Record 5305) : Boolean;
     VAR
-      OSynchDependency@1002 : Record 5311;
+      OSynchDependency@1003 : Record 5311;
     BEGIN
```

**Тесты:** [правило CAL040](internal/rules/cal040_test.go), [CLI](internal/cli/cal040_test.go), [uniqueness_test.go](internal/uniqueness/uniqueness_test.go), [cal040_section_ids](testdata/cases/cal040_section_ids/input/p50060%20-%20CAL040%20Section%20IDs.txt)

---

<a id="cal041"></a>
### CAL041 — уникальность имён в области видимости (дубли git-мерджей)

Работает **только в diff-режиме** (`--staged`, `--git-base` или новый файл); в полнофайловом режиме неактивно. Проверяет глобальный `VAR`, локальные `VAR` процедур и триггеров, списки параметров и имена процедур в `CODE`. Имена из baseline неизменяемы.

- **Идентичный дубль** (совпадают имя, тип/свойства или тело процедуры без учёта `@ID`) — входящая копия удаляется автоматически.
- **Конфликт** (разные типы или тела) — `error`; без `renameSuffix` файл не меняется.
- Опция `rules.CAL041.renameSuffix` (по умолчанию `""`, например `"P"`): входящий конфликт переименовывается с суффиксом, а ссылки обновляются только внутри diff-изменённого кода этого объекта (ссылки вне diff дают `warning`).
- Затенение глобальной переменной локальной/параметром — только `warning`.

**Пример (конфликт процедур с `renameSuffix: "P"`):**

```cal
    PROCEDURE DoCalc@1000(Value@1000 : Integer);   // НЕ трогать: baseline
    BEGIN
      Value := Value + 1;
    END;

    PROCEDURE DoCalc@1001(Value@1001 : Integer);   // НАРУШЕНИЕ -> DoCalcP@1001
    BEGIN
      Value := Value * 2;
    END;

    PROCEDURE Added@3();                           // новый код
    BEGIN
      DoCalc(5);                                   // Исправлено -> DoCalcP(5)
    END;

    PROCEDURE RunCalc@2();                         // неизменённый baseline
    BEGIN
      DoCalc(1);                                   // НЕ трогать + warning: ссылка вне diff
    END;
```

**Тесты:** [cal041_test.go](internal/rules/cal041_test.go)

---

## 5. Проверки кода и схемы (CAL050–CAL074, CAL080–CAL085)

По [реестру](internal/config/registry.go) CAL072 и CAL080–CAL085 имеют уровень `error`. Большинство проверок этого раздела оставляют код без изменений. CAL051 и CAL052 применяют правки при включённом `autoFix`. Для CAL051 также нужны `sourceLocale=ENU` и непустой список `verifiedFormulas`. CAL055 добавляет `LOCAL` подписчикам событий. В diff-режиме нетронутые процедуры и триггеры пропускаются, а в частично изменённых проверяются только изменённые строки (если ниже не указано иное).

<a id="cal050"></a>
### CAL050 — плейсхолдеры формата против аргументов (AL AA0131)

Проверяет неквалифицированные вызовы `STRSUBSTNO`, `ERROR`, `MESSAGE`, `CONFIRM` (у `CONFIRM` аргумент 1 — `Default : Boolean`, значения начинаются с индекса 2). Для `STRSUBSTNO` дополнительно учитываются форматные поля фиксированной ширины `#1`, `#1###`, `###2####` (одиночные `#` без номера остаются текстом; в `ERROR`/`MESSAGE`/`CONFIRM` `#N` не считается плейсхолдером). Формат берётся из строкового литерала или `TextConst` (проверяется каждый язык, сегменты `@@@` пропускаются). Прочие выражения пропускаются.

```cal
    VAR
      GlobalErr@1000 : TextConst '@@@Comment %1 %2;ENU=Bad value %1;RUS=Bad value %1 %2';

    PROCEDURE Check@1(ItemNo@1000 : Code[20]);
    BEGIN
      ERROR('%1 and %3', ItemNo);          // НАРУШЕНИЕ: максимум %3, передан 1 аргумент
      ERROR();                             // НЕ трогать: без аргументов допустимо
      MESSAGE('%1', ItemNo, ItemNo);       // НАРУШЕНИЕ: 2 аргумента на один %1
      IF CONFIRM('Proceed %1?', TRUE) THEN;// НАРУШЕНИЕ: Default не является значением
      ERROR(GlobalErr, ItemNo);            // НАРУШЕНИЕ для RUS (ENU совпал)
    END;
```

**Тесты:** [cal050_placeholders_test.go](internal/rules/cal050_placeholders_test.go)

---

<a id="cal051"></a>
<a id="cal051-calcdate"></a>
### CAL051 — формула даты `CALCDATE` в угловых скобках (AL AA0462)

Проверяет аргумент 0 неквалифицированного `CALCDATE(dateExpr [, refDate])`:
- строковый литерал — токены формулы должны быть внутри `<...>` (пустая строка `''` валидна);
- `STRSUBSTNO(fmt, ...)` — проверяется литерал `fmt` (цифры плейсхолдеров `%1..%N` игнорируются);
- `TextConst` — проверяются языковые значения (без `@@@`);
- переменные `DateFormula`/`Text` и прочие выражения не предупреждаются.

```cal
      ResL := CALCDATE('<1M>+<2D>', RefDateL);                // НЕ трогать
      ResL := CALCDATE('', RefDateL);                         // НЕ трогать
      ResL := CALCDATE('1M', RefDateL);                       // НАРУШЕНИЕ -> '<1M>'
      ResL := CALCDATE('<1M>+2D', RefDateL);                  // НАРУШЕНИЕ: '2D' вне скобок
      ResL := CALCDATE(STRSUBSTNO('+%1D', DaysL), TODAY());   // НАРУШЕНИЕ -> '<+%1D>'
      ResL := CALCDATE(FormulaDF, TODAY());                   // НЕ трогать: DateFormula
      CalcDateMgt.CALCDATE('1M', TODAY());                    // НЕ трогать: метод объекта
```

По умолчанию CAL051 только предупреждает. Угловые скобки переключают разбор на независимый от языка формат. Перед включением проверьте в целевой NAV, что обе записи дают одну дату для нужных опорных дат, в том числе на границе месяца. Перечислите проверенные литералы без кавычек C/AL и угловых скобок. Пример настройки после проверки `1M` и `-2D` в ENU

```json
{"rules":{"CAL051":{"autoFix":true,"sourceLocale":"ENU","verifiedFormulas":["1M","-2D"]}}}
```

Поддерживается одно смещение со знаком или без него, числом от 1 до 999 без ведущих нулей и единицей `D`, `W`, `M`, `Q` или `Y`. Список сопоставляется точно. При другой или неизвестной локали, внутри `WITH`, для составных выражений, `TextConst` и `STRSUBSTNO` правок нет. Язык отчётов не задаёт локаль NAV.

**Тесты** [диагностика](internal/rules/cal051_calcdate_test.go) и [безопасность правок](internal/rules/cal051_fix_test.go).

---

<a id="with-record-checks"></a>
### Проверки записей внутри `WITH ... DO`

`CAL052` и `CAL059`–`CAL063` учитывают `WITH`, даже если `CAL005` отключён или оставил блок в коде. Например, в diff-режиме заголовок `WITH` может остаться на старой строке, а нарушение появиться на новой. Для проверки не нужно добавлять `Rec.` вручную.

`WITH` действует на следующий оператор или блок. После вложенного `WITH` снова действует внешняя запись. Если для проверки нужна схема таблицы и она неизвестна, правило пропускает неоднозначное обращение. Явные обращения и код до и после `WITH` проверяются как обычно.

Если `CAL005` раскрыл `WITH`, правила проверяют уже преобразованный код. В отчёте `line` и комментарий GitLab указывают на исходный оператор, а `outputLine` — на его строку после исправлений, если номер изменился.

```cal
      // В текущей таблице ShortText — Text[10], LongText — Text[100].
      ShortText := LongText;                 // CAL059: 100 > 10
      WITH Rec DO BEGIN
        VALIDATE(ShortText, LongText);       // CAL059: 100 > 10
        ShortText := COPYSTR(LongText, 1, 10); // НЕ трогать
      END;
      ShortText := LongText;                 // CAL059: 100 > 10
```

**Тесты:** [with_context_test.go](internal/rules/with_context_test.go), [with_linemap_test.go](internal/rules/with_linemap_test.go), [with_position_test.go](internal/gitlab/with_position_test.go)

---

<a id="cal052"></a>
### CAL052 — паттерны доступа к Record (AL AA0181, AA0233, LC0081)

По умолчанию автоисправление CAL052 выключено. В [конфигурации репозитория](.prereviewcal.json) оно включено. При `"autoFix": true` правило преобразует отдельные сравнения `COUNT()` с нулём для явно указанной записи в `ISEMPTY()` или `NOT ISEMPTY()`. Например, `IF ItemL.COUNT() > 0 THEN` становится `IF NOT ItemL.ISEMPTY() THEN`. Сравнения с комментариями внутри, многострочные выражения и вызовы позиционирования не исправляются. См. [тесты автофикса](internal/rules/cal052_fix_test.go).

Проверяет только `Record`-получателей (включая DataItems, неявный `Rec` и запись из [`WITH`](#with-record-checks)):

- **AA0181:** `FINDSET()`, `FIND('-')`, `FIND('+')` без `NEXT()` на том же `Record` в юните (пропускается для `VAR`-параметров и если запись передаётся в другой вызов).
- **AA0233:** `GET`/`FINDFIRST`/`FINDLAST` перед `NEXT()` (`RESET` или более поздний `FINDSET`/`FIND` сбрасывают якорь).
- **LC0081 (a):** `r.COUNT() = 0`, `<> 0`, `> 0` (и обратные сравнения) — следует использовать `ISEMPTY()`.
- **LC0081 (b):** для локальных не-`VAR` `Record` — `FINDFIRST()`/`FINDLAST()` в булевом контексте, если поля/данные записи нигде не читаются — следует использовать `ISEMPTY()`.

```cal
      IF ItemL.FINDSET() THEN          // НАРУШЕНИЕ AA0181: нет NEXT()
        TotalL := ItemL.Quantity;

      IF ItemL.FINDFIRST() THEN        // НАРУШЕНИЕ AA0233: FINDFIRST + NEXT()
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;

      IF ItemL.COUNT() = 0 THEN        // НАРУШЕНИЕ LC0081: используйте ISEMPTY()
        MESSAGE('%1', 0);

      IF ItemL.ISEMPTY() THEN          // НЕ трогать
        MESSAGE('%1', 1);
```

**Тесты:** [cal052_record_access_test.go](internal/rules/cal052_record_access_test.go)

---

<a id="cal053"></a>
### CAL053 — фильтр-операторы внутри `SETRANGE` (AL LC0008)

Проверяет аргументы `FromValue` и `ToValue` в вызовах `SETRANGE` (включая строковые конкатенации через `+`, но не имя поля и не `DotNet`/`Automation`/`OCX`):

| Оператор | Значение |
|---|---|
| `..` | диапазон |
| `*` | маска |
| `\|` / `&` | OR / AND |
| `<`, `>`, `<>`, `<=`, `>=` | сравнение |
| ведущий `@` | регистронезависимый префикс (`@` внутри строки, как в e-mail, игнорируется) |

```cal
      ItemL.SETRANGE("No.", 'A..Z');                    // НАРУШЕНИЕ: '..' -> используйте SETFILTER
      ItemL.SETRANGE("Name", '*' + SearchTextP + '*');  // НАРУШЕНИЕ: '*'
      ItemL.SETRANGE("Vendor No.", 'V1|V2');            // НАРУШЕНИЕ: '|'
      ItemL.SETRANGE("E-Mail", 'user@company.com');     // НЕ трогать: '@' не в начале
```

**Тесты:** [cal053_setrange_test.go](internal/rules/cal053_setrange_test.go)

---

<a id="cal054"></a>
### CAL054 — `OptionString` vs `OptionCaptionML` (AL AA0224)

Сканирует метаданные `FIELDS`, `CONTROLS`, `REQUESTPAGE`, `ELEMENTS`, `DATASET` (без C/AL-триггеров и `CODE`). Сравнивает число опций в `OptionString` с каждым языком в `OptionCaptionML` (с учётом пустых опций, кавычек и переносов строк; `@@@` пропускается). В diff-режиме проверяются только entry, где изменены строки `OptionString` или `OptionCaptionML`.

```cal
  FIELDS
  {
    { 1   ;   ;Status             ;Option       ;OptionString=[Open,Released,Pending];
                                                OptionCaptionML=[ENU=Open,Released,Pending;
                                                                 RUS=Открыт,Выпущен] }  // НАРУШЕНИЕ: RUS=2, ожидалось 3
  }
```

**Тесты:** [cal054_option_caption_test.go](internal/rules/cal054_option_caption_test.go)

---

<a id="cal055"></a>
### CAL055 — сигнатуры событий (AL AA0207, LC0073)

- **AA0207 (автоисправление):** процедура с `[EventSubscriber(...)]` без `LOCAL` автоматически получает `LOCAL ` перед `PROCEDURE` (`Fixed`, уровень `info`). Атрибуты, комментарии между ними и заголовком, однострочная запись и окончания строк CRLF сохраняются.
- **LC0073 (только warning):** у издателей событий (`[Integration]`, `[Business]`, `[IntegrationEvent]`, `[BusinessEvent]`) параметры типа `Boolean` с именем `Handled` / `IsHandled` (или оканчивающиеся на `handled`, в т.ч. с суффиксом `P`) должны передаваться по `VAR`. Файл не изменяется: правка сигнатуры издателя может сломать подписчиков.

В частичном diff-режиме срабатывает только при изменении строк атрибутов или заголовка процедуры.

```cal
    [EventSubscriber(Codeunit,50055,OnAfterCalc)]
    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);        // АВТОИСПРАВЛЕНИЕ: станет LOCAL PROCEDURE (AA0207)

    [Integration]
    LOCAL PROCEDURE OnIntegration@11(IsHandled@1000 : Boolean);  // НАРУШЕНИЕ: нужен VAR (LC0073), только warning
```

**Тесты:** [cal055_events_test.go](internal/rules/cal055_events_test.go)

---

<a id="cal056"></a>
### CAL056 — `COMMIT()` требует поясняющего комментария (AL LC0002)

Проверяет неквалифицированные операторы `COMMIT;` / `COMMIT();` (методы вида `Tx.Commit()` и объявленная переменная `commit` игнорируются). Пояснением считается непустой комментарий в той же строке или непосредственно над `COMMIT` (строки-маркеры `comments.codeMarkerPattern` пропускаются и сами пояснением не считаются; пустая строка или код прерывают поиск).

```cal
      COMMIT();                                        // НАРУШЕНИЕ: нет комментария
      COMMIT(); // LCG PSY NAV-12345 01.01.2026        // НАРУШЕНИЕ: маркер — не пояснение

      // Ensure invoice is saved before external call
      // LCG PSY NAV-12345 01.01.2026 <<
      COMMIT();                                        // НЕ трогать: выше есть пояснение
      Tx.Commit();                                     // НЕ трогать: вызов метода
```

**Тесты:** [cal056_commit_test.go](internal/rules/cal056_commit_test.go)

---

<a id="cal057"></a>
### CAL057 — неиспользуемая `LOCAL PROCEDURE` (AL AA0228)

Предупреждает о `LOCAL PROCEDURE`, которая нигде не вызывается вне собственного тела (саморекурсия не считается использованием). Учитываются вызовы из процедур, триггеров и внешних ссылок объекта (`SourceExpr`, `Visible` и т.п.).

- **Исключения:** `EVENT`-объявления, издатели и подписчики событий, `[Test]`, `*Handler`-атрибуты, системные триггеры (`OnRun`, ...).
- Пустые неиспользуемые `LOCAL PROCEDURE` при включённом `CAL001` удаляются раньше, поэтому дублирующего предупреждения нет.
- В diff-режиме проверяются только новые и полностью перерабатываемые процедуры.

```cal
    LOCAL PROCEDURE DeadHelper@2();  // НАРУШЕНИЕ: нигде не вызывается
    BEGIN
      MESSAGE('never invoked');
    END;
```

**Тесты:** [cal057_unused_local_proc_test.go](internal/rules/cal057_unused_local_proc_test.go)

---

<a id="cal058"></a>
### CAL058 — недостижимый код после `EXIT` / `ERROR` (AL AA0136)

Выдаёт одно предупреждение на первый оператор после безусловного `EXIT`/`EXIT(...)` или встроенного `ERROR(...)` внутри `BEGIN..END` и `REPEAT..UNTIL`. `IF..THEN..ELSE` завершает поток только если завершают обе ветки; `FOR`/`WHILE`/`CASE` и пустые `;`/комментарии не вызывают ложных срабатываний.

```cal
    PROCEDURE Check@50003(Value@1000 : Integer);
    BEGIN
      IF Value = 0 THEN
        ERROR('Value must not be zero.');
      EXIT;
      Rec.TESTFIELD(Value);              // НАРУШЕНИЕ: недостижимый код после EXIT
    END;
```

**Тесты:** [cal058_unreachable_test.go](internal/rules/cal058_unreachable_test.go)

---

<a id="cal059"></a>
### CAL059 — возможное усечение строки при присваивании / `VALIDATE` (AL AA0139)

Проверяет `<target> := <rhs>` и `[Recv.]VALIDATE(<field>, <value>)`, когда цель — `Code`/`Text` с ограниченной длиной, а статически известная длина источника больше (либо источник — неограниченный `Text`). Длина вычисляется для строковых литералов и их конкатенаций, переменных/параметров/`TextConst`, полей таблиц (через `--symbols-dir` или собственную таблицу) и `COPYSTR(..., N | MAXSTRLEN(target))`. Результаты функций (`FORMAT`, `STRSUBSTNO` и т.п.) пропускаются.

```cal
    PROCEDURE Copy@1(LongTextP@1000 : Text[100]);
    VAR
      ShortL@1010 : Code[10];
      FreeL@1011 : Text;
      ItemL@1012 : Record 27;
    BEGIN
      ShortL := LongTextP;                                // НАРУШЕНИЕ: 100 > 10
      ShortL := '0123456789ABC';                          // НАРУШЕНИЕ: 13 > 10
      ShortL := FreeL;                                    // НАРУШЕНИЕ: неограниченный Text
      ItemL.VALIDATE("No.", LongTextP);                   // НАРУШЕНИЕ: Code20 <- Text[100]
      ShortL := COPYSTR(LongTextP, 1, MAXSTRLEN(ShortL)); // НЕ трогать
      ShortL := FORMAT(LongTextP);                        // НЕ трогать: длина неизвестна
    END;
```

**Тесты:** [cal059_string_truncation_test.go](internal/rules/cal059_string_truncation_test.go)

---

<a id="cal060"></a>
### CAL060 — `CALCFIELDS` / `SETAUTOCALCFIELDS` только по `FlowField` или `BLOB` (AL AA0211)

Проверяет аргументы `CALCFIELDS(...)` и `SETAUTOCALCFIELDS(...)` по схеме таблицы записи: допустимы только `FlowField` и `BLOB`; `Normal` и `FlowFilter` вызывают предупреждение. Неизвестные таблицы/поля и вызов без аргументов (`SETAUTOCALCFIELDS()`) пропускаются.

```cal
      Rec.CALCFIELDS("Qty. Assembled (Base)");  // НЕ трогать: FlowField
      Rec.CALCFIELDS(Description);              // НАРУШЕНИЕ: Normal
      Rec.CALCFIELDS("Date Filter");            // НАРУШЕНИЕ: FlowFilter
      Rec.SETAUTOCALCFIELDS();                  // НЕ трогать: сброс
```

**Тесты:** [cal060_calcfields_test.go](internal/rules/cal060_calcfields_test.go)

---

<a id="cal061"></a>
### CAL061 — совместимость полей в `TRANSFERFIELDS` (AL LC0044)

Для `TRANSFERFIELDS(FromRec [, InitPrimaryKeyFields])` сравнивает пары `Normal`-полей с одинаковым Field ID в исходной и целевой таблицах (по схеме из `--symbols-dir`; отключённые поля, `FlowField`/`FlowFilter`, одинаковая таблица и неоднозначный `WITH` пропускаются):
1. **Несовместимый тип** (допустимо только `Code` <-> `Text`).
2. **Усечение строки** — длина `Code`/`Text` источника больше длины цели.

```cal
      DstL.TRANSFERFIELDS(SrcL);             // НАРУШЕНИЕ: несовместимый тип или усечение
      DstL.TRANSFERFIELDS(SrcArrL[1], TRUE); // НАРУШЕНИЕ: элемент массива также проверяется
      Rec.TRANSFERFIELDS(xRec);              // НЕ трогать: одна и та же таблица
```

**Тесты:** [cal061_transferfields_test.go](internal/rules/cal061_transferfields_test.go)

---

<a id="cal062"></a>
### CAL062 — прямая запись в `FlowFilter`-поле (AL LC0074)

Предупреждает о прямом присваивании (`:=`, `+=`, `-=`, `*=`, `/=`) и `VALIDATE(Field, ...)` по `FlowFilter`-полю записи. `SETRANGE`, `SETFILTER` и чтение фильтра не затрагиваются.

```cal
      LedgerL."Date Filter" := TODAY();              // НАРУШЕНИЕ: прямое присваивание
      LedgerL."Global Dim 1 Filter" += 'A';          // НАРУШЕНИЕ: составное присваивание
      LedgerL.VALIDATE("Date Filter", D1);           // НАРУШЕНИЕ: VALIDATE по FlowFilter
      LedgerL.SETRANGE("Date Filter", D1, D2);       // НЕ трогать
      LedgerL.SETFILTER("Date Filter", '..%1', D2);  // НЕ трогать
      DateL := LedgerL."Date Filter";                // НЕ трогать: чтение
```

**Тесты:** [cal062_flowfilter_assign_test.go](internal/rules/cal062_flowfilter_assign_test.go)

---

<a id="cal063"></a>
### CAL063 — аргументы `Record.GET()` против первичного ключа (AL LC0075)

Для `Record.GET(...)` и `GET(...)` без префикса сверяет аргументы с первичным ключом таблицы из схемы:
1. **Число аргументов** должно совпадать с числом полей PK (исключение: `Setup.GET()` с 0 аргументами для таблицы с одиночным `Code`-ключом).
2. **Типы** статически известных аргументов (литералы, опции `X::Y`, переменные, поля `Rec.Field`) должны быть совместимы с полями PK (`Code`<->`Text`, `Integer`/`BigInteger`/`Option`, `Integer`->`Decimal`).
3. **Длина** строкового литерала не должна превышать длину `Code`/`Text`-поля PK.

Составные выражения и неизвестные таблицы молча пропускаются.

```cal
      SalesHeader.GET(1);                                             // НАРУШЕНИЕ: ожидается 2 аргумента PK
      SalesHeader.GET('SO-001', 1);                                   // НАРУШЕНИЕ: несовместимые типы
      ItemLedgEntry.GET();                                            // НАРУШЕНИЕ: Integer-ключ, 0 аргументов
      SalesHeader.GET(SalesHeader."Document Type"::Order, 'SO-001');  // НЕ трогать
      SetupL.GET();                                                   // НЕ трогать: Setup с Code-ключом
      RegexHelper.Get('a', 'b');                                      // НЕ трогать: DotNet
```

**Тесты:** [cal063_record_get_test.go](internal/rules/cal063_record_get_test.go)

---

<a id="cal068"></a>
### CAL068 — маски в SETFILTER (LC0050)

Вызов `CustomerL.SETFILTER(Name, '*%1*', SearchTextL)` требует проверки. При сочетании маски с плейсхолдером подстановка может дать неожиданный результат. Правило оставляет текст фильтра без изменений.

<a id="cal069"></a>
### CAL069 — длина поля TableRelation (LC0076)

Если поле `Code[10]` с `TableRelation=Customer` ссылается на первичный ключ `Code[20]`, часть допустимых номеров клиентов не поместится. Проверка использует схему из `--symbols-dir`. Для ссылки без явного поля требуется первичный ключ из одного поля. Условные связи и выражения с `WHERE` пропускаются. Длина поля автоматически не меняется.

<a id="cal070"></a>
### CAL070 — прямая запись в `FlowField` без пояснения (AL LC0017)

Предупреждает о прямом присваивании (`:=`, `+=`, `-=`, `*=`, `/=`) в поле со свойством `FieldClass=FlowField` без поясняющего комментария (на той же строке или непосредственно строкой выше). Служебные маркеры изменений (например, `// LCG PSY NAV-12345 18.12.26 <<`) сами по себе не считаются пояснением. Чтения, `CALCFIELDS`, обычные поля, `FlowFilter` (остаётся в `CAL062`) и неизвестные схемы молча пропускаются.

```cal
      CustomerL.Balance := 0;                          // НАРУШЕНИЕ: запись в FlowField без пояснения
      CustomerL.Balance := 0; // cached subtotal       // НЕ трогать: есть пояснение
      CustomerL.CALCFIELDS(Balance);                   // НЕ трогать
```

**Тесты:** [cal070_flowfield_assign_test.go](internal/rules/cal070_flowfield_assign_test.go)

<a id="cal071"></a>
### CAL071 — триггеры временных записей (LC0078)

`TempLineL.INSERT(TRUE)` для `TEMPORARY Record` запускает триггер, который может изменить данные в других таблицах. Правило предупреждает о явном `TRUE` и сохраняет исходный вызов.

<a id="cal072"></a>
### CAL072 — контракт подписчика событий против издателя (AL LC0065)

Только диагностика (`error`, без автоисправления). Каждую процедуру `[EventSubscriber]` правило сверяет с издателем, на который она ссылается: издатель события должен существовать в целевом объекте (включая `LOCAL`-издателей текущего объекта), каждый параметр подписчика с совпадающим именем должен совпадать с параметром издателя по модификатору `VAR` и по типу, а для стандартных validate-событий таблицы `ElementName` должен быть известным полем. Подписчик может принимать подмножество параметров издателя.

```cal
    [Integration]
    PROCEDURE OnBeforePost@1(VAR IsHandled@1000 : Boolean; Amount@1001 : Decimal);
    BEGIN
    END;

    [EventSubscriber(Codeunit,50010,OnBeforePost)]
    LOCAL PROCEDURE HandleBeforePost@1(IsHandled@1000 : Boolean;  // НАРУШЕНИЕ: нет VAR, как у издателя
                                       Amount@1001 : Text[50]);    // НАРУШЕНИЕ: тип не совпадает с Decimal
    BEGIN
    END;
```

- **Исключения (анти-FP):** неопределяемая или неоднозначная цель (неизвестный/неоднозначный ID, объект вне рабочей области, имя нет-таблицы, виртуальная таблица) молча пропускается; стандартные триггерные события не ищутся среди издателей, а системные триггеры (`OnRun` и т.п.) не считаются отсутствующими издателями; параметр `Sender` принимается неявно (издатель может использовать `IncludeSender`); неизвестные и wildcard-типы не диагностируются. Дифф-режим по-прежнему учитывается: проверяются только подписчики, попавшие в diff-scope.

**Тесты:** [cal072_event_contract_test.go](internal/rules/cal072_event_contract_test.go)

---

<a id="cal073"></a>
### CAL073 — сброс флага `IsHandled` в подписчике событий (AL LC0071)

Предупреждает (без изменения файла), если в теле `[EventSubscriber]` сбрасывается `VAR`-параметр флага (`IsHandled`, `Handled`, с учётом суффикса параметров из конфига) через `IsHandled := FALSE` или `CLEAR(IsHandled)`. Издатели событий (`[Integration]`/`[Business]`), обычные процедуры, `IsHandled := TRUE`, выражения (`IsHandled OR CondL`), одноимённые поля (`Rec.IsHandled`) и `WITH` не затрагиваются.

```cal
    [EventSubscriber(Codeunit,50010,OnBeforePost)]
    LOCAL PROCEDURE HandleBeforePost@1(VAR IsHandled@1000 : Boolean);
    BEGIN
      IsHandled := FALSE;    // НАРУШЕНИЕ: сброс флага обработанного события
      CLEAR(IsHandled);      // НАРУШЕНИЕ: сброс через CLEAR
      IsHandled := TRUE;     // НЕ трогать
    END;
```

**Тесты:** [cal073_ishandled_reset_test.go](internal/rules/cal073_ishandled_reset_test.go)

---

<a id="cal074"></a>
### CAL074 — действие страницы без эффекта (AA0194)

В блоках `ACTIONS` страницы правило проверяет каждое действие после очистки CAL001. В примере предупреждение относится только к `ShowDetails`. У соседнего действия есть собственный `RunObject`.

```cal
    ActionList=ACTIONS
    {
      { 1;0;Action;Name=ShowDetails;OnAction=BEGIN END; }
      { 2;0;Action;Name=ShowOrders;RunObject=Page 42; }
    }
```

Пустой обработчик и обработчик с одними комментариями не выполняют команд. Группы, контейнеры, разделители, системные действия и неоднозначные записи пропускаются. CAL074 не удаляет действия.

**Тесты** [cal074_empty_action_test.go](internal/rules/cal074_empty_action_test.go).

---

<a id="cal080"></a>
### CAL080 — неразрешённые идентификаторы и члены

Только диагностика (`error`, без автоисправления). Предкомпиляторная проверка: неизвестные идентификаторы, неизвестные члены у известных схем объектов, вызовы `LOCAL`-процедур другого объекта и неизвестные значения `Option`.

```cal
    PROCEDURE Calc@1();
    VAR
      CustomerL@1000 : Record 18;
    BEGIN
      CustomerL.GET('10000');
      TotalL := CustomerL.Balanc;             // НАРУШЕНИЕ: неизвестный член 'Balanc' у Record 18
      UnknownTotalL := 1;                     // НАРУШЕНИЕ: неизвестный идентификатор 'UnknownTotalL'
      OtherCustL.DoLocalCalc();               // НАРУШЕНИЕ: DoLocalCalc — LOCAL в другом объекте
    END;
```

- **Исключения (анти-FP):** встроенные и системные идентификаторы/квалификаторы; методы `Record` в контексте собственного `Rec` или активного `WITH`; голые имена полей/ключей внутри аргументов методов вида `SETRANGE`/`SETFILTER`/`VALIDATE`/`CALCFIELDS` и др.; получатели типов DotNet/Automation/OCX/Variant/RecordRef/FieldRef/KeyRef/TestPage/Query/Page/Form/Report/XMLport (динамические или не полностью каталогизированные для NAV 2017); неизвестная схема `SourceTable` текущего объекта (неявные поля не отличить от опечаток); неизвестный `WITH` и неразрешённые схемы; неизвестные значения `Option` проверяются только при известных вариантах опции. В diff-режиме учитывается `LineChanged`.

**Тесты:** [cal080_unresolved_test.go](internal/rules/cal080_unresolved_test.go)

---

<a id="cal081"></a>
### CAL081 — сигнатуры вызовов пользовательских процедур

Только диагностика (`error`, без автоисправления). Проверяет вызовы пользовательских процедур (своего объекта и публичных процедур других объектов рабочей области): число аргументов, аргументы-выражения (не переменные и не поля) для `VAR`-параметров, доказуемо несовместимые типы аргументов и void-процедуру, использованную как значение.

```cal
    PROCEDURE Calc@1(AmountP@1000 : Decimal; FlagP@1001 : Boolean);
    BEGIN
      PostAmount(AmountP, 'EXTRA');        // НАРУШЕНИЕ: PostAmount ожидает 1 аргумент, передано 2
      PostAmount(FlagP);                   // НАРУШЕНИЕ: аргумент 1 имеет тип Boolean, ожидается Decimal
      SetTotal(AmountP + 1);               // НАРУШЕНИЕ: VAR-параметр SetTotal требует переменную или поле
      IF PostAmount(AmountP) THEN          // НАРУШЕНИЕ: PostAmount не возвращает значение
        EXIT;
    END;
```

- **Исключения (анти-FP):** вызовы, разрешённые моделью в системный builtin (например, двухаргументный `EVALUATE` рядом с пользовательской процедурой `Evaluate`), глобальные builtin без префикса, процедуры событий и неразрешённые вызываемые процедуры с неизвестной сигнатурой не проверяются; неизвестный или wildcard-тип аргумента никогда не диагностируется; вызов без скобок проверяется только на число аргументов (процедура с параметрами обязана вызываться с ними); при несовпадении числа аргументов дальнейшие проверки по позициям не выполняются. В diff-режиме учитываются только изменённые строки тела.

Для объявленной выше процедуры `Calc` вызов `Calc(AmountP)` даёт ошибку количества аргументов. В `Calc(AmountP,)` редактор подчёркивает запятую и сообщает, что пропущен аргумент №2 `FlagP`. Пробелы и комментарии после запятой не заменяют аргумент.

**Тесты:** [cal081_call_signature_test.go](internal/rules/cal081_call_signature_test.go)

---

<a id="cal082"></a>
### CAL082 — доказуемо несовместимые типы

Только диагностика (`error`, без автоисправления). Консервативная проверка статически доказуемых несовместимостей типов в присваиваниях (`:=`, `+=`, `-=`, `*=`, `/=`), условиях `IF`/`WHILE`/`UNTIL`, значениях `EXIT(expr)` и заголовках циклов `FOR` (тип переменной цикла и типы границ).

```cal
    PROCEDURE Calc@1() Result : Integer;
    VAR
      TextL@1000 : Text[50];
      FlagL@1001 : Boolean;
    BEGIN
      FlagL := TextL;          // НАРУШЕНИЕ: нельзя присвоить Text переменной типа Boolean
      IF TextL THEN            // НАРУШЕНИЕ: условие IF должно быть Boolean, получен Text
        EXIT(TextL);           // НАРУШЕНИЕ: тип EXIT несовместим с типом возврата Integer
    END;
```

- **Исключения (анти-FP):** неизвестные и wildcard-типы никогда не дают диагностику; неразрешённые выражения (неизвестный тип значения) пропускаются; присваивание в заголовке `FOR` не проверяется дважды (его проверяет отдельный разбор заголовка `FOR`); членские доступы (`Rec.Field`) не путаются с условиями/операторами. Собственный тип возврата процедуры при `EXIT` без возвращаемого типа даёт отдельную диагностику «EXIT со значением в процедуре без типа возврата». В diff-режиме учитывается `LineChanged`.

**Тесты:** [cal082_type_mismatch_test.go](internal/rules/cal082_type_mismatch_test.go)

---

<a id="cal083"></a>
### CAL083 — целостность объявлений

Только диагностика (`error`, без автоисправления). Проверяет объект целиком независимо от diff-режима: повторяющиеся имена переменных, параметров и возвращаемого значения внутри одной области (глобальный `VAR`, каждая процедура, каждый триггер) без учёта регистра; повторяющиеся имена не-`EVENT`-процедур в `CODE`; повторяющиеся числовые `@ID` в одной области (включая общий пул ID параметров и локальных переменных процедуры); повторяющиеся ID и имена в `FIELDS`; лимиты имён NAV 2017 (30 символов — объект и поле, 128 — переменная, параметр и процедура) и длину `Code`/`Text`-полей вне диапазона 1..250.

```cal
    VAR
      TotalL@1000 : Decimal;
      totall@1001 : Integer;     // НАРУШЕНИЕ: повторяющееся имя переменной (без учёта регистра)
      OtherL@1000 : Decimal;     // НАРУШЕНИЕ: повторяющийся @ID 1000 в одной области

    PROCEDURE Calc@1(Amount@1000 : Decimal);
    VAR
      Amount@1000 : Decimal;     // НАРУШЕНИЕ: имя и @ID параметра повторяются локально
    BEGIN
    END;
```

- **Исключения (анти-FP):** возвращаемое значение участвует в проверках имён, но не в проверках `@ID`; процедуры-`EVENT` не участвуют в дубликатах имён процедур; объявление без `@ID` не даёт диагностику дубля ID; поле `Text` без явной длины не диагностируется; в diff-режиме дубли имён оставляет CAL041, если он включён (ID и длины всегда проверяет CAL083), а диагностики по неизменённым строкам и нетронутым процедурам подавляются. Правило работает в CLI и в LSP (Tier-1).

**Тесты:** [cal083_decl_integrity_test.go](internal/rules/cal083_decl_integrity_test.go)

---

<a id="cal084"></a>
### CAL084 — ссылки на поля в метаданных таблицы

Только диагностика (`error`, без автоисправления). Для объектов `Table` сверяет поле-ссылки в метаданных с фактически объявленными `FIELDS`: каждое поле ключа `KEYS` должно существовать в своей таблице; явно указанное целевое поле `TableRelation` должно существовать в целевой таблице; целевое поле `CalcFormula` для `Lookup`/`Sum`/`Min`/`Max`/`Average` должно существовать в целевой таблице.

```cal
    { 3   ;   ;Customer No.       ;Code20       ;TableRelation=Customer."No2" }  // НАРУШЕНИЕ: поле No2 нет в Customer
    KEYS
    {
      {    ;Customer No.,Balance ;Clustered=Yes }                                // НАРУШЕНИЕ: Balance нет в FIELDS этой таблицы
    }
```

- **Исключения (анти-FP):** неразрешимая целевая таблица (не текущий объект, отсутствует в индексе рабочей области, не известная виртуальная/системная таблица, неоднозначное совпадение имени) молча пропускается — неполная рабочая область не даёт ложных срабатываний; `TableRelation` без явного поля неявно ссылается на первичный ключ и никогда не диагностируется; `CalcFormula` вида `Count`/`Exist` называют только таблицу без целевого поля и также не диагностируются. В diff-режиме сообщаются только изменённые строки.

**Тесты:** [cal084_metadata_refs_test.go](internal/rules/cal084_metadata_refs_test.go)

---

<a id="cal085"></a>
### CAL085 — синтаксические ошибки (CST)

Только диагностика (`error`, без автоисправления) на CLI-пути `check`/`gitlab-review`: ошибки CST-парсера `internal/syntax` публикуются как `CAL085` с тем же span, что и у остальных правил (BOM при необходимости снимается до разбора). В LSP правило отключено, чтобы не дублировать собственные `SYNTAX`-диагностики редактора; синтаксис там показывает сервер редактора.

```cal
    PROCEDURE Foo@1();
    BEGIN
      X := 1
      Y := 2;        // НАРУШЕНИЕ (CAL085): пропущена ';' после X := 1
    END;
```

- **Исключения (анти-FP):** пустой исходник не даёт диагностик; координаты span не сдвигаются BOM (`obj.Raw` без BOM); в diff-режиме сообщаются только ошибки, чей span пересекает изменённую строку. Корректный код (в том числе массивы, `FOREACH`, DotNet-переменные) не диагностируется.

**Тесты:** [cal085_syntax_test.go](internal/rules/cal085_syntax_test.go)

---

## 6. Комбинированные и режимные тесты

- **Все правила на Codeunit целиком:** [all_rules_codeunit](testdata/cases/all_rules_codeunit/input/c50100%20-%20All%20Rules%20Combined.txt) -> [expected](testdata/cases/all_rules_codeunit/expected/c50100%20-%20All%20Rules%20Combined.txt).
- **Вложенные триггеры (Table / Report / XMLport):** правила применяются к `OnValidate`, `OnAfterGetRecord`, `OnPreXMLport` и др. — [all_rules_table](testdata/cases/all_rules_table/input/t50101%20-%20Custom%20Entry.txt), [all_rules_report](testdata/cases/all_rules_report/input/r50102%20-%20Custom%20Report.txt), [all_rules_xmlport](testdata/cases/all_rules_xmlport/input/x50103%20-%20Custom%20Export.txt).
- **Отключение правил в конфиге:** выключенные правила не применяются, остальные работают — [TestConfigToggleDisablesSpecificRules](internal/rules/rules_test.go#L175).
- **Diff-режим (`MaxOldFunctionLines`):** при `>0` неизменённые строки больших старых процедур и их `WITH` не трогаются, форматируются только новые строки; при `0` любая затронутая процедура чистится целиком, а нетронутые остаются байт-в-байт — [diff_mode_test.go](internal/rules/diff_mode_test.go).
- **Идемпотентность и сохранность:** повторный прогон даёт 0 изменений, при всех выключенных правилах вход равен выходу байт-в-байт, CRLF сохраняется — [rules_test.go](internal/rules/rules_test.go#L84).

---

## 7. Инфраструктура (не правила)

| Аспект | Что проверяется | Тесты |
|---|---|---|
| Лексер | Lossless round-trip CRLF, комментарии, строки с `''`, quoted-ident, `0D` | [parser_test.go](internal/cal/parser_test.go#L14) |
| Парсер секций | `VAR`, `PROCEDURE`, `[EventSubscriber]` | [parser_test.go](internal/cal/parser_test.go#L29), [events_test.go](internal/cal/events_test.go#L8) |
| CLI | Режимы `fix` / `check` / `diff` | [cli_test.go](internal/cli/cli_test.go#L20) |
| Git-режимы | Сценарии staged / branch / CI diff | [git_workflow_test.go](internal/cli/git_workflow_test.go#L39) |
