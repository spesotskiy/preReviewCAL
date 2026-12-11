<img src="assets/icon.svg" width="64" height="64" alt="">

# PreReviewCAL
## Каталог правил
Подробное описание всех правил (`CAL001`–`CAL063`) с примерами «до/после» и ссылками на тесты см. в [RULES_EXAMPLES.md](RULES_EXAMPLES.md).
Каждое правило можно включать/выключать и настраивать в `.prereviewcal.json`.
Правило `CAL041` (уникальность имен переменных/процедур в области видимости, дубли git-мерджей) включено по умолчанию и действует только в diff-режиме; опция `rules.CAL041.renameSuffix` включает автоматическое переименование конфликтующих входящих дублей (например `"P"` -> `DoCalc` -> `DoCalcP`) с обновлением ссылок только в измененном коде.
Правило `CAL053` (AL LC0008, только warning) включено по умолчанию и отмечает фильтр-операторы (`..`, `*`, `|`, `&`, `<`/`>`, ведущий `@`) в аргументах `FromValue`/`ToValue` вызовов `SETRANGE` — для них следует использовать `SETFILTER`.

## Команды
### Сборка бинарника
```powershell
go build -o prereviewcal.exe ./cmd/prereviewcal
```
### Обновить файл или папку на месте
```powershell
.\prereviewcal.exe fix "path\to\c50000 - My Object.txt"
.\prereviewcal.exe fix ./objects/
```
### Посмотреть diff без изменения файла
```powershell
.\prereviewcal.exe fix --diff --symbols-dir "path\to\objects" "path\to\c50000 - My Object.txt"
```
### Проверка без изменений (exit code 1 при нарушениях/предупреждениях)
```powershell
.\prereviewcal.exe check "path\to\objects"
```
### Своя конфигурация правил
```powershell
.\prereviewcal.exe fix --config .prereviewcal.json "./objects/"
```
### Исключение путей из правил суффиксов (CAL010/CAL011)
Правила `CAL010` (суффикс `L` у локальных переменных) и `CAL011` (суффикс `P` у параметров) поддерживают параметр `excludePattern` — регулярное выражение, отключающее правило для объектов, путь файла которого ему соответствует. Значение по умолчанию — `"(?i)(^|/)TEST/"`, поэтому тестовые объекты в папке `TEST/` (где суффиксы не используются) остаются без `L`/`P`, а прод-код в `NAV/` контролируется как раньше. Остальные правила к исключённым файлам применяются полностью.
```json
{
  "rules": {
    "CAL010": { "enabled": true, "suffix": "L", "excludePattern": "(?i)(^|/)TEST/" },
    "CAL011": { "enabled": true, "suffix": "P", "excludePattern": "(?i)(^|/)(TEST|DEVTEST)/" }
  }
}
```
- Путь нормализуется перед сопоставлением: `\` -> `/`, сворачивание `./` и `..` через `path.Clean`; регистр букв задаётся самим шаблоном (`(?i)`), поэтому `TEST/`, `Test/` и `test/` совпадают, а `TESTDATA/` — нет.
- В git-режимах (`--staged`, `--git-diff`, `--git-base`, `gitlab-review`) сопоставляется путь файла относительно корня репозитория; в полнофайловом режиме — относительно папки загруженного `.prereviewcal.json` (если файл лежит вне неё, используется путь как есть).
- `"excludePattern": ""` отключает исключение — правило снова действует для всех папок; отсутствие ключа сохраняет значение по умолчанию.
- Некорректное регулярное выражение прерывает загрузку конфига: `rules.CAL010.excludePattern: invalid regexp: ...`.
### Язык вывода
Терминальные отчёты (check/fix) и комментарии GitLab локализованы. Язык задаётся топовым параметром `language` в `.prereviewcal.json` (`"rus"` по умолчанию, `"enu"` для английского) или флагом `--language <rus|enu>` для `check`, `fix` и `gitlab-review` (флаг имеет приоритет над конфигом):
```json
{
  "language": "rus"
}
```
```powershell
.\prereviewcal.exe check --language enu "./objects/"
.\prereviewcal.exe fix --language rus ./objects/
.\prereviewcal.exe gitlab-review --language enu --codequality-out gl-code-quality-report.json
```
### Режимы
1. Внутри разработки (до коммита): staged против HEAD
```powershell
.\prereviewcal.exe fix --staged
.\prereviewcal.exe check --staged
```
2. Преревью: полировка локальной ветки относительно базовой ветки (например origin/main)
```powershell
.\prereviewcal.exe fix --git-base origin/main
.\prereviewcal.exe fix --git-base origin/main --max-old-func-lines 0   # править затронутые старые функции любого размера
```
3. Uniqueness-ID (CAL040): приоритетный ref задаёт неизменяемые числовые ID объектов; дубликаты во входящих (изменённых merge-ом) файлах перенумеровываются и переименовываются
```powershell
.\prereviewcal.exe fix --git-base origin/master --priority-ref origin/TEST
```
4. CI/CD (Merge Request): только проверка двух коммитов без изменения файлов (exit code 1 при нарушениях)
```powershell
.\prereviewcal.exe check --git-base origin/main --git-head HEAD --diff
.\prereviewcal.exe check --git-base origin/main --git-head HEAD --format json --output review.json
.\prereviewcal.exe check --git-base origin/main --git-head HEAD --format codequality --output gl-code-quality-report.json
```

### Интеграция с GitLab (CE v19.5+)
Подкоманда `gitlab-review` запускает проверку MR-diff (или читает готовый отчёт `--report review.json`) и идемпотентно синхронизирует замечания в Merge Request через GitLab REST API v4:
- **Важные правила (`placement: "inline"`)** публикуются как diff-дискуссии на конкретных строках (с учётом лимита `review.maxInlineComments`, автопереносом строк вне diff / сверх лимита в сводку и скрытым fingerprint для защиты от дублей).
- **Мелкие и автоисправимые правила (`placement: "summary"`)** собираются в один обновляемый («липкий») сводный комментарий со сворачиваемыми таблицами по файлам и подсказкой `prereviewcal fix`.
- При новых пушах в MR старые открытые треды не дублируются, вручную закрытые разработчиком (*Resolved*) не переоткрываются, а исправленные автоматически закрываются (`review.resolvedPolicy`: `"auto-resolve"` | `"delete-empty"` | `"keep"`).

Настройка градации и языка в `.prereviewcal.json`:
```json
{
  "language": "rus",
  "review": {
    "defaultPlacement": "summary",
    "maxInlineComments": 20,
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

Пример `.gitlab-ci.yml` (токен `PREREVIEWCAL_GITLAB_TOKEN` — Project/Personal Access Token со scope `api` в *Settings → CI/CD → Variables*):
```yaml
prereviewcal:
  stage: test
  variables:
    GIT_DEPTH: 0
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  script:
    - git fetch origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    - prereviewcal gitlab-review
        --symbols-dir ./objects
        --codequality-out gl-code-quality-report.json
  artifacts:
    when: always
    reports:
      codequality: gl-code-quality-report.json
```

Для локальной проверки без изменения MR используйте `--dry-run`.

Created in [T3 Code](https://t3.codes).
