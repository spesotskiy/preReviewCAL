# C/AL (NAV 2017) для VS Code

Тонкое расширение: минимальная TextMate-грамматика для C/AL и клиент [`vscode-languageclient`](https://www.npmjs.com/package/vscode-languageclient), который запускает `prereviewcal lsp` (этап E7.1). Вся семантика — в языковом сервере; расширение только подключает его к редактору.

## Что работает (`v0.2.0`)

- **Язык `cal`**: файлы с расширением `.cal` и файлы, у которых первая строка `OBJECT <Type> <id> ...` (Table, Form, Report, Dataport, Codeunit, XMLport, MenuSuite, Page, Query). Файлы `.txt` автоматически не назначаются (см. «Файлы `.txt`»).
- **Подсветка синтаксиса + Semantic Tokens**: базовая TextMate-грамматика (заголовок `OBJECT`, секции, комментарии `//` и `{ ... }`, строки, идентификаторы, атрибуты, числа, `@ID`) дополняется семантической подсветкой от LSP (`textDocument/semanticTokens/full` и `range`: параметры, локальные/глобальные переменные, `TextConst`, поля таблиц, значения `Option`, процедуры и встроенные функции).
- **Диагностики Tier-1 и Tier-2**: мгновенные синтаксические ошибки (`SYNTAX`), правила PreReviewCAL с инкрементальным кэшем (`< 30 мс` на 400 процедурах), кросс-файловые проверки на несохранённых буферах и публикация ошибок компиляции `finsql` (`source = "finsql"`).
- **Форматирование**: `textDocument/formatting` и `textDocument/rangeFormatting` (`editor.formatOnSave`), не удаляет закомментированный код `CAL035`.
- **Быстрые исправления и действия C/SIDE**: `quickfix`, `source.fixAll.prereviewcal`, назначение свободных `@ID` / `ElementID`, объявление локальной/глобальной переменной с выводом типа, вынос строки в глобальный `TextConst` (`refactor.extract`), `Compile in NAV` на строке заголовка `OBJECT`.
- **Навигация, подсказки и рефакторинг**: `definition`, `references`, `hover`, безопасный `prepareRename`/`rename` (лимит 30 символов, коллизии, встроенные функции), `completion` (переменные, поля, методы встроенных типов, `Option::`, свойства `FIELDS`/`CONTROLS`, шаблоны объектов и триггеров), `inlayHint` (имена параметров и индексы `Option`), `documentSymbol` и `workspace/symbol`.
- **Управление сервером**: перезапуск командой **PreReviewCAL: Restart Language Server** и автоматически при изменении настроек `prereviewcal.*`.

### Ограничения TextMate-грамматики

Базовая грамматика намеренно минимальна:

- Структурные `{` и `}` на отдельной строке (блоки секций) подсвечиваются как пунктуация; многострочные определения полей, ключей и контролов (`{ 1 ; ;No. ... }`) в TextMate окрашиваются как комментарий.
- Содержимое `RDLDATA` и `WORDLAYOUT` не подсвечивается.
- Точную подсветку переменных, параметров, полей, процедур и встроенных функций обеспечивает сервер через `semanticTokens`.

## Требования

- VS Code 1.85 или новее.
- Бинарник `prereviewcal` (`prereviewcal.exe` в Windows): в `PATH` или по пути из `prereviewcal.serverPath`. Проверка в терминале: `prereviewcal lsp --help` должен вывести справку.
- Для сборки из исходников: Node.js 18+ и npm.

## Установка

Из готового `.vsix`:

```powershell
code --install-extension prereviewcal-0.2.0.vsix
```

Или в VS Code: вкладка Extensions → меню `...` → **Install from VSIX...**.

## Сборка

Из каталога `editors/vscode`:

```powershell
npm install          # зависимости (создаст node_modules/ и package-lock.json, если его нет)
npm run compile      # tsc -p ./ -> out/extension.js
npm run watch        # пересборка при изменениях (по желанию)
npm run package      # vsce package -> prereviewcal-0.2.0.vsix
```

- `npm run package` включает в `.vsix` runtime-зависимость `vscode-languageclient`, поэтому используется `vsce package` без `--no-dependencies`.
- `vsce` выводит предупреждение `LICENSE ... not found`. Это не ошибка: лицензия для расширения пока не задана.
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

## Настройки

| Настройка | По умолчанию | Описание |
| --- | --- | --- |
| `prereviewcal.serverPath` | `""` | Путь к `prereviewcal` или `prereviewcal.exe`. Пусто: `prereviewcal` из `PATH`. Область `machine`: задаётся в пользовательских настройках, рабочая папка переопределить её не может. |
| `prereviewcal.logPath` | `""` | Файл лога сервера (передаётся как `--log`). Пусто: лог не пишется в файл. |
| `prereviewcal.showFormatDiagnostics` | `false` | Показывать диагностики форматирования (`CAL030`–`CAL034`). Если значение в VS Code не задано явно, сервер читает `lsp.showFormatDiagnostics` из `.prereviewcal.json`. Явные `true` и `false` в VS Code имеют приоритет. |

Пример `settings.json` (Ctrl+Shift+P → **Preferences: Open User Settings (JSON)**):

```json
{
  "prereviewcal.serverPath": "C:\\Tools\\prereviewcal\\prereviewcal.exe",
  "prereviewcal.logPath": "C:\\Temp\\prereviewcal-lsp.log",
  "prereviewcal.showFormatDiagnostics": false,
  "[cal]": {
    "editor.formatOnSave": true,
    "editor.codeActionsOnSave": {
      "source.fixAll.prereviewcal": "explicit"
    }
  }
}
```

- `editor.formatOnSave` и `source.fixAll.prereviewcal` работают с сервером `prereviewcal` `v0.2.0+`.
- Для включения `inlayHint` и `semanticTokens` в VS Code обычно достаточно настроек по умолчанию (`editor.semanticHighlighting.enabled: true`, `editor.inlayHints.enabled: "on"`).
- Настройки задаются в блоке `[cal]`, чтобы не затрагивать другие языки.
- Чтобы перезапустить сервер вручную: Ctrl+Shift+P → **PreReviewCAL: Restart Language Server**. Изменение любой настройки `prereviewcal.*` перезапускает сервер автоматически.

### Файлы `.txt`

Экспорты NAV имеют расширение `.txt`. Расширение не регистрирует `.txt` (чтобы не перехватывать обычные текстовые файлы), но `firstLine` распознаёт файл, если первая строка — `OBJECT <Type> <id> ...`. Чтобы назначить язык всем `.txt` в папке с экспортами NAV, добавьте в настройки рабочей области (`.vscode/settings.json` проекта с объектами NAV):

```json
{
  "files.associations": {
    "*.txt": "cal"
  }
}
```

Это затронет все `.txt` в проекте, поэтому используйте такую настройку только в проектах с объектами NAV. Для одного файла: нижняя панель → значок языка → **Configure File Association** или выбор языка `C/AL`.

## Задачи (`tasks.json`)

Пример `.vscode/tasks.json` в корне проекта. Компилирует текущий объект через `finsql.exe`, который задан в `.prereviewcal.json`:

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
