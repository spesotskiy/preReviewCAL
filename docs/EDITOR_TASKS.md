# Запуск finsql из редактора: `tasks.json`

Этот документ описывает, как вызвать `prereviewcal finsql compile|import|export` из задач редактора. Примеры готовы к копированию для **Zed** (переменная `$ZED_FILE`) и **VS Code** (переменная `${file}`).

## Что нужно заранее

1. Бинарник `prereviewcal` (или `prereviewcal.exe`) доступен в `PATH`. Иначе укажите полный путь к нему в поле `command`.
2. В репозитории с объектами NAV добавьте `.prereviewcal.local.json` в `.gitignore`. Рядом с проектным `.prereviewcal.json` создайте `.prereviewcal.local.json` по [шаблону](../.prereviewcal.local.example.json). Перенесите туда всю секцию `finsql` и, если используется, `navSync.databaseAlias`. Пример личного файла для Windows-аутентификации приведён ниже.

   ```json
   {
     "finsql": {
       "path": "C:\\Program Files (x86)\\Microsoft Dynamics NAV\\100\\RoleTailored Client\\finsql.exe",
       "servername": "SQLSRV01",
       "database": "NAV_DEV",
       "ntauthentication": true,
       "navservername": "NAVSRV01",
       "navserverinstance": "DynamicsNAV100",
       "navservermanagementport": 7045,
       "encoding": "cp866",
       "dateFormat": "dd.MM.yy",
       "compileOnSave": false,
       "timeoutSeconds": 300
     }
   }
   ```

   Путь к `finsql.exe` можно переопределить переменной окружения `PREREVIEWCAL_FINSQL`. Параметры `servername` и `database` обязательны даже при явном выборе программы. Пароль SQL-пользователя (`ntauthentication: false`) читается только из переменной `PREREVIEWCAL_FINSQL_PASSWORD`. **Не записывайте пароль в файлы конфигурации или задач.**

## Команды CLI

| Команда | Что делает |
|---|---|
| `prereviewcal finsql compile <файл>...` | Импортирует объект в базу NAV и компилирует его |
| `prereviewcal finsql import <файл>...` | Только импорт (без компиляции) |
| `prereviewcal finsql export --filter "Type=Codeunit;ID=50100"` | Экспортирует объекты, очищает `OBJECT-PROPERTIES` и пишет файлы в `--out-dir` |

Полезные флаги: `--config <путь>` (явный `.prereviewcal.json`), `--finsql-path <путь>`, `--timeout <секунды>`, `--language rus|enu`.

Команды `compile` и `import` завершаются кодом `1`, если NAV сообщил об ошибке, и кодом `2` при неверных параметрах или сбое запуска.

Результат каждого запуска записывается в `.prereviewcal/compile/<Type><ID>.json` рядом с `.prereviewcal.json` (например, `.prereviewcal/compile/Codeunit50100.json`). Файл содержит статус, код возврата, текст ответа NAV и список диагностик (сообщение, строка, процедура или триггер).

## Zed

Создайте файл `.zed/tasks.json` в корне проекта (или глобальный `tasks.json` в настройках Zed):

```json
[
  {
    "label": "NAV: compile object",
    "command": "prereviewcal",
    "args": ["finsql", "compile", "$ZED_FILE"],
    "reveal": "always",
    "hide": "never",
    "allow_concurrent_runs": false
  },
  {
    "label": "NAV: import object",
    "command": "prereviewcal",
    "args": ["finsql", "import", "$ZED_FILE"],
    "reveal": "always",
    "hide": "never",
    "allow_concurrent_runs": false
  }
]
```

Запуск: `task: spawn` и выбор «NAV: compile object». Ошибки компиляции видны в терминале задачи, а также появляются в редакторе как диагностики с источником `finsql` (см. раздел «Диагностики в редакторе»).

## VS Code

Создайте файл `.vscode/tasks.json` в корне рабочей папки:

```json
{
  "version": "2.0.0",
  "tasks": [
    {
      "label": "NAV: compile object",
      "type": "shell",
      "command": "prereviewcal",
      "args": ["finsql", "compile", "${file}"],
      "presentation": { "reveal": "always", "panel": "shared" },
      "problemMatcher": []
    },
    {
      "label": "NAV: import object",
      "type": "shell",
      "command": "prereviewcal",
      "args": ["finsql", "import", "${file}"],
      "presentation": { "reveal": "always", "panel": "shared" },
      "problemMatcher": []
    }
  ]
}
```

Запуск: `Terminal → Run Task…` и выбор «NAV: compile object». Поле `problemMatcher` оставлено пустым намеренно: диагностики приходят через LSP-сервер, а не через разбор вывода задачи.

## Диагностики в редакторе

- `tasks.json` в Zed и VS Code не превращает вывод в диагностики. Поэтому LSP-сервер PreReviewCAL следит за папкой `.prereviewcal/compile/` и публикует ошибки finsql с источником `finsql`. Это работает и для запусков из задач, и для запусков из редактора.
- Чтобы очистить старые ошибки, выполните задачу ещё раз на исправленном объекте: успешная компиляция удаляет диагностики `finsql` для этого объекта.

## Ограничения

- Задачи выполняются по одной: finsql блокирует базу NAV, параллельные операции не имеют смысла.
- Компиляция занимает время, поэтому при таймауте (`timeoutSeconds`) процесс `finsql.exe` завершается.
- Кодировка файлов в репозитории — UTF-8 без BOM. Конвертация в `cp866` (или `finsql.encoding`) выполняется только при передаче файла в finsql.
