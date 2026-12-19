# C/AL (NAV 2017) для VS Code

Тонкое расширение: минимальная TextMate-грамматика для C/AL и клиент [`vscode-languageclient`](https://www.npmjs.com/package/vscode-languageclient), который запускает `prereviewcal lsp` (этап E7.1). Вся семантика — в языковом сервере; расширение только подключает его к редактору.

## Что работает

- **Язык `cal`**: файлы с расширением `.cal` и файлы, у которых первая строка `OBJECT <Type> <id> ...` (Table, Form, Report, Dataport, Codeunit, XMLport, MenuSuite, Page, Query). Файлы `.txt` автоматически не назначаются (см. «Файлы `.txt`»).
- **Подсветка синтаксиса**: заголовок `OBJECT`, секции (`PROPERTIES`, `FIELDS`, `CODE` и т.д.), комментарии `//` и `{ ... }`, строки `'...'` и идентификаторы `"..."`, атрибуты (`[EventSubscriber(...)]`, `[Integration]`, `[Test]` и др.), ключевые слова, числа (`0D`, `010117D`, `120000T`, `0DT`, `100L`, десятичные), `@ID`.
- **Языковой сервер**: `prereviewcal lsp` через stdio. Диагностики при открытии, изменении и сохранении документа. Перезапуск сервера командой и автоматически при изменении настроек `prereviewcal.*`.
- **Форматирование, быстрые исправления и document symbols** сервер пока не отдаёт: они появятся после E4.3–E4.5. Настройки `formatOnSave` и `source.fixAll.prereviewcal` ниже уже готовы, но до этих этапов ничего не меняют.

### Ограничения подсветки

Грамматика намеренно минимальна.

- Структурные `{` и `}` на отдельной строке (блоки секций) подсвечиваются как пунктуация. Многострочные определения полей, ключей и контролов (`{ 1 ; ;No. ... }`) сейчас окрашиваются как комментарий.
- Содержимое `RDLDATA` и `WORDLAYOUT` не подсвечивается.
- Точная подсветка придёт через semantic tokens (E11).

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
| `prereviewcal.showFormatDiagnostics` | `false` | Показывать диагностики форматирования (`CAL035`). Передаётся серверу в `initializationOptions`. |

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

- `editor.formatOnSave` и `source.fixAll.prereviewcal` начнут работать после E4.3 и E4.4 на стороне сервера.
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
- Задача не превращает вывод в диагностики (`problemMatcher` пуст). Ошибки компиляции видны в терминале задачи. Результаты записываются в `.prereviewcal/compile/<Type><ID>.json`. Публикация их как диагностик в редакторе относится к E12.2.

## Ручная проверка

1. Установите расширение и откройте `.cal` или `.txt`, первая строка которого `OBJECT ...`. В строке состояния должен быть язык `C/AL`.
2. Проверьте подсветку: `OBJECT`, секции, `//` и `{ }` комментарии, строки, `@ID`.
3. Сломайте строку (например, уберите `;` в `FIELDS`) и проверьте, что сервер показывает диагностики во вкладке **Problems**.
4. Откройте **Output** → канал **PreReviewCAL**: там лог `vscode-languageclient`. Для лога сервера задайте `prereviewcal.logPath`.
5. Измените `prereviewcal.serverPath` (или выполните команду перезапуска) и убедитесь, что диагностики вернулись.
6. Для E4.3–E4.4: форматирование при сохранении и быстрое исправление на сохранении.

## Известные ограничения

- Подсветка минимальна (см. выше). Семантическая подсветка — после E11.
- Форматирование, быстрые исправления и document symbols зависят от E4.3–E4.5 на стороне сервера.
- Сборка `.vsix` в CI в этом этапе не настроена. Workflow не менялся.
- Ручной сценарий в VS Code на Windows в этой версии не проверялся в GUI. Проверены сборка, упаковка и грамматика.
