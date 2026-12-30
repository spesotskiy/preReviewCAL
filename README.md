<img src="assets/icon.svg" width="64" height="64" alt="">

# ripSide

**`rs.exe` — современный C/AL-инструментарий для Microsoft Dynamics NAV 2017: пред-компилятор, линтер, форматтер и LSP.**

Быстрый пред-компилятор, языковой сервер (LSP), форматтер и инструмент статического анализа C/AL-кода перед компиляцией в `finsql.exe` и код-ревью в GitLab. Один бинарник `rs` (на Windows — `rs.exe`) обслуживает CLI, интеграцию с GitLab, расширения редакторов и синхронизацию с NAV.

## Лицензия

Copyright © 2026 ripSide contributors.

Проект распространяется по [GNU Affero General Public License версии 3](LICENSE) (`AGPL-3.0-only`). Лицензия охватывает CLI, языковой сервер, расширения VS Code и Zed, грамматику C/AL и документацию. Программа поставляется без гарантий.

Лицензии сторонних компонентов сохраняются. Заголовочные файлы Tree-sitter в `editors/tree-sitter-cal/src/tree_sitter` распространяются по [MIT](editors/tree-sitter-cal/src/tree_sitter/LICENSE). Тексты лицензий зависимостей расширения VS Code включены в VSIX в файле `out/ThirdPartyNotices.txt`.

## Содержание

- [Быстрый пред-компилятор](#быстрый-пред-компилятор)
- [Каталог правил](#каталог-правил)
- [Настройки проекта и разработчика](#настройки-проекта-и-разработчика)
- [Команды](#команды) · [NAV Sync](#синхронизация-с-nav) · [Профиль и статистика](#профиль-проверки-и-статистика-правил)
- [Редакторы (Zed и VS Code) и LSP-сервер](#редакторы-zed-и-vs-code-и-lsp-сервер)
- [Язык вывода](#язык-вывода)
- [Режимы работы](#режимы-работы)
- [Интеграция с GitLab (CE v19.5+)](#интеграция-с-gitlab-ce-v195)
- [Архитектура](docs/ARCHITECTURE.md) · [Открытые ошибки](TASKS.md) · [Очередь правил](rules-roadmap.md)

## Быстрый пред-компилятор

ripSide проверяет текстовые экспорты без запуска `finsql.exe` и подключения к БД. Проверки доступны в редакторе, локальном CLI (`check`) и GitLab CI (`gitlab-review`). Для межобъектных проверок нужны схемы. Окончательный результат даёт компиляция в NAV.

- **Синтаксис и структура:** синтаксические ошибки CST (`CAL085` в CLI/`gitlab-review`, мгновенный `SYNTAX` в LSP), дубликаты имён/`@ID`, полей `FIELDS` и превышение лимитов длины `Code`/`Text`/идентификаторов (`CAL083`).
- **Разрешение символов и метаданные:** неизвестные переменные, поля, процедуры, внешние вызовы `LOCAL`-процедур и несуществующие значения `Option` с учётом 29 виртуальных таблиц NAV 2017 (`CAL080`); ссылки на несуществующие поля в `KEYS`, `TableRelation` и `CalcFormula` (`CAL084`).
- **Типы, вызовы и события:** арность, `VAR`-lvalue, несовместимые типы аргументов и void-вызовы в выражениях (`CAL081`); несовместимые типы в присваиваниях, условиях, `EXIT` и `FOR` (`CAL082`); контракты `[EventSubscriber]` против издателей и триггеров (`CAL072`).

## Каталог правил

Подробное описание всех правил (`CAL001`–`CAL085`) с примерами «до/после», исключениями и ссылками на тесты см. в [RULES_EXAMPLES.md](RULES_EXAMPLES.md).
Каждое правило можно включать, выключать и настраивать в `.ripside.json`.

Параметр `autoFix` управляет исправлениями отдельных правил. Для `CAL013` и `CAL022`–`CAL024` исправления включены по умолчанию. Для `CAL014`, `CAL015`, `CAL025`, `CAL051` и `CAL052` по умолчанию выдаётся только диагностика. В конфигурации этого репозитория включены сортировка локальных переменных по типам ([CAL015](RULES_EXAMPLES.md#cal015)) и замена сравнений `COUNT()` с нулём на `ISEMPTY()` (`CAL052`). Для [CAL051](RULES_EXAMPLES.md#cal051) дополнительно укажите локаль NAV и проверенные формулы. Команда `check` файлы не изменяет.

При включённом `CAL005` (по умолчанию) укажите каталог экспортов NAV через `--symbols-dir` или `"symbolsDir": "./objects"` в `.ripside.json`. Примеры ниже предполагают, что объекты лежат в `./objects/`. Без каталога схем можно выполнить `rs check --skip CAL005 ./objects/`. Схемы также помогают разрешать имена в `CAL024` и связанные поля в `CAL069`.

Расширение исходников задаёт последняя часть `fileNaming.template` в `.ripside.json`. По умолчанию шаблон `{prefix}{id} - {name}.txt` выбирает `.txt`. При шаблоне `{prefix}_{id}_{name}.navobj` обход каталогов, явные пути, Git, CAL040 и индекс LSP учитывают только `.navobj` без учёта регистра. Для нестандартного имени с подходящим расширением тип и ID можно определить по заголовку `OBJECT`.

Для [Zed](editors/zed/README.md) выполните в каталоге проекта `rs zed --write`. Повторите после изменения `fileNaming`. Без `--write` команда только показывает правила.

## Настройки проекта и разработчика

В [`.ripside.json`](.ripside.json) храните общие правила проверки и исправлений. Команды `gitlab-review`, `check` и `fix` читают только проектный файл. Для статического анализа подключение к NAV не требуется.

> **Миграция с бывшего имени PreReviewCAL.** Для плавного перехода временно поддерживается fallback на старые имена: `.prereviewcal.json`, `.prereviewcal.local.json`, каталог `.prereviewcal/`, переменные окружения `PREREVIEWCAL_*` и прежние GitLab-маркеры комментариев (`<!-- prereviewcal:... -->`). Новые имена (`.ripside.json`, `.ripside.local.json`, `.ripside/`, `RIPSIDE_*`) имеют приоритет, старые — только запасной вариант на время миграции.

| Где хранить | Какие настройки |
| --- | --- |
| В Git, в `.ripside.json` | `rules`, `review`, `diff`, `uniqueness`, `comments`, `textConst`, `maxLineLength`, `fileNaming`, `encoding`, `lineEnding`, язык отчётов `language`, общий относительный путь `symbolsDir`, а также общие адреса `gitlab` (`baseUrl`, `projectId`) и `jira` (`baseUrl`) |
| Только в `.ripside.local.json` | Вся секция `finsql`, включая путь, сервер, базу, авторизацию, параметры NAV Server, кодировку обмена, тайм-аут и `compileOnSave`. Сюда же относится `navSync.databaseAlias` |
| В личном файле или как общие значения по умолчанию | Настройки редактора `lsp`, ветка сравнения `navSync.baseRef`, каталог экспорта `navSync.exportDir`, а также локальные переопределения `gitlab` и `jira` (например, на локальный стенд). Общий каталог экспорта лучше оставить в проекте, если от него зависит структура репозитория |
| В окружении или параметрах запуска | Пароль SQL (`RIPSIDE_FINSQL_PASSWORD`), токены GitLab (`GITLAB_TOKEN` для `gitlab-mr`, `RIPSIDE_GITLAB_TOKEN` в CI для `gitlab-review`) и Jira (`JIRA_TOKEN`). Для разового выбора языка или личного каталога схем используйте `--language` и `--symbols-dir` |

**Переход со старой конфигурации.** Добавьте `.ripside.local.json` в `.gitignore` репозитория с объектами NAV. Скопируйте [шаблон](.ripside.local.example.json) под этим именем рядом с `.ripside.json` и перенесите в него `finsql` и `navSync.databaseAlias`. Удалите их из общего файла. Эти поля в проектной конфигурации теперь игнорируются. Перед запуском укажите сервер и базу, а путь задайте в `finsql.path` или через `RIPSIDE_FINSQL`. См. [пример подключения](docs/EDITOR_TASKS.md#что-нужно-заранее).

В VS Code можно нажать **Create .ripside.local.json** в заголовке [панели NAV Sync](editors/vscode/README.md#настройки). Кнопка доступна только при отсутствии файла. Расширение создаст его из встроенного шаблона и откроет в редакторе.

Команды `finsql`, `nav` и сервер LSP ищут личный файл только рядом с выбранным файлом проекта, в том числе при явном `--config` в CLI. Личные значения `lsp` и `navSync` заменяют только указанные поля. Другие секции, включая `rules` и `review`, в личном файле игнорируются. При ошибке в нём LSP продолжает анализ по правилам проекта и отключает операции NAV до исправления.

### Когда нужен `navSync.databaseAlias`

Оставьте `databaseAlias` пустым, если во всех рабочих копиях одинаково записано имя SQL-сервера. ripSide уже различает базы по паре `servername` и `database`.

Например, у вас на одном компьютере открыты две рабочие копии проекта. Обе подключаются к одной базе, но в первой указано короткое имя сервера, а во второй — полное. Чтобы не запускать импорт и компиляцию одновременно, укажите одинаковый псевдоним в обоих личных файлах.

| Рабочая копия | `finsql.servername` | `finsql.database` | `navSync.databaseAlias` |
| --- | --- | --- | --- |
| `main` | `SQL01` | `NAV_DEV` | `nav-dev` |
| `feature` | `sql01.corp.local` | `NAV_DEV` | `nav-dev` |

Пока в `main` идёт импорт, компиляция из `feature` ждёт освобождения общей блокировки в пределах тайм-аута. Псевдоним заменяет имя сервера только при выборе локальной блокировки. Для подключения по-прежнему используется `finsql.servername`. Базы с разными именами получают отдельные блокировки. По умолчанию блокировка действует в пределах профиля пользователя на одном компьютере.

### Приоритет настроек LSP

Для каждого поля `lsp` сервер сначала ищет значение в `.ripside.local.json`, затем учитывает явные параметры клиента, настройки `.ripside.json` и встроенные значения по умолчанию. [Шаблон](.ripside.local.example.json) явно задаёт все пять полей. Например, `"showFormatDiagnostics": false` скроет замечания форматирования, даже если в VS Code они включены. Чтобы снова управлять этим параметром из VS Code, удалите только это поле из личного файла.

## Команды

### Сборка бинарника
```powershell
$env:CGO_ENABLED = "0"
go build -o rs.exe ./cmd/rs
```

### Обновить файл или папку на месте
```powershell
.\rs.exe fix --symbols-dir ./objects "./objects/c50000 - My Object.txt"
.\rs.exe fix --symbols-dir ./objects ./objects/
```

### Посмотреть diff без изменения файла
```powershell
.\rs.exe fix --diff --symbols-dir ./objects "./objects/c50000 - My Object.txt"
```

При `--diff` в stdout выводится патч для `git apply`, а диагностики — в stderr. Для staged-режима патч строится относительно версии из Git-индекса.

### Проверка без изменений (exit code 1 при нарушениях/предупреждениях)
```powershell
.\rs.exe check --symbols-dir ./objects ./objects/
```

### Своя конфигурация правил
```powershell
.\rs.exe fix --symbols-dir ./objects --config .ripside.json "./objects/"
```

### LSP-сервер и интеграция с `finsql.exe` (NAV 2017)
```powershell
.\rs.exe lsp --log ripside-lsp.log
.\rs.exe finsql import "./objects/c50000 - My Object.txt"
.\rs.exe finsql compile "./objects/c50000 - My Object.txt"
.\rs.exe finsql export --filter "Type=Codeunit;ID=50000" --out-dir ./objects/
```

### Профиль проверки и статистика правил

Флаг `--profile` у `check` и `fix` выводит в `stderr` время по проходам и число повторных разборов. Для оценки замечаний в MR сохраните JSON-отчёты последовательных запусков `check --format json` или `gitlab-review --json-out`.

```powershell
.\rs.exe check --profile --symbols-dir ./objects ./objects/
.\rs.exe rule-stats --mr "mr42-1.json,mr42-2.json" --mr "mr57-1.json,mr57-2.json"
```

В каждом `--mr` перечислите файлы одного MR от старого к новому. Команда отдельно учитывает сдвиги строк, переименования и выход файла за пределы diff. По умолчанию результат выводится в Markdown. Для JSON добавьте `--format json`.

### Синхронизация с NAV

В VS Code откройте **Управление версиями → NAV Sync**. Кнопка [Проверить изменения](editors/vscode/README.md#проверка-изменений-в-nav-sync) проверяет изменённые объекты и тех, кто обращается к изменённым процедурам, полям и событиям. Подключение к NAV не требуется. Git определяет исходный список файлов, а для открытых объектов сервер учитывает несохранённые правки.

Из CLI запускайте `nav` в корне Git-репозитория с [настроенным подключением](#настройки-проекта-и-разработчика). Для просмотра ветки, сравнения версий и проверки списка импорта без записи используйте следующие команды.

```powershell
.\rs.exe nav status
.\rs.exe nav list --mode importBranch
.\rs.exe nav diff --key Codeunit:50000 --side both
.\rs.exe nav import --dry-run
```

`--base <ref>` задаёт базовую ветку для одного вызова. `--auto-base` игнорирует `navSync.baseRef` и включает автоматический выбор. Перед выполнением проверьте сервер, базу и ветку в `nav status`.

| Команда | Что меняется при запуске без `--dry-run` |
|---|---|
| `nav import` | Загружает в БД изменённые объекты из рабочей копии. |
| `nav restore` | Загружает в БД версии с вершины базовой ветки. Рабочие файлы сохраняются. |
| `nav export` | Записывает в рабочую копию объекты с признаком `Modified` в БД. С `--by-id` выгружает указанные объекты независимо от этого признака. |
| `nav compile` | Компилирует объекты в БД без импорта файлов. Команда `finsql compile` сначала импортирует файл. |

Для записи укажите один или несколько `--key Тип:ID` либо `--all`. Для `export --by-id` нужны явные ключи. Импорт и восстановление по умолчанию включают компиляцию, её можно пропустить флагом `--no-compile`. Для импорта, восстановления и компиляции таблиц (`Table`) требуется `finsql.synchronizeschemachanges = "yes"` (значение по умолчанию); для остальных типов объектов (`Codeunit`, `Page`, `Report` и др.) допускается `"no"`.

**Перед записью сохраните изменения и проверьте список объектов.** Предпросмотр показывает кандидатов. При запуске список строится заново, возможен частичный успех без автоматического отката. Подробнее о [выборе версий и блокировках](docs/ARCHITECTURE.md#синхронизация-объектов-nav).

## Редакторы (Zed и VS Code) и LSP-сервер

Основной клиент для разработки и тестирования — **VS Code**. **Zed** использует тот же сервер `rs lsp` через stdio. Отличия клиента и проверки к следующей синхронизации собраны в [ZED_SYNC.md](docs/ZED_SYNC.md).

- **Диагностики и пред-компилятор (Tier-1 и Tier-2):** мгновенные синтаксические ошибки (`SYNTAX`) на базе CST без потерь и проверка целостности объявлений (`CAL083`) в Tier-1; быстрый инкрементальный кэш анализа процедур/триггеров и кросс-файловый пред-компилятор (`CAL072`, `CAL080`–`CAL082`, `CAL084`, а также `CAL005`, `CAL024`, `CAL059`–`CAL063`, `CAL069` и др.) на несохранённых буферах в Tier-2.
- **Форматирование:** `textDocument/formatting` и `textDocument/rangeFormatting` (`formatOnSave`, минимальные правки, без удаления закомментированного кода `CAL035`).
- **Исправления и действия C/SIDE:** `quickfix`, `source.fixAll.ripside`, назначение свободных `@ID` / `ElementID`, объявление локальной/глобальной переменной с выводом типа, вынос строки в глобальный `TextConst` (`refactor.extract`), компиляция `Compile in NAV`.
- **Навигация и рефакторинг:** `definition`, `references` (включая кросс-файловые процедуры и поля таблиц), `hover` (тип, длина, значения `Option` с номерами для полей и переменных, `TableRelation`, сигнатуры, `TextConst`), безопасный `prepareRename` / `rename` (лимит 30 символов, коллизии, встроенные функции), `documentSymbol` и `workspace/symbol` (с gob-кэшем).
- **Подсказки и подсветка:** `completion` (переменные, поля `Record`, методы встроенных типов, `Option::`, свойства `FIELDS`/`CONTROLS`, шаблоны 6 типов объектов и стандартных триггеров), `inlayHint` (имена параметров и индексы `Option`), `semanticTokens/full` и `range`.
- **Компиляция в NAV 2017:** `rs finsql import|compile|export`, Code Action `Compile in NAV`, `compileOnSave`, наблюдение за `.ripside/compile/*.json` с публикацией диагностик `source = "finsql"`.

### Подсказки для Record.GET

В VS Code и Zed наведите указатель на `GET`, чтобы увидеть таблицу и поля первичного ключа в порядке объявления, их типы и длину `Code` или `Text`. При вводе `(` и `,` сервер передаёт редактору сигнатуру и номер текущего аргумента. Для `Option` в описании параметра перечислены значения с их номерами.

Например, для `SalesLine.GET(DocType, DocNo, 10000)` из таблицы 37 Sales Line сервер показывает следующую сигнатуру.

```cal
GET("Document Type": Option, "Document No.": Code[20], "Line No.": Integer): Boolean
```

Если в редакторе включены встроенные подсказки (`inlayHint`), рядом с аргументами появятся имена полей. Чтобы скрыть только эти подписи, задайте `"lsp": { "hideGetInlayHints": true }` в `.ripside.local.json`. Наведение и подсказка сигнатуры останутся доступны.

Таблица должна быть открыта или доступна в индексе рабочего пространства. Если сервер не может определить таблицу или состав ключа, он пропускает подсказку.

### Область исправлений при сохранении

По умолчанию (`lsp.fixScope: "diff"`) Fix All и форматирование документа обрабатывают только процедуры и триггеры, добавленные или изменённые после последнего сохранения. До первого сохранения сервер сравнивает буфер с текстом при открытии. Это работает и вне Git. Если сравнение невозможно или текст совпадает, сервер пропускает автоматические правки.

Например, если вы открыли файл с незакоммиченными изменениями в функции A и отредактировали только B, при сохранении сервер обработает только B. После сохранения правка A уже не вызовет повторную обработку B. Для длинных процедур действуют ограничения `diff.maxOldFunctionLines`.

Эти же ограничения действуют при ручном запуске Fix All и форматирования документа. Для разовой правки используйте Quick Fix или форматирование выделения. Чтобы обрабатывать весь файл, укажите `"lsp": { "fixScope": "file" }` в `.ripside.local.json`. В обоих режимах диагностика охватывает весь документ, а удаление глобальных переменных (CAL002) доступно через Quick Fix и CLI и исключено из Fix All.

Если клиент передаёт `workspace/didChangeWatchedFiles`, изменение `.ripside.json` или `.ripside.local.json` обновляет диагностики открытых документов. Изменение `symbolsDir` или `fileNaming` также перестраивает индекс с сохранением несохранённых правок. Если клиент не передаёт события, перезапустите сервер после смены настроек.

Документация по редакторам:
- Расширение **Zed**: [editors/zed/README.md](editors/zed/README.md)
- Расширение **VS Code**: [editors/vscode/README.md](editors/vscode/README.md)
- Настройка `tasks.json` для `finsql`: [docs/EDITOR_TASKS.md](docs/EDITOR_TASKS.md)
- Чек-лист ручной проверки в Zed и VS Code: [docs/EDITOR_MANUAL_CHECKLIST.md](docs/EDITOR_MANUAL_CHECKLIST.md)

## Язык вывода

Терминальные отчёты (`check`/`fix`) и комментарии GitLab локализованы. Язык задаётся параметром `language` в `.ripside.json` (`"rus"` по умолчанию, `"enu"` для английского) или флагом `--language <rus|enu>` для `check`, `fix` и `gitlab-review` (флаг имеет приоритет над конфигом):

```json
{
  "language": "rus"
}
```

```powershell
.\rs.exe check --symbols-dir ./objects --language enu "./objects/"
.\rs.exe fix --symbols-dir ./objects --language rus ./objects/
.\rs.exe gitlab-review --symbols-dir ./objects --language enu --codequality-out gl-code-quality-report.json
```

## Режимы работы

1. **Внутри разработки (до коммита):** staged против `HEAD`
```powershell
.\rs.exe fix --symbols-dir ./objects --staged
.\rs.exe check --symbols-dir ./objects --staged
```

`fix --staged` записывает исправления в рабочие файлы, не обновляя Git-индекс. Если в выбранном файле есть незастейдженные правки, команда останавливается до записи. `fix --staged --diff` показывает исправления для версии из индекса.

2. **Преревью:** полировка локальной ветки относительно базовой ветки (например `origin/main`)
```powershell
.\rs.exe fix --symbols-dir ./objects --git-base origin/main
.\rs.exe fix --symbols-dir ./objects --git-base origin/main --max-old-func-lines 0   # править затронутые старые функции любого размера
.\rs.exe fix --git-base origin/main --only CAL001,CAL032     # исправить только выбранные правила (без массовых правок)
.\rs.exe fix --git-base origin/main --skip CAL005,CAL010     # пропустить указанные правила (если CAL005 пропущен, --symbols-dir не нужен)
```

3. **Приоритетный ref при слияниях:** указанный ref задаёт неизменяемые числовые ID объектов (подробнее см. в [RULES_EXAMPLES.md](RULES_EXAMPLES.md#cal040))
```powershell
.\rs.exe fix --symbols-dir ./objects --git-base origin/master --priority-ref origin/TEST
```

4. **CI/CD (Merge Request):** проверка двух коммитов без изменения файлов (exit code 1 при нарушениях)
```powershell
.\rs.exe check --symbols-dir ./objects --git-base origin/main --git-head HEAD --diff
.\rs.exe check --symbols-dir ./objects --git-base origin/main --git-head HEAD --format json --output review.json
.\rs.exe check --symbols-dir ./objects --git-base origin/main --git-head HEAD --format codequality --output gl-code-quality-report.json
```

Для `check --output` выбирайте отдельный файл отчёта. При совпадении с исходником или конфигурацией команда завершится с кодом 2. Отчёт публикуется при кодах 0 и 1. Ошибка анализа оставляет предыдущий отчёт на месте.

Если `--symbols-dir` находится в том же Git-репозитории, в staged-режиме схемы берутся из индекса, а при `--git-head` — из указанного коммита. Изменения этих файлов только в рабочей копии на результаты такой проверки не влияют.

## Интеграция с GitLab (CE v19.5+)

[Руководство по развёртыванию](GITLAB_DEPLOYMENT.md) содержит шаблоны для Docker и Windows, настройку токена и кодов завершения.

Подкоманда `gitlab-review` запускает проверку MR-diff (или читает готовый отчёт `--report review.json`) и идемпотентно синхронизирует замечания в Merge Request через GitLab REST API v4. Для публикации из файла используйте JSON от `check --git-base <ref> --git-head <ref> --format json`: его SHA должны совпадать с текущим diff MR. Отчёт без SHA можно открыть с `--dry-run`.

- **Важные правила (`placement: "inline"`)** публикуются пакетно через GitLab Draft Notes API (`bulk_publish`, на старых версиях GitLab — по отдельности) как diff-дискуссии на конкретных строках (с учётом лимита `review.maxInlineComments`, по умолчанию `7`, автопереносом строк вне diff / сверх лимита в сводку и скрытым fingerprint для защиты от дублей).
- **Все замечания**, включая inline и подавленные, собраны в одной обновляемой сводке со сворачиваемыми таблицами по файлам. У номера строки 📌 ведёт к обсуждению, ✅ отмечает подавленное замечание. Рядом с кодом правила цветной кружок показывает уровень, а 🔧 — возможность автоисправления. Команда `rs fix` и подсказки `--only` / `--skip` находятся под таблицами. Для `placement: "summary"` отдельный комментарий у строки не создаётся.
- При новых пушах в MR треды на неизменившихся строках не пересоздаются (даже при смене коммита `head_sha`), исправленные автоматически закрываются (`review.resolvedPolicy`), а оставшиеся некритические предупреждения можно подавить без правки старого кода — нажав **Resolve thread** у inline-тредов и у самой сводки (при `--warn-exit-code` джоба станет зелёной, но при появлении нового предупреждения или ошибки `error` сводка автоматически переоткроется).

**Итог ревью по почте через GitLab.** Один раз добавьте `--notify-user "$GITLAB_USER_LOGIN"` к команде `gitlab-review` в CI, как в примере ниже. Бот упомянет инициатора пайплайна в той же сводке, даже если новых замечаний нет. GitLab отправляет письмо с её содержимым с учётом личных настроек уведомлений. Логины команды перечислять не нужно. [Настройка для всей команды, включая PowerShell](GITLAB_DEPLOYMENT.md#review-notifications).

Настройка градации и языка в `.ripside.json`:
```json
{
  "language": "rus",
  "review": {
    "defaultPlacement": "summary",
    "maxInlineComments": 7,
    "resolvedPolicy": "auto-resolve",
    "postSummaryWhenClean": true,
    "failOn": "error"
  },
  "rules": {
    "CAL030": { "enabled": true, "placement": "summary" },
    "CAL053": { "enabled": true, "placement": "inline" },
    "CAL056": { "enabled": true, "placement": "ignore" }
  }
}
```

Пример `.gitlab-ci.yml` (токен `RIPSIDE_GITLAB_TOKEN` — Project/Personal Access Token со scope `api` в *Settings → CI/CD → Variables*):
```yaml
ripside:
  stage: test
  variables:
    GIT_DEPTH: 0
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  script:
    - git fetch origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    - rs gitlab-review
        --notify-user "$GITLAB_USER_LOGIN"
        --symbols-dir ./objects
        --codequality-out gl-code-quality-report.json
  artifacts:
    when: always
    reports:
      codequality: gl-code-quality-report.json
```

Для локальной проверки без изменения MR используйте `--dry-run`.

### Создание Merge Request из ветки (`gitlab-mr`)

Когда изменения в ветке готовы, `rs gitlab-mr` формирует краткое описание по затронутым C/AL-объектам (поля, ключи, процедуры, события, триггеры, контролы, действия, dataset, RDLC и пометки об изменении публичного интерфейса) и создаёт или обновляет Merge Request через GitLab REST API v4.

- **Заголовок MR:** для веток `feature/<JiraTaskNo>` (например `feature/NAV-45678`) команда запрашивает название задачи из Jira Server / Data Center (`GET /rest/api/2/issue/<KEY>?fields=summary` с `Authorization: Bearer $JIRA_TOKEN`) и формирует:
  - `[<navSync.databaseAlias>] <JiraTaskNo> : <JiraTaskName>` — если задан `navSync.databaseAlias` в `.ripside.local.json`;
  - `<JiraTaskNo> : <JiraTaskName>` — если `databaseAlias` не задан.
  - Если ветка не подходит под шаблон или Jira недоступна / `JIRA_TOKEN` не задан, выполняется мягкий fallback на имя ветки с предупреждением.
- **Адреса GitLab и Jira:** задаются в секциях `gitlab` (`baseUrl`, `projectId`, `insecure`) и `jira` (`baseUrl`, `insecure`) в `.ripside.json` и могут переопределяться в `.ripside.local.json` (например, для локального стенда). Если `gitlab.baseUrl` / `gitlab.projectId` не указаны, они автоматически определяются из `git remote origin`. Токены передаются только через `GITLAB_TOKEN` и `JIRA_TOKEN` (или флаги `--token` / `--jira-token`).
- **VS Code:** в заголовке панели **NAV Sync** и в палитре команд доступна команда **ripSide: Create GitLab Merge Request…** с выбором режима (создать сразу, создать как Draft, открыть предпросмотр и редактирование Markdown перед отправкой или обновить существующий MR).
- **Локальный стенд (mock Jira):** см. [tools/jira-mock/README.md](tools/jira-mock/README.md).

```powershell
# Предпросмотр заголовка и описания без обращения к GitLab
.\rs.exe gitlab-mr --dry-run

# Создать MR (целевая ветка берётся из navSync.baseRef или определяется автоматически)
.\rs.exe gitlab-mr --push

# Создать Draft MR или обновить уже открытый MR этой ветки
.\rs.exe gitlab-mr --draft --target master
.\rs.exe gitlab-mr --update
```

### Аудит ветки `TEST` по статусам Jira (`test-audit`)

Команда `rs test-audit` сравнивает `origin/master` и `origin/TEST`, для каждого отличающегося файла находит коммиты **после последнего совпадения `blob` файла с `origin/master`**, запрашивает статусы упомянутых задач в Jira Server / Data Center (REST API v2, `Bearer $JIRA_TOKEN`) и раскладывает файлы по 5 корзинам:

- `behind_master` — файл менялся только в `master` (0 коммитов в `TEST` после границы); безопасен для обновления из `master`;
- `safe_to_reset` — все упомянутые задачи найдены в Jira и неактивны (`Closed`, `Done`, `Cancelled`, `Rejected` и русские аналоги); кандидат на перезапись из `master` или удаление (для новых файлов);
- `in_progress` — все задачи файла активны; не трогать;
- `mixed` — есть и активные, и неактивные задачи; не трогать автоматически;
- `unknown` — есть коммиты без ключа Jira или ключи, не найденные в Jira; требуется ручная проверка.

В секции `jira` файла `.ripside.json` (или `.ripside.local.json`) можно дополнительно задать `issueKeyPattern` (кастомный regex ключа задачи) и `inactiveStatuses` (список статусов, считающихся неактивными).

С флагом `--create-branch <name>` команда дополнительно собирает чистую ветку от `--test` со всеми безопасными изменениями (`behind_master` + `safe_to_reset`, либо `clean`-файлами в режиме `--issue`) через временный `GIT_INDEX_FILE` — **без переключения ветки и без касания рабочей копии**. Перед созданием коммита по умолчанию выполняется проверка обратных C/AL-зависимостей (`CAL080`–`CAL085`, отключается флагом `--no-check-deps`): если сброс/удаление кандидата ломает оставшийся активный объект, кандидат автоматически исключается из ветки и попадает в секцию `blocked_by_dep`. С флагами `--push` и `--create-mr` ветку можно сразу отправить в `origin` и открыть (или обновить с `--update`) Merge Request в `TEST` с Markdown-отчётом в описании.

```powershell
# Общий отчёт по 5 корзинам (text / markdown / json)
.\rs.exe test-audit --master origin/master --test origin/TEST --format markdown objects

# Точечный отчёт по одной задаче (разделение на чистые и пересекающиеся файлы)
.\rs.exe test-audit --master origin/master --test origin/TEST --issue NAV-12345 objects

# Подготовить локальную ветку с безопасными изменениями (с проверкой C/AL-зависимостей)
.\rs.exe test-audit --master origin/master --test origin/TEST --create-branch cleanup/test-2026-12-30 objects

# Подготовить ветку, запушить и создать Draft MR в TEST с Markdown-отчётом в описании
.\rs.exe test-audit --master origin/master --test origin/TEST --create-branch cleanup/test-2026-12-30 --push --create-mr --draft objects
```

Created in [T3 Code](https://t3.codes).
