# C/AL (NAV 2017) для Zed

Расширение распространяется по [GNU AGPL v3](https://github.com/spesotskiy/preReviewCAL/blob/master/LICENSE) (`AGPL-3.0-only`). Текст лицензии включён в архив расширения.

Языковое расширение C/AL для [Zed](https://zed.dev) на базе грамматики [`editors/tree-sitter-cal`](../tree-sitter-cal) (E5.1) и языковой сервер `prereviewcal lsp` (E6.2).

Этапы: **E6.1** — подсветка, структура и редакторские функции без сервера; **E6.2** — подключение языкового сервера `prereviewcal lsp` (диагностики и заготовки под форматирование, быстрые исправления и document symbols).

## Что работает

### Язык (E6.1)

- **Определение языка по проекту**. Для настройки выполните `prereviewcal zed --write` в корне проекта NAV. [Как обновить ассоциации](#ассоциации-файлов-проекта).
- **Подсветка синтаксиса**: комментарии, строки, ключевые слова, типы, вызовы, встроенные функции и методы, свойства, переменные и параметры.
- **Outline**: объект, секции (`PROPERTIES`, `FIELDS`, `CONTROLS` и т.д.), триггеры, процедуры.
- **Сворачивание** (folds): объект, секции, процедуры, триггеры, блоки `BEGIN/END`, `CASE`, `REPEAT`.
- **Автоотступы** (indents): секции, `VAR`, `BEGIN ... END`, `CASE ... END`, `REPEAT ... UNTIL`.
- **Парные скобки и блоки** (brackets): `{}`, `[]`, `()`, `BEGIN/END`, `CASE/END`, `REPEAT/UNTIL`; автозакрытие `{}`, `[]`, `()`, `''`, `""`.
- **Text objects**: процедуры и триггеры (функции), объект (класс), комментарии.
- **Вложенный XML**: содержимое `RDLDATA` и `WORDLAYOUT` подсвечивается как XML (injections).

### Языковой сервер (`v0.2.2`)

- Zed запускает `prereviewcal lsp` для языка C/AL (`[language_servers.prereviewcal]` в `extension.toml`). Сервер работает через stdio (UTF-8 / UTF-16).
- **Диагностики (Tier-1 и Tier-2):** мгновенные синтаксические ошибки (`SYNTAX`), правила PreReviewCAL с инкрементальным кэшем (`< 30 мс` на 400 процедурах), кросс-файловые проверки на несохранённых буферах, а также публикация ошибок компиляции `finsql` из `.prereviewcal/compile/*.json` (`source = "finsql"`). Включение диагностик форматирования (`CAL030`–`CAL034`): `initialization_options.showFormatDiagnostics` (по умолчанию выключено).
- **Форматирование:** `textDocument/formatting` и `textDocument/rangeFormatting` (`format_on_save`), без удаления `CAL035`.
- **Быстрые исправления и действия C/SIDE:** `quickfix`, `source.fixAll.prereviewcal`, назначение свободных `@ID` / `ElementID`, объявление локальной/глобальной переменной, вынос строки в глобальный `TextConst` (`refactor.extract`), `Compile in NAV` на заголовке `OBJECT`.
- **Навигация, подсказки, рефакторинг и подсветка:** `documentSymbol` / `workspace/symbol`, `definition` / `references`, `hover`, `prepareRename` / `rename`, `completion` (включая шаблоны объектов и триггеров), `inlayHint` (имена параметров и индексы `Option`), `semanticTokens/full` и `range`.
- [Подсказки для `Record.GET`](../../README.md#подсказки-для-recordget) показывают первичный ключ при наведении, активный аргумент при вводе и имена полей рядом с аргументами.

## Структура

```
editors/zed/
  extension.toml                 манифест; грамматика cal (rev зафиксирован); сервер prereviewcal
  Cargo.toml                     пакет Rust-расширения (zed_extension_api 0.3)
  src/lib.rs                     запуск prereviewcal lsp: поиск и загрузка бинарника
  languages/cal/config.toml      имя языка, комментарии, скобки
  languages/cal/*.scm            highlights, outline, brackets, indents, folds, textobjects, injections
  scripts/install-dev.ps1        dev-копия для локальной установки (Windows PowerShell 5.1 / PowerShell 7+)
  scripts/validate-queries.mjs   проверка конфигов и всех запросов против грамматики
```

## Требования

- Zed с поддержкой dev extensions.
- **Rust** (через [rustup](https://rustup.rs)): Zed собирает Rust-часть расширения в WASM при установке. Без Rust установка с LSP не пройдёт; для установки только подсветки используйте `install-dev.ps1 -GrammarOnly`.
- Сервер `prereviewcal`: из GitHub Releases, из `PATH` или собранный локально (см. «Откуда берётся `prereviewcal`»).
- Windows 10/11, Windows PowerShell 5.1 или PowerShell 7+.
- Git в `PATH`.
- Для `validate-queries.mjs`: Node.js 18+ и однократный `npm ci` в `editors/tree-sitter-cal` (ставит tree-sitter CLI 0.25.10 в `node_modules`, каталог игнорируется git).

## Откуда берётся `prereviewcal`

Расширение ищет бинарник в таком порядке:

1. **`lsp.prereviewcal.binary.path`** из настроек Zed. Используется как есть, без проверок. Ошибки запуска видны в `zed: open log`.
2. **`prereviewcal` в `PATH`** (через окружение воркспейса).
3. **`lsp.prereviewcal.settings.download_url`**: прямой URL на бинарник во внутреннем контуре. Заголовки авторизации не передаются: WASM-песочница Zed не отправляет `PRIVATE-TOKEN` и подобные заголовки, поэтому приватный GitLab/GitHub без открытого зеркала не подойдёт. Файл сохраняется в `prereviewcal-custom/` и скачивается один раз за сессию Zed.
4. **Последний релиз `spesotskiy/preReviewCAL` на GitHub** (`latest_github_release`, без pre-release). Ассеты, которые публикует `.github/workflows/go.yml` без архивации:
   - Windows x86-64: `prereviewcal.exe`;
   - Linux x86-64: `prereviewcal-linux-amd64`.

   Файл сохраняется в `prereviewcal-<версия>/`. Новый релиз подхватывается при следующем запуске Zed. Старые папки версий не удаляются. Для других ОС и архитектур расширение сообщит, что готовой сборки нет: соберите `go build ./cmd/prereviewcal` и укажите `binary.path`.

У `binary` есть ещё два поля, которые применяются к бинарнику из любого источника выше:

- `arguments`: по умолчанию `["lsp"]`. Если задаёте свой список, добавьте `"lsp"` первым элементом.
- `env`: дополнительные переменные окружения поверх окружения воркспейса.

## Настройки Zed (`settings.json`)

Полный пример для `settings.json` (пользовательские настройки или `.zed/settings.json` в проекте). Замените путь к `prereviewcal.exe` на свой:

```json
{
  "lsp": {
    "prereviewcal": {
      "binary": {
        "path": "C:\\Tools\\prereviewcal\\prereviewcal.exe"
      },
      "initialization_options": {
        "showFormatDiagnostics": false
      }
    }
  },
  "languages": {
    "C/AL": {
      "format_on_save": "on",
      "semantic_tokens": "combined",
      "inlay_hints": {
        "enabled": true
      },
      "code_actions_on_format": {
        "source.fixAll.prereviewcal": true
      }
    }
  }
}
```

- `format_on_save`, `code_actions_on_format`, `semantic_tokens: "combined"` и `inlay_hints` работают с сервером `prereviewcal` `v0.2.0+`.
- По умолчанию [Fix All и форматирование документа](../../README.md#область-исправлений-при-сохранении) затрагивают только процедуры и триггеры, изменённые с открытия или последнего сохранения.
- `showFormatDiagnostics: true` показывает диагностики форматирования (`CAL030`–`CAL034`).

Если путь к бинарнику не задан, расширение возьмёт `prereviewcal` из `PATH` или скачает релиз. Внутренний контур без GitHub:

```json
{
  "lsp": {
    "prereviewcal": {
      "settings": {
        "download_url": "https://intranet.example.local/tools/prereviewcal.exe"
      }
    }
  }
}
```

Для отладки сервера добавьте лог-файл. Тогда `arguments` задаются полностью:

```json
"binary": {
  "path": "C:\\Tools\\prereviewcal\\prereviewcal.exe",
  "arguments": ["lsp", "--log", "C:\\Temp\\prereviewcal-lsp.log"]
}
```

## Задачи (`tasks.json`)

Пример `.zed/tasks.json` в корне проекта (или через `zed: open tasks` для пользовательских задач). Компилирует текущий объект через `finsql.exe`, который задан в `.prereviewcal.json`:

```json
[
  {
    "label": "PreReviewCAL: compile current object",
    "command": "prereviewcal",
    "args": ["finsql", "compile", "$ZED_FILE"],
    "cwd": "$ZED_WORKTREE_ROOT",
    "use_new_terminal": false,
    "allow_concurrent_runs": false,
    "reveal": "always",
    "hide": "never"
  }
]
```

- Запуск: палитра команд → `task: spawn` → нужная задача. Если `prereviewcal` нет в `PATH`, укажите полный путь в `command`.
- Результаты компиляции записываются в `.prereviewcal/compile/<Type><ID>.json`, за которыми следит LSP-сервер и автоматически публикует ошибки с источником `finsql` прямо в редакторе. Также доступен Code Action **Compile in NAV** на строке `OBJECT`. Подробнее — в [docs/EDITOR_TASKS.md](../../docs/EDITOR_TASKS.md).

## Установка как dev extension на Windows

### Вариант 1: скрипт (рекомендуется)

Нужен, потому что в `extension.toml` грамматика привязана к коммиту `rev`, а свежие изменения грамматики ещё не запушены. Скрипт не меняет tracked-файлы: он копирует `extension.toml`, `languages/`, `Cargo.toml` и `src/` во временную папку и подставляет `repository = "file:///<этот репозиторий>"` и `rev = <HEAD>`.

1. Из корня репозитория:

   ```powershell
   powershell -ExecutionPolicy Bypass -File editors\zed\scripts\install-dev.ps1
   ```

   По умолчанию папка создаётся в `%TEMP%\prereviewcal-zed-dev`. Другой путь: `-OutDir C:\zed\cal-dev`. Существующая папка заменяется только если в ней есть маркер `.prereviewcal-zed-dev` от этого скрипта.

   Если Rust не установлен, добавьте `-GrammarOnly`: скрипт скопирует только подсветку и структуру, без `Cargo.toml`, `src/` и секции `[language_servers.prereviewcal]`. Языкового сервера в этом режиме не будет.

2. В Zed откройте палитру команд (`ctrl-shift-p`) и выполните `zed: install dev extension`. Выберите папку, которую вывел скрипт. Zed соберёт Rust-часть сам.

Грамматика собирается из **закоммиченного** `HEAD`. После правок в `editors/tree-sitter-cal` сначала сделайте коммит, затем снова запустите скрипт и переустановите dev extension. Скрипт предупреждает, если в `editors/tree-sitter-cal` есть незакоммиченные изменения.

### Вариант 2: напрямую

1. `zed: install dev extension` → выберите папку `editors/zed` этого репозитория. Zed соберёт Rust-часть из `src/` и `Cargo.toml`.
2. Zed возьмёт грамматику из `[grammars.cal]`: `repository = https://github.com/spesotskiy/preReviewCAL`, ревизия указана в поле `rev`. Если этого коммита ещё нет на GitHub, используйте вариант 1.

## Сборка Rust-части вручную

Проверка компиляции до установки в Zed:

```powershell
rustup target add wasm32-wasip1
cd editors\zed
cargo check
cargo build --release --target wasm32-wasip1
```

`cargo check` проверяет код на хост-платформе, `cargo build --target wasm32-wasip1` собирает WASM-модуль в `target\wasm32-wasip1\release\zed_cal.wasm`. Каталог `target/` игнорируется git (`editors/zed/.gitignore`).

## Ассоциации файлов проекта

Zed выбирает язык до запуска сервера. Из корня проекта NAV с `.prereviewcal.json` выполните команды с сервером версии 0.2.2.

```powershell
prereviewcal zed          # посмотреть правила
prereviewcal zed --write  # сохранить в .zed/settings.json
```

Команда заменяет только значение `file_types["C/AL"]`. Другие параметры сохраняются, форматирование JSON может измениться. Для настроек с комментариями или завершающими запятыми используйте вывод первой команды и перенесите правила вручную. Если файл не удалось разобрать, запись отменяется.

- При стандартном шаблоне `{prefix}{id} - {name}.txt` пустой `c50000 - New Codeunit.txt` получит язык C/AL. Обычный `notes.txt` останется текстом.
- При шаблоне `{prefix}_{id}_{name}.navobj` и префиксе Table `TAB` подойдёт `TAB_18_Customer.NAVOBJ`. Учитываются имена с числовым ID от 1 до 10 цифр.
- Для остальных имён с тем же расширением команда проверяет первую строку. Например, для существующего `copy.navobj` с заголовком `OBJECT Table 18 Customer` добавляется отдельная привязка.

Повторите команду с `--write` после изменения `fileNaming.template` или `typePrefixes`, а также при добавлении, удалении или переименовании объектов с нестандартными именами. Переоткройте файлы в Zed. Для одного файла язык можно выбрать вручную в нижней панели через `Select Language`.

## Диагностика

- `zed: open log` (палитра команд): ошибки загрузки расширения, сборки Rust-части, клонирования и сборки грамматики, компиляции запросов, запуска сервера и загрузки бинарника.
- Лог самого сервера: добавьте `--log <путь>` в `binary.arguments` (см. пример выше).
- Проверка сервера вне Zed: `prereviewcal lsp --help` в терминале должен вывести справку.
- Если языка нет в списке: проверьте в панели расширений, что `C/AL (NAV 2017)` установлен как dev extension и указывает на нужную папку.
- Подсветки RDLDATA нет: в Zed должен быть доступен язык `xml` (встроенный или из галереи расширений).

## Проверка без GUI

```powershell
node editors/zed/scripts/validate-queries.mjs
```

Скрипт проверяет:

- `extension.toml`, версию `0.2.2`, привязку грамматики к коммиту и наличие парсера.
- Отсутствие глобальных привязок в `config.toml` и работу `prereviewcal zed` для девяти типов объектов, нестандартного расширения, реальных заголовков и посторонних файлов. Для запуска нужны Go и Node.js с `path.matchesGlob`.
- Все 7 `.scm` компилируются через `tree-sitter query` и дают ожидаемые захваты на реальных объектах из `testdata/` и на синтетическом отчёте с `RDLDATA` (и без него).

Проверка Rust-части (`cargo check`, сборка под `wasm32-wasip1`) в скрипт не входит: она требует Rust-тулчейна, см. «Сборка Rust-части вручную».

## Известные ограничения

- **Ручная проверка в GUI Zed на Windows** выполняется по чек-листу [docs/EDITOR_MANUAL_CHECKLIST.md](../../docs/EDITOR_MANUAL_CHECKLIST.md).
- Сборка Rust-части (`cargo check` и `cargo build --release --target wasm32-wasip1`) и архива `prereviewcal-zed-<версия>.zip` выполняется в CI (`.github/workflows/go.yml`).
- Загрузка из `download_url` не передаёт заголовки авторизации (ограничение WASM-песочницы Zed).
- Старые `prereviewcal-<версия>/` не очищаются автоматически.
- Автоотступы не охватывают `IF ... THEN` без `BEGIN` (однострочное тело без отступа).
- Outline для строк `FIELDS`/`KEYS`/`CONTROLS` берёт первое значение строки, а не имя элемента; для полей это обычно номер поля.
- `not_in` в `brackets` работает по областям (`string`, `comment`), которые задаются в `overrides.scm`. Этот файл пока не добавлен, поэтому автозакрытие кавычек внутри строк и комментариев не отключается.
