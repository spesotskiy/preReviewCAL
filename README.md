<img src="assets/icon.svg" width="64" height="64" alt="">

# PreReviewCAL

Инструмент автоматического форматирования, очистки и статического анализа C/AL-кода (Microsoft Dynamics NAV) перед код-ревью.

## Содержание

- [Каталог правил](#каталог-правил)
- [Команды](#команды)
- [Язык вывода](#язык-вывода)
- [Режимы работы](#режимы-работы)
- [Интеграция с GitLab (CE v19.5+)](#интеграция-с-gitlab-ce-v195)

## Каталог правил

Подробное описание всех правил (`CAL001`–`CAL073`) с примерами «до/после», исключениями и ссылками на тесты см. в [RULES_EXAMPLES.md](RULES_EXAMPLES.md).
Каждое правило можно включать, выключать и настраивать в `.prereviewcal.json`.

Для `CAL013`, `CAL015`, `CAL022`–`CAL025` и `CAL052` можно управлять автоматической правкой через `"autoFix"` внутри настройки правила. Для `CAL013` и `CAL022`–`CAL024` автофикс включён по умолчанию; для `CAL015`, `CAL025` и `CAL052` по умолчанию работает режим диагностики (`"autoFix": false`, для `CAL052` в конфиге этого репозитория автофикс включён). Например, `"CAL052": { "enabled": true, "autoFix": true }` разрешает замену сравнений `COUNT()` с нулём на `ISEMPTY()`. Команда `check` файлы не изменяет.

Передайте `--symbols-dir` с экспортами объектов для разрешения имён в `CAL024` и связанных полей в `CAL069`. Если данных недостаточно, анализатор пропускает неоднозначные замены.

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

При `--diff` в stdout выводится патч для `git apply`, а диагностики — в stderr. Для staged-режима патч строится относительно версии из Git-индекса.

### Проверка без изменений (exit code 1 при нарушениях/предупреждениях)
```powershell
.\prereviewcal.exe check "path\to\objects"
```

### Своя конфигурация правил
```powershell
.\prereviewcal.exe fix --config .prereviewcal.json "./objects/"
```

### LSP-сервер и интеграция с `finsql.exe` (NAV 2017)
```powershell
.\prereviewcal.exe lsp --log prereviewcal-lsp.log
.\prereviewcal.exe finsql import "path\to\c50000 - My Object.txt"
.\prereviewcal.exe finsql compile "path\to\c50000 - My Object.txt"
.\prereviewcal.exe finsql export --filter "Type=Codeunit;ID=50000" --out-dir ./objects/
```

Языковой сервер (`lsp`) работает по JSON-RPC 2.0 / LSP 3.17 поверх stdio (`didOpen`, инкрементальный `didChange`, `didSave`, `didClose`, `publishDiagnostics` в UTF-8 и UTF-16). План развития редакторских возможностей см. в [TASKS_EDITOR.md](TASKS_EDITOR.md), очередь правил — в [rules-roadmap.md](rules-roadmap.md).

## Язык вывода

Терминальные отчёты (`check`/`fix`) и комментарии GitLab локализованы. Язык задаётся параметром `language` в `.prereviewcal.json` (`"rus"` по умолчанию, `"enu"` для английского) или флагом `--language <rus|enu>` для `check`, `fix` и `gitlab-review` (флаг имеет приоритет над конфигом):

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

## Режимы работы

1. **Внутри разработки (до коммита):** staged против `HEAD`
```powershell
.\prereviewcal.exe fix --staged
.\prereviewcal.exe check --staged
```

`fix --staged` записывает исправления в рабочие файлы, не обновляя Git-индекс. Если в выбранном файле есть незастейдженные правки, команда останавливается до записи. `fix --staged --diff` показывает исправления для версии из индекса.

2. **Преревью:** полировка локальной ветки относительно базовой ветки (например `origin/main`)
```powershell
.\prereviewcal.exe fix --git-base origin/main
.\prereviewcal.exe fix --git-base origin/main --max-old-func-lines 0   # править затронутые старые функции любого размера
.\prereviewcal.exe fix --git-base origin/main --only CAL001,CAL032     # исправить только выбранные правила (без массовых правок)
.\prereviewcal.exe fix --git-base origin/main --skip CAL005,CAL010     # пропустить указанные правила (если CAL005 пропущен, --symbols-dir не нужен)
```

3. **Приоритетный ref при слияниях:** указанный ref задаёт неизменяемые числовые ID объектов (подробнее см. в [RULES_EXAMPLES.md](RULES_EXAMPLES.md#cal040))
```powershell
.\prereviewcal.exe fix --git-base origin/master --priority-ref origin/TEST
```

4. **CI/CD (Merge Request):** проверка двух коммитов без изменения файлов (exit code 1 при нарушениях)
```powershell
.\prereviewcal.exe check --git-base origin/main --git-head HEAD --diff
.\prereviewcal.exe check --git-base origin/main --git-head HEAD --format json --output review.json
.\prereviewcal.exe check --git-base origin/main --git-head HEAD --format codequality --output gl-code-quality-report.json
```

Если `--symbols-dir` находится в том же Git-репозитории, в staged-режиме схемы берутся из индекса, а при `--git-head` — из указанного коммита. Изменения этих файлов только в рабочей копии на результаты такой проверки не влияют.

## Интеграция с GitLab (CE v19.5+)

Подкоманда `gitlab-review` запускает проверку MR-diff (или читает готовый отчёт `--report review.json`) и идемпотентно синхронизирует замечания в Merge Request через GitLab REST API v4. Для публикации из файла используйте JSON от `check --git-base <ref> --git-head <ref> --format json`: его SHA должны совпадать с текущим diff MR. Отчёт без SHA можно открыть с `--dry-run`.

- **Важные правила (`placement: "inline"`)** публикуются пакетно через GitLab Draft Notes API (`bulk_publish`, на старых версиях GitLab — по отдельности) как diff-дискуссии на конкретных строках (с учётом лимита `review.maxInlineComments`, по умолчанию `7`, автопереносом строк вне diff / сверх лимита в сводку и скрытым fingerprint для защиты от дублей).
- **Все замечания**, включая inline и подавленные, собраны в одной обновляемой сводке со сворачиваемыми таблицами по файлам. У номера строки 📌 ведёт к обсуждению, ✅ отмечает подавленное замечание. Рядом с кодом правила цветной кружок показывает уровень, а 🔧 — возможность автоисправления. Команда `prereviewcal fix` и подсказки `--only` / `--skip` находятся под таблицами. Для `placement: "summary"` отдельный комментарий у строки не создаётся.
- При новых пушах в MR треды на неизменившихся строках не пересоздаются (даже при смене коммита `head_sha`), исправленные автоматически закрываются (`review.resolvedPolicy`), а оставшиеся некритические предупреждения можно подавить без правки старого кода — нажав **Resolve thread** у inline-тредов и у самой сводки (при `--warn-exit-code` джоба станет зелёной, но при появлении нового предупреждения или ошибки `error` сводка автоматически переоткроется).

**Итог ревью по почте через GitLab.** Один раз добавьте `--notify-user "$GITLAB_USER_LOGIN"` к команде `gitlab-review` в CI, как в примере ниже. Бот упомянет инициатора пайплайна в той же сводке, даже если новых замечаний нет. GitLab отправляет письмо с её содержимым с учётом личных настроек уведомлений. Логины команды перечислять не нужно. [Настройка для всей команды, включая PowerShell](GITLAB_DEPLOYMENT.md#review-notifications).

Настройка градации и языка в `.prereviewcal.json`:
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
        --notify-user "$GITLAB_USER_LOGIN"
        --symbols-dir ./objects
        --codequality-out gl-code-quality-report.json
  artifacts:
    when: always
    reports:
      codequality: gl-code-quality-report.json
```

Для локальной проверки без изменения MR используйте `--dry-run`.

Created in [T3 Code](https://t3.codes).
