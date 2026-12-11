# Примеры исполнения правил PreReviewCAL

Документ сгенерирован по всем существующим тестам: golden-кейсы `testdata/cases/` (проверяются `TestGoldenCases` — побайтовое сравнение, идемпотентность, round-trip, CRLF), unit-тесты и дифф-тесты режимов.

Правила, помеченные «только warning», не изменяют код. Комментарии `//` в примерах показывают: **НАРУШЕНИЕ** — что нарушало правило; **Исправлено** — что изменил процессор; **НЕ трогать** — что выглядело как нарушение, но менять его нельзя.

## Сводная таблица

| Правило | Что делает | Тест |
|---|---|---|
| [CAL001](#cal001) | Удаляет неиспользуемые локальные переменные, пустые `VAR`-блоки, [пустые триггеры и неиспользуемые пустые `LOCAL PROCEDURE`](#cal001-empty-triggers); `warning` на триггеры/процедуры только с комментариями (bugs #3, задача 7) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [TestEmptyTriggerTableRemoval](internal/rules/empty_trigger_test.go#L68), [TestUnreferencedCommentOnlyLocalProcedureRemoved](internal/rules/empty_proc_test.go) |
| [CAL002](#cal002) | Удаляет неиспользуемые глобальные переменные | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [input](testdata/cases/cal002_unused_global/input/p50002%20-%20Unused%20Global%20Page.txt) / [expected](testdata/cases/cal002_unused_global/expected/p50002%20-%20Unused%20Global%20Page.txt) |
| [CAL003](#cal003) | Неиспользуемый параметр — только warning, без правок; [события NAV 2017](#cal003-cal011-nav2017) | [TestDiagnosticWarnings#L124](internal/rules/rules_test.go#L124), [TestNAV2017EventPublisherExclusion](internal/rules/events_rules_test.go#L65), [c50003](testdata/cases/cal003_unused_param/input/c50003%20-%20Unused%20Param.txt) / [c50023](testdata/cases/nav2017_events/input/c50023%20-%20NAV2017%20Events.txt) |
| [CAL004](#cal004) | Локальные `TextConst` переносит в глобальный `VAR` | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [input](testdata/cases/cal004_local_textconst/input/c50004%20-%20Local%20TextConst.txt) / [expected](testdata/cases/cal004_local_textconst/expected/c50004%20-%20Local%20TextConst.txt) |
| [CAL006](#cal006-hardcoded-textconst) | Пункт 6.4: хардкод-строки выражений -> глобальные `TextConst<N>Err/Qst/Msg` (дедуп, экранирование, тех-контексты) | [TestTextConstSuffixesByContext#L33](internal/rules/textconst_rule_test.go#L33), [input](testdata/cases/hardcoded_textconst/input/c50041%20-%20Hardcoded%20TextConst.txt) / [expected](testdata/cases/hardcoded_textconst/expected/c50041%20-%20Hardcoded%20TextConst.txt) |
| [CAL005](#cal005) | Удаляет `WITH ... DO`, квалифицирует все ссылки; [строгая схема + обязательный `--symbols-dir`](#cal005-strict) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [input](testdata/cases/cal005_no_with/input/c50005%20-%20No%20With.txt) / [expected](testdata/cases/cal005_no_with/expected/c50005%20-%20No%20With.txt) |
| [CAL010](#cal010) | Суффикс `L` у локальных переменных; >30 символов — только warning; [конфликт с builtin](#cal010-011-033-builtin-conflict); `excludePattern` — исключение `TEST/` по пути объекта | [TestDiagnosticWarnings#L168](internal/rules/rules_test.go#L168), [suffix_exclude_test.go](internal/rules/suffix_exclude_test.go), [input](testdata/cases/cal010_local_suffix/input/c50010%20-%20Local%20Suffix.txt) / [expected](testdata/cases/cal010_local_suffix/expected/c50010%20-%20Local%20Suffix.txt) |
| [CAL011](#cal011) | Суффикс `P` у параметров; `[EventSubscriber]` — только warning; [события NAV 2017](#cal003-cal011-nav2017); `excludePattern` — исключение `TEST/` по пути объекта | [TestDiagnosticWarnings#L143](internal/rules/rules_test.go#L143), [suffix_exclude_test.go](internal/rules/suffix_exclude_test.go), [input](testdata/cases/cal011_param_suffix/input/c50011%20-%20Param%20Suffix%20And%20EventSub.txt) / [expected](testdata/cases/cal011_param_suffix/expected/c50011%20-%20Param%20Suffix%20And%20EventSub.txt) |
| [CAL012](#cal012) | Регистр идентификаторов по объявлению | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [input](testdata/cases/cal012_identifier_casing/input/c50012%20-%20Identifier%20Casing.txt) / [expected](testdata/cases/cal012_identifier_casing/expected/c50012%20-%20Identifier%20Casing.txt) |
| [CAL020](#cal020) | `()` к вызовам без аргументов; [EXIT](#cal020-exit); [защита DotNet/Automation/OCX](#cal020-cal033-dotnet) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [input](testdata/cases/cal020_call_parens/input/c50020%20-%20Call%20Parens.txt) / [expected](testdata/cases/cal020_call_parens/expected/c50020%20-%20Call%20Parens.txt) |
| [CAL021](#cal021) | Удаляет избыточные скобки; [без склейки токенов](#cal021-glue) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [input](testdata/cases/cal021_redundant_parens/input/c50021%20-%20Redundant%20Parens.txt) / [expected](testdata/cases/cal021_redundant_parens/expected/c50021%20-%20Redundant%20Parens.txt) |
| [CAL030](#cal030) | Отступы блоков (`+2`), стек diff-режима, ветки `CASE`, [маркеры `<<`/`>>`](#cal030-markers), [лимит 132 символа и переносы](#cal030-line-wrap) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [indentation_rules_test.go](internal/rules/indentation_rules_test.go), [line_wrap_test.go](internal/rules/line_wrap_test.go) |
| [CAL031](#cal031-single) | Размещение `IF`/`THEN`/`ELSE`, `CASE`, `REPEAT`, разделение `;`, [многострочный `IN [...]`](#cal031-in-list) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [control_flow_format_test.go](internal/rules/control_flow_format_test.go), [line_wrap_test.go](internal/rules/line_wrap_test.go) |
| [CAL032](#cal032) | Пробелы вокруг операторов, запятых, скобок и inline-комментариев `{...}` | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [spacing_rules_test.go](internal/rules/spacing_rules_test.go) |
| [CAL033](#cal033) | Ключевые слова и встроенные функции в UPPERCASE; [защита DotNet](#cal020-cal033-dotnet) и [конфликтов builtin](#cal010-011-033-builtin-conflict) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [dotnet_guard_test.go](internal/rules/dotnet_guard_test.go), [builtin_conflict_test.go](internal/rules/builtin_conflict_test.go) |
| [CAL034](#cal034) | Убирает двойные `;;`, лишние пустые строки и [пустые `CASE` / `ELSE;`](#cal034-case-cleanup) | [TestGoldenCases#L24](internal/rules/rules_test.go#L24), [case_cleanup_test.go](internal/rules/case_cleanup_test.go), [c50035](testdata/cases/case_empty_cleanup/input/c50035%20-%20Case%20Cleanup.txt) |
| [CAL035](#cal035-commented-code) | Удаляет отдельные `{...}`-блоки и закомментированный `//`-код, чистит пустые пары `<<`/`>>`, защищает `{...}` | [comments_rules_test.go](internal/rules/comments_rules_test.go), [input](testdata/cases/comments_cleanup/input/c50040%20-%20Comments%20Cleanup.txt) / [expected](testdata/cases/comments_cleanup/expected/c50040%20-%20Comments%20Cleanup.txt) |
| [CAL040](#cal040) | Уникальность числовых ID после git-слияний: ID из `--priority-ref` неизменяемы, дубликаты входящих объектов перенумеровываются (+переименование файла), дубликаты секций/`@anchor` — внутри объекта | [TestCAL040ObjectIDDuplicateRenumber](internal/cli/cal040_test.go), [TestBuildPlanModifiedDuplicateConflicts](internal/uniqueness/uniqueness_test.go), [cal040_section_ids](testdata/cases/cal040_section_ids/input/p50060%20-%20CAL040%20Section%20IDs.txt) |
| [CAL041](#cal041) | Уникальность имен в области видимости (дубли git-мерджей): идентичные дубли удаляются, конфликты — ошибка; `renameSuffix` переименовает входящий дуп и правит ссылки только в измененном коде; только diff-режим | [TestCal041DuplicateVarIdentical#L77](internal/rules/cal041_test.go#L77), [TestCal041DuplicateFuncConflictRenameSuffix#L256](internal/rules/cal041_test.go#L256), [TestCal041BaselineNameImmutable#L374](internal/rules/cal041_test.go#L374) |
| [CAL050](#cal050) | AL AA0131: число `%1..%99`-плейсхолдеров в формате `STRSUBSTNO`/`ERROR`/`MESSAGE`/`CONFIRM` против числа аргументов; формат из литерала или `TextConst` (все языки); только warning, файл не изменяется (Pass 10) | [TestCAL050Basics](internal/rules/cal050_placeholders_test.go), [TestCAL050TextConstLanguages](internal/rules/cal050_placeholders_test.go), [TestCAL050DiffModes](internal/rules/cal050_placeholders_test.go) |
| [CAL051](#cal051-calcdate) | AL AA0462: строковая формула даты в `CALCDATE(...)` должна быть заключена в угловые скобки `<...>`; **только warning**, файл не изменяется | [TestCAL051StringLiterals](internal/rules/cal051_calcdate_test.go), [TestCAL051StrSubstNo](internal/rules/cal051_calcdate_test.go), [TestCAL051Variables](internal/rules/cal051_calcdate_test.go), [TestCAL051DiffModes](internal/rules/cal051_calcdate_test.go) |
| [CAL052](#cal052) | Только проверка (без правок): паттерны доступа к Record — `FINDSET`/`FIND('-')`/`FIND('+')` без `NEXT` (AA0181), `GET`/`FINDFIRST`/`FINDLAST` вместе с `NEXT` (AA0233), проверки существования через `COUNT()` в сравнении с 0 и неиспользуемые по данным `FINDFIRST`/`FINDLAST` у локальных Record — нужен `ISEMPTY()` (LC0081) | [cal052_record_access_test.go](internal/rules/cal052_record_access_test.go) |
| [CAL053](#cal053) | Только warning (AL LC0008): фильтр-операторы (`..`, `*`, `|`, `&`, `<`/`>`, ведущий `@`) в аргументах `FromValue`/`ToValue` вызова `SETRANGE` — вместо них нужен `SETFILTER`; `DotNet`/`Automation`/`OCX`-ресиверы пропускаются | [TestCAL053PositiveCases#L103](internal/rules/cal053_setrange_test.go#L103), [TestCAL053NegativeCases#L126](internal/rules/cal053_setrange_test.go#L126), [TestCAL053DiffModes#L287](internal/rules/cal053_setrange_test.go#L287) |
| [CAL054](#cal054) | AL AA0224: число опций в language-записи `OptionCaptionML` не совпадает с `OptionString` того же поля/control/element — только warning, файл не меняется | [TestCal054RusMismatchOnly](internal/rules/cal054_option_caption_test.go), [TestCal054PageControls](internal/rules/cal054_option_caption_test.go), [TestCal054DiffModeScopesToChangedLines](internal/rules/cal054_option_caption_test.go) |
| [CAL055](#cal055) | Check-only (AL AA0207 + LC0073): процедуры-подписчики `[EventSubscriber]` должны быть `LOCAL`; Boolean-флаги `Handled`/`IsHandled` издателей событий (`[Integration]`/`[Business]`, `[IntegrationEvent]`/`[BusinessEvent]`) должны передаваться по `VAR`; байты файла не изменяются | [TestCAL055SubscriberMustBeLocal](internal/rules/cal055_events_test.go), [TestCAL055PublisherHandledMustBeVAR](internal/rules/cal055_events_test.go), [TestCAL055ProcessReadOnlyAndWired](internal/rules/cal055_events_test.go) |
| [CAL056](#cal056) | Только warning (read-only, AL LC0002): unqualified `COMMIT;` / `COMMIT();` без поясняющего комментария (предыдущей строкой или в конце той же строки); чистые маркеры `// LCG ... <<`/`>>` пояснением не считаются | [TestCal056BareCommitWarns](internal/rules/cal056_commit_test.go), [TestCal056MarkerOnlyWarns](internal/rules/cal056_commit_test.go), [TestCal056DiffModePartial](internal/rules/cal056_commit_test.go) |
| [CAL057](#cal057) | `warning` на неиспользуемые `LOCAL PROCEDURE` (AL AA0228): только проверка (Pass 10), байты файла не изменяются; саморекурсия не считается использованием; исключения — события, атрибуты `[Test]`/`*Handler`, системные триггеры; в diff-режиме нетронутые (`ModeSkip`) процедуры не флагуются; при включенном CAL001 пустые неиспользуемые процедуры уже удалены Pass 9 — дублирующего warning нет | [TestCAL057UnusedLocalProcedureWarnsFileUnmodified](internal/rules/cal057_unused_local_proc_test.go), [TestCAL057SelfRecursiveWarns](internal/rules/cal057_unused_local_proc_test.go), [TestCAL057CAL001Interaction](internal/rules/cal057_unused_local_proc_test.go) |
| [CAL058](#cal058) | AL AA0136: недостижимый код после безусловного `EXIT`/`ERROR(...)` внутри `BEGIN..END`, `REPEAT..UNTIL`, `CASE..ELSE` (только warning, без правок; встроенный `ERROR` не считается при квалифицированном доступе или затенении переменной `Error`) | [TestCal058WarnsAfterExitInBeginEnd](internal/rules/cal058_unreachable_test.go), [cal058_unreachable_test.go](internal/rules/cal058_unreachable_test.go) |
| [CAL059](#cal059) | AL AA0139: запись значения Text/Code со статически известной длиной в цель с меньшим объявленным максимумом (присваивание и `VALIDATE(Field, Value)`) — риск молчаливого усечения, предлагается `COPYSTR`; длина берется из литералов/конкатенаций, переменных/параметров/`TextConst`, полей таблиц (`--symbols-dir` желателен, но не обязателен) и `COPYSTR(..., N|MAXSTRLEN(target))`; только warning, файл не изменяется (Pass 10) | [TestCAL059VariableToVariable](internal/rules/cal059_string_truncation_test.go), [TestCAL059StringLiterals](internal/rules/cal059_string_truncation_test.go), [TestCAL059RecordFieldsWithWorkspace](internal/rules/cal059_string_truncation_test.go), [TestCAL059OwnTableFields](internal/rules/cal059_string_truncation_test.go), [TestCAL059CopyStr](internal/rules/cal059_string_truncation_test.go), [TestCAL059DiffModes](internal/rules/cal059_string_truncation_test.go) |
| [CAL060](#cal060) | AL AA0211: аргументы `CALCFIELDS`/`SETAUTOCALCFIELDS` должны быть только `FlowField` или `BLOB` полями таблицы-ресивера (`Normal`, `FlowFilter` — warning); неквалифицированный вызов относится к собственному `Rec` только без выжившего `WITH`; неизвестные таблицы/поля — молча пропускаются; только warning, файл не изменяется (Pass 10) | [TestCAL060QualifiedFlowFieldAndBlobOK](internal/rules/cal060_calcfields_test.go), [TestCAL060WarnsNormalAndFlowFilter](internal/rules/cal060_calcfields_test.go), [TestCAL060DiffModes](internal/rules/cal060_calcfields_test.go) |
| [CAL061](#cal061) | AL LC0044: совместимость типов и длин полей с одинаковым ID в исходной и целевой таблицах вызова `TRANSFERFIELDS` (допустимо только `Code` <-> `Text`; усечение строки — warning; disabled/FlowField/FlowFilter и отсутствие схемы пропускаются; **только warning**, файл не изменяется) | [TestCAL061TypeMismatchWarns](internal/rules/cal061_transferfields_test.go), [TestCAL061LengthTruncationWarns](internal/rules/cal061_transferfields_test.go), [TestCAL061DiffModes](internal/rules/cal061_transferfields_test.go) |
| [CAL062](#cal062) | AL LC0074: прямая запись в `FlowFilter`-поле — `:=`/`+=`/`-=`/`*=`/`/=` или `VALIDATE(Field, ...)` по квалифицированному Record-ресиверу или неявному `Rec` объекта — только warning, файл не изменяется; `SETRANGE`/`SETFILTER` и чтение полей — НЕ трогать (Pass 10) | [TestCAL062QualifiedAssignAndValidate](internal/rules/cal062_flowfilter_assign_test.go), [TestCAL062UnqualifiedInTable](internal/rules/cal062_flowfilter_assign_test.go), [TestCAL062DiffModes](internal/rules/cal062_flowfilter_assign_test.go) |
| [CAL063](#cal063) | AL LC0075: вызовы `Record.GET()` — число аргументов должно совпадать с первичным ключом таблицы, типы/длину аргументов правило сверяет со схемой таблицы (статически известные литералы, переменные, поля `Rec.Field`, опции `X::Y`); `Setup.GET()` с одиночным `Code`-ключом — идиома, не нарушается; неизвестные выражения и нерезолвнутые таблицы молча пропускаются; **только warning**, файл не изменяется (Pass 10) | [TestCAL063CountAndTypeViolations](internal/rules/cal063_record_get_test.go), [TestCAL063ValidCallsNotFlagged](internal/rules/cal063_record_get_test.go), [TestCAL063UnqualifiedInTableNoWorkspace](internal/rules/cal063_record_get_test.go), [TestCAL063DiffModes](internal/rules/cal063_record_get_test.go) |

---

## 1. Переменные и параметры (CAL001–CAL006, CAL010–CAL012)

<a id="cal001"></a>
### CAL001 — неиспользуемые локальные переменные

**Исходный код:**

```cal
    OnRun=VAR
            UnusedTrigVarL@1000 : Integer;   // НАРУШЕНИЕ: переменная нигде не используется
          BEGIN
    ...
    VAR
      UsedVarL@1000 : Integer;               // НЕ трогать: используется в теле
      UnusedVarL@1001 : Text[50];            // НАРУШЕНИЕ: переменная нигде не используется
      UnusedLocalTxt@1002 : TextConst 'ENU=Never used';  // НАРУШЕНИЕ: нигде не используется
```

**Исправленный код:**

```cal
    OnRun=BEGIN          // Исправлено: пустой VAR-блок удалён вместе с последней переменной
    ...
    VAR
      UsedVarL@1000 : Integer;   // НЕ трогать: осталась (используется)
```

**Тест:** [input](testdata/cases/cal001_unused_local/input/c50001%20-%20Unused%20Local%20Var.txt) / [expected](testdata/cases/cal001_unused_local/expected/c50001%20-%20Unused%20Local%20Var.txt), триггер в таблице: [input](testdata/cases/all_rules_table/input/t50101%20-%20Custom%20Entry.txt), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal001-empty-triggers"></a>
### CAL001 — удаление пустых триггеров

Проход `runEmptyTriggerRule` (выполняется в конце пайплайна, после `CAL001`, `CAL035` и `CAL034`) удаляет свойство триггера целиком (`OnValidate=...;`, `OnPostXMLport=...;`) в секциях `FIELDS` (таблицы), `PROPERTIES` (таблица/page/report/xmlport) и `ELEMENTS` (XMLport), если в триггере нет исполняемого кода, комментариев и переменных — изначально или после очистки `CAL001`/`CAL035`/`CAL034`. **Исключения:** `OnLookup` никогда не удаляется (пустой `OnLookup` меняет поведение UI — появляется кнопка `...`) и `OnRun` в Codeunit. Инлайн-свойства склеиваются со следующим атрибутом через сохранённый `;`, а если триггер был последним/единственным свойством поля или элемента перед `}` — лишняя `;` перед `}` удаляется. В diff-режиме пустые триггеры удаляются только у `ModeFull`-триггеров.

**Исходный код:**

```cal
  PROPERTIES
  {
    OnDelete=BEGIN                    // НАРУШЕНИЕ: пустой триггер - удалить свойство целиком (вместе с пустой строкой после END;)
             END;

    OnInsert=BEGIN                    // НЕ трогать: есть код
               TotalL := 1;
             END;

    OnRename=BEGIN                    // НЕ трогать: есть только комментарий - триггер остаётся
               // explanatory comment stays
             END;

    OnLookup=BEGIN                    // НЕ трогать: исключение OnLookup (кнопка ... в UI)
             END;
  }
  FIELDS
  {
    { 1   ;   ;Entry No.           ;Integer        ;OnValidate=VAR
                                                                  UnusedL@1000 : Integer;  // CAL001 удалит переменную -> триггер станет пустым
                                                                BEGIN
                                                                END;                        // НАРУШЕНИЕ: после CAL001 пустой - удалить свойство, CaptionML подтянется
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
    { 1   ;   ;Entry No.           ;Integer        ;CaptionML=ENU=Entry No. }   // Исправлено: пустое свойство удалено, ';' разделитель сохранён
```

**Тест:** [TestEmptyTriggerTableRemoval](internal/rules/empty_trigger_test.go#L68), [TestEmptyTriggerCodeunitOnRunKept](internal/rules/empty_trigger_test.go#L104), [TestEmptyTriggerXMLportElements](internal/rules/empty_trigger_test.go#L134), [TestEmptyTriggerDiffModeKeepsUntouched](internal/rules/empty_trigger_test.go#L179), [TestEmptyTriggerRuleDisabledWithCAL001](internal/rules/empty_trigger_test.go#L193), golden: [input](testdata/cases/empty_trigger_cleanup/input/t50036%20-%20Empty%20Trig%20Table.txt) / [expected](testdata/cases/empty_trigger_cleanup/expected/t50036%20-%20Empty%20Trig%20Table.txt)

<a id="cal001-empty-procs"></a>
### CAL001 — пустые и comment-only процедуры (bugs #3, задача 7)

Pass 9 (`runEmptyTriggersAndProcsRule`) дополнительно анализирует `PROCEDURE` в `CODE` (только `ModeFull`, в diff-режиме нетронутые процедуры не удаляются и не получают warning):
- **глобальная `PROCEDURE`** с пустым телом или только с комментариями (в т.ч. после `CAL035`) — остаётся + `warning` (`global procedure '...' contains no/only comments...`);
- **`LOCAL PROCEDURE`** без исполняемого кода: если имя нигде не referenced (тела всех процедур, встроенные триггеры, `obj.ExternalRefs`, имена `EVENT`/атрибуты; включая квалифицированные `Rec.LocalProc()`) — удаляется целиком (атрибуты, заголовок, локальный `VAR`, тело `BEGIN ... END;` и пустая строка-разделитель); при наличии ссылок — остаётся + `warning` (чтобы не сломать компиляцию);
- удаление каскадное: если удаление `LocalA` освободило единственную ссылку на пустую `LocalB` — удаляется и `LocalB`; при удалении хотя бы одной локальной процедуры повторно запускается `CAL002` (освободившийся глобал удаляется за один прогон — идемпотентность);
- **исключения (не удалять и не предупреждать):** издатели событий `[Integration]`/`[Business]`/`[IntegrationEvent]`/`[BusinessEvent]`, `[EventSubscriber]`, `[Test]` и любые атрибуты с суффиксом `Handler` (`[MessageHandler]`, `[ModalPageHandler]`, `[StrMenuHandler]`, ...), `EVENT`-процедуры, триггеры `OnLookup` и `OnRun` в Codeunit.

**Тест:** [empty_proc_test.go](internal/rules/empty_proc_test.go) — [comment-only trigger warned](internal/rules/empty_proc_test.go), [global procs warned](internal/rules/empty_proc_test.go), [unreferenced local removed](internal/rules/empty_proc_test.go), [cascading + CAL002 one pass](internal/rules/empty_proc_test.go), [referenced kept](internal/rules/empty_proc_test.go), [exclusions silent](internal/rules/empty_proc_test.go), [diff mode keeps untouched](internal/rules/empty_proc_test.go)

<a id="cal002"></a>
### CAL002 — неиспользуемые глобальные переменные

**Исходный код:**

```cal
    VAR
      UsedInVisibleGlobal@1002 : Boolean INDATASET;  // НЕ трогать: используется
      UnusedGlobal@1003 : Decimal;                   // НАРУШЕНИЕ: нигде не используется
      UnusedGlobal2@1004 : Code[20];                 // НАРУШЕНИЕ: нигде не используется
```

**Исправленный код:**

```cal
    VAR
      UsedInVisibleGlobal@1002 : Boolean INDATASET;  // неиспользуемые удалены
```

**Тест:** [input](testdata/cases/cal002_unused_global/input/p50002%20-%20Unused%20Global%20Page.txt) / [expected](testdata/cases/cal002_unused_global/expected/p50002%20-%20Unused%20Global%20Page.txt), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal003"></a>
### CAL003 — неиспользуемый параметр (только warning)

**Исходный код (остаётся без изменений):**

```cal
    PROCEDURE Calculate@1(AmountP@1000 : Decimal;     // НЕ трогать: параметр используется
                          UnusedParamP@1001 : Integer) Result : Decimal;
    BEGIN
      Result := AmountP * 2;
    END;
```

**Исправленный код:** без изменений — по `UnusedParamP` выдаётся только `warning` (автоудаление параметров запрещено, это меняло бы сигнатуру).

**Тест:** [input](testdata/cases/cal003_unused_param/input/c50003%20-%20Unused%20Param.txt) / [expected](testdata/cases/cal003_unused_param/expected/c50003%20-%20Unused%20Param.txt), [TestDiagnosticWarnings/CAL003_warning](internal/rules/rules_test.go#L124)

<a id="cal004"></a>
### CAL004 — локальные `TextConst` в глобальный `VAR`

**Исходный код (объявление в процедуре):**

```cal
    VAR
      ConfirmMsg@1005 : TextConst 'ENU=Proceed with %1?;RUS=Продолжить для %1?';  // НАРУШЕНИЕ: TextConst должен быть глобальным
      TotalQty@1006 : Decimal;                                       // НЕ трогать: не TextConst
```

**Исправленный код (в глобальном `VAR`, `@ID` перенумерован):**

```cal
    VAR
      UsedGlobal@1001 : Integer;                                     // НЕ трогать: уже глобальная, используется
      ConfirmMsg@1002 : TextConst 'ENU=Proceed with %1?;RUS=Продолжить для %1?';  // Исправлено: перенесён в глобальный VAR
```

**Тест:** [input](testdata/cases/cal004_local_textconst/input/c50004%20-%20Local%20TextConst.txt) / [expected](testdata/cases/cal004_local_textconst/expected/c50004%20-%20Local%20TextConst.txt), [all_rules_codeunit](testdata/cases/all_rules_codeunit/expected/c50100%20-%20All%20Rules%20Combined.txt), [TestGoldenCases](internal/rules/rules_test.go#L24), [TestLocalTextConstStripsLSuffix](internal/rules/textconst_rule_test.go), [TestLocalTextConstReusesIdenticalGlobal](internal/rules/textconst_rule_test.go), [TestLocalTextConstNameConflictWarns](internal/rules/textconst_rule_test.go)

При переносе суффикс локальных переменных (`CAL010.suffix`, дефолт `L`) снимается, если перед ним строчная буква или цифра: `BirthDateErrL` -> `BirthDateErr`, `TextConst1L` -> `TextConst1` (но не `InvalidXML`), ссылки в теле переименовываются. Если в глобальном `VAR` уже есть идентичная `TextConst` с таким именем — она переиспользуется без дубликата; конфликт нового имени с глобалом/процедурой/полем/`DataItem`/локальной переменной — предупреждение без автопереноса.

<a id="cal006-hardcoded-textconst"></a>
### CAL006 — строковые литералы в глобальные `TextConst` (пункт 6.4)

Новое правило CAL006 / hardcoded-textconst: текстовые литералы выражений поднимаются в глобальные `TextConst` с возрастающим номером `<N>` (занятые имена в `VAR`, поля таблицы, локальные переменные/параметры пропускаются) и суффиксом по контексту вызова: `ERROR`/`FIELDERROR` -> `Err`, `CONFIRM` -> `Qst`, `MESSAGE`/`STRSUBSTNO`/`STRMENU`/`DIALOG.*` и прочие выражения -> `Msg`. Порядок в движке — после CAL004 (нет коллизий имён/`@ID`) и перед форматированием CAL030–CAL034. Дедупликация: одинаковая `(значение, суффикс)` — одна константа; идентичная существующая глобальная `TextConst` переиспользуется. Формат значения — реальный C/SIDE NAV 2017: запятая и `#` не экранируются; сегмент языка `<LANG>=<значение>`, где значение оборачивается в `"..."` (`"` -> `""`) только при наличии `;`, `=`, `"` или ведущих/концевых пробелов; одиночные `'` удваиваются во внешнем литерале `'...'`. Тестовые объекты (`Subtype=Test`/`TestRunner`) пропускаются при `skipTestCodeunits: true` (дефолт). Параметры `textConst`: `languages` (дефолт `["ENU","RUS"]`, одно значение на оба кода), `skipTestCodeunits`, `excludeFunctions` (точные имена и префиксные маски `PREFIX.*`, например `ASSERT.*` для квалифицированных вызовов `Assert.AreEqual`), `excludePatterns` (дефолты: SQL-выражения `SELECT/INSERT/UPDATE...SET/DELETE/EXEC`, строки, начинающиеся с `{`/`[`/`"`).

Не поднимаются (даже если похожи на текст):
- литералы без пробелов (`''`, `'OPEN'`, `'Selection'`, `'<>0'`, `'NAV-46640'`, `'GTD_REVERT'`);
- коды без строчных букв (`'SOME CODE 5'`) и чисто шаблонные строки без слов (`'%1 %2 - %3, %4, %5'`);
- метки `CASE` (перед `:`), операнды сравнений `=`/`<>`/`<`/`>`/`<=`/`>=` (с любой стороны) и границ диапазонов `..`, списки `IN [...]`;
- технические контексты: `SETFILTER`, `SETRANGE`, 3-й аргумент `FORMAT`, `CALCDATE`, `DELCHR`, `CONVERTSTR`, `STRPOS` + настроенные исключения (включая маску `ASSERT.*`).

**Исходный код:**

```cal
      IF DocNoP = '' THEN
        ERROR('Document number is missing');             // НАРУШЕНИЕ: UI-текст в ERROR -> Err
      MESSAGE('Processed %1 documents for total %2', 5, TotalL);  // НАРУШЕНИЕ: MESSAGE -> Msg
      IF CONFIRM('Continue with next batch?', FALSE) THEN         // НАРУШЕНИЕ: CONFIRM -> Qst
        MESSAGE('Continuing now %1', DocNoP);
      ERROR('Document number is missing');               // дублиат -> переиспользует ту же Err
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
        ERROR(TextConst1Err);                            // Исправлено
      MESSAGE(TextConst2Msg, 5, TotalL);                 // Исправлено
      IF CONFIRM(TextConst3Qst, FALSE) THEN              // Исправлено
        MESSAGE(TextConst4Msg, DocNoP);                  // Исправлено
      ERROR(TextConst1Err);                              // Исправлено: переиспользован дубликат
      DocNoP := FORMAT(TotalL, 0, '<[ >]');              // НЕ тронуто
      IF DocNoP IN ['Draft mode', 'Open state'] THEN     // НЕ тронуто
```

**Тест:** [textconst_rule_test.go](internal/rules/textconst_rule_test.go#L33) ([суффиксы](internal/rules/textconst_rule_test.go#L33), [дедуп](internal/rules/textconst_rule_test.go#L75), [разные суффиксы](internal/rules/textconst_rule_test.go#L94), [исключения](internal/rules/textconst_rule_test.go#L107), [коллизия имён](internal/rules/textconst_rule_test.go#L148), [переиспользование глобала](internal/rules/textconst_rule_test.go#L185), [экранирование](internal/rules/textconst_rule_test.go#L222), [триггеры](internal/rules/textconst_rule_test.go#L243), [выключено](internal/rules/textconst_rule_test.go#L280), [идемпотентность](internal/rules/textconst_rule_test.go#L299), [кастомные параметры](internal/rules/textconst_rule_test.go#L313)), [TestTextConstConfigDefaultsAndOverride](internal/config/textconst_config_test.go#L8), golden: [input](testdata/cases/hardcoded_textconst/input/c50041%20-%20Hardcoded%20TextConst.txt) / [expected](testdata/cases/hardcoded_textconst/expected/c50041%20-%20Hardcoded%20TextConst.txt)

<a id="cal051-calcdate"></a>
### CAL051 — формула даты `CALCDATE` в угловых скобках (AL AA0462)

**Только warning** (`Fixed: false`), проверка без правок байт файла. Исполняется в `Pass 10` движка — финальном read-only проходе по полностью преобразованному файлу (рядом с проверкой длинных строк `CAL030`), поэтому номера строк в диагностиках точны для выхода. В diff-режиме: `ModeSkip`-единицы пропускаются, в `ModePartial` реагируют только изменённые строки тела.

Проверяются неквалифицированные вызовы builtin `CALCDATE(dateExpr [, refDate])` (методы вида `Obj.CALCDATE(...)` не трогаются) в аргументе 0:

- строковый литерал — все токены формулы должны сидеть внутри пары `<...>`; пустая строка `''` валидна; буквы/цифры вне `<...>` или полное отсутствие пары `<...>` в непустой строке -> warning;
- `STRSUBSTNO(fmt, ...)` как аргумент 0 — та же проверка литерала `fmt` (цифры плейсхолдеров `%1..%N` вне скобок игнорируются);
- переменная `TextConst` (локальная или глобальная) — проверяются языковые значения объявления (сегмент `@@@` пропускается);
- переменная типа `DateFormula`, `Text`, любое другое выражение — всегда валидно, никогда не предупреждает.

**Пример (фрагмент `PROCEDURE`):**

```cal
      ResL := CALCDATE('<1M>', RefDateL);            // НЕ трогать: корректная формула
      ResL := CALCDATE('<1M>+<2D>', RefDateL);       // НЕ трогать
      ResL := CALCDATE('', RefDateL);                // НЕ трогать: пустая строка валидна
      ResL := CALCDATE('1M', RefDateL);              // НАРУШЕНИЕ (AA0462) -> '<1M>'
      ResL := CALCDATE('-1D', TODAY());              // НАРУШЕНИЕ -> '<-1D>'
      ResL := CALCDATE('<1M>+2D', RefDateL);         // НАРУШЕНИЕ: '2D' вне скобок
      ResL := CALCDATE(STRSUBSTNO('+%1D', DaysL), TODAY());   // НАРУШЕНИЕ -> '<+%1D>'
      ResL := CALCDATE(STRSUBSTNO('<+%1D>', DaysL), TODAY()); // НЕ трогать
      ResL := CALCDATE(BadTC, TODAY());              // НАРУШЕНИЕ: значение TextConst 'ENU=1M' без <...>
      ResL := CALCDATE(FormulaDF, TODAY());          // НЕ трогать: DateFormula всегда валиден
      CalcDateMgt.CALCDATE('1M', TODAY());           // НЕ трогать: квалифицированный вызов — не builtin
```

**Диагностика:** `line N: [CAL051] (warn) CALCDATE date formula '1M' must be enclosed in angle brackets: CALCDATE('<1M>', ...) (AA0462)`.

**Тест:** [cal051_calcdate_test.go](internal/rules/cal051_calcdate_test.go) ([литералы](internal/rules/cal051_calcdate_test.go), [`STRSUBSTNO`](internal/rules/cal051_calcdate_test.go), [`TextConst`/`DateFormula`/`Text`](internal/rules/cal051_calcdate_test.go), [табличный триггер + CODE-процедура](internal/rules/cal051_calcdate_test.go), [квалифицированный вызов игнорируется](internal/rules/cal051_calcdate_test.go), [выключено в конфиге](internal/rules/cal051_calcdate_test.go), [diff-режимы Skip/Partial/Full](internal/rules/cal051_calcdate_test.go))

<a id="cal005"></a>
### CAL005 — удаление `WITH ... DO`

**Исходный код:**

```cal
      WITH ItemLedgEntryL DO BEGIN       // НАРУШЕНИЕ: WITH запрещена
        SETRANGE("Item No.", ItemNoP);   // НАРУШЕНИЕ: метод без префикса таблицы
        SETRANGE(Open, TRUE);            // НАРУШЕНИЕ: поле Open без префикса таблицы
        IF FINDSET() THEN                // НАРУШЕНИЕ: метод без префикса таблицы
          REPEAT
            TotalQtyL += Quantity;       // НАРУШЕНИЕ: поле Quantity без префикса (TotalQtyL — локальная, НЕ трогать)
          UNTIL NEXT() = 0;              // НАРУШЕНИЕ: метод NEXT без префикса
      END;

      // CAL005: single-statement WITH
      WITH ItemLedgEntryL DO             // НАРУШЕНИЕ: однострочный WITH тоже раскрывается
        TotalQtyL += "Remaining Quantity";  // НАРУШЕНИЕ: quoted-поле без префикса
```

**Исправленный код:**

```cal
      ItemLedgEntryL.SETRANGE("Item No.", ItemNoP);  // Исправлено: добавлен префикс ItemLedgEntryL.
      ItemLedgEntryL.SETRANGE(Open, TRUE);           // Исправлено: добавлен префикс ItemLedgEntryL.
      IF ItemLedgEntryL.FINDSET() THEN               // Исправлено: добавлен префикс ItemLedgEntryL.
        REPEAT
          TotalQtyL += ItemLedgEntryL.Quantity;      // Исправлено: поле квалифицировано, TotalQtyL не тронута
        UNTIL ItemLedgEntryL.NEXT() = 0;             // Исправлено: добавлен префикс ItemLedgEntryL.

      TotalQtyL += ItemLedgEntryL."Remaining Quantity";  // Исправлено: WITH удалена, поле квалифицировано
```

**Тест:** [input](testdata/cases/cal005_no_with/input/c50005%20-%20No%20With.txt) / [expected](testdata/cases/cal005_no_with/expected/c50005%20-%20No%20With.txt), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal005-strict"></a>
### CAL005 — строгая анализ схемы + обязательный `--symbols-dir` (пункт 1.3)

С 1.3 CAL005 работает строго: CLI отказывается запускаться без `--symbols-dir` (или `symbolsDir` в конфиге) при включённом CAL005; `WITH` раскрывается **только** если цель резолвится в схему объекта из `--symbols-dir` (таблицы — поля, все объекты — публичные процедуры), и каждый идентификатор в блоке классифицирован. Неизвестная схема или неизвестный идентификатор → блок **не трогается**, выдаётся `warning`. Системные enum-типы NAV 2017 (`ACTION`, `DATATYPE`, `TRANSACTIONTYPE`, `TESTPERMISSIONS`, ...) добавлены в `GlobalBuiltins` и никогда не префиксируются перед `::`.

**Пример 1 — неизвестная схема: WITH остаётся + warning:**

```cal
    PROCEDURE UseUnknown@1();
    VAR
      SomeRec@1000 : Record 99999;              // НЕ трогать: таблицы нет в --symbols-dir
      TotalL@1001 : Decimal;
    BEGIN
      WITH SomeRec DO                           // НЕ раскрывать (было: слепой префикс всего подряд)
        TotalL += Quantity;                     // Quantity НЕ получит SomeRecL.Quantity — схема неизвестна
    END;
```

**Пример 2 — публичные процедуры индексируются; enum перед `::` не префиксируется:**

```cal
    PROCEDURE ApplyAdo@1(UseAdoP@1000 : Boolean);   // Исходный код
    VAR
      ItemLedgEntryL@1001 : Record 32;              // схема t32 из --symbols-dir (поля + SetUseADO)
    BEGIN
      WITH ItemLedgEntryL DO
        SetUseADO(UseAdoP);                         // НАРУШЕНИЕ: публичная процедура таблицы -> префикс нужен
    END;
```

```cal
    PROCEDURE ApplyAdo@1(UseAdoP@1000 : Boolean);   // Исправленный код
    VAR
      ItemLedgEntryL@1001 : Record 32;
    BEGIN
      ItemLedgEntryL.SetUseADO(UseAdoP);            // Исправлено: () раскрыт, SetUseADO префиксован из схемы (п.3)
    END;
```

```cal
      // enum-гард (п.2): в теле WITH ...
      IF FORM.RUNMODAL(0, ItemLedgEntryL) = ACTION::LookupOK THEN
        TotalQtyL := Quantity;                      // ACTION — НЕ трогать (enum), Quantity — поле, префикс нужен
      // результат: IF FORM.RUNMODAL(...) = ACTION::LookupOK THEN TotalQtyL := ItemLedgEntryL.Quantity;
```

**Пример 3 — CLI-гейт (п.1):**

```
prereviewcal fix c50005 - No With.txt            // error: --symbols-dir is required when rule CAL005 (no-with) is enabled (exit 2)
prereviewcal fix --symbols-dir <dir> c50005 ...  // ОК; при "CAL005": {"enabled": false} флаг не требуется
```

**Тест:** [TestWithUnknownSchemaNotExpanded](internal/rules/with_strict_test.go#L35), [TestWithKnownSchemaUnknownIdentifier](internal/rules/with_strict_test.go#L67), [TestWithSchemaProcedureQualified](internal/rules/with_strict_test.go#L100), [TestWithEnumScopeNotPrefixed](internal/rules/with_strict_test.go#L120), [TestWithNestedInnerBlocked](internal/rules/with_strict_test.go#L149), [TestWorkspaceIndexObjectProcedures](internal/objectfile/symbols_dir_test.go#L13), [TestSystemEnumTypesAreGlobalBuiltins](internal/cal/enums_builtins_test.go#L7), [TestCLIFixCheckAndDiff](internal/cli/cli_test.go#L11) (шаги 0 и 5), [input](testdata/cases/cal005_no_with/input/c50005%20-%20No%20With.txt) / [expected](testdata/cases/cal005_no_with/expected/c50005%20-%20No%20With.txt)

#### Ревью-фиксы CAL005

- **Option-поля цели `WITH` префиксируются и перед `::`** (гард enum-квалификатора пропускает только не-поля схемы):

```cal
        IF "Entry Type" = "Entry Type"::Sale THEN   // Исходный код (в WITH ItemLedgEntryL)
        IF ItemLedgEntryL."Entry Type" = ItemLedgEntryL."Entry Type"::Sale THEN  // Исправлено
```

- Собственные поля текущего объекта (`osym.ownFields`) внутри тела `WITH` не блокируют раскрытие и остаются без префикса; для не-Table целей (Codeunit/Page/...) методы Record не префиксируются; неизвестные идентификаторы в warning дедуплицируются; `switch` по типу цели — регистронезависимый.
- Относительный `symbolsDir` в `.prereviewcal.json` резолвится от папки конфига, а не от CWD.

**Тест:** [TestWithOptionFieldBeforeScopeIsPrefixed](internal/rules/review_fixes_test.go#L15), [TestWithOwnFieldsDoNotBlock](internal/rules/review_fixes_test.go#L173), [TestWithNonTableSchemaAndUnknownDedup](internal/rules/review_fixes_test.go#L224), [TestCLIRelativeConfigSymbolsDir](internal/cli/cli_test.go#L176)

<a id="cal010"></a>
### CAL010 — суффикс `L` у локальных переменных

**Исходный код:**

```cal
    VAR
      Counter@1001 : Integer;                       // НАРУШЕНИЕ: локальной переменной нужен суффикс L
      AlreadyHasL@1002 : Decimal;                   // НЕ трогать: суффикс L уже есть
      VeryLongLocalVariableName30Chr@1003 : Decimal; // НЕ переименовывать: с 'L' будет >30 символов — только warning
    BEGIN
      Counter := 10;                                // ссылка будет переименована вместе с объявлением
      AlreadyHasL := Counter * FactorP;             // FactorP — параметр, НЕ трогать
```

**Исправленный код:**

```cal
    VAR
      CounterL@1001 : Integer;                      // Исправлено: добавлен суффикс L
      AlreadyHasL@1002 : Decimal;                   // НЕ трогать: уже с суффиксом
    BEGIN
      CounterL := 10;                               // Исправлено: ссылка обновлена
      AlreadyHasL := CounterL * FactorP;            // Исправлено: только ссылка на CounterL
```

**Исключение по пути (`excludePattern`):** правило отключается для объектов, путь которых совпадает с регулярным выражением; по умолчанию — `"(?i)(^|/)TEST/"` (тестовые объекты в `TEST/` пишутся без `L`/`P`). Путь нормализуется (`\` -> `/`, `path.Clean`), в git-режимах берётся путь относительно корня репозитория. `"excludePattern": ""` снимает исключение, невалидное выражение — ошибка загрузки конфига. Остальные правила (`CAL001`, `CAL033`, ...) к исключённым файлам применяются полностью.

```json
{ "rules": { "CAL010": { "enabled": true, "suffix": "L", "excludePattern": "(?i)(^|/)TEST/" } } }
```

**Тест:** [input](testdata/cases/cal010_local_suffix/input/c50010%20-%20Local%20Suffix.txt) / [expected](testdata/cases/cal010_local_suffix/expected/c50010%20-%20Local%20Suffix.txt), warning по 30-символьному лимиту: [TestDiagnosticWarnings/CAL010](internal/rules/rules_test.go#L168), исключение `TEST/`: [TestSuffixExcludeSkipsTestFolder](internal/rules/suffix_exclude_test.go#L126), [TestSuffixExcludeRulesIndependently](internal/rules/suffix_exclude_test.go#L203), [TestSuffixExcludeCLIFullFileDefaults](internal/cli/suffix_exclude_cli_test.go#L112)

<a id="cal011"></a>
### CAL011 — суффикс `P` у параметров

**Исходный код:**

```cal
    PROCEDURE UpdateDoc@1(DocNo@1000 : Code[20];   // НАРУШЕНИЕ: параметру нужен суффикс P
                          QtyP@1001 : Decimal);    // НЕ трогать: суффикс P уже есть
    BEGIN
      MESSAGE('%1 %2', DocNo, QtyP);               // ссылка будет переименована
    END;
```

**Исправленный код:**

```cal
    PROCEDURE UpdateDoc@1(DocNoP@1000 : Code[20];  // Исправлено: добавлен суффикс P
                          QtyP@1001 : Decimal);
    BEGIN
      MESSAGE('%1 %2', DocNoP, QtyP);              // Исправлено: ссылка обновлена
    END;
```

Параметры `[EventSubscriber]` не переименовываются — только warning (см. [NAV 2017 события](#cal003-cal011-nav2017)).

**Исключение по пути (`excludePattern`):** как и `CAL010`, правило поддерживает регулярное выражение для пути объекта (по умолчанию `"(?i)(^|/)TEST/"`). Для файлов из `TEST/` пропускается всё, что делает `CAL011`: переименование параметров с `P`-суффиксом **и** warnings по параметрам `[EventSubscriber]`. Настройка и нормализация пути описаны в разделе [CAL010](#cal010).

```json
{ "rules": { "CAL011": { "enabled": true, "suffix": "P", "excludePattern": "(?i)(^|/)TEST/" } } }
```

**Тест:** [input](testdata/cases/cal011_param_suffix/input/c50011%20-%20Param%20Suffix%20And%20EventSub.txt) / [expected](testdata/cases/cal011_param_suffix/expected/c50011%20-%20Param%20Suffix%20And%20EventSub.txt), [TestDiagnosticWarnings/CAL011_EventSubscriber_warning](internal/rules/rules_test.go#L143), исключение `TEST/` (включая EventSubscriber-warning): [TestSuffixExcludeSkipsTestFolder](internal/rules/suffix_exclude_test.go#L126), [TestSuffixExcludeDiffMode](internal/rules/suffix_exclude_test.go#L312), [TestSuffixExcludeCLIGitModes](internal/cli/suffix_exclude_cli_test.go#L259)

<a id="cal012"></a>
### CAL012 — регистр идентификаторов по объявлению

**Исходный код:**

```cal
      globalcounter := inputvaluep;                              // НАРУШЕНИЕ: регистр не совпадает с объявлениями GlobalCounter / InputValueP
      itemledgentryl.SETRANGE("Entry No.", globalcounter);       // НАРУШЕНИЕ: не ItemLedgEntryL
      IF itemledgentryl.FINDFIRST() THEN
        helperproc();                                            // НАРУШЕНИЕ: не HelperProc
```

**Исправленный код:**

```cal
      GlobalCounter := InputValueP;                              // Исправлено: регистр по объявлению
      ItemLedgEntryL.SETRANGE("Entry No.", GlobalCounter);
      IF ItemLedgEntryL.FINDFIRST() THEN
        HelperProc();
```

**Тест:** [input](testdata/cases/cal012_identifier_casing/input/c50012%20-%20Identifier%20Casing.txt) / [expected](testdata/cases/cal012_identifier_casing/expected/c50012%20-%20Identifier%20Casing.txt), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal010-011-033-builtin-conflict"></a>
### CAL010 + CAL011 + CAL033 — конфликт имени переменной с системной функцией (пункт 1.5)

Имя переменной, совпадающее с системной функцией (`Time` vs `TIME()`), переименовывается **только при коллизии**: локальная переменная / Return Value -> `+L`, параметр -> `+P`, глобальная переменная -> `+G`, всегда с `warning`. CAL033 никогда не переводит в UPPERCASE объявленные переменные/параметры/Return Value и левую часть `:=`; ссылки на встроенную функцию в точном UPPERCASE (`WORKDATE`) при переименовании не затрагиваются. Без коллизии суффиксы `L/G` не добавляются, Return Value и глобальные переменные не трогаются.

**Исходный код:**

```cal
    VAR
      WorkDate@1000 : Date;                     // НАРУШЕНИЕ: коллизия с системной функцией WORKDATE() -> переименовать в WorkDateG

    PROCEDURE GetValueAsTime@1(Value@1000 : DateTime) Time : Time;
                                                // НАРУШЕНИЕ: параметр без P; Return Value 'Time' коллизируют с TIME()
    VAR
      Counter@1001 : Integer;                   // НАРУШЕНИЕ: локальная без L (не builtin, обычный путь CAL010)
    BEGIN
      Time := DT2TIME(Value);                   // НАРУШЕНИЕ: до фикса превращалось в "TIME := ..." (CAL033)
      WorkDate := WORKDATE;                     // глобальная ссылка -> WorkDateG; сама WORKDATE — НЕ трогать (builtin)
      Counter := 1;
      MESSAGE('%1 %2', Time, Counter);
    END;
```

**Исправленный код:**

```cal
    VAR
      WorkDateG@1000 : Date;                    // Исправлено: +G из-за коллизии с WORKDATE() (warning)

    PROCEDURE GetValueAsTime@1(ValueP@1000 : DateTime) TimeL : Time;
                                                // Исправлено: Value -> ValueP (CAL011); Return Value Time -> TimeL (коллизия, warning); тип Time НЕ трогать
    VAR
      CounterL@1001 : Integer;                  // Исправлено: обычный суффикс L (без warning коллизии)
    BEGIN
      TimeL := DT2TIME(ValueP);                 // Исправлено: ссылка переименована; TIME := не возникло (CAL033 guard)
      WorkDateG := WORKDATE();                  // Исправлено: глобал -> WorkDateG; builtin WORKDATE сохранён и получил () от CAL020
      CounterL := 1;
      MESSAGE('%1 %2', TimeL, CounterL);
    END;
```

Case с тенью: глобальная `WorkDate` **не** переименовывается (только warning), если локальная/параметр с тем же именем перекрывает её в какой-либо процедуре.

**Тест:** [TestKeywordCasingDeclaredNameGuard](internal/rules/builtin_conflict_test.go#L23), [TestReturnVarBuiltinConflictRename](internal/rules/builtin_conflict_test.go#L99), [TestGlobalBuiltinConflictRename](internal/rules/builtin_conflict_test.go#L143), [TestGlobalBuiltinConflictShadowedWarnsOnly](internal/rules/builtin_conflict_test.go#L199), [TestReturnVarBuiltinConflictCollisionWarnsOnly](internal/rules/builtin_conflict_test.go#L250), golden: [input](testdata/cases/builtin_name_conflict/input/c50024%20-%20Builtin%20Name%20Conflict.txt) / [expected](testdata/cases/builtin_name_conflict/expected/c50024%20-%20Builtin%20Name%20Conflict.txt)

#### Ревью-фиксы конфликта с системными функциями

- **Синтаксис вместо регистра** при переименовании ссылок: левая часть `:=`/`+=`/`-=`/`*=`/`/=` переименоывается **всегда**, даже в UPPERCASE (`TIME := DT2TIME(Value)` → `TimeL := ...`); ссылка вида `NAME(` — вызов builtin, не переименовывается; точная UPPERCASE-ссылка на 0-арг builtin без `()` пропускается только в RHS-позиции (`WorkDate := WORKDATE;`).
- Переименование глобальной переменной блокируется (`warning`), если имя встречается в **не-CoDE** секциях (`obj.ExternalRefs`: SourceExpr/Visible/DATASET/ELEMENTS), а также проверяются коллизии с полями таблицы (`ownFields`) и `dataItems` по ключу; переименование Return Value выполняется только в `ModeFull` (в diff-режиме `ModePartial` нетронутые строки не переписываются).
- CAL033 дополнительно защищает собственные поля таблицы, процедуры объекта и DataItems (`localScope.reserved`) — поле `Time` на Table больше не превратится в `TIME`.
- Коллизия builtin у локальной переменной/параметра даёт **одну** `warning`-диагностику (вместо info+warning); фиксированные warning-диагностики печатаются в CLI без `--verbose` с тегом `(fixed, warn)` и не влияют на exit code `check` (`HasWarnings()` считает только нефиксированные).
- UTF-8-хвосты в CAL021 читаются через `utf8.DecodeLastRuneInString`; CAL020 резолвит тип получателя по корню цепочки (`chainRootIdx`) — `Arr[1].DoSomething` для `ARRAY [..] OF Codeunit` теперь корректно получает `()`.

**Тест:** [TestRenameUppercaseAssignmentLHS](internal/rules/review_fixes_test.go#L52), [TestGlobalRenameBlockedByExternalRefs](internal/rules/review_fixes_test.go#L100), [TestDiagnosticStringFixedWarning](internal/rules/review_fixes_test.go#L152), [TestKeywordCasingOwnFieldGuard](internal/rules/review_fixes_test.go#L255), [TestCLIFixedWarningVisible](internal/cli/cli_test.go#L146), [TestCallParensDotNetGuard](internal/rules/dotnet_guard_test.go#L83), [TestFixRedundantParensNoTokenGluing](internal/rules/parens_rules_test.go#L34)

---

## 2. Скобки вызовов (CAL020–CAL021)

<a id="cal020"></a>
### CAL020 — `()` для вызовов без аргументов

**Исходный код:**

```cal
      WorkDateL := TODAY;              // НАРУШЕНИЕ: встроенная функция без ()
      CompanyL := COMPANYNAME;         // НАРУШЕНИЕ: встроенная функция без ()
      DoInternal;                      // НАРУШЕНИЕ: вызов процедуры без ()
      ItemLedgEntryL.RESET;            // НАРУШЕНИЕ: метод Record без ()
      IF ItemLedgEntryL.ISEMPTY THEN   // НАРУШЕНИЕ: метод Record без ()
        ...
        UNTIL ItemLedgEntryL.NEXT = 0; // НАРУШЕНИЕ: метод Record без ()
```

**Исправленный код:**

```cal
      WorkDateL := TODAY();            // Исправлено: добавлено ()
      CompanyL := COMPANYNAME();       // Исправлено: добавлено ()
      DoInternal();                    // Исправлено: добавлено ()
      ItemLedgEntryL.RESET();          // Исправлено: добавлено ()
      IF ItemLedgEntryL.ISEMPTY() THEN // Исправлено: добавлено ()
        ...
        UNTIL ItemLedgEntryL.NEXT() = 0;  // Исправлено: добавлено ()
```

**Тест:** [input](testdata/cases/cal020_call_parens/input/c50020%20-%20Call%20Parens.txt) / [expected](testdata/cases/cal020_call_parens/expected/c50020%20-%20Call%20Parens.txt), `SalesHeader.FINDSET` → `FINDSET()`: [all_rules_codeunit](testdata/cases/all_rules_codeunit/expected/c50100%20-%20All%20Rules%20Combined.txt), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal020-exit"></a>
### CAL020 — `EXIT` без пустых скобок

**Исходный код:**

```cal
        EXIT();                        // НАРУШЕНИЕ: у EXIT не должно быть пустых ()
```

**Исправленный код:**

```cal
        EXIT;                          // Исправлено: пустые () убраны; EXIT(val) не меняется
```

**Тест:** [input](testdata/cases/cal020_call_parens/input/c50020%20-%20Call%20Parens.txt) / [expected](testdata/cases/cal020_call_parens/expected/c50020%20-%20Call%20Parens.txt)

<a id="cal021"></a>
### CAL021 — удаление избыточных скобок

**Исходный код:**

```cal
      IF (FlagP) THEN                  // НАРУШЕНИЕ: всё условие в лишних скобках
        TotalL := (QtyP) + (1);        // НАРУШЕНИЕ: атомарные выражения в лишних скобках

      IF ((QtyP > 0) AND (TotalL > 0)) THEN  // НАРУШЕНИЕ: только внешняя пара; внутренние — НЕ трогать (приоритет AND)
        Result := TRUE;

      IF NOT (QtyP = 0) THEN           // НЕ трогать: скобки вокруг сравнения после NOT обязательны
        EXIT((Result));                // НАРУШЕНИЕ: дублирующиеся скобки в аргументе
```

**Исправленный код:**

```cal
      IF FlagP THEN                    // Исправлено: внешние скобки удалены
        TotalL := QtyP + 1;            // Исправлено: скобки вокруг атомов удалены

      IF (QtyP > 0) AND (TotalL > 0) THEN  // Исправлена только внешняя пара, обязательные скобки сравнений сохранены
        Result := TRUE;

      IF NOT (QtyP = 0) THEN           // НЕ тронуто
        EXIT(Result);                  // Исправлено: дубликат скобок удалён
```

**Тест:** [input](testdata/cases/cal021_redundant_parens/input/c50021%20-%20Redundant%20Parens.txt) / [expected](testdata/cases/cal021_redundant_parens/expected/c50021%20-%20Redundant%20Parens.txt), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal021-glue"></a>
### CAL021 — удаление скобок не склеивает токены (пункт 1.1)

При удалении `(`/`)` соседние символы проверяются: если удаление склеило бы два идентификатора/ключевых слова/числа, скобка заменяется на пробел.

**Исходный код:**

```cal
      IF NOT(_SalesHeaderExt.GET(TEXT('Doc No.'))) THEN
                                         // НАРУШЕНИЕ: скобки вокруг атома; при простом удалении NOT слился бы с _SalesHeaderExt
        EXIT(FALSE);
      IF (FlagL)THEN                     // НАРУШЕНИЕ: скобки + отсутствие пробела перед THEN
        EXIT(FALSE);
      Result := (1)AND (2);              // НАРУШЕНИЕ: лишние скобки, склейка 1AND
      IF NOT(Документ) THEN              // НАРУШЕНИЕ: кириллический идентификатор сливается с NOT
        EXIT(FALSE);
```

**Исправленный код:**

```cal
      IF NOT _SalesHeaderExt.GET(TEXT('Doc No.')) THEN
                                         // Исправлено: скобки удалены, вставлен пробел вместо пустой строки
        EXIT(FALSE);
      IF FlagL THEN                      // Исправлено: скобки удалены, пробел перед THEN сохранён склейкой
        EXIT(FALSE);
      Result := 1 AND 2;                 // Исправлено: без склейки токенов
      IF NOT Документ THEN               // Исправлено: пробел между NOT и Документ
        EXIT(FALSE);
```

**Тест:** [TestFixRedundantParensNoTokenGluing](internal/rules/parens_rules_test.go#L34) (10 кейсов, вкл. кириллические идентификаторы, quoted-ident, вызовы), [TestFixRedundantParensOutputLexesSeparately](internal/rules/parens_rules_test.go#L103)

<a id="cal020-cal033-dotnet"></a>
### CAL020 + CAL033 — защита членов DotNet / Automation / OCX (пункт 1.2)

Методы и свойства .NET/Automation/OCX регистрозависимы: CAL033 не меняет регистр членов после `.` у таких получателей (включая цепочки), CAL020 не добавляет `()` к их свойствам. Область видимости переменных (`localScope`) прокидывается в `applyKeywordCasing`.

**Исходный код:**

```cal
      _ServerDocumentFile.delete(_ServerDocumentFileName);  // НЕ трогать: .NET-метод регистрозависим (не DELETE!)
      IF _XmlDoc.Count > 0 THEN                             // НЕ трогать: .NET-свойство, () добавлять нельзя
        ERROR('Xml count is %1', _XmlDoc.Count);
      _XmlDoc.DocumentElement.set_OuterXml(_ServerDocumentFileName);  // НЕ трогать: цепочка корня _XmlDoc (DotNet)
      OutlookApp.Quit;                                      // НЕ трогать: Automation-член, () не добавляем
      ItemLedgEntryL.reset;                                 // НАРУШЕНИЕ: Record-метод без () — скобки НУЖНЫ
      ItemLedgEntryL.deleteall(FALSE);                      // НАРУШЕНИЕ: Record-метод в нижнем регистре
```

**Исправленный код:**

```cal
      _ServerDocumentFile.delete(_ServerDocumentFileNameP); // НЕ тронуто: регистр delete сохранён
      IF _XmlDoc.Count > 0 THEN                             // НЕ тронуто: Count без ()
        ERROR('Xml count is %1', _XmlDoc.Count);
      _XmlDoc.DocumentElement.set_OuterXml(_ServerDocumentFileNameP);  // НЕ тронуто
      OutlookAppL.Quit;                                     // НЕ тронуто: Quit без () (сам OutlookApp переименован CAL010)
      ItemLedgEntryL.RESET();                               // Исправлено: добавлены () и UPPERCASE
      ItemLedgEntryL.DELETEALL(FALSE);                      // Исправлено: UPPERCASE record-метода
```

**Тест:** [TestKeywordCasingDotNetGuard](internal/rules/dotnet_guard_test.go#L25), [TestCallParensDotNetGuard](internal/rules/dotnet_guard_test.go#L83), [TestChainRootVarAndInterop](internal/rules/dotnet_guard_test.go#L138), golden: [input](testdata/cases/dotnet_member_guard/input/c50022%20-%20DotNet%20Guard.txt) / [expected](testdata/cases/dotnet_member_guard/expected/c50022%20-%20DotNet%20Guard.txt)

<a id="cal020-cal033-type-aware"></a>
### CAL020 + CAL033 — типобезопасная проверка встроенных методов (bugs #3, задача 1)

Имена встроенных методов больше не сопоставляются по всему глобальному списку — набор методов определяется по типу непосредственного получателя (`directReceiverInfo` в `internal/rules/engine.go`, наборы `IsBuiltinMethodForType` / `IsZeroArgMethodForType` в `internal/cal/builtins.go`):
- `Record` (`Rec`/`xRec`/`DataItem`): **только** `AllRecordMethods` — `UPDATE`, `RUN`, `CLOSE`, `SKIP`, `BREAK` и т.п. к Record **не** применяются;
- `Codeunit`: только `RUN`; `Page`/`Form`/`CurrPage`, `Report`, `XMLport`, `Query`, `Dialog`, `File`, `InStream`/`OutStream`, `BigText`, `RecordRef`/`FieldRef`/`KeyRef`, `TestPage` — свои наборы;
- тип неизвестен (цепочка `A.B.C`, результат вызова `Func().Method`, undeclared-идентификатор) — **нет ни UPPERCASE, ни авто-`()`**;
- если у получателя по `--symbols-dir` (`ws.LookupObject`) резолвится пользовательская процедура с таким именем — она **не** переводится в UPPERCASE даже при совпадении с builtin.

**Пример (без изменений — типы не совпадают):**

```cal
      EXIT(TelemetryData.Count());                     // Codeunit.Count() — НЕ трогать (не Record.COUNT)
      TELRecordToListen.Update(RecIDL, EnableL);       // процедура Record 50101 — НЕ трогать (не Page/Dialog.UPDATE)
      IF SalesHeader."Update" THEN ...                 // поле таблицы "Update" — CAL020 НЕ добавляет ()
      SomeRec.GetHelper().Count();                     // тип промежуточного результата неизвестен — НЕ трогать
```

**Исправляется корректно (тип получателя известен):**

```cal
      SalesHeaderL.findset();                          // -> SalesHeaderL.FINDSET()   (Record)
      MyCodeunitL.run();                               // -> MyCodeunitL.RUN()        (Codeunit)
      CurrPage.update(FALSE);                          // -> CurrPage.UPDATE(FALSE)   (Page)
```

**Тест:** [TestKeywordCasingTypeAware](internal/rules/type_safe_methods_test.go), [TestCallParensTypeAware](internal/rules/type_safe_methods_test.go), [TestKeywordCasingUserProcShadowedByBuiltinName](internal/rules/type_safe_methods_test.go), [TestTypeAwareMethodsEndToEnd](internal/rules/type_safe_methods_test.go), [TestTypeAwareChainEndToEnd](internal/rules/type_safe_methods_test.go)

<a id="cal003-cal011-nav2017"></a>
### CAL003 + CAL011 — события NAV 2017 `[Integration]` / `[Business]` (пункт 1.4)

Издатели событий распознаются по атрибутам `Integration`, `Business`, `IntegrationEvent`, `BusinessEvent` (без учёта регистра, с аргументами и без) и **полностью исключены** из `CAL003` и `CAL011`. Для `[EventSubscriber]`: неиспользуемый параметр даёт `warning` CAL003 (без удаления), параметры не переименовываются — только `warning` CAL011.

**Исходный код:**

```cal
    [Integration]                                    // издатель NAV 2017
    LOCAL PROCEDURE OnAfterCalcDiscount@10(DiscountGroup@1000 : Code[20];DiscValue@1001 : Decimal);
                                                     // НЕ трогать: издатели исключены из CAL003/CAL011, хоть параметры и без P и не используются
    BEGIN
    END;

    [Business(Scope='Instance', IntegrationKey='SaleKey')]   // издатель с параметрами атрибута, любой регистр
    LOCAL PROCEDURE OnScopedSale@13(BizData@1000 : Record 36);   // НЕ трогать: исключён
    BEGIN
    END;

    [EventSubscriber(Codeunit,50023,OnAfterCalcDiscount)]
    LOCAL PROCEDURE HandleDiscount@14(UsedDocNo@1000 : Code[20];UnusedSub@1001 : Integer);
                                                     // НЕ переименовывать: только warning; по UnusedSub — warning CAL003
    BEGIN
      MESSAGE('%1', UsedDocNo);
    END;

    PROCEDURE RegularProc@1(Amount@1000 : Decimal);  // НАРУШЕНИЕ: обычный параметр без суффикса P
    VAR
      TotalL@1001 : Decimal;
    BEGIN
      TotalL := Amount;
    END;
```

**Исправленный код:**

```cal
    [Integration]
    LOCAL PROCEDURE OnAfterCalcDiscount@10(DiscountGroup@1000 : Code[20];DiscValue@1001 : Decimal);
                                                     // без изменений, диагностик нет
    ...
    [EventSubscriber(Codeunit,50023,OnAfterCalcDiscount)]
    LOCAL PROCEDURE HandleDiscount@14(UsedDocNo@1000 : Code[20];UnusedSub@1001 : Integer);
                                                     // без изменений (только CAL003/CAL011 warning)
    ...
    PROCEDURE RegularProc@1(AmountP@1000 : Decimal); // Исправлено: добавлен суффикс P
    VAR
      TotalL@1001 : Decimal;
    BEGIN
      TotalL := AmountP;
    END;
```

**Тест:** [TestProcDeclEventAttributes](internal/cal/events_test.go#L8), [TestNAV2017EventPublisherExclusion](internal/rules/events_rules_test.go#L65), golden: [input](testdata/cases/nav2017_events/input/c50023%20-%20NAV2017%20Events.txt) / [expected](testdata/cases/nav2017_events/expected/c50023%20-%20NAV2017%20Events.txt)

---

## 3. Форматирование и очистка (CAL030–CAL035)

<a id="cal030"></a>
### CAL030 — отступы, стек блоков, маркеры `<<`/`>>` и лимит 132 символа

Тело на `+2` от открывающей конструкции, `VAR`-секции и вложенные блоки (`BEGIN`/`END`, `CASE`/`END`, `REPEAT`/`UNTIL`) по уровню. В diff-режиме (`ModePartial`) используется единый стек блочного контекста (`indentCodeBody`), исключающий утечку внешнего `ELSE`/`THEN` через вложенные `BEGIN ... END` и сдвиг веток `CASE` после криво сдвинутых `END;`.

**Исходный код:**

```cal
    procedure ProcessEntries@1(...) Result : Decimal;
    begin
      with itemledgentry do begin
        if findset then
        begin
            repeat                       // НАРУШЕНИЕ: смещение в 4 пробела вместо уровня
              totalqty:=totalqty+Quantity;   // НАРУШЕНИЕ: лишние смещения и отсутствующий уровень +2
            until next=0;                // НАРУШЕНИЕ: не выровнен с repeat
        end;
      end;
```

**Исправленный код:**

```cal
    PROCEDURE ProcessEntries@1(...) Result : Decimal;
    VAR
      ItemLedgEntryL@1003 : Record 32;
      TotalQtyL@1006 : Decimal;
    BEGIN
      IF ItemLedgEntryL.FINDSET() THEN BEGIN
        REPEAT                           // Исправлено: уровень +2
          TotalQtyL := TotalQtyL + ItemLedgEntryL.Quantity;  // Исправлено: уровень +2 от REPEAT
        UNTIL ItemLedgEntryL.NEXT() = 0; // Исправлено: UNTIL выровнен под REPEAT
      END;
```

<a id="cal030-markers"></a>
#### CAL030 — выравнивание парных маркеров кода (`<<` / `>>`)

Закрывающий маркер `>>` всегда выравнивается строго по отступу соответствующего открывающего маркера `<<`, даже если стоит сразу после `IF ... THEN` или `IF ... THEN BEGIN`:

```cal
      // LCG NEO STR29268 23.05.2022 <<
      LineSkipL := FALSE;
      IF NOT LineSkipL THEN
      // LCG NEO STR29268 23.05.2022 >>   // Исправлено: выровнен по <<, не сдвинут в THEN (+2)
        DoNext();
```

<a id="cal030-line-wrap"></a>
#### CAL030 — лимит длины строки (`maxLineLength`, по умолчанию 132) и многострочные выражения

Длина строки считается в рунах от **первичного `BEGIN + 2`** (`codeOrigin = tr.BaseIndent + indentSize`; bugs #3, задача 2), а не от колонки 0 файла `.txt`:
- для процедуры в `CODE` (`    BEGIN`) — отсчёт от колонки 6, для `OnRun=BEGIN` (`baseIndent=10`) — от 12, для триггера поля таблицы (`baseIndent≈62`) — от `baseIndent + 2`; поэтому длинные тела табличных триггеров больше не переносятся ложно;
- длинные вызовы функций и `ERROR(...)` оканчиваются на `(`, аргументы переносятся на следующие строки со сдвигом `+2` и упаковываются в лимит 132;
- многострочные присваивания (`:=`) сдвигают продолжение на `+2` и переносятся по бинарным операторам (`AND`/`OR`/`+`/`-`);
- длинное присваивание с вызовом сначала разрывается **по самому раннему top-level `:=`** (bugs #3, задача 3); если строка RHS всё ещё длиннее лимита — на следующем итерационном проходе разрывается после `(` со сдвигом `+4`:
  `"Doc. No. Occurrence" :=` / `  ArchiveManagement.GetNextOccurrenceNo(` / `    36 {DATABASE::"Sales Header"}, "Document Type", "No.");`
- длинные условия `IF`/`WHILE` переносятся по `AND`/`OR` с выносом `THEN` / `THEN BEGIN` под `IF`; если `AND`/`OR` нет, а условие не влезает — перенос после `(`/бинарных операторов, `THEN [BEGIN]` / `DO [BEGIN]` **всегда** отдельной строкой под `IF`/`WHILE` (bugs #3, задача 4);
- строки, удлинившиеся после раскрытия `WITH` (`CAL005`), также переносятся;
- для неразбиваемых строк > 132 (длинный строковый литерал `'...'` или комментарий) выдаётся `warning`.

<a id="cal030-final-pass"></a>
**Точные номера строк в warning (bugs #3, задача 6).** Проверка неразбиваемых строк перенесена из `formatCodeBody` в **финальный read-only проход** `runOverlongLineCheck` (после Pass 8 и Pass 9): файл перепарсится по итоговому тексту, поэтому `line N` в предупреждении `[CAL030]` — точный 1-based номер строки в результате (даже если выше были добавлены `TextConst` (`CAL006`), удалены строки закомментированного кода (`CAL035`), удалены пустые триггеры/`LOCAL PROCEDURE` (Pass 9) или выполнены переносы). Аналогично исправлены номера строк в диагностиках `applyCaseCleanup`/`removeUnnecessaryBeginEnd`/`runEmptyProcsRule` (смещения больше не смешиваются с исходным `obj.Raw`). В diff-режиме (`ModePartial`) warning выдаётся только на изменённые строки; `ModeSkip`-блоки не проверяются.

```cal
      CreateMockWebSetupJsonViaSOAP(
        GTDApiMgt.GetGTDSelectionAPI(), GetWebServiceName(), SOAPUrl, 'Selection');

      EnableGTDReselection :=
        (Rec.Функциональность = Rec.Функциональность::МежОфис) OR
        (Rec."Document SubType" = Rec."Document SubType"::External);
```

**Тест:** [input](testdata/cases/all_rules_codeunit/input/c50100%20-%20All%20Rules%20Combined.txt) / [expected](testdata/cases/all_rules_codeunit/expected/c50100%20-%20All%20Rules%20Combined.txt), [indentation_rules_test.go](internal/rules/indentation_rules_test.go), [TestTableFieldTriggerLineLengthMeasuredFromPrimaryBeginPlusTwo](internal/rules/line_wrap_test.go), [TestCodeProcedureLineLengthBoundaryFromBeginPlusTwo](internal/rules/line_wrap_test.go), [TestWrapAssignmentBreaksOnAssignOpBeforeCallParens](internal/rules/line_wrap_test.go), [TestOverlongLineFinalPassCodeUnitExactLineNumber](internal/rules/line_wrap_test.go), [TestOverlongLineFinalPassTableTriggerExactLineNumber](internal/rules/line_wrap_test.go), [TestOverlongLineFinalPassDiffModeExactLineNumbers](internal/rules/line_wrap_test.go), [TestConfigMaxLineLength](internal/config/config_test.go#L81)

<a id="cal031-single"></a>
### CAL031 — размещение управляющих конструкций (`IF`/`THEN`/`ELSE`, `CASE`, `REPEAT`, `;`)

- **Однострочный `IF`/`WHILE`:** `THEN`/`DO` остаётся в строке с `IF`/`WHILE`; `THEN BEGIN` / `ELSE BEGIN` в одной строке; любой другой оператор после `THEN`/`ELSE` переносится на следующую строку (`+2`), кроме хвостового комментария. Исключение (bugs #3, задача 4): `IF ... THEN;` (пустой оператор) остаётся в одну строку — `;` не переносится; после `ELSE`/`DO` перенос `;` выполняется как обычно.
- **Многострочный `IF`/`WHILE`:** продолжения условия выравниваются под первым выражением (`IF ` -> `+3`, `WHILE ` -> `+6`), `THEN`/`DO` выносится на отдельную строку под `IF`/`WHILE`, при наличии `BEGIN` — `THEN BEGIN` / `DO BEGIN` в одной строке. `IF <однострочное условие>\nTHEN [BEGIN]` **не склеивается**, если объединённая строка превышает лимит от `BEGIN + 2` (задача 4); при переносе длинного вызова в условии `THEN BEGIN` / `DO BEGIN` никогда не приклеивается к последней строке аргументов.
- **`ELSE IF` / `END ELSE IF`:** `IF` переносится на новую строку со сдвигом `+2`.
- **`CASE ... OF`:** `ELSE` сдвинут на `+2` от `CASE` (на уровне меток); однострочные ветки (`200: EXIT(TRUE);`) и `BEGIN` в ветках и `ELSE` переносятся на новую строку (`+2`), `END;` под `BEGIN`.
- **`REPEAT ... UNTIL`:** `REPEAT` всегда на новой строке (`+2`), `UNTIL` ровно под `REPEAT`.
- **Несколько команд в одной строке:** операторы через `;` (`_SalesLine.MODIFY(FALSE); CheckRules();`) разбиваются на разные строки.

<a id="cal031-multi"></a>
**Исходный код:**

```cal
      if TotalL>0 then
      begin                              // НАРУШЕНИЕ: BEGIN на отдельной строке при однострочном условии
          TotalL:=TotalL+1;
      end;

      if (QtyP>0) and
         (PriceP>0) then begin           // НАРУШЕНИЕ: THEN на строке условия при многострочном IF
        TotalL:=TotalL+PriceP;
      end;

      IF SalesLineL.FINDSET() THEN REPEAT  // НАРУШЕНИЕ: REPEAT на строке с THEN
        SalesLineL.MODIFY(FALSE); CheckRules();  // НАРУШЕНИЕ: две команды в одной строке
      UNTIL SalesLineL.NEXT() = 0;

      CASE StatusP OF
        200: EXIT(TRUE);                 // НАРУШЕНИЕ: тело ветки на строке с меткой
      ELSE BEGIN                         // НАРУШЕНИЕ: ELSE не сдвинут (+2) и BEGIN в строке с ELSE
        Processed := FALSE;
      END;
      END;
```

**Исправленный код:**

```cal
      IF TotalL > 0 THEN BEGIN           // Исправлено: однострочный IF -> THEN BEGIN в одной строке
        TotalL := TotalL + 1;
      END;

      IF (QtyP > 0) AND
         (PriceP > 0)
      THEN BEGIN                         // Исправлено: многострочный IF -> THEN BEGIN под IF
        TotalL := TotalL + PriceP;
      END;

      IF SalesLineL.FINDSET() THEN
        REPEAT                           // Исправлено: REPEAT на новой строке (+2)
          SalesLineL.MODIFY(FALSE);      // Исправлено: команды разделены по строкам
          CheckRules();
        UNTIL SalesLineL.NEXT() = 0;     // Исправлено: UNTIL выровнен под REPEAT

      CASE StatusP OF
        200:
          EXIT(TRUE);                    // Исправлено: тело ветки на новой строке (+2)
        ELSE                             // Исправлено: ELSE сдвинут на +2 от CASE
          BEGIN                          // Исправлено: BEGIN на новой строке (+2 от ELSE)
            Processed := FALSE;
          END;
      END;
```

<a id="cal031-in-list"></a>
#### CAL031 — многострочный и длинный оператор `IN [...]`

Однострочный `IN [...]` ≤ 132 символов остаётся в одну строку; многострочный (в т.ч. с leading comma) или > 132 символов разбивается по элементам (`[` на `+2`, элементы на `+3`, `]` в конце последнего элемента, `THEN` на новой строке под `IF`):

```cal
      IF GetCurrFieldNo IN
        [FIELDNO("Location Code"),
         0,
         FIELDNO("Sell-to Customer No."),
         FIELDNO("Salesperson Code")]
      THEN
```

**Тест:** [input](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt) / [expected](testdata/cases/cal030_034_formatting/expected/c50030%20-%20Formatting%20Guidelines.txt), [control_flow_format_test.go](internal/rules/control_flow_format_test.go), [TestFormatInListsSingleMultilineAndLong](internal/rules/line_wrap_test.go#L156), [TestFormatIfThenSemicolonKeptOnOneLine](internal/rules/control_flow_format_test.go), [TestNoJoinWhenIfThenBeginExceedsMaxLen](internal/rules/line_wrap_test.go)

<a id="cal031-beginend"></a>
#### CAL031 — снятие лишних `BEGIN ... END;` вокруг одного оператора (bugs #3, задача 5C)

`removeUnnecessaryBeginEnd` (`internal/rules/begin_end_cleanup.go`, шаг 0d в `formatCodeBody` — после `CAL035`/очистки `CASE`, до размещения `BEGIN` и отступов) убирает `BEGIN ... END;`, содержащие **ровно один оператор** (простой или составной: `IF`, `REPEAT`, `FOR`/`WHILE`, вложенный `CASE`), в:
1. именованных ветках `CASE` (`WorkMode::"Load Cust 2GIS": BEGIN LoadFromLine := 2; END;` -> `...:\r\n  LoadFromLine := 2;`);
2. ветке `CASE ... ELSE` (`ELSE BEGIN Processed := FALSE; END;` -> `ELSE\r\n  Processed := FALSE;`);
3. `IF ... THEN BEGIN <1 stmt> END`, `ELSE BEGIN ... END` и `FOR`/`WHILE ... DO BEGIN ... END`.

Гарантии:
- комментарии (в т.ч. маркеры `// LCG ... << / >>`) внутри блока сохраняются;
- **dangling `ELSE`:** блок не снимается, если единственный внутренний оператор — `IF ... THEN` без собственного `ELSE` и далее следует `ELSE`;
- `;` на границе: `IF C THEN BEGIN DoA(); END ELSE DoB();` -> `IF C THEN\r\n  DoA()\r\nELSE\r\n  DoB();` (точка с запятой перед `ELSE` удаляется); `BEGIN DoA() END;` -> `DoA();` (`;` сохраняется у оператора); хвостовой комментарий на строке `END;` не теряется;
- внешний `BEGIN ... END;` тела процедуры/триггера никогда не трогается;
- итеративно до 10 проходов (вложенные разворачиваются за один запуск, идемпотентно); в `ModePartial` — только если `BEGIN`, `END` и содержимое на изменённых строках.

**Тест:** [begin_end_cleanup_test.go](internal/rules/begin_end_cleanup_test.go) — [CASE arm (п.12)](internal/rules/begin_end_cleanup_test.go), [CASE ELSE](internal/rules/begin_end_cleanup_test.go), [IF/THEN](internal/rules/begin_end_cleanup_test.go), [dangling ELSE kept](internal/rules/begin_end_cleanup_test.go), [комментарии сохранены](internal/rules/begin_end_cleanup_test.go), [end-to-end п.10](internal/rules/begin_end_cleanup_test.go), [partial gate](internal/rules/begin_end_cleanup_test.go)

<a id="cal032"></a>
### CAL032 — пробелы вокруг операторов, запятых и inline-комментариев `{...}`

**Исходный код:**

```cal
      TotalL:=QtyP*PriceP;               // НАРУШЕНИЕ: нет пробелов вокруг := и *
      MESSAGE( '%1, %2' ,TotalL ,IdxL ); // НАРУШЕНИЕ: пробелы внутри скобок и перед запятыми
      MakeOrder(Rec, FALSE {OzonOnly} ); // НАРУШЕНИЕ: лишний пробел между {...} и ')'
      IF Kind IN [1 {Amount} , 2 {Percent} ] THEN  // НАРУШЕНИЕ: пробелы перед ',' и ']'
```

**Исправленный код:**

```cal
      TotalL := QtyP * PriceP;           // Исправлено: пробелы вокруг операторов
      MESSAGE('%1, %2', TotalL, IdxL);   // Исправлено: пробелы после запятых, убраны внутри скобок
      MakeOrder(Rec, FALSE {OzonOnly});  // Исправлено: нет пробела перед ')'
      IF Kind IN [1 {Amount}, 2 {Percent}] THEN    // Исправлено: нет пробелов перед ',' и ']'
```

**Тест:** [input](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt) / [expected](testdata/cases/cal030_034_formatting/expected/c50030%20-%20Formatting%20Guidelines.txt), [spacing_rules_test.go](internal/rules/spacing_rules_test.go), [TestGoldenCases](internal/rules/rules_test.go#L24)

<a id="cal033"></a>
### CAL033 — ключевые слова в UPPERCASE

**Исходный код:**

```cal
    local procedure FormatDemo@1(QtyP@1000 : Decimal;PriceP@1001 : Decimal);
                                                     // НАРУШЕНИЕ: ключевые слова lower-case
    var
    begin
      if (QtyP>0) and (PriceP>0) then    // НАРУШЕНИЕ: if/and/then в нижнем регистре
      if confirm(confirmmsg,false,companyname) then
                                                     // НАРУШЕНИЕ: confirm/companyname — встроенные функции;
                                                     // НЕ трогать: QtyP/confirmmsg — переменные, регистр по объявлению
```

**Исправленный код:**

```cal
    LOCAL PROCEDURE FormatDemo@1(QtyP@1000 : Decimal;PriceP@1001 : Decimal);
                                                     // Исправлено: ключевые слова в UPPERCASE
    VAR
    BEGIN
      IF (QtyP > 0) AND (PriceP > 0) THEN
      IF CONFIRM(ConfirmMsg, FALSE, COMPANYNAME()) THEN
                                                     // Исправлено: встроенные функции в UPPERCASE;
                                                     // ConfirmMsg не изменён — это переменная (CAL012/CAL004)
```

**Тест:** [input](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt) / [expected](testdata/cases/cal030_034_formatting/expected/c50030%20-%20Formatting%20Guidelines.txt), [input](testdata/cases/all_rules_codeunit/input/c50100%20-%20All%20Rules%20Combined.txt), [TestGoldenCases](internal/rules/rules_test.go#L24); защита .NET-членов: [TestKeywordCasingDotNetGuard](internal/rules/dotnet_guard_test.go#L25)

<a id="cal034"></a>
### CAL034 — двойные `;;` и лишние пустые строки

**Исходный код:**

```cal
      usedglobal:=1;;                    // НАРУШЕНИЕ: двойная точка с запятой


                                         // НАРУШЕНИЕ: два подряд идущих пустых ряда
      TotalL:=QtyP*PriceP;;              // НАРУШЕНИЕ: двойная точка с запятой
```

**Исправленный код:**

```cal
      UsedGlobal := 1;                   // Исправлено: одинарный ;
 
      TotalL := QtyP * PriceP;           // Исправлено: одинарный ;, пустые строки схлопнуты до одной
```

<a id="cal034-blank-begin-end"></a>
**Пустые строки у `BEGIN`/`END` (bugs #3, задача 5B).** В `applyBlankLinesAndSemicolons` помимо схлопывания 2+ пустых строк удаляются пустые строки **сразу после строки, оканчивающейся на `BEGIN`**, и **сразу перед строкой, начинающейся с `END`** (в т.ч. после удаления `{...}`-блока в `CAL035`). Строки внутри `{...}` и нетронутые строки в `ModePartial` не затрагиваются.

```cal
        BEGIN

          IF FlagL THEN                  // Исправлено: пустая строка после BEGIN удалена
```

**Тест:** [input](testdata/cases/cal030_034_formatting/input/c50030%20-%20Formatting%20Guidelines.txt) / [expected](testdata/cases/cal030_034_formatting/expected/c50030%20-%20Formatting%20Guidelines.txt), [TestGoldenCases](internal/rules/rules_test.go#L24), [TestBlankLinesAfterBeginBeforeEndRemoved](internal/rules/blank_lines_format_test.go), [TestBlankLinesAfterCommentRemovalEndToEnd](internal/rules/blank_lines_format_test.go), [TestBlankLinesBoundaryPartialModeGate](internal/rules/blank_lines_format_test.go)

<a id="cal034-case-cleanup"></a>
### CAL034 — очистка пустых веток и пустого `CASE`

Проход `applyCaseCleanup` выполняется в `formatCodeBody` **до** остальных форматирований:
1. пустая секция `ELSE;` (и `ELSE` без тела перед `END`) внутри `CASE` удаляется;
2. ветки `CASE` с пустым телом (`1: ;`, `"Status"::New: ;`) удаляются, только если в `CASE` **нет содержательного `ELSE`** (пустой `ELSE;` считается удалённым);
3. если после удаления в `CASE ... END;` не осталось исполняемого кода — конструкция удаляется целиком; если селектор содержит вызов (`CASE Fn() OF`, `CASE Rec.IsProcessed() OF`) — блок **не трогается**, выдаётся `warning` о побочных эффектах.

Комментарии между `:` и `;` делают ветку «непустой»; хвостовой комментарий на строке удалённой ветки сохраняется; в diff-режиме (`ModePartial`) удаляются только ветки/блоки полностью на изменённых строках; вложенные пустые `CASE` схлопываются каскадом без нарушения синтаксиса соседних веток.

**Исходный код:**

```cal
      CASE DocTypeP OF
        1: ;                                   // НАРУШЕНИЕ: пустая ветка (ELSE ниже пустой -> после его удаления ветки чистятся)
        2:
          BEGIN
            TotalL := TotalL + 1;
          END;                                 // НЕ трогать: ветка с кодом
      ELSE;                                    // НАРУШЕНИЕ: пустая ELSE; секция
      END;

      CASE 1 OF
      END;                                     // НАРУШЕНИЕ: полностью пустой CASE -> удалить целиком

      CASE SalesHeaderL.IsProcessed() OF       // НЕ трогать: в селекторе вызов -> только warning
        TRUE: ;
      END;
```

**Исправленный код:**

```cal
      CASE DocTypeP OF
        2:
          BEGIN
            TotalL := TotalL + 1;
          END;
      END;                                     // Исправлено: пустые ветка и ELSE; удалены

      // Исправлено: CASE 1 OF END; удалён целиком

      CASE SalesHeaderL.IsProcessed() OF       // Без изменений + warning о возможных побочных эффектах
        TRUE:
          ;
      END;
```

**Тест:** [case_cleanup_test.go](internal/rules/case_cleanup_test.go#L15), golden: [input](testdata/cases/case_empty_cleanup/input/c50035%20-%20Case%20Cleanup.txt) / [expected](testdata/cases/case_empty_cleanup/expected/c50035%20-%20Case%20Cleanup.txt)

<a id="cal035-commented-code"></a>
### CAL035 — комментарии `{...}`, `//` и маркеры кода

Настраиваемое правило `CAL035` / `commented-code` (выполняется в `formatCodeBody`: удаление `{...}` и `//`-кода до `applyCaseCleanup`, удаление пустых пар `<<`/`>>` — после `applyCaseCleanup`):

- Параметры `.prereviewcal.json` (секция `comments`): `codeMarkerPattern` (дефолт — regex маркеров `// LCG <TEAM> <TAG><num> <дата> [<<|>>]`), `commentedCodePattern` (дефолт: `:=`, `;` в конце, управляющее слово в начале строки, вся строка — вызов `Name(...)`), `keepCommentPrefix` (дефолт `-`).
- Отдельные (не inline) блочные комментарии `{...}` — однострочные и многострочные — удаляются; **inline** `{...}` на строке с кодом сохраняются байт-в-байт; содержимое/отступы внутри `{...}` никогда не анализируются и не меняются (защита строк block-комментариев в `applyIndentation`/`applySpacing`/`applyBlankLines`/`applyAnchoredIndentation` работает всегда, в т.ч. при выключенном правиле).
- Строковые `//` комментарии: совпал `codeMarkerPattern` -> оставить; текст начинается с `keepCommentPrefix` (`// - ...`) -> всегда оставить; совпал `commentedCodePattern` -> удалить; обычный поясняющий комментарий -> оставить.
- **Вложенные `//` и `//THEN`/`//ELSE` (bugs #3, задача 5A):** перед проверкой `commentedCodePattern` из комментария срезается вложенный хвостовой `//...` (`stripInnerLineComment`, с учётом `'...'`/`"` `"`, URL `http://`/`https://` не обрезаются) — поэтому `skip // VALIDATE("Task ID", 0);//STR13513` и `// SalesHeaderExt.MODIFY(TRUE); //STR13513 ANTONB ...` удаляются; паттерн распознаёт `//THEN <вызов/ключевое слово>` / `//ELSE ...` (`THEN SQLBigText.ADDTEXT(...)` удаляется) и незавершённые многострочные условия `^IF ...`, не трогая пояснения вида `// if you need to check`.
- Если после удаления закомментированного кода между парными маркерами `<<`/`>>` (с одинаковой меткой) не осталось исполняемого кода и защищённых комментариев — удаляются оба маркера; непарные/безнаправленные маркеры и пары с кодом остаются.
- Хвостовые комментарии на строках с кодом (`Do(); // ...`) не затрагиваются; в diff-режиме обрабатываются только полностью изменённые строки.

**Исходный код:**

```cal
      { legacy vendor note from 2008 }              // НАРУШЕНИЕ: отдельный блочный комментарий -> удалить
      // Deprecated: OldVal := 1;                   // НАРУШЕНИЕ: закомментированный код (:=) -> удалить
      // DoCleanup();                               // НАРУШЕНИЕ: закомментированный вызов с ';' -> удалить
      // - important explanation, keep me           // НЕ трогать: keepCommentPrefix '-'
      // LCG PSY NAV-46641 23.11.2026 <<            // НАРУШЕНИЕ: пара пуста после очистки кода -> удалить оба маркера
      // DeadCode();                                // НАРУШЕНИЕ: закомментированный код -> удалить
      { fenced block }                              // НАРУШЕНИЕ: блочный комментарий внутри пары -> удалить
      // LCG PSY NAV-46641 23.11.2026 >>
      // LCG AL STR119 17.09.2008                   // НЕ трогать: маркер кода (безнаправленный)
      IF CodeP > 0 { inline } THEN BEGIN            // НЕ трогать: inline-комментарий сохраняется как есть
        TotalL := CodeP;
        // LCG PSY NAV-46641 23.11.2026 <<          // НЕ трогать: между маркерами есть исполняемый код
        ActiveCode();
        // LCG PSY NAV-46641 23.11.2026 >>
      END;
```

**Исправленный код:**

```cal
      // - important explanation, keep me           // Исправлено: блок и закомментированный код удалены
      // LCG AL STR119 17.09.2008                   // Исправлено: пустая пара << / >> удалена целиком
      IF CodeP > 0 { inline } THEN BEGIN            // inline { ... } не тронут
        TotalL := CodeP;
        // LCG PSY NAV-46641 23.11.2026 <<          // пара с кодом ActiveCode(); сохранена
        ActiveCode();
        // LCG PSY NAV-46641 23.11.2026 >>
      END;
```

**Тест:** [TestCommentsConfigDefaultsAndOverride](internal/config/comments_test.go#L5), [comments_rules_test.go](internal/rules/comments_rules_test.go#L17) ([блоки](internal/rules/comments_rules_test.go#L17), [заметки с кодом](internal/rules/comments_rules_test.go#L40), [keep-префикс](internal/rules/comments_rules_test.go#L64), [пустая пара](internal/rules/comments_rules_test.go#L80), [пара с кодом](internal/rules/comments_rules_test.go#L100), [защищённый комментарий в паре](internal/rules/comments_rules_test.go#L112), [непарные маркеры](internal/rules/comments_rules_test.go#L124), [гейт diff](internal/rules/comments_rules_test.go#L136), [идемпотентность](internal/rules/comments_rules_test.go#L151), [защита содержимого {...}](internal/rules/comments_rules_test.go#L172), [правило выключено](internal/rules/comments_rules_test.go#L196), [end-to-end](internal/rules/comments_rules_test.go#L246)), [вложенные `//`-хвосты (5A)](internal/rules/comments_rules_test.go), [`stripInnerLineComment`](internal/rules/comments_rules_test.go), golden: [input](testdata/cases/comments_cleanup/input/c50040%20-%20Comments%20Cleanup.txt) / [expected](testdata/cases/comments_cleanup/expected/c50040%20-%20Comments%20Cleanup.txt)

---

<a id="cal041"></a>
### CAL041 — уникальность имен в области видимости (дубли git-мерджей)

Правило выполняется в отдельном проходе `Pass 0b` (до CAL005/CAL001 и до форматирования) и работает **только в diff-режиме** (`--staged`, `--git-base`, либо совсем новый файл): без базовой версии невозможно отличить «входящий» дубль от неизменяемого baseline. Включение по умолчанию; в полнофайловом `Process` правило молча ничего не делает (осознанный выбор вместо выключенного дефолта — так конфигурация `CAL041.enabled` остаётся единой для всех режимов).

Проверяемые области: глобальный `VAR`, локальные `VAR` процедур и триггеров, списки параметров процедур, имена процедур в `CODE`. Объявление считается «входящим», если его нормализованный текст отсутствует в baseline-версии соответствующей области (сверка по порядку вхождений); имена, существующие в неизменённом baseline, **неизменяемы** — такие дубли не репортятся и не правятся.

- **Чистый дубль** (одинаковые имя, тип и свойства без учёта `@ID`; для процедур — побайтово совпадающее нормализованное объявление целиком: lower-case, схлопнутые пробелы, удалённые `@<номер>`, строковые литералы body тоже нормализуются по регистру) -> входящая копия удаляется автоматически (строка объявления / вся вторая процедура вместе с `BEGIN..END;`): `duplicate declaration of '<name>' removed (<где>)`.
- **Конфликт** (разные типы/свойства или разные тела) -> `error` с указанием строки конфликтующего объявления; без `renameSuffix` файл не меняется.
- Опция `rules.CAL041.renameSuffix` (дефолт `""`): при непустом значении (например `"P"`) входящее объявление переименовывается с суффиксом, а ссылки на него обновляются **только внутри diff-изменённого кода этого же объекта** (`ModeFull` — всё тело новой/малой изменённой функции, `ModePartial` — только изменённые строки); ссылки вне изменённого кода не трогаются и дают warning `reference(s) to renamed ... outside diff-changed code at line ... ; not updated`. Переименование процедуры не трогает ссылки внутри тела выжившей процедуры.
- Локальная переменная/параметр, затеняющий глобальное имя -> только warning, никогда не правится.
- Конфликты с builtin-именами остаются за существующими правилами (`builtin_conflict`), CAL041 их не дублирует.

**Исходный код (merge двух веток — копия переменной в локальном `VAR`):**

```cal
    PROCEDURE DoWork@1();
    VAR
      Total@1000 : Integer;
      Buffer@1001 : Text[50];         // Исправлено: идентичный дубль из baseline удалён
      Buffer@1002 : Text[50];         // НАРУШЕНИЕ: чистый дубль (тот же тип, другой @ID)
    BEGIN
      Total := 1;
      Buffer := 'x';
    END;
```

**Конфликт с `renameSuffix: "P"` (вторая копия процедуры — другая реализация):**

```cal
    PROCEDURE DoCalc@1000(Value@1000 : Integer);   // НЕ трогать: выжившее объявление
    BEGIN
      Value := Value + 1;
    END;

    PROCEDURE DoCalc@1001(Value@1001 : Integer);   // НАРУШЕНИЕ: другой body -> DoCalcP@1001
    BEGIN
      Value := Value * 2;
    END;

    PROCEDURE Added@3();                           // новый код: вызов обновлён
    BEGIN
      DoCalc(5);                                   // Исправлено -> DoCalcP(5)
    END;

    PROCEDURE RunCalc@2();                         // неизменённый baseline: НЕ трогать
    BEGIN
      DoCalc(1);                                   // + warning: ссылка вне diff-скоупа
    END;
```

**Тест:** [TestCal041DuplicateVarIdentical](internal/rules/cal041_test.go#L77), [TestCal041DuplicateGlobalVarIdentical](internal/rules/cal041_test.go#L131), [TestCal041DuplicateVarConflict](internal/rules/cal041_test.go#L167), [TestCal041DuplicateFuncIdenticalBody](internal/rules/cal041_test.go#L206), [TestCal041DuplicateFuncConflictRenameSuffix](internal/rules/cal041_test.go#L256), [TestCal041DuplicateVarConflictRenameSuffix](internal/rules/cal041_test.go#L327), [TestCal041BaselineNameImmutable](internal/rules/cal041_test.go#L374), [TestCal041ShadowGlobalWarningOnly](internal/rules/cal041_test.go#L424), [TestCal041TriggerDuplicateVar](internal/rules/cal041_test.go#L466), [TestCal041SilentInFullFileMode](internal/rules/cal041_test.go#L533)

---

<a id="cal050"></a>
### CAL050 — плейсхолдеры формата против аргументов (AL AA0131, только warning)

Финальный read-only проход Pass 10: номера строк предупреждений соответствуют итоговому файлу.
Проверяются неквалифицированные вызовы `STRSUBSTNO` / `ERROR` / `MESSAGE` / `CONFIRM`
(не после `.`/`::`, не затененные переменной с тем же именем). `CONFIRM` с ≥2 аргументами:
аргумент 1 — флаг `Default : Boolean`, значения начинаются с индекса 2.
Формат разрешается из строкового литерала или из `TextConst` (локального, затем глобального;
проверяется КАЖДЫЙ языковой вариант, сегменты `@@@`-комментариев игнорируются);
любые другие выражения (переменная `Text`, вызов, конкатенация) пропускаются.

```cal
    VAR
      GlobalErr@1000 : TextConst '@@@Do not translate %1 %2;ENU=Bad value %1;RUS=Bad value %1 %2';

    PROCEDURE Check@1(ItemNo@1000 : Code[20]);
    BEGIN
      ERROR('%1 and %3', ItemNo);          // НАРУШЕНИЕ: максимум %3, один аргумент
      ERROR();                             // НЕ трогать: ERROR() без аргументов допустим
      MESSAGE('%1', ItemNo, ItemNo);       // НАРУШЕНИЕ: два аргумента при одном %1
      IF CONFIRM('Proceed %1?', TRUE) THEN;// НАРУШЕНИЕ: Default не является значением
      ERROR(STRSUBSTNO('%1 %2', ItemNo));  // warning только по вложенному STRSUBSTNO
      ERROR(GlobalErr, ItemNo);            // НАРУШЕНИЕ только для (RUS): ENU совпал
    END;
```

**Тест:** [TestCAL050Basics](internal/rules/cal050_placeholders_test.go), [TestCAL050ShadowedBuiltinsIgnored](internal/rules/cal050_placeholders_test.go), [TestCAL050TextConstLanguages](internal/rules/cal050_placeholders_test.go), [TestCAL050TextConstQuotedAndCommentSegments](internal/rules/cal050_placeholders_test.go), [TestCAL050EmbeddedTrigger](internal/rules/cal050_placeholders_test.go), [TestCAL050DiffModes](internal/rules/cal050_placeholders_test.go), [TestCAL050ProcessReadOnly](internal/rules/cal050_placeholders_test.go), [TestCAL050ProcessAfterCAL006UsesTextConst](internal/rules/cal050_placeholders_test.go)

---

<a id="cal052"></a>
### CAL052 — паттерны доступа к Record (AA0181 + AA0233 + LC0081, только warning)

Правило **проверочное**: выполняется в финальном `Pass 10` на полностью преобразованном файле (рядом с проверкой длины строк CAL030, переиспользуя тот же парсинг `finalObj`) и **никогда не меняет байты файла** — все диагностики `SeverityWarning`, `Fixed: false`. Область анализа — каждый embedded-триггер и каждая `PROCEDURE` из `CODE`; в diff-режиме: `ModeSkip` — молчание, `ModePartial` — предупреждения только на изменённых строках (гейт `ChangedBodyLines`, как у CAL030).

Приёмники распознаются строго как Record (через `directReceiverInfo`): локальные/параметрические/глобальные переменные `BaseType=Record`, DataItems отчётов/XMLport, неявные `Rec`/`xRec` (только когда у объекта есть собственный `Rec`) и **неквалифицированные** вызовы `FINDSET/FINDFIRST/FINDLAST/FIND/NEXT/GET/COUNT` внутри объектов с собственным `Rec` (при наличии неразрешённого `WITH`-блока неквалифицированные вызовы не приписываются `Rec`). Не-Record приёмники (`Codeunit.Count()`, `_XmlDoc.Count` у DotNet, `Page`, `Query`) не трогаются.

- **AA0181** — `FINDSET()`, `FIND('-')` или `FIND('+')` без единого `NEXT()` на том же приёмнике в юните: `"%s on '%s' is called without NEXT(); consider FINDFIRST()/FINDLAST() or ISEMPTY() (AA0181)"`. Пропускается, если запись передаётся аргументом в другой вызов (итерирует callee) или является `VAR`-параметром; локальные, не-VAR параметры и глобальные без передачи — предупреждаются.
- **AA0233** — позиционирование `GET`/`FINDFIRST`/`FINDLAST` непосредственно перед `NEXT()` (цепочки `IF r.FINDFIRST() THEN REPEAT ... UNTIL r.NEXT() = 0` и `WHILE r.NEXT() <> 0 DO` распознаются; `RESET` снимает якорь, более поздний `FINDSET`/`FIND('-')/FIND('+')` перекрывает): `"%s() on '%s' should not be used with NEXT(); use FINDSET() or FIND('-')/FIND('+') instead (AA0233)"`. Одно предупреждение на позиционирование.
- **LC0081 (a)** — `r.COUNT() = 0`, `<> 0`, `> 0` и обратные `0 = ...`, `0 <> ...`, `0 < ...` (в т.ч. `COUNT` без скобок и неквалифицированный на `Rec`): `"use ISEMPTY() instead of COUNT() to check record existence on '%s' (LC0081)"`.
- **LC0081 (b)** — только для **локальных не-VAR** Record-переменных: позиционирование в булевом/выраженческом контексте (`IF [NOT] r.FINDFIRST() THEN`, `EXIT(r.FINDFIRST())`, `Flag := r.FINDFIRST()`), если во всей юните запись нигде не читается (доступ к полям, `NEXT`, передача аргументом в любой вызов, присваивание туда/обратно) — `"use r.ISEMPTY() instead of r.FINDFIRST() when record fields are not used (LC0081)"`. `Rec`/`xRec`, `VAR`-параметры и глобальные никогда не предупреждаются (их состояние видны вызывающему/UI). Совместная строка `FIND('-')`/`FIND('+')` не дублируется: LC0081 сильнее AA0181.

**Примеры (нарушения):**

```cal
    PROCEDURE FindSetNoNext@1();
    VAR
      ItemL@1000 : Record 32;
      TotalL@1001 : Decimal;
    BEGIN
      IF ItemL.FINDSET() THEN          // НАРУШЕНИЕ AA0181: нет NEXT() на ItemL
        TotalL := ItemL.Quantity;
      IF ItemL.FINDFIRST() THEN        // НАРУШЕНИЕ AA0233: FINDFIRST + UNTIL NEXT
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
      IF ItemL.COUNT() = 0 THEN        // НАРУШЕНИЕ LC0081: проверка существования
        MESSAGE('%1', 0);
      IF ItemL.ISEMPTY() THEN          // НЕ трогать: корректная проверка
        MESSAGE('%1', 1);
    END;
```

**Примеры (не трогать):**

```cal
    PROCEDURE Negatives@2(VAR RecP@1000 : Record 32);
    VAR
      ItemL@1001 : Record 32;
      TotalL@1002 : Decimal;
    BEGIN
      IF ItemL.FINDSET() THEN          // НЕ трогать: классический цикл
        REPEAT
          TotalL += ItemL.Quantity;
        UNTIL ItemL.NEXT() = 0;
      IF ItemL.FINDFIRST() THEN
        MESSAGE('%1', ItemL.Quantity); // НЕ трогать LC0081: поле читается
      IF RecP.FINDSET() THEN           // НЕ трогать: VAR-параметр, итерирует callee
        MESSAGE('%1', 2);
    END;
```

**Тест:** [cal052_record_access_test.go](internal/rules/cal052_record_access_test.go) — `TestCAL052AA0181FINDSETWithoutNext`, `TestCAL052AA0181FINDPlusMinus`, `TestCAL052AA0181Negatives`, `TestCAL052AA0233FindFirstRepeatUntilNext`, `TestCAL052AA0233WhileNextAndGet`, `TestCAL052AA0233WarnsOncePerPositioning`, `TestCAL052AA0233ResetClearsPositioning`, `TestCAL052LC0081CountZero`, `TestCAL052LC0081CountNegatives`, `TestCAL052LC0081CountUnqualifiedRec`, `TestCAL052LC0081UnusedFindFirst`, `TestCAL052LC0081ExitContext`, `TestCAL052LC0081UnusedNegatives`, `TestCAL052NonRecordReceiversIgnored`, `TestCAL052UnqualifiedRec`, `TestCAL052WithBlockBlocksUnqualifiedAttribution`, `TestCAL052EndToEndReadOnly`, `TestCAL052DiffModeSkip`, `TestCAL052DiffModePartialAndFull`, `TestCAL052ModeFullNoScope`.

---

<a id="cal054"></a>
### CAL054 — `OptionString` vs `OptionCaptionML` (AL AA0224, только warning)

Правило выполняется в **Pass 10** (финальный read-only проход по полностью преображённому файлу, рядом с `runOverlongLineCheck`; один общий парсинг `finalObj` на все проверки прохода) и **никогда не меняет байты файла** (`Fixed: false`, `res.Changed` не появляется).

Сканируются метаданные-секции объектов: `FIELDS` (Table), `CONTROLS` (Page), `REQUESTPAGE` (Report/XMLport), `ELEMENTS` (XMLport), `DATASET` (Report). Секции `CODE`, `RDLDATA`, `WORDLAYOUT` и встроенные C/AL-триггеры (`OnValidate=BEGIN...END;`, маскируются по `obj.Triggers`) **не сканируются**.

Для каждой пары `OptionString` / `OptionCaptionML` внутри одного `{ ... }`-entry (свойства в вложенных `PROPERTIES`-блоках принадлежат самому блоку):
- `OptionString`: снимается внешняя `[...]`, число опций = 1 + количество запятых **вне** кавычек `"..."`; ведущие/концевые пустые опции — валидные опции (`[ ,Order,Invoice]` = 3, `A,B,` = 3);
- `OptionCaptionML`: снимается внешняя `[...]`, значение ре-джойнится по переносам NAV `.txt` (новая строка + отступ продолжения внутри `[...]` удаляются), сегменты `<LANG>=<значение>` разделяются по `;` вне кавычек; псевдо-язык `@@@` (комментарий) пропускается; целиком заключённое в кавычки значение раскавычивается (`""` -> `"`) и считается по всем запятым;
- при несовпадении числа опций у языка с `OptionString` -> `warning` на строку `OptionCaptionML`.

В diff-режиме диагностика выдаётся, только если хотя бы одна строка в диапазоне `OptionString` или `OptionCaptionML` этого entry помечена `fscope.LineChanged`.

**Код (остаётся без изменений, только предупреждение):**

```cal
  FIELDS
  {
    { 1   ;   ;Status             ;Option       ;OptionString=[Open,Released,Pending];
                                                OptionCaptionML=[ENU=Open,Released,Pending;
                                                                 RUS=Открыт,Выпущен] }  // НАРУШЕНИЕ: RUS=2 опции, ожидалось 3
    { 2   ;   ;Stage              ;Option       ;OptionString=[One,Two,Three];
                                                OptionCaptionML=[ENU=One,Two,
                                                 Three;RUS=Один,Два,Три] }               // НЕ трогать: перенос внутри [...] = 3 опции
  }
```

**Диагностика:** `line 13: [CAL054] (warn) OptionCaptionML language 'RUS' has 2 option(s), expected 3 to match OptionString (AA0224)`

**Тест:** [cal054_option_caption_test.go](internal/rules/cal054_option_caption_test.go) — [совпадающие количества (в т.ч. переносы и пустая опция)](internal/rules/cal054_option_caption_test.go), [только RUS не совпадает](internal/rules/cal054_option_caption_test.go), [OptionString короче caption](internal/rules/cal054_option_caption_test.go), [неквадрированные значения](internal/rules/cal054_option_caption_test.go), [кавычки защищают запятые](internal/rules/cal054_option_caption_test.go), [Page CONTROLS + вложенный PROPERTIES](internal/rules/cal054_option_caption_test.go), [OptionString без OptionCaptionML](internal/rules/cal054_option_caption_test.go), [триггер с текстом OptionString не мешает](internal/rules/cal054_option_caption_test.go), [язык-комментарий @@@](internal/rules/cal054_option_caption_test.go), [CODE/PROPERTIES не сканируются](internal/rules/cal054_option_caption_test.go), [выключено в конфиге](internal/rules/cal054_option_caption_test.go), [diff-режим: только изменённые entry](internal/rules/cal054_option_caption_test.go), [включено по умолчанию](internal/rules/cal054_option_caption_test.go)

---

<a id="cal056"></a>
### CAL056 — `COMMIT()` требует поясняющего комментария (AL LC0002)

Правило **только warning** и **только проверка**: байты файла никогда не меняются (`Fixed: false`). Выполняется в финальном `Pass 10` на полностью преобразованном файле (рядом с проверкой длины строк CAL030; один общий парсинг `finalObj`), поэтому номера строк в диагностике точны для выходного текста. В diff-режиме учитывается `fscope`: `ModeSkip` — пропуск юнита, `ModePartial` — только изменённые строки тела.

Проверяются unqualified вызовы встроенной функции `COMMIT` в теле embedded-триггеров и процедур `CODE`: `COMMIT;` и `COMMIT();` (регистр не важен). Не репортятся:

- квалифицированные обращения: `Trans.Commit()`, `SomeCodeunit::Commit()` (после `.` / `::`);
- `commit`, объявленная в области видимости как переменная/параметр/поле, и любые чтения вида `X := COMMIT;` (не позиция начала оператора);
- вхождения в комментариях и строковых литералах (токенный разбор `cal.Lex`).

`COMMIT` считается пояснённым, если рядом есть **комментарий с текстом**, не являющийся чистым маркером изменений (`comments.codeMarkerPattern`):

- **Check 1 (та же строка):** `COMMIT(); // Commit before web service call` или `COMMIT(); { Save batch progress }` -> ok.
- **Check 2 (сверху, построчно вверх от строки над `COMMIT`):** строка-маркер (`// LCG PSY NAV-12345 01.01.2026 <<`) пропускается и обход продолжается выше; комментарий-only строка с текстом (`// ...`, `{ ... }`, включая закрывающую строку многострочного `{...}`-блока) -> ok; пустая строка или строка с кодом -> стоп, нарушение.

Сообщение: `COMMIT() must have a leading or trailing explanatory comment (LC0002)`.

**Исходный код:**

```cal
    PROCEDURE DoWork@1();
    BEGIN
      COMMIT();                                        // НАРУШЕНИЕ: без комментария
      COMMIT(); // LCG PSY NAV-12345 01.01.2026        // НАРУШЕНИЕ: маркер — не пояснение
      // LCG PSY NAV-12345 01.01.2026 <<
      // Ensure invoice is saved before external call
      COMMIT();                                        // НЕ трогать: маркер пропущен, выше есть текст
      Tx.Commit();                                     // НЕ трогать: member call
    END;
```

**Тест:** [TestCal056BareCommitWarns](internal/rules/cal056_commit_test.go), [TestCal056TrailingCommentOK](internal/rules/cal056_commit_test.go), [TestCal056LeadingCommentOK](internal/rules/cal056_commit_test.go), [TestCal056MarkerSeparatedLeadingCommentOK](internal/rules/cal056_commit_test.go), [TestCal056MarkerOnlyWarns](internal/rules/cal056_commit_test.go), [TestCal056BlankLineBetweenCommentAndCommitWarns](internal/rules/cal056_commit_test.go), [TestCal056MemberAndScopedCallsIgnored](internal/rules/cal056_commit_test.go), [TestCal056DeclaredCommitIgnored](internal/rules/cal056_commit_test.go), [TestCal056TriggerAndProcedure](internal/rules/cal056_commit_test.go), [TestCal056ConfigDisabled](internal/rules/cal056_commit_test.go), [TestCal056DiffModeSkip/Full/Partial](internal/rules/cal056_commit_test.go)

---

<a id="cal058"></a>
### CAL058 — недостижимый код после `EXIT` / `ERROR` (AL AA0136)

Только-проверочное (read-only) правило `internal/rules/cal058_unreachable.go`, выполняемое в **Pass 10** на финальном тексте вместе с `runOverlongLineCheck` (общий перепарсинг `finalObj`, точные 1-based номера строк вывода). Файл никогда не меняется (`res.Changed == false`).

Рекурсивный анализатор операторов (`cal.Lex`) вычисляет, безусловно ли оператор завершает поток (`terminates`):

- `EXIT`, `EXIT(...)` и неквалифицированный встроенный `ERROR(...)` (не после `.`/`::`, не затенён переменной `Error` в области видимости юнита, за ним идёт `(`) завершают поток;
- `BEGIN..END` завершает, если завершил любой оператор последовательности; после первого завершающего оператора следующая непустая операция — **недостижимый код**: один `warning` на первый оператор «мертвого хвоста» (`unreachable code detected after EXIT|ERROR (AA0136)`), пустые `;` и комментарии не флагуются;
- `REPEAT <операторы> UNTIL <expr>` — та же проверка внутри тела; завершает, если тело завершает до `UNTIL`;
- `IF..THEN..ELSE` завершает только если есть `ELSE` и завершают обе ветки (`IF Cond THEN EXIT; Next();` — `Next()` достижим!);
- `FOR`/`WHILE ... DO` никогда не завершают (0 итераций), `WITH ... DO` наследует завершение тела, `CASE ... END` — консервативно не завершает; метки веток (`1..10:`, `Opt::A, Opt::B:`, `'A':`) не путаются с `::`;
- в diff-режиме: `ModeSkip`-юниты не анализируются, в `ModePartial` warning только на изменённых строках тела.

**Нарушение (warning на строке `Rec.TESTFIELD(Value);`):**

```cal
    PROCEDURE Check@50003(Value@1000 : Integer);
    BEGIN
      IF Value = 0 THEN
        ERROR('Value must not be zero.');
      EXIT;
      Rec.TESTFIELD(Value);              // НЕДОСТИЖИМО: после EXIT
    END;
```

**Не нарушение:**

```cal
      IF Value > 0 THEN
        EXIT(TRUE);                      // нет ELSE -> продолжение достижимо
      Rec.TESTFIELD(Value);

      CASE Value OF
        1: EXIT;                         // ветки CASE независимы
        2: DoWork();
      ELSE
        DoElse();
      END;
```

**Тест:** [cal058_unreachable_test.go](internal/rules/cal058_unreachable_test.go) — EXIT/ERROR-хвосты однократный warning, мёртвые ветки внутри `IF THEN BEGIN`, `IF/ELSE` с обеими терминациями, `REPEAT..UNTIL`, тишина для `CASE`, комментариев/пустых `;`, `Obj.Error`, затеняющей переменной `Error`, `ModeSkip`/`ModePartial`/отключённого правила и `res.Changed == false`.

---

<a id="cal059"></a>
### CAL059 — возможное усечение строки при присваивании / `VALIDATE` (AL AA0139)

Только-проверочное (read-only) правило `internal/rules/cal059_string_truncation.go`, выполняемое в **Pass 10** на финальном тексте (общий перепарсинг `finalObj`, точные 1-based номера строк вывода). Файл никогда не меняется (`res.Changed == false`). Не требует `--symbols-dir`: без индекса воркспейса пропускаются внешние поля неизвестных таблиц, но переменные, литералы и поля собственной таблицы проверяются.

Проверяются две формы записи:

- присваивание `<target> := <rhs>;`;
- вызов `[Recv.]VALIDATE(<field>, <value>)` с двумя аргументами.

Цель учитывается только если это `Code`/`Text` с явным ограничением длины (локальная/глобальная/параметр-переменная без `ARRAY`, квалифицированное `Rec.Field`/`Rec."Field Name"` через `directReceiverInfo` + схему таблицы, либо поле собственной таблицы — но не внутри выжившего блока `WITH`). Неограниченный `Text` в цели (длины нет) не флагуется.

Длина источника статически вычисляется для: строковых литералов (в `''`-котировках, считается по ранам — кириллица тоже), конкатенаций `'a' + 'b'` только из литералов, идентификаторов (переменные/параметры/`TextConst` — максимум по всем языкам без `@@@`/поля таблиц), и `COPYSTR(expr, pos, maxLen)` с числовым литералом `maxLen` (`COPYSTR(..., 1, MAXSTRLEN(target))` безопасен). Результаты функций (`FORMAT`, `UPPERCASE`, `STRSUBSTNO`, пользовательские) и прочие выражения считаются неизвестными — предупреждения нет (защита от ложных срабатываний).

**Нарушения:**

```cal
    PROCEDURE Copy@1(LongTextP@1000 : Text[100]);
    VAR
      ShortL@1010 : Code[10];
      FreeL@1011 : Text;
      ItemL@1012 : Record 27;        // schema from --symbols-dir
    BEGIN
      ShortL := LongTextP;           // длина 100 > 10 (AA0139)
      ShortL := '0123456789ABC';     // длина 13 > 10
      ShortL := FreeL;               // неограниченный Text
      ItemL."No." := LongTextP;      // Code20 <- Text[100]
      ItemL.VALIDATE("No.", LongTextP);
    END;
```

**Не нарушение:**

```cal
      ShortL := COPYSTR(LongTextP, 1, MAXSTRLEN(ShortL));  // безопасно
      ShortL := COPYSTR(LongTextP, 1, 10);
      ShortL := FORMAT(LongTextP);                         // длина неизвестна
      FreeL := ShortL;                                     // цель неограниченная
```

**Сообщение:** `line N: [CAL059] (warn) possible string truncation assigning length 100 to 'ShortL' (max length 10); consider COPYSTR (AA0139)` (для неограниченного источника — `assigning unlimited Text to ...`).

**Тест:** [cal059_string_truncation_test.go](internal/rules/cal059_string_truncation_test.go) — переменные (в т.ч. `ARRAY`/`Integer`-пропуски), литералы и `''`-конкатенации с кириллицей, `TextConst` с пропуском `@@@`-сегмента, `Record.Field` через `WorkspaceIndex` и собственные поля таблицы без `ws`, `VALIDATE` (включая встроенные триггеры FIELDS), `COPYSTR` (число/`MAXSTRLEN`/неизвестная граница), неизвестные функции и отсутствующая схема (тишина), отключённое правило, дефолтный пайплайн, diff-режимы `ModeSkip`/`ModePartial`/`ModeFull` и `res.Changed == false`.

---

<a id="cal063"></a>
### CAL063 — аргументы `Record.GET()` vs первичный ключ (AL LC0075, только warning)

Правило **только проверочное** (`internal/rules/cal063_record_get.go`), выполняется в **Pass 10** на полностью преобразованном файле (общий парсинг `finalObj`), байты файла никогда не меняются (`Fixed: false`, `res.Changed == false`). В diff-режиме `fscope` учитывается как у `runOverlongLineCheck`: `ModeSkip`-юниты пропускаются, в `ModePartial` — только изменённые строки тела.

Проверяются вызовы `GET(...)` (после CAL020 скобки уже проставлены):

- **квалифицированные** `Recv.GET(...)` — `Recv` резолвится через `directReceiverInfo` строго в `Record` с известным ID таблицы ( receivers `DotNet`, `Codeunit`, `RecordRef`, цепочки `A.B.C` и результаты вызовов не флагуются);
- **унквалифицированные** `GET(...)` — только в объектах с собственным Rec (Table / Page / объект с `SourceTable`) и только если в теле не осталось `WITH`-блока.

Схема таблицы ищется через `lookupTableSchema` (объект-таблица сам / `--symbols-dir`); при неразрешимой схеме или пустом PK — молчаливый пропуск.

Диагностики на строке вызова:

1. **Число аргументов** не равно числу полей PK: `GET() on table '%s' expects %d primary key argument(s) (%s), got %d (LC0075)`. Исключение-идиома NAV 2017: одиночный `Code`-ключ Setup-таблицы (`GLSetup.GET()`, `SalesSetup.GET()`) при **0 аргументах не нарушается**.
2. **Несовместимый тип** статически известного аргумента (строковый/числовой/boolean/date-литералы, опции `X::Y`, переменные и параметры, поля `Rec.Field` и собственные поля таблицы): `GET() argument %d for primary key field '%s' on table '%s' has incompatible type %s (expected %s) (LC0075)`. Допустимы: точное совпадение, `Code`<->`Text`, семейство `Integer`/`BigInteger`/`Option`, `Integer` -> `Decimal`.
3. **Переполнение длины** строкового литерала для `Code`/`Text`-поля ключа: `... exceeds the declared length: %d characters > %d (LC0075)`.

Любые составные выражения (вызовы функций, конкатенации, арифметика) считаются неизвестными и не флагуются — ноль ложных срабатываний.

**Нарушения:**

```cal
      SalesHeader.GET(1);                                   // НАРУШЕНИЕ: expects 2 PK args (Document Type, No.), got 1
      SalesHeader.GET('SO-001', 1);                         // НАРУШЕНИЯ: Text для Option, Integer для Code
      ItemLedgEntry.GET();                                  // НАРУШЕНИЕ: Integer-ключ, got 0 (Code-исключение не действует)
```

**Не нарушения:**

```cal
      SalesHeader.GET(SalesHeader."Document Type"::Order, 'SO-001');  // опция + Code20
      SalesHeader.GET(1, 'SO-001');                                    // Integer -> Option допустим
      SetupL.GET();                                                    // Setup-таблица с PK "Primary Key" : Code10
      RegexHelper.Get('a', 'b');                                       // DotNet-ресивер
```

**Тест:** [cal063_record_get_test.go](internal/rules/cal063_record_get_test.go) — композитный PK (число/тип/длина), одиночный `Integer`-PK (`Entry No.`), Setup-исключение `Code10`, унквалифицированный `GET` в Table без `ws`, `WITH`-блок, не-Record-ресиверы и неизвестные таблицы, отключённый конфиг, `ModeSkip`/`ModePartial`/`ModeFull` и неизменность байтов.

---

## 4. Комбинированные и режимные тесты

<a id="combined-codeunit"></a>
### Все правила сразу (Codeunit целиком)

**Исходный код:**

```cal
    procedure ProcessEntries@1(ItemNo@1000 : Code[20];PostingDate@1001 : Date) Result : Decimal;
                                                     // НАРУШЕНИЯ: CAL011 (нет P), CAL033 (procedure), CAL003 (UnusedParam — только warning)
    begin
      with itemledgentry do begin        // НАРУШЕНИЕ: CAL005
        setrange("Item No.",itemno);     // НАРУШЕНИЕ: CAL005/CAL012/CAL033
        if findset then                  // НАРУШЕНИЕ: CAL020 (нет ()), CAL031, CAL033
        begin
            repeat                       // НАРУШЕНИЕ: CAL030
              totalqty:=totalqty+Quantity;
            until next=0;
        end;
      end;
    end;
```

**Исправленный код:**

```cal
    PROCEDURE ProcessEntries@1(ItemNoP@1000 : Code[20];PostingDateP@1001 : Date) Result : Decimal;
                                                     // Исправлено: P-суффиксы, ключевые слова; UnusedParam → только warning
    VAR
      ItemLedgEntryL@1003 : Record 32;   // Исправлено: L-суффикс (CAL010)
      TotalQtyL@1006 : Decimal;
    BEGIN
      IF ItemLedgEntryL.FINDSET() THEN BEGIN
        REPEAT                           // Исправлено: CAL005 (WITH удалена), CAL030/031/032/033
          TotalQtyL := TotalQtyL + ItemLedgEntryL.Quantity;
        UNTIL ItemLedgEntryL.NEXT() = 0;
      END;
    END;
```

**Тест:** [TestGoldenCases](internal/rules/rules_test.go#L24), [input](testdata/cases/all_rules_codeunit/input/c50100%20-%20All%20Rules%20Combined.txt) / [expected](testdata/cases/all_rules_codeunit/expected/c50100%20-%20All%20Rules%20Combined.txt)

<a id="combined-nested"></a>
### Table / Report / XMLport — вложенные триггеры

`OnValidate` в поле таблицы, `OnAfterGetRecord` в DataItem отчёта, `OnPreXMLport` XMLport — все правила применяются к телам вложенных триггеров.

**Исходный код:**

```cal
    OnValidate=VAR
                 ItemLedg@1000 : Record 32;          // НАРУШЕНИЕ: CAL010 (нет L)
               BEGIN
                 with itemledg do begin              // НАРУШЕНИЕ: CAL005
                     setrange("Item No.",Rec."Item No.");   // НАРУШЕНИЕ: CAL033
                     if findfirst then               // НАРУШЕНИЕ: CAL020 (нет ())
                       Rec.Quantity:=Quantity;       // Quantity без префикса — CAL005
                 end;
               END;
```

**Исправленный код:**

```cal
    OnValidate=VAR
                 ItemLedgL@1000 : Record 32;         // Исправлено: суффикс L
               BEGIN
                 ItemLedgL.SETRANGE("Item No.", Rec."Item No.");  // Исправлено: WITH удалена, UPPERCASE
                 IF ItemLedgL.FINDFIRST() THEN       // Исправлено: () добавлены
                   Rec.Quantity := ItemLedgL.Quantity;  // Исправлено: поле квалифицировано
               END;
```

**Тест:** [TestGoldenCases](internal/rules/rules_test.go#L24), [input](testdata/cases/all_rules_table/input/t50101%20-%20Custom%20Entry.txt) / [expected](testdata/cases/all_rules_table/expected/t50101%20-%20Custom%20Entry.txt), [input](testdata/cases/all_rules_report/input/r50102%20-%20Custom%20Report.txt), [input](testdata/cases/all_rules_xmlport/input/x50103%20-%20Custom%20Export.txt)

<a id="config-toggle"></a>
### Отключение правил в конфиге

**Исходный код (CAL005/CAL010/CAL020 выключены, остальные работают):**

```cal
      WITH ItemLedgEntry DO BEGIN        // НЕ трогать: CAL005 выключён в конфиге
        TotalQty := TODAY;               // НЕ трогать: TotalQty без L (CAL010 выключён), TODAY без () (CAL020 выключён)
```

**Результат:** `WITH` сохранена, `TotalQty` не переименована, `TODAY` без `()`; при этом включённые правила сработали: `ItemNo` → `ItemNoP` (CAL011), `ConfirmMsg` → в глобальный `VAR` (CAL004).

**Тест:** [TestConfigToggleDisablesSpecificRules](internal/rules/rules_test.go#L175), [input](testdata/cases/all_rules_codeunit/input/c50100%20-%20All%20Rules%20Combined.txt)

<a id="diff-limit"></a>
### Diff-режим: `MaxOldFunctionLines=10`

Неизменённые строки старых процедур не трогаются; изменённая строка внутри старого `WITH` форматируется по anchored-отступам, но `WITH` не раскрывается.

**Исходный код (фрагмент, новые строки помечены):**

```cal
        with oldrec do begin             // СТАРАЯ неизменённая строка: НЕ трогать (и WITH не раскрывать)
          setrange("Item No.",'OLD');    // СТАРАЯ: НЕ трогать
          NewFlagL := (TODAY() <> 0D);   // НОВАЯ строка внутри старого WITH: форматируется (CAL020/032/033)
        end;
```

**Результат:** старая строка `with oldrec do begin` сохранена как есть; новая строка отформатирована по anchored-отступам (вариант A).

**Тест:** [TestDiffModeLimitAndVariantAIndentation](internal/rules/diff_mode_test.go#L254)

<a id="diff-unlimited"></a>
### Diff-режим: `MaxOldFunctionLines=0` — изменённая старая процедура чистится целиком

**Исходный код:**

```cal
    procedure LargeOldProc@3(OldParam@1000 : Integer);   // НАРУШЕНИЯ в изменённой процедуре: CAL011, CAL033
    begin
      with oldrec do begin               // НАРУШЕНИЕ: CAL005 (процедура чистится целиком)
        setrange("Item No.",'OLD');
      end;
```

**Исправленный код:**

```cal
    PROCEDURE LargeOldProc@3(OldParamP@1000 : Integer);  // Исправлено: P-суффикс, ключевые слова
    begin
      OldRecL.SETRANGE("Item No.", 'OLD');  // Исправлено: WITH раскрыта, неиспользуемые переменные удалены
```

Нетронутые процедуры (например, `UntouchedLegacyProc` с `dirtyvar:=oldarg+1;;`) остаются без изменений байт в байт.

**Тест:** [TestDiffModeUnlimitedZeroTransformsLargeOldFunctionWholly](internal/rules/diff_mode_test.go#L279)

<a id="idempotency"></a>
### Идемпотентность и побайтовая сохранность

Повторный прогон по исправленному коду = 0 изменений; при всех выключенных правилах вход = выход байт в байт; CRLF сохраняется.

**Тест:** [TestGoldenCases, шаги 3–5](internal/rules/rules_test.go#L84), [input](testdata/cases/all_rules_codeunit/input/c50100%20-%20All%20Rules%20Combined.txt) / [expected](testdata/cases/all_rules_codeunit/expected/c50100%20-%20All%20Rules%20Combined.txt)

---

## 4b. Уникальность числовых ID после слияний

### CAL040 - numeric-id-uniqueness

После git-merge два объекта могут получить одинаковый числовой ID (или внутри
объекта появляются дубликаты ID секций/элементов/`@anchor` объявлений). CAL040
работает Pass 0 (до CAL005) в режимах `fix` и `check` и опирается на
**приоритетный источник** — git-ref, чьи ID неизменяемы:

```jsonc
"uniqueness": {
  "prioritySource": "",                      // или --priority-ref <ref>
  "objectIDRanges": { "Table": "50000-59999", "Default": "50000-99999" },
  "onConflict": "error"                      // error | renumber
}
```

Семантика:
- При слиянии в TEST: `--priority-ref origin/TEST`; при подтягивании master:
  `--priority-ref origin/master`. Без флага базлайном считаются файлы репозитория
  за вычетом diff-изменённых.
- Дубликат входящего (созданного в diff) объекта перенумеровывается в
  `max(занятых ID диапазона)+1` и поднимается вверх; заголовок `OBJECT`
  переписывается, файл переименовывается по шаблону `fileNaming`;
  числовые перекрёстные ссылки (`SourceTable=TableN`, `Page=N;`,
  `Codeunit.Run(N, ...)` и т.п.) правятся только в diff-изменённых строках,
  иначе — warning «update manually».
- Внутри объекта дубликаты числовых ID (FIELDS, CONTROLS «N»-колонка и
  `ID = N;`, DATASET, ELEMENTS, MENUNODES) и объявленческих `@anchor` в одной
  области видимости (`VAR` глобальных/процедур/триггеров) перенумеровываются в
  `max(группы)+1`, тоже только на изменённых строках.
- Дубликат, затрагивающий **уже существующий** (изменённый, не новый) объект,
  при `onConflict: "error"` не перенумеровывается: `check`/`fix` завершается с
  кодом 1 и диагностикой `CONFLICT, resolve manually`.

Диагностика: `CAL040: duplicate <kind> ID <id> — renumbered to <newID>` /
`— CONFLICT, resolve manually`.

Пример (fix, два новых объекта с Table 50050):

```
before: t50050 - Incoming Alpha.txt (OBJECT Table 50050)
        t50050 - Incoming Beta.txt  (OBJECT Table 50050)   <- дубликат merge
after:  t50050 - Incoming Alpha.txt (без изменений ID)
        t50051 - Incoming Beta.txt  (OBJECT Table 50051, файл переименован)
```

**Тесты:** [TestCAL040ObjectIDDuplicateRenumber](internal/cli/cal040_test.go),
[TestCAL040PriorityBaselineImmutable](internal/cli/cal040_test.go),
[TestCAL040DuplicateConflict](internal/cli/cal040_test.go),
[uniqueness_test.go](internal/uniqueness/uniqueness_test.go),
golden-кейсы [testdata/cases/cal040_*](testdata/cases).

---

## 4c. Диагностические правила (только warning)

<a id="cal053"></a>
### CAL053 — фильтр-операторы внутри SETRANGE (AL LC0008)

Правило **только предупреждает** (`Fixed=false`, байты файла не меняются) и
выполняется в `Pass 10` — финальном read-only проходе по полностью
трансформированному файлу (рядом с проверкой длинных строк `CAL030`, общий
парсинг `finalObj`). Проверяются все встроенные триггеры и процедуры `CODE`
с учётом diff-скоупа (`ModeSkip` — пропуск юнита, `ModePartial` — только
изменённые строки).

Ищутся вызовы `SETRANGE(Field [, FromValue [, ToValue]])` — квалифицированные
(`Rec.SETRANGE(...)`, `ItemLedgL.SETRANGE(...)`) и неквалифицированные
(`SETRANGE(...)`); ресиверы `DotNet`/`Automation`/`OCX` не проверяются. В
аргументах `FromValue` (индекс 1) и `ToValue` (индекс 2) — никогда в имени
поля (аргумент 0) — обнаруживаются операторы C/AL filter expressions в
строковых литералах (включая литеральные операнды конкатенаций через `+`,
например `'*' + SearchText + '*'`):

| Оператор | Смысл |
|---|---|
| `..` | диапазон |
| `*` | маска |
| `\|` | OR |
| `&` | AND |
| `<`, `>` (в т.ч. `<>`, `<=`, `>=`) | сравнение |
| ведущий `@` | регистронезависимый префикс ( `@` внутри значения, например в e-mail, не считается) |

Диагностика на строку вызова: `filter operator '<op>' in SETRANGE argument;
use SETFILTER instead (LC0008)`.

**Исходный код:**

```cal
      ItemL.SETRANGE("No.", 'A..Z');                    // НАРУШЕНИЕ: '..'
      ItemL.SETRANGE("Name", '*' + SearchTextP + '*');  // НАРУШЕНИЕ: '*'
      ItemL.SETRANGE("Vendor No.", 'V1|V2');            // НАРУШЕНИЕ: '|'
```

**После проверки (код не меняется, только warning):**

```cal
      ItemL.SETRANGE("No.", 'A..Z');           // warning: use SETFILTER instead
      ItemL.SETRANGE("Name", '*' + SearchTextP + '*');  // warning
      ItemL.SETRANGE("Vendor No.", 'V1|V2');   // warning
      // НЕ трогать: SETRANGE("No.", 'ITEM-001'), SETRANGE("E-Mail", 'user@company.com'),
      // SETRANGE("Blocked") (1 аргумент), SETFILTER("No.", '<>'''''), DotNet.SetRange('*')
```

**Тест:** [TestCAL053PositiveCases](internal/rules/cal053_setrange_test.go#L103), [TestCAL053NegativeCases](internal/rules/cal053_setrange_test.go#L126), [TestCAL053EmbeddedTriggers](internal/rules/cal053_setrange_test.go#L217), [TestCAL053ConfigDisabled](internal/rules/cal053_setrange_test.go#L230), [TestCAL053DefaultPipelineCheckOnly](internal/rules/cal053_setrange_test.go#L244), [TestCAL053DiffModes](internal/rules/cal053_setrange_test.go#L287)

<a id="cal055"></a>
### CAL055 - event-signature-check (AA0207 + LC0073)

**Только проверка** (`Severity: warning`, `Fixed: false`), выполняется в финальном
`Pass 10` по полностью преобразованному файлу (байты файла никогда не меняются).

- **AA0207**: процедура с атрибутом `[EventSubscriber(...)]`, объявленная без
  `LOCAL`, даёт `event subscriber procedure '<имя>' must be declared LOCAL (AA0207)`.
- **LC0073**: у издателей событий — NAV 2017 `[Integration]` / `[Business]`
  (в т.ч. с параметрами) и AL `[IntegrationEvent]` / `[BusinessEvent]` — каждый
  параметр типа `Boolean` с именем `Handled` / `IsHandled` (или оканчивающимся на
  `handled`, допускается суффикс CAL011: `IsHandledP` -> `IsHandled`), объявленный
  без `VAR`, даёт `handled parameter '<имя>' in event publisher '<процедура>' must be passed by VAR (LC0073)`.
  Не-Boolean параметры (`HandledBy : Code[50]`, `HandledDate : Date`) и обычные
  процедуры не затрагиваются.

Diff-режим: неизменённые процедуры (`ModeSkip`) не проверяются; в `ModePartial`
нарушение сообщается только если изменена строка атрибутов/заголовка процедуры.

Пример (check):

```cal
    [EventSubscriber(Codeunit,50055,OnAfterCalc)]
    PROCEDURE SubNotLocal@10(CustomerNo@1000 : Code[20]);   // CAL055: нужен LOCAL (AA0207)

    [Integration]
    LOCAL PROCEDURE OnIntegration@11(IsHandled@1000 : Boolean);  // CAL055: нужен VAR (LC0073)
```

**Тесты:** [TestCAL055SubscriberMustBeLocal](internal/rules/cal055_events_test.go),
[TestCAL055PublisherHandledMustBeVAR](internal/rules/cal055_events_test.go),
[TestCAL055DisabledViaConfig](internal/rules/cal055_events_test.go),
[TestCAL055DiffModes](internal/rules/cal055_events_test.go),
[TestCAL055ProcessReadOnlyAndWired](internal/rules/cal055_events_test.go).

<a id="cal057"></a>
### CAL057 - неиспользуемая LOCAL PROCEDURE (AL AA0228)

Правило **только проверяет** (Pass 10, `Fixed: false`, байты файла не меняются):
каждая `LOCAL PROCEDURE` секции CODE, не являющаяся событием, должна быть
хоть раз упомянута вне своего тела — в другом `PROCEDURE`/`LOCAL PROCEDURE`
(включая квалификация `Rec.Helper()`), в embedded-триггерах (`OnRun`,
`OnValidate`, …) или во вне-C/AL ссылках объекта (`ExternalRefs`:
`SourceExpr`/`Visible` полей страницы, свойства Report/XMLport).

```cal
    PROCEDURE Main@1();
    BEGIN
      MESSAGE('main');            // НЕ трогать: глобальная процедура — вне CAL057
    END;

    LOCAL PROCEDURE DeadHelper@2();  // НАРУШЕНИЕ: нигде не вызывается
    BEGIN
      MESSAGE('never invoked');
    END;
```

Семантика и границы:
- Диагностика: `local procedure 'DeadHelper' is declared but never used (AA0228)`
  на строку объявления (severity `warning`, файл не изменяется).
- **Саморекурсия не считается использованием**: процедура, вызывающая только
  саму себя, флагуются как неиспользуемая.
- Исключения (никогда не флагуются): `EVENT`-объявления, издатели событий
  (`[Integration]`/`[Business]`), подписчики (`[EventSubscriber]`),
  `[Test]`/`*Handler`-атрибуты, системные имена триггеров (`OnRun`, …).
- Взаимодействие с CAL001: пустые неиспользуемые `LOCAL PROCEDURE` удаляются
  CAL001 в Pass 9, поэтому CAL057 не дублирует репорт; при отключенном CAL001
  CAL057 предупреждает и о пустых неиспользуемых процедурах.
- Diff-режим: проверяются только `ModeFull`-процедуры — нетронутые legacy
  `LOCAL PROCEDURE` (`ModeSkip`) не флагуются, newly added — флагуются.

**Тесты:** [cal057_unused_local_proc_test.go](internal/rules/cal057_unused_local_proc_test.go)
(`TestCAL057UnusedLocalProcedureWarnsFileUnmodified`,
`TestCAL057UsedLocalProceduresSilent`, `TestCAL057SelfRecursiveWarns`,
`TestCAL057ExclusionsSilent`, `TestCAL057CAL001Interaction`,
`TestCAL057DiffModeScope`).

<a id="cal060"></a>
### CAL060 — `CALCFIELDS`/`SETAUTOCALCFIELDS` только по FlowField/BLOB (AL AA0211)

Правило **только проверяет** (Pass 10, `Severity: warning`, `Fixed: false`,
байты файла никогда не меняются): аргументы-идентификаторы вызовов
`CALCFIELDS(...)` и `SETAUTOCALCFIELDS(...)` должны быть полями класса
`FlowField` или типа `BLOB`; `Normal`-поля и `FlowFilter` молча игнорируются
рантаймом (а `FlowFilter` — недопустимый аргумент).

Ресиверы:
- квалифицированные (`Rec.CALCFIELDS(...)`, `ItemLedgL.SETAUTOCALCFIELDS(...)`) —
  проверяются только когда ресивер разрешается в `Record` с известным ID
  таблицы (`directReceiverInfo`); `DotNet`/`Codeunit`/`RecordRef`/цепочки —
  пропускаются;
- неквалифицированные (`CALCFIELDS(...)`) — относятся к собственному `Rec`
  объекта только при `hasOwnRec && SourceTable > 0` и отсутствии выжившего
  блока `WITH` в теле (как в CAL052).

Схема таблицы берётся из самого объекта или `--symbols-dir`; при отсутствии
схемы или неизвестном имени поля диагностика **не выдаётся** (ложных
срабатываний нет). Вызов без аргументов (`Rec.SETAUTOCALCFIELDS()` — сброс)
валиден.

```cal
      Rec.CALCFIELDS("Qty. Assembled (Base)");        // НЕ трогать: FlowField
      Rec.CALCFIELDS(Description);                    // НАРУШЕНИЕ: Normal/Text
      Rec.CALCFIELDS(Date Filter);                    // НАРУШЕНИЕ: FlowFilter
      Rec.SETAUTOCALCFIELDS();                        // НЕ трогать: 0 аргументов
```

**Диагностика:** `CALCFIELDS argument 'Description' on table 'Item' is neither a FlowField nor a BLOB (FieldClass=Normal, Type=Text50) (AA0211)` на строку аргумента.

Diff-режим: `ModeSkip`-юниты не проверяются, в `ModePartial` — только
изменённые строки.

**Тесты:** [cal060_calcfields_test.go](internal/rules/cal060_calcfields_test.go)
(`TestCAL060QualifiedFlowFieldAndBlobOK`, `TestCAL060WarnsNormalAndFlowFilter`,
`TestCAL060MultiArgMixed`, `TestCAL060ZeroArgsOK`, `TestCAL060UnqualifiedTableAndEmbeddedTrigger`,
`TestCAL060IgnoredCases`, `TestCAL060ConfigDisabled`, `TestCAL060DiffModes`,
`TestCAL060ReadOnly`).

<a id="cal061"></a>
### CAL061 - совместимость полей в TRANSFERFIELDS (AL LC0044)

Правило **только проверяет** (Pass 10, `Severity: warning`, `Fixed: false`,
байты файла не меняются). Для каждого вызова
`TRANSFERFIELDS(FromRec [, InitPrimaryKeyFields])` в embedded-триггерах и
процедурах `CODE` сопоставляются поля с **одинаковым Field ID** целевой и
исходной таблиц (в порядке возрастания ID):

- **Целевая таблица**: квалифицированный вызов `DstRec.TRANSFERFIELDS(...)` —
  ресолвер `directReceiverInfo` требует `Record <N>` (`subtypeID > 0`);
  неквалифицированный `TRANSFERFIELDS(...)` — только в объекте с собственным
  `Rec` (`Table`/`Page`/`SourceTable=...`) и при отсутствии уцелевшего блока
  `WITH ... DO` в теле (иначе цель неоднозначна — пропуск).
- **Исходная таблица**: аргумент 0 — прямое Record-выражение: идентификатор
  (`Rec`/`xRec`, локальная/параметровая/глобальная `Record`, DataItem) или
  элемент массива `Arr[i]`; любые цепочки/результаты вызовов пропускаются.
- Одна и та же таблица (`dst == src`) всегда совместима — пропуск; если схема
  одной из таблиц не найдена (`--symbols-dir`) — молчаливый пропуск.
- Пропускаются пары, где любое поле выключено (`Enabled=No`) или имеет
  `FieldClass` ≠ `Normal` (FlowField/FlowFilter NAV игнорирует).

Нарушения (оба сообщения — на строку вызова):

1. **Несовместимый тип** (кроме взаимозаменяемых `Code` <-> `Text`):
   `TRANSFERFIELDS field ID 1 type mismatch: source 'SalesLine.No' (Integer) -> destination 'Buffer.No' (Option) (LC0044)`.
2. **Усечение строки** (оба поля `Code`/`Text`): длина источника больше
   целевой либо безлимитна при ограниченной цели:
   `TRANSFERFIELDS field ID 3 length mismatch: source 'Src.Name' (Text100) is larger than destination 'Dst.Name' (Text50) (LC0044)`.

Пример:

```cal
      DstL.TRANSFERFIELDS(SrcL);           // НАРУШЕНИЕ: ID 1 Integer -> Option (LC0044)
      DstL.TRANSFERFIELDS(SrcArrL[1], TRUE); // НАРУШЕНИЕ: аргумент-массив резолвится
      Rec.TRANSFERFIELDS(xRec);            // НЕ трогать: одна и та же таблица
      WITH TempL DO TRANSFERFIELDS(SrcL);  // НЕ трогать: WITH — цель неоднозначна
```

Diff-режим: `ModeSkip`-юниты не проверяются, в `ModePartial` warning только на
изменённых строках тела.

**Тесты:** [cal061_transferfields_test.go](internal/rules/cal061_transferfields_test.go)
(`TestCAL061CompatibleTablesSilent`, `TestCAL061TypeMismatchWarns`,
`TestCAL061LengthTruncationWarns`, `TestCAL061SameTableSkipped`,
`TestCAL061UnqualifiedInTableObject`, `TestCAL061IndexedArrayArgument`,
`TestCAL061UnresolvableFormsSkipped`, `TestCAL061MissingSchemaSkipped`,
`TestCAL061ConfigDisabled`, `TestCAL061DefaultPipelineWired`,
`TestCAL061DiffModes`).

<a id="cal062"></a>
### CAL062 — прямая запись в FlowFilter-поле (AL LC0074, только warning)

```al
OBJECT Codeunit 50962 CAL062 Qualified Writes
  VAR
    LedgerL@1000 : Record 50990;   // таблица имеет "Date Filter" / "Global Dim 1 Filter" = FlowFilter

  PROCEDURE Writes@1(D1@1004 : Date; D2@1005 : Date);
  BEGIN
    LedgerL."Date Filter" := TODAY();              // НАРУШЕНИЕ: прямое присваивание FlowFilter
    LedgerL."Global Dim 1 Filter" += 'A';          // НАРУШЕНИЕ: += / -= / *= /= — тоже запись
    LedgerL.VALIDATE("Date Filter", D1);           // НАРУШЕНИЕ: VALIDATE по FlowFilter-полю
    LedgerL.SETRANGE("Date Filter", D1, D2);       // НЕ трогать: правильный способ
    LedgerL.SETFILTER("Date Filter", '..%1', D2);  // НЕ трогать: правильный способ
    DateL := LedgerL."Date Filter";                // НЕ трогать: чтение фильтра
  END;
```

Семантика и границы:
- Диагностика: `do not assign directly to FlowFilter field 'Date Filter' on table
  '<имя таблицы>'; use SETRANGE or SETFILTER instead (LC0074)` на строку токена
  поля (severity `warning`, файл не изменяется, `Fixed=false`).
- Проверяются встроенные триггеры и `CODE`-процедуры финального файла (Pass 10).
- Квалифицированные ссылки (`Recv.Field := ...`, `[Recv.]VALIDATE(Field, ...)`)
  разрешаются через `directReceiverInfo` + схему таблицы (`--symbols-dir` или
  собственная Table-секция); аргумент `VALIDATE` может быть именем поля или его
  номером (`VALIDATE(11, ...)`).
- Неквалифицированные ссылки (`"Date Filter" := ...`) флагуются только когда
  объект владеет неявным `Rec` (Table/Page/SourceTable), имя не затенено
  локальной/параметром/глобальной переменной и в теле не осталось `WITH`-блоков.
- Никогда не флагуются: `SETRANGE`/`SETFILTER`, чтение FlowFilter
  (`D := Rec."Date Filter"`, `GETFILTER(...)`), запись в `Normal`/`FlowField`,
  неизвестная схема таблицы, нерезолвнутые цепочки-ресиверы.
- Diff-режим: `ModeSkip`-единицы не сканируются, `ModePartial` — только
  изменённые строки, `ModeFull` — всё тело (как у остальных проверок Pass 10).

**Тесты:** [cal062_flowfilter_assign_test.go](internal/rules/cal062_flowfilter_assign_test.go)
(`TestCAL062QualifiedAssignAndValidate`, `TestCAL062UnqualifiedInTable`,
`TestCAL062UnqualifiedInTableNilWorkspace`, `TestCAL062ConfigDisabled`,
`TestCAL062DiffModes`); фикстура схемы — [t50990 - CAL062 FlowFilter Base.txt](testdata/symbols/t50990%20-%20CAL062%20FlowFilter%20Base.txt).

---

## 5. Инфраструктура (не правила)

| Аспект | Что проверяется | Тест |
|---|---|---|
| Лексер | Lossless round-trip CRLF, комментарии, строки с `''`, quoted-ident, `0D` | [TestLexRoundTrip](internal/cal/parser_test.go#L5) |
| Парсер секций | `VAR` / `PROCEDURE` / `[EventSubscriber]` | [TestParseCodeSection](internal/cal/parser_test.go#L20), [TestProcDeclEventAttributes](internal/cal/events_test.go#L8) |
| CLI | Режимы fix/check/diff | [TestCLIFixCheckAndDiff](internal/cli/cli_test.go#L11) |
| Git-режимы | Три режима диффа | [TestGitWorkflowsThreeModes](internal/cli/git_workflow_test.go#L39) |
