# PreReviewCAL — C/AL (NAV 2017) для VS Code

**C/AL pre-compiler, linter, formatter & LSP for Dynamics NAV 2017.**

Тонкое расширение: минимальная TextMate-грамматика для C/AL и клиент [`vscode-languageclient`](https://www.npmjs.com/package/vscode-languageclient), который запускает `prereviewcal lsp`. Вся логика пред-компилятора, диагностики, форматирования и навигации живёт в языковом сервере `prereviewcal`; расширение подключает его к редактору.

## Что работает (`v0.3.0`)

- **Язык `cal`** определяется для экспортов NAV по правилам `fileNaming` проекта и заголовку объекта.
- **Подсветка синтаксиса + Semantic Tokens**. TextMate выделяет заголовок `OBJECT`, секции, свойства, триггеры, комментарии, строки, идентификаторы, атрибуты, числа и якоря `@ID`. LSP уточняет подсветку параметров, переменных, `TextConst`, полей таблиц, значений `Option`, процедур, триггеров и встроенных функций для всего документа и выбранного диапазона.
- **Быстрый пред-компилятор и диагностики Tier-1 / Tier-2**: мгновенные синтаксические ошибки (`SYNTAX`) и целостность объявлений (`CAL083`) в Tier-1; кросс-файловый пред-компилятор (`CAL072` — контракты событий, `CAL080` — разрешение идентификаторов/полей/опций и 29 виртуальных таблиц, `CAL081` — сигнатуры вызовов и `VAR`, `CAL082` — проверка типов, `CAL084` — ссылки `KEYS`/`TableRelation`/`CalcFormula`) и остальные правила PreReviewCAL с инкрементальным кэшем (`< 30 мс` на 400 процедурах) на несохранённых буферах, а также публикация ошибок компиляции `finsql` (`source = "finsql"`).
- **Форматирование**: `textDocument/formatting` и `textDocument/rangeFormatting` (`editor.formatOnSave`), не удаляет закомментированный код `CAL035`. Дополнительно `textDocument/onTypeFormatting` (`editor.formatOnType` — включено по умолчанию для `[cal]`): регистр ключевых слов и встроенных функций `CAL033` и идентификаторов `CAL012` на лету, пробелы `CAL032`, `;;` → `;` и отступ строки `CAL030` по `;` и `Enter`, без переноса строк и без удаления кода.
- **Быстрые исправления и действия C/SIDE**: `quickfix`, `source.fixAll.prereviewcal`, назначение свободных `@ID` / `ElementID`, объявление локальной/глобальной переменной с выводом типа, вынос строки в глобальный `TextConst` (`refactor.extract`), `Compile in NAV` на строке заголовка `OBJECT`.
- **Навигация, подсказки и рефакторинг**: `definition`, `references`, `hover`, безопасный `prepareRename`/`rename` (лимит 30 символов, коллизии, встроенные функции), `completion` (переменные, поля, методы встроенных типов, `Option::`, свойства `FIELDS`/`CONTROLS`, шаблоны объектов и триггеров), `inlayHint` (имена параметров и индексы `Option`), `documentSymbol` и `workspace/symbol`.
- [Подсказки для `Record.GET`](../../README.md#подсказки-для-recordget) показывают первичный ключ при наведении, активный аргумент при вводе и имена полей рядом с аргументами.
- **Управление сервером**: перезапуск командой **PreReviewCAL: Restart Language Server** и автоматически при изменении настроек `prereviewcal.*`.

### Подсветка C/AL

Как в Microsoft AL, `VAR`, `LOCAL PROCEDURE` и `IN` относятся к `keyword.control`, а `AND`, `OR` и `NOT` — к `keyword.operators`. Имена триггеров, например `OnValidate`, получают скоуп `entity.name.function.trigger.cal`. LSP помечает их как объявления функций.

В темах с `Dark` в названии, включая Dark 2026, расширение применяет палитру Dark+ только к коду C/AL. Фон редактора и цвета других языков остаются прежними. Комментарии зелёные (`#6A9955`), строки рыжие (`#CE9178`), имена переменных голубые (`#9CDCFE`). При включённой семантической подсветке LSP выделяет имена глобальных `TextConst` более насыщенным голубым (`#4FC1FF`).

В `Customer@1000 : Record 18` автоматически созданный якорь `@1000` выделен приглушённым серым (`#707880`). В Default High Contrast он сохраняет цвет `#FF91B8`, в темах с `Light` в названии — `#A52660`, в остальных — `#BF5787`. Якоря подсвечиваются и без LSP.

Собственный массив `textMateRules` может заменить правила расширения. Чтобы изменить только цвет якорей в Dark 2026, задайте отдельное правило для этой темы в `settings.json`.

```json
{
  "editor.tokenColorCustomizations": {
    "[Dark 2026]": {
      "textMateRules": [
        { "scope": "constant.other.anchor.cal", "settings": { "foreground": "#858585" } }
      ]
    }
  }
}
```

### Ограничения TextMate-грамматики

Базовая грамматика намеренно минимальна:

- Скобки секций и записей полей, ключей и контролов распознаются по структуре экспорта. Внутри блоков `BEGIN … END` и `CASE … END` фигурные скобки выделяют комментарии.
- Содержимое `RDLDATA` и `WORDLAYOUT` не подсвечивается.
- Грамматика выделяет объявления процедур, типы и вызовы со скобками. Для вызова без скобок (`OnBeforeCompanyOpen;`) и точной классификации идентификаторов нужны `semanticTokens` сервера.

## Требования

- VS Code 1.85 или новее.
- Бинарник `prereviewcal` (`prereviewcal.exe` в Windows): в `PATH` или по пути из `prereviewcal.serverPath`. Проверка в терминале: `prereviewcal lsp --help` должен вывести справку.
- Для сборки из исходников: Node.js 18+ и npm.

## Установка

Из готового `.vsix`:

```powershell
code --install-extension prereviewcal-vscode-0.3.0.vsix
```

Или в VS Code: вкладка Extensions → меню `...` → **Install from VSIX...**.

## Сборка

Из каталога `editors/vscode`:

```powershell
npm ci
npm test             # компиляция TypeScript и тесты расширения
npm run package -- --out prereviewcal-vscode-0.3.0.vsix
```

- `npm run package` проверяет типы и собирает клиент вместе с `vscode-languageclient` в один файл через esbuild. Модуль `vscode` предоставляет редактор. В VSIX входят тексты лицензий зависимостей (`out/ThirdPartyNotices.txt`), грамматика и настройки языка. Папка `node_modules` для запуска расширения не нужна.
- Расширение распространяется по [GNU AGPL v3](LICENSE) (`AGPL-3.0-only`). [Исходный код](https://github.com/spesotskiy/preReviewCAL/tree/master/editors/vscode) доступен в репозитории проекта.
- Артефакты `out/`, `node_modules/` и `*.vsix` не попадают в git (см. `.gitignore`).

## Структура

```
editors/vscode/
  package.json                  манифест: язык, грамматика, настройки, команда, скрипты
  tsconfig.json
  language-configuration.json   комментарии, скобки, автозакрытие
  syntaxes/cal.tmLanguage.json  TextMate-грамматика (source.cal)
  src/extension.ts              запуск prereviewcal lsp через vscode-languageclient
  package-lock.json             версии зависимостей для воспроизводимой сборки
```

## Проверка изменений в NAV Sync

После слияния или `cherry-pick` откройте **Управление версиями → NAV Sync**. Проверьте базовую ветку в заголовке панели и нажмите **Проверить изменения** (значок списка с галочками). Команда также доступна в палитре команд. Если найдены замечания, откроется панель **Проблемы** (`Ctrl+Shift+M`). Щёлкните сообщение, чтобы перейти к строке.

Сервер заново получает из Git изменения от общего предка текущей и выбранной базовой веток. В проверку входят сохранённые локальные изменения и новые файлы объектов, кроме игнорируемых Git. Удалённые файлы пропускаются. Для каждого попавшего в выборку объекта сервер проверяет весь файл по правилам проекта. Если файл открыт, используется текст из редактора, включая несохранённые правки. Сохраните новый файл хотя бы один раз, чтобы Git его увидел.

В рабочей области с несколькими папками проверяется корень панели NAV Sync (при запуске первая локальная папка). Переключение вкладок его не меняет. После смены базы или следующего слияния запустите проверку снова, чтобы обновить список. Для проверки не нужны VS Code Tasks или подключение к NAV. Команда не изменяет файлы и не запускает импорт или компиляцию.

## Настройки

В `.prereviewcal.json` храните правила команды. Личные настройки редактора задавайте в секции `lsp` файла `.prereviewcal.local.json` рядом с ним. Добавьте этот файл в `.gitignore` проекта. VS Code сообщает серверу о создании, изменении и удалении обоих файлов.

Путь к серверу PreReviewCAL и путь к журналу удобнее задавать в пользовательских настройках VS Code. Параметры подключения к NAV и путь к `finsql.exe` перенесите в [личный файл](../../README.md#настройки-проекта-и-разработчика).

При первом открытии репозитория без `.prereviewcal.local.json` анализ и форматирование работают по настройкам проекта. Статус NAV скрыт, в панели NAV Sync отображается `NAV database is not configured`.

Для подключения откройте **Управление версиями → NAV Sync** и нажмите **Create .prereviewcal.local.json** (значок нового файла в заголовке). Расширение создаст файл рядом с `.prereviewcal.json` из встроенного [шаблона](../../.prereviewcal.local.example.json) и откроет его в редакторе. Укажите сервер, базу и путь к `finsql.exe`, затем сохраните файл. Панель обновится автоматически.

Кнопка видна только при отсутствии личного файла. Даже пустой или повреждённый файл расширение не перезаписывает. После удаления файла кнопка появится снова.

Оставьте `navSync.databaseAlias` пустым, если подключаетесь к серверу всегда под одним именем. См. [пример для двух рабочих копий](../../README.md#когда-нужен-navsyncdatabasealias).

### Личные настройки LSP

**Поля личного файла имеют наивысший приоритет**, даже если их значения совпадают со встроенными. Если поле отсутствует, сервер использует явно заданную настройку расширения, затем настройку проекта и, наконец, встроенное значение.

| Поле `lsp` | В шаблоне | Действие |
| --- | --- | --- |
| `showFormatDiagnostics` | `false` | Скрывает замечания форматирования CAL030–CAL034 |
| `hideGetInlayHints` | `false` | Разрешает подписи полей ключа в вызовах `GET` |
| `fixScope` | `"diff"` | Ограничивает Fix All и форматирование изменёнными процедурами и триггерами. Значение `"file"` охватывает весь файл |
| `formatOnType` | `true` | Разрешает форматирование при вводе, если оно включено в редакторе |
| `formatGroupThreshold` | `5` | Группирует исправимые замечания одного правила форматирования начиная с пяти на файл. Значение `0` отключает группировку |

### Настройки расширения

| Настройка | По умолчанию | Описание |
| --- | --- | --- |
| `prereviewcal.serverPath` | `""` | Путь к `prereviewcal` или `prereviewcal.exe`. Пусто: `prereviewcal` из `PATH`. Область `machine`: задаётся в пользовательских настройках, рабочая папка переопределить её не может. |
| `prereviewcal.logPath` | `""` | Путь к журналу сервера. Для пути из пользовательских настроек расширение создаёт недостающие каталоги. Для пути из настроек проекта каталог должен существовать. При ошибке проверки пути расширение предупреждает и запускает сервер без `--log`. Пустое значение отключает запись в файл. |
| `prereviewcal.showFormatDiagnostics` | `false` | Видимость диагностик форматирования, если в личном файле отсутствует `lsp.showFormatDiagnostics`. |
| `prereviewcal.formatGroupThreshold` | `5` | Порог группировки в окне **Проблемы**, если в личном файле отсутствует `lsp.formatGroupThreshold`. В группе доступны список мест и два Quick Fix для изменённых процедур и для всего файла. |

Пример `settings.json` (Ctrl+Shift+P → **Preferences: Open User Settings (JSON)**):

```json
{
  "prereviewcal.serverPath": "C:\\Tools\\prereviewcal\\prereviewcal.exe",
  "prereviewcal.logPath": "C:\\Temp\\prereviewcal-lsp.log",
  "prereviewcal.showFormatDiagnostics": true,
  "[cal]": {
    "editor.defaultFormatter": "spesotskiy.prereviewcal",
    "editor.formatOnSave": true,
    "editor.codeActionsOnSave": {
      "source.fixAll.prereviewcal": "explicit"
    }
  }
}
```

- `editor.formatOnSave` и `source.fixAll.prereviewcal` работают с сервером `prereviewcal` `v0.2.0+`.
- On-type форматирование (`textDocument/onTypeFormatting`) включено по умолчанию для `[cal]` (`editor.formatOnType: true`). При необходимости отключить его можно в VS Code через `"[cal]": { "editor.formatOnType": false }` или в `.prereviewcal.local.json` через `"lsp": { "formatOnType": false }`.
- За перенос операторов после `THEN` и `ELSE` отвечает форматирование (CAL031). Настройка `prereviewcal.showFormatDiagnostics` управляет только видимостью сообщений. При первом ручном сохранении после запуска расширение дополнительно запрашивает форматирование, если включён `editor.formatOnSave` в режиме `file` и не выбран другой форматтер.
- По умолчанию [Fix All и форматирование документа](../../README.md#область-исправлений-при-сохранении) затрагивают только процедуры и триггеры, изменённые с открытия или последнего сохранения.
- Для включения `inlayHint` и `semanticTokens` в VS Code обычно достаточно настроек по умолчанию (`editor.semanticHighlighting.enabled: true`, `editor.inlayHints.enabled: "on"`).
- Настройки задаются в блоке `[cal]`, чтобы не затрагивать другие языки.
- Чтобы перезапустить сервер вручную: Ctrl+Shift+P → **PreReviewCAL: Restart Language Server**. Изменение любой настройки `prereviewcal.*` перезапускает сервер автоматически.

### Ошибка `spawn prereviewcal ENOENT` в Windows

VSIX содержит клиент. Для запуска сервера нужен отдельный файл `prereviewcal.exe`.
Если путь к нему добавили после запуска VS Code, терминал и расширение могут видеть разный `PATH`.
При пустом `prereviewcal.serverPath` расширение сначала проверяет `PATH` процесса VS Code.
Если файл не найден, оно через Windows PowerShell читает сохранённые системный и пользовательский `PATH`.
Повторить поиск можно командой **PreReviewCAL: Restart Language Server**.

Если поиск не помог или PowerShell заблокирован, выполните в PowerShell
`(Get-Command prereviewcal.exe -CommandType Application).Source`.
Укажите полученный полный путь в пользовательской настройке `prereviewcal.serverPath`.
В окне Remote SSH, WSL или контейнера сервер должен быть доступен там, где запущено расширение.

### Распознавание экспортов NAV

При открытии локального файла в режиме Plain Text расширение ищет `.prereviewcal.json` сначала от корня рабочей папки вверх, затем от папки документа вверх. Если конфигурации нет или JSON повреждён, используются стандартные правила именования NAV.

1. Расширение файла должно совпасть с последним расширением в `fileNaming.template` без учёта регистра. По умолчанию шаблон `{prefix}{id} - {name}.txt` задаёт `.txt`.
2. При совпадении имени с шаблоном и префиксом из `typePrefixes` выбирается C/AL. Так можно создать пустой `c50000 - New Codeunit.txt` и сразу вызвать автодополнение.
3. Для остальных имён с тем же расширением проверяется первая строка `OBJECT <Type> <id> <name>`. Например, `copy.txt` с заголовком `OBJECT Table 18 Customer` получит режим C/AL, а обычный `notes.txt` останется в Plain Text.

Пример настройки в `.prereviewcal.json` для файлов вида `CU_1_ApplicationManagement.navobj`:

```json
{
  "fileNaming": {
    "template": "{prefix}_{id}_{name}.navobj",
    "typePrefixes": { "Codeunit": "CU" }
  }
}
```

Изменения применяются при следующем открытии файла. Выбранный вручную язык и явная ассоциация с `plaintext` сохраняются. Идентификатор языка PreReviewCAL для ручного выбора — `cal`.

Для индексации закрытых файлов с нестандартным расширением используйте сервер 0.2.2. В нём поиск схем, анализ Git и индекс LSP читают расширение из того же `fileNaming.template`.

## Задачи (`tasks.json`)

Пример `.vscode/tasks.json` в корне проекта. Задача компилирует текущий объект через `finsql.exe` с подключением из `.prereviewcal.local.json`.

```json
{
  "version": "2.0.0",
  "tasks": [
    {
      "label": "PreReviewCAL: compile current object",
      "type": "process",
      "command": "prereviewcal",
      "args": ["finsql", "compile", "${file}"],
      "options": {
        "cwd": "${workspaceFolder}"
      },
      "presentation": {
        "reveal": "always",
        "panel": "shared"
      },
      "problemMatcher": []
    }
  ]
}
```

- Запуск: Ctrl+Shift+P → **Tasks: Run Task** → нужная задача. Если `prereviewcal` нет в `PATH`, укажите полный путь в `command`.
- Поле `problemMatcher` оставлено пустым намеренно: результаты пишутся в `.prereviewcal/compile/<Type><ID>.json`, за которыми следит LSP-сервер и публикует их во вкладке **Problems** с источником `finsql`. Подробнее — в [docs/EDITOR_TASKS.md](../../docs/EDITOR_TASKS.md).

## Ручная проверка

Подробный пошаговый чек-лист ручной проверки всех возможностей расширения в VS Code и Zed вынесен в [docs/EDITOR_MANUAL_CHECKLIST.md](../../docs/EDITOR_MANUAL_CHECKLIST.md).

## Известные ограничения

- Базовая TextMate-грамматика минимальна (см. выше); точную семантическую подсветку дают `semanticTokens`.
- Сборка `.vsix` автоматически выполняется в CI (`.github/workflows/go.yml`) и прикладывается к GitHub Release вместе с бинарниками.
- Полный GUI-прогон в VS Code на Windows выполняется по чек-листу [docs/EDITOR_MANUAL_CHECKLIST.md](../../docs/EDITOR_MANUAL_CHECKLIST.md).
