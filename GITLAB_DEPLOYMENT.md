# Размещение PreReviewCAL на стороннем сервере GitLab

Руководство по развёртыванию автоматического pre-review C/AL-кода (NAV 2017) в **GitLab Community Edition v19.5+** (и EE).

---

## 1. Нужен ли репозиторий `preReviewCAL` на сервере GitLab?

**Нет, исходный репозиторий `preReviewCAL` на сервере GitLab не нужен.**

`prereviewcal` компилируется в **один самодостаточный статический бинарник** (чистый Go, без внешних зависимостей и библиотек времени выполнения). Для работы на раннере требуется только сам бинарник `prereviewcal` и обычный `git`.

### Варианты доставки бинарника на сторонний GitLab Runner

Выберите способ, который лучше соответствует вашей инфраструктуре и требованиям ИБ:

| Способ | Кому подходит | Плюсы | Минусы |
| :--- | :--- | :--- | :--- |
| **1. Docker-образ в корпоративном Registry** *(рекомендуется)* | Есть GitLab Runner с `docker`-экзекьютором | Можно закрепить версию образа в CI | Нужен доступ к Container Registry (встроенному в GitLab или внешнему Harbor/Nexus) |
| **2. Бинарник на машине раннера** (`shell` / `powershell` executor) | Нет Docker на раннере или используется Windows-раннер | Нулевой оверхед, просто скопировать один файл `prereviewcal` / `prereviewcal.exe` | Обновлять бинарник нужно вручную на каждом хосте раннера |
| **3. Generic Package Registry в GitLab / корпоративный артефакторий** | Нельзя хранить Docker-образы, но есть файловое хранилище | Версионирование через URL, простая замена версии одной переменной | Бинарник скачивается при запуске джобы (можно кешировать) |
| **4. Зеркало репозитория + сборка внутри контура** | Требование ИБ: все бинарники должны собираться из исходников внутри периметра | Полная прозрачность для ИБ | Нужен Go-тулчейн в отдельном служебном проекте сборки |

#### Вариант 1: Сборка минимального Docker-образа

В примерах используется тег `v0.3.0`. Для другой сборки укажите её версию при публикации и в настройках раннера.

Собрать бинарник под Linux можно на любой машине (включая Windows):

```powershell
$env:GOOS = "linux"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"
go build -o prereviewcal ./cmd/prereviewcal
```

`Dockerfile`:

```dockerfile
FROM alpine:3.21
RUN apk add --no-cache git ca-certificates bash
COPY prereviewcal /usr/local/bin/prereviewcal
RUN chmod +x /usr/local/bin/prereviewcal
ENTRYPOINT []
```

Сборка и загрузка в корпоративный registry (или перенос tar-архивом в закрытый контур):

```bash
docker build -t registry.corp.local/tools/prereviewcal:v0.3.0 .
docker push registry.corp.local/tools/prereviewcal:v0.3.0

# Если нет registry — перенос файлом на хост раннера:
# docker save -o prereviewcal-v0.3.0.tar registry.corp.local/tools/prereviewcal:v0.3.0
# (на хосте раннера) docker load -i prereviewcal-v0.3.0.tar
```

#### Вариант 2: Размещение бинарника на Shell / Windows Runner

- **Linux runner:** положить бинарник в `/usr/local/bin/prereviewcal` и выдать `chmod +x /usr/local/bin/prereviewcal`.
- **Windows runner:** собрать `go build -o prereviewcal.exe ./cmd/prereviewcal`, положить в `C:\Tools\prereviewcal\prereviewcal.exe` (добавить в `PATH` или вызывать по полному пути).

#### Вариант 3: GitLab Generic Package Registry (без Docker-образов)

Загрузить бинарник в пакеты любого проекта GitLab:

```bash
curl --header "PRIVATE-TOKEN: <ADMIN_OR_MAINTAINER_TOKEN>" \
     --upload-file prereviewcal \
     "https://gitlab.corp.local/api/v4/projects/<TOOLS_PROJECT_ID>/packages/generic/prereviewcal/0.3.0/prereviewcal"
```

И скачивать в `before_script` джобы (подходит стандартный `$CI_JOB_TOKEN`, если проект доступен в allowlist):

```yaml
before_script:
  - >-
    curl -fSL --header "JOB-TOKEN: $CI_JOB_TOKEN"
    "$CI_API_V4_URL/projects/<TOOLS_PROJECT_ID>/packages/generic/prereviewcal/0.3.0/prereviewcal"
    -o /usr/local/bin/prereviewcal
  - chmod +x /usr/local/bin/prereviewcal
```

---

## 2. Настройка прав и токена в GitLab

Встроенный `$CI_JOB_TOKEN` в GitLab 19.x имеет только права на чтение Merge Request API — **публиковать комментарии и закрывать треды им нельзя**.

### Что нужно настроить в целевом репозитории с NAV-объектами

1. **Выпустить токен со scope `api`:**
   - **Project Access Token** *(рекомендуется, доступен в Self-Managed CE)*:
     `Settings → Access Tokens → Add new token`
     - **Token name:** `PreReviewCAL Bot` *(это имя будет отображаться как автор комментариев в MR)*
     - **Role:** `Reporter` или `Developer`
     - **Scopes:** `api`
   - *Альтернатива для множества репозиториев:* завести одну сервисную учётную запись бота, добавить её в группу проектов с ролью `Reporter`/`Developer` и выпустить ей **Personal Access Token** со scope `api`.

2. **Сохранить токен в CI/CD Variables:**
   `Settings → CI/CD → Variables → Add variable`
   - **Key:** `PREREVIEWCAL_GITLAB_TOKEN`
   - **Value:** `<выпущенный токен>`
   - Включите маскирование. Оно помогает скрыть токен в журнале, но код джобы по-прежнему может прочитать переменную. См. [рекомендации GitLab](https://docs.gitlab.com/ci/variables/#cicd-variable-security).
   - Ограничьте доступ к токену доверенными пайплайнами. Проверьте [условия доступа к защищённым переменным](https://docs.gitlab.com/ci/pipelines/merge_request_pipelines/#control-access-to-protected-variables-and-runners). Для MR из незащищённой ветки или форка оставьте в недоверенной джобе `check --format json` без токена и выполняйте публикацию из доверенной конфигурации.

3. **Корпоративные TLS-сертификаты.** Если GitLab использует внутренний УЦ, добавьте его корневой сертификат в Docker-образ (`update-ca-certificates`) или передайте путь к файлу через `SSL_CERT_FILE` на Linux.

---

## 3. Подготовка целевого репозитория (NAV-объекты)

Добавьте `.prereviewcal.local.json` в `.gitignore` целевого репозитория. [Личные настройки NAV и редактора](README.md#настройки-проекта-и-разработчика) не нужны в CI. Команда `gitlab-review` их не читает.

В корне репозитория с объектами NAV 2017 размещаются два файла:

1. **`.prereviewcal.json`** — конфигурация правил, языка и градации комментариев:
   - `"language": "rus"` (`"rus"` или `"enu"`);
   - `"symbolsDir": "./Store"` (путь к папке со схемами таблиц — обходится **рекурсивно**, поэтому достаточно указать родительскую папку, например `./Store` для `./Store/NAV` и `./Store/TEST`; обязателен, если включено правило `CAL005`);
   - `"review"`:
     - `"maxInlineComments": 7` — лимит открытых inline-дискуссий (по умолчанию `7`, сверх лимита уходит в сводный комментарий; новые inline-треды публикуются пакетно через GitLab Draft Notes API, а треды на неизменившихся строках не пересоздаются при новых пушах);
     - `"resolvedPolicy": "auto-resolve"` — исправленные треды автоматически закрываются (`"delete-empty"` удаляет пустые, `"keep"` не трогает);
     - `"failOn": "error"` — политика красного стопа (`exit 1`): `"error"` (по умолчанию), `"inline"`, `"any"`, `"never"`;
     - `"warnExitCode": 10` — отдельный код возврата (`3..125`, `0` = выключено) при наличии неподавленных замечаний без срабатывания `failOn` (для жёлтого статуса пайплайна в GitLab через `allow_failure: { exit_codes: [10] }`; если разработчик выборочно поправил часть через `fix --only`/`--skip`, а оставшиеся не-error предупреждения закрыл кнопкой **Resolve thread** на inline-тредах и сводке, джоба вернёт `exit 0`);
   - `"rules"`:
     - `"placement"`: `"inline"` | `"summary"` | `"ignore"` — куда отправлять замечания правила;
     - `"severity"`: `"error"` | `"warning"` | `"info"` — опциональное переопределение уровня важности правила (см. раздел 5).

2. **`.gitlab-ci.yml`** — описание пайплайна (примеры ниже).

---

## 4. Ограничение срабатывания pipeline только для определённых пользователей (пилот / тестирование)

В GitLab CI/CD на этапе создания пайплайна доступны предопределённые переменные (их можно использовать прямо в `rules:if`):

- `$GITLAB_USER_LOGIN` — логин пользователя, который запушил коммит / открыл MR / нажал *Run pipeline*.
- `$CI_COMMIT_USER_LOGIN` — логин автора коммита *(доступна с GitLab 18.10, если email коммита совпадает с публичным профилем в GitLab)*.
- `$CI_MERGE_REQUEST_LABELS` — метки (Labels) на MR через запятую.
- `$CI_MERGE_REQUEST_SOURCE_BRANCH_NAME` — имя ветки-источника MR.
- `$CI_MERGE_REQUEST_ASSIGNEES` — логины назначенных (Assignees) на MR.
- `$CI_MERGE_REQUEST_DRAFT` — `"true"`, если MR в статусе Draft.

### Способ А — Белый список логинов через CI/CD Variable *(лучший для пилота)*

Главный плюс: состав пилотной группы меняется в веб-интерфейсе GitLab (`Settings → CI/CD → Variables`) **без правки `.gitlab-ci.yml` и лишних коммитов**.

1. Создайте CI/CD Variable (не Masked, не Protected):
   - **Key:** `PREREVIEW_PILOT_USERS`
   - **Value:** `/^(ivanov|petrov|sidorov)$/` *(в GitLab CI регулярное выражение внутри переменной для оператора `=~` обязательно обрамляется слэшами `/.../`)*.
2. Используйте её в `rules`:

```yaml
prereviewcal-mr-review:
  stage: review
  image: registry.corp.local/tools/prereviewcal:v0.3.0
  variables:
    GIT_DEPTH: 0
  rules:
    # Автоматический запуск ТОЛЬКО для пользователей из белого списка
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $PREREVIEW_PILOT_USERS != "" && $GITLAB_USER_LOGIN =~ $PREREVIEW_PILOT_USERS'
      when: on_success
    # Для всех остальных джоба вообще не создаётся
    - when: never
```

> **Важно:** когда в `.gitlab-ci.yml` нет других джоб для `merge_request_event`, у остальных разработчиков MR-пайплайн даже не будет создаваться — для них ничего не изменится.

### Способ Б — По Assignee MR (если MR создаёт служебная учётка Jira / бот)

Если MR открывает интеграция с Jira (или другой бот), то в момент создания MR переменная `$GITLAB_USER_LOGIN` будет равна логину сервисной учётки (`jira-bot`), а не разработчику. В этом случае используйте предопределённую переменную **`$CI_MERGE_REQUEST_ASSIGNEES`** — она содержит список логинов назначенных исполнителей через запятую (`ivanov` или `ivanov,petrov`).

1. Создайте CI/CD Variable (не Masked, не Protected):
   - **Key:** `PREREVIEW_PILOT_ASSIGNEES`
   - **Value:** `/(^|,)(ivanov|petrov|sidorov)(,|$)/` *(границы `(^|,)` и `(,|$)` обязательны, чтобы `ivan` не совпал с `ivanov` и корректно обрабатывался случай нескольких Assignees)*.
2. Пример `rules`:

```yaml
  rules:
    # Запуск, если среди Assignee есть пилотный пользователь
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $PREREVIEW_PILOT_ASSIGNEES != "" && $CI_MERGE_REQUEST_ASSIGNEES =~ $PREREVIEW_PILOT_ASSIGNEES'
      when: on_success
    # Дополнительно: если пуш в ветку MR сделал сам пилотный пользователь
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $PREREVIEW_PILOT_USERS != "" && $GITLAB_USER_LOGIN =~ $PREREVIEW_PILOT_USERS'
      when: on_success
    - when: never
```

**Два важных нюанса при работе с Jira-ботом:**
- **Когда срабатывает триггер:** если Jira передаёт `assignee_id` сразу в запросе создания MR — пайплайн сработает мгновенно. Если же Assignee назначается **после** создания MR (вторым шагом или вручную), то сама смена Assignee новый пайплайн не запускает — проверка запустится при следующем пуше в ветку MR или по кнопке **Run pipeline** в MR.
- **Запасной вариант — автор коммита:** если Assignee вообще не гарантирован на момент пуша, а коммиты делает разработчик, можно фильтровать по `$CI_COMMIT_USER_LOGIN` *(доступно с GitLab 18.10)* или по email в `$CI_COMMIT_AUTHOR` (формат `Имя <email>`):
  ```yaml
  - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $CI_COMMIT_AUTHOR =~ /<(ivanov|petrov)@corp\.ru>/'
  ```

### Способ В — Жёсткий список логинов прямо в `.gitlab-ci.yml`

Если не хочется заводить отдельную переменную:

```yaml
  rules:
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $GITLAB_USER_LOGIN =~ /^(ivanov|petrov|sidorov)$/'
```

### Способ Г — По метке (Label) на MR или префиксу ветки

Удобно, когда пилотники хотят выборочно прогнать проверку на конкретном MR (в том числе чужом):

```yaml
  rules:
    # 1. Автозапуск для пилотных пользователей
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $GITLAB_USER_LOGIN =~ $PREREVIEW_PILOT_USERS'
      when: on_success
    # 2. Или если на MR повешена метка "prereview"
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $CI_MERGE_REQUEST_LABELS =~ /(^|,)prereview(,|$)/'
      when: on_success
    # 3. Или по префиксу ветки
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $CI_MERGE_REQUEST_SOURCE_BRANCH_NAME =~ /^(pilot|prereview)\//'
      when: on_success
    - when: never
```

*(Обратите внимание: добавление метки в UI само по себе не запускает пайплайн — после добавления метки нужно либо запушить коммит, либо нажать **Run pipeline** на вкладке Pipelines в MR.)*

### Способ Д — Автозапуск пилотникам + ручная кнопка для желающих

Если хочется дать остальным разработчикам возможность добровольно попробовать инструмент без принудительного запуска:

```yaml
  rules:
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event" && $GITLAB_USER_LOGIN =~ $PREREVIEW_PILOT_USERS'
      when: on_success
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event"'
      when: manual
      allow_failure: true
```

### Дополнительная страховка на время пилота

Чтобы тест гарантированно не мешал работе команды:
1. В `.gitlab-ci.yml` задайте `--fail-on never` и `allow_failure: true` — джоба никогда не сделает пайплайн красным.
2. В настройках проекта (`Settings → Merge requests`) **не включайте** *«All threads must be resolved»* до завершения пилота, иначе открытые inline-дискуссии будут блокировать кнопку Merge.
3. На самом первом прогоне можно добавить флаг `--dry-run` — бот ничего не опубликует в MR, но напечатает в логе джобы полный план и текст сводного комментария.
4. При желании можно пропускать черновики MR, добавив условие `&& $CI_MERGE_REQUEST_DRAFT != "true"`.

---

## 5. Светофор статусов MR (🟢 ОК / 🟡 Предупреждение / 🔴 Стоп) и настройка `error`

Встроенный виджет **Code Quality** в GitLab имеет только 2 иконки (🟢 `0 new findings` и 🟠 `≥ 1 new findings`) и никогда не блокирует Merge сам по себе.

Полноценный 3-цветный светофор с управляемой блокировкой Merge достигается связкой **exit-кодов пайплайна** и **настроек Merge checks** проекта (*Settings → Merge requests → Merge checks*):

### Рекомендуемая схема («Светофор + мягкая блокировка inline-тредов»)

1. Включите в настройках проекта GitLab:
   - **`Pipelines must succeed`** — красный пайплайн (`exit 1`) жёстко блокирует Merge.
   - **`All threads must be resolved`** — открытые `inline`-дискуссии (важные предупреждения) блокируют Merge, но разработчик может либо исправить код, либо осознанно закрыть тред (*Resolve*) с объяснением — без перезапуска пайплайна.
2. Запускайте `prereviewcal gitlab-review` с `--fail-on error --warn-exit-code 10`, а в `.gitlab-ci.yml` укажите:
   ```yaml
   allow_failure:
     exit_codes:
       - 10
   ```

Итоговое поведение на 4 типах MR:

| Состояние MR | Exit code | Статус пайплайна | Можно ли мерджить? |
| :--- | :---: | :--- | :--- |
| Замечаний нет | `0` | 🟢 **Passed** | **Да** |
| Только `summary`-замечания (стиль, мелкие предупреждения) | `10` | 🟡 **Passed with warnings** | **Да** (0 открытых тредов) |
| Есть важные `inline`-предупреждения (`warning`), но нет `error` | `10` | 🟡 **Passed with warnings** | **Заблокировано до Resolve/исправления** (`All threads must be resolved`) |
| Есть критические ошибки уровня `error` | `1` | 🔴 **Failed** | **Жёсткий стоп** (`Pipelines must succeed`), ручной Resolve не обойдёт |

### Какие правила сейчас дают уровень `error` и как это настроить

В [реестре правил](internal/config/registry.go) уровень `error` задан для следующих групп.

- **CAL040 и CAL041** — конфликты числовых ID объектов и неразрешимые конфликты имён.
- **CAL072** — нарушения контракта подписчика и издателя события.
- **CAL080–CAL085** — ошибки разрешения имён, вызовов, типов, объявлений, ссылок в метаданных и синтаксиса.

[Конфигурация этого репозитория](.prereviewcal.json) дополнительно задаёт `error` для CAL051, CAL054, CAL061 и CAL063. Если вы скопировали её в проект NAV, эти правила тоже могут остановить пайплайн при `failOn: "error"`. Замечания с `placement: "ignore"` при расчёте статуса пропускаются.

Чтобы повысить **любое** правило до красного стопа (`error`), добавьте ему `"severity": "error"` в `.prereviewcal.json`:

```json
{
  "review": {
    "failOn": "error",
    "warnExitCode": 10
  },
  "rules": {
    "CAL050": { "enabled": true, "placement": "inline", "severity": "error" },
    "CAL053": { "enabled": true, "placement": "inline", "severity": "error" },
    "CAL063": { "enabled": true, "placement": "inline", "severity": "error" }
  }
}
```

---

## 6. Готовые шаблоны `.gitlab-ci.yml` для стороннего GitLab CE 19.5+

Шаблоны со встроенной публикацией рассчитаны на доверенный запуск с доступом к токену. Для проверки без токена используйте [команды `check` в режиме CI](README.md#режимы-работы). Режим `gitlab-review --dry-run` тоже обращается к API GitLab.

### Вариант 1: Docker-раннер (тег `:v0.3.0`, светофор 🟢 / 🟡 / 🔴)

```yaml
stages:
  - review

# Базовый пустой Code Quality отчёт на основной ветке: нужен, чтобы вкладка
# "Reports -> Code quality" в GitLab CE 19.5+ показывала только новые замечания MR.
prereviewcal-baseline:
  stage: review
  image:
    name: registry.corp.local/tools/prereviewcal:v0.3.0
    pull_policy: always
  rules:
    - if: '$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH'
  script:
    - echo '[]' > gl-code-quality-report.json
  artifacts:
    reports:
      codequality: gl-code-quality-report.json

prereviewcal-mr-review:
  stage: review
  image:
    name: registry.corp.local/tools/prereviewcal:v0.3.0
    pull_policy: always
  variables:
    GIT_DEPTH: 0 # полная история нужна для корректного git merge-base / diff
  allow_failure:
    exit_codes:
      - 10 # жёлтый статус (Passed with warnings) для некритических замечаний
  rules:
    # Для пилота замените условие на одно из условий раздела 4.
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event"'
    - when: never
  script:
    - git fetch origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    - prereviewcal gitlab-review
        --notify-user "$GITLAB_USER_LOGIN"
        --symbols-dir ./Store
        --language rus
        --fail-on error
        --warn-exit-code 10
        --json-out prereviewcal-report.json
        --codequality-out gl-code-quality-report.json
  artifacts:
    when: always
    expire_in: 14 days
    paths:
      - prereviewcal-report.json
    reports:
      codequality: gl-code-quality-report.json
```

### Вариант 2: Windows-раннер (PowerShell, локальный `prereviewcal.exe`)

```yaml
stages:
  - review

prereviewcal-baseline:
  stage: review
  tags:
    - windows
  rules:
    - if: '$CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH'
  script:
    - Set-Content -Path gl-code-quality-report.json -Value '[]' -NoNewline -Encoding Ascii
  artifacts:
    reports:
      codequality: gl-code-quality-report.json

prereviewcal-mr-review:
  stage: review
  tags:
    - windows
  variables:
    GIT_DEPTH: 0
  allow_failure:
    exit_codes:
      - 10
  rules:
    # Для пилота замените условие на одно из условий раздела 4.
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event"'
    - when: never
  script:
    - git fetch origin "$env:CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    - >-
      C:\Tools\prereviewcal\prereviewcal.exe gitlab-review
      --notify-user "$env:GITLAB_USER_LOGIN"
      --symbols-dir .\Store
      --language rus
      --fail-on error
      --warn-exit-code 10
      --json-out prereviewcal-report.json
      --codequality-out gl-code-quality-report.json
  artifacts:
    when: always
    expire_in: 14 days
    paths:
      - prereviewcal-report.json
    reports:
      codequality: gl-code-quality-report.json
```

> **Примечание для продакшена:** флаг `--gitlab-url` указывать **не нужно** — `prereviewcal gitlab-review` автоматически берёт адрес API из `$CI_API_V4_URL`, токен из `$PREREVIEWCAL_GITLAB_TOKEN`, ID проекта из `$CI_PROJECT_ID`, номер MR из `$CI_MERGE_REQUEST_IID`, базовый коммит из `$CI_MERGE_REQUEST_DIFF_BASE_SHA`, а коммит исходной ветки из `$CI_MERGE_REQUEST_SOURCE_BRANCH_SHA` (если задан) или `$CI_COMMIT_SHA`.

При публикации из `--report` используйте JSON, полученный через `check --git-base <ref> --git-head <ref> --format json`. Синхронизация проверяет `baseSha` и `headSha` отчёта по текущему diff MR. Если после нового пуша SHA разошлись, нужно заново сформировать отчёт. Старые отчёты без SHA доступны для `--dry-run`.

Если в репозитории уже существуют другие джобы для `merge_request_event`, добавьте в верхнюю часть `.gitlab-ci.yml` защиту от дублирования branch + MR пайплайнов:

```yaml
workflow:
  rules:
    - if: '$CI_PIPELINE_SOURCE == "merge_request_event"'
    - if: '$CI_COMMIT_BRANCH && $CI_OPEN_MERGE_REQUESTS'
      when: never
    - if: '$CI_COMMIT_BRANCH'
```

---

<a id="review-notifications"></a>

## Итог ревью по почте через GitLab

Бот ведёт одну сводку в MR. Чтобы GitLab отправлял её инициатору каждого пайплайна, включите персональное `@упоминание` прямо в сводке.

1. Обновите `prereviewcal` на раннере и используйте токен отдельного бота. **Для всей команды** один раз добавьте к команде `gitlab-review` аргумент `--notify-user "$GITLAB_USER_LOGIN"` (Linux) или `--notify-user "$env:GITLAB_USER_LOGIN"` (PowerShell). В `rules` оставьте условие `$CI_PIPELINE_SOURCE == "merge_request_event"` без фильтра пользователей. Оба шаблона раздела 6 уже настроены так. Переменную `PREREVIEWCAL_NOTIFY_USER` создавать не нужно.
2. В **Preferences → Notifications** проверьте **Global notification email** и адрес для группы. Чтобы получать только итог с упоминанием, выберите **On mention** у колокольчика на странице проекта. Это личная настройка каждого разработчика для всего проекта: она влияет и на другие обсуждения и пайплайны. Проверьте также ручную подписку на конкретный MR и отдельные почтовые интеграции проекта.
3. Запустите MR-пайплайн и проверьте вкладку **Overview**. Найдите сводку PreReviewCAL с вашим `@упоминанием`, номером пайплайна и результатом проверки. Если письма нет, проверьте подтверждение адреса, спам и доставку уведомлений у администратора GitLab. Если бот использует ваш личный токен, GitLab по умолчанию не уведомляет о ваших собственных действиях.

**Как читать сводку.** В заголовке указаны итоги по всем файлам, у каждого файла — его собственные счётчики. Они включают подавленные замечания. Правила с `placement: "ignore"` в сводку не попадают.

- **Строка:** 📌 ведёт к обсуждению у строки кода, ✅ означает, что замечание подавлено. У закрытого inline-комментария видны обе отметки. Замечание без 📌 видно только в сводке, например при достижении `maxInlineComments`.
- **Правило:** 🔴 ошибка, 🟡 предупреждение, 🔵 `info`. Значок 🔧 означает, что замечание можно исправить автоматически. Команда автоисправления находится после последнего файла.
- **Описание:** текст замечания и, если GitLab не удалось прикрепить комментарий к строке, причина.

Кнопка **Resolve thread** на сводке относится к замечаниям без отдельных обсуждений; inline-треды закрываются по отдельности.

**Кого упомянет бот.** GitLab подставляет `GITLAB_USER_LOGIN` для каждой задачи. Иванов запушил изменения в открытый MR — итог адресован `@ivanov`. Петров запушил следующий коммит в тот же MR — следующий итог адресован `@petrov`. Если один человек отправил коммиты нескольких авторов, упоминание получит только отправивший их. При создании MR или ручном запуске получателем может стать инициатор этого действия, в том числе служебная учётная запись.

Для одного постоянного получателя вместо флага задайте `PREREVIEWCAL_NOTIFY_USER` в CI/CD Variables. Явный `--notify-user` имеет приоритет. Без логина режим выключен. Для включённого режима обязателен `CI_PIPELINE_ID`; `--dry-run` показывает запланированный итог без публикации.

**Как отправляется письмо.** Сначала бот публикует inline-обсуждения, затем обновляет сводку со ссылками на них. GitLab уведомляет пользователя, когда упоминание добавлено. Если инициатор тот же, бот сначала снимает старое упоминание и затем добавляет его к обновлённой сводке. Номер комментария и ответы в обсуждении сохраняются. Это поведение проверено на GitLab CE 19.5.9. При уровне **Participating** GitLab может отдельно присылать письма об inline-обсуждениях и падении пайплайна.

При включённых уведомлениях даже с `postSummaryWhenClean: false` чистое ревью получит итог без пустых таблиц. При **Retry** бот проверяет скрытые метки пайплайнов в сводке и не добавляет упоминание повторно. Для параллельных запусков на одном MR задайте в задаче ревью `resource_group: "prereviewcal-$CI_MERGE_REQUEST_IID"`.

Итог появляется при завершении `gitlab-review`, включая красный результат по `failOn`. Если в проекте есть другие стадии, поместите ревью в последнюю стадию, чтобы уведомление приходило в конце пайплайна. Сбой анализа или несовпадение SHA не являются результатом ревью. За рассылку и количество писем отвечает [GitLab](https://docs.gitlab.com/user/profile/notifications/); почтовые настройки на раннере не нужны.

---

## 7. Рекомендуемый поэтапный запуск (чеклист)

1. **Этап 0 — Инфраструктура:**
   - Доставить бинарник (Docker-образ или файл на раннере).
   - Выпустить `Project Access Token` (`PreReviewCAL Bot`, scope `api`) и положить в `PREREVIEWCAL_GITLAB_TOKEN` с ограничениями доступа из раздела 2.
   - Для пилота задать переменную `PREREVIEW_PILOT_USERS = /^(ваш_логин)$/` и применить фильтр из раздела 4, способ А.
2. **Этап 1 — «Тихий» прогон (`--dry-run`):**
   - Добавить `.prereviewcal.json` и `.gitlab-ci.yml` с флагом `--dry-run`.
   - Открыть тестовый MR, убедиться по логу джобы, что `git fetch`, парсинг `.txt`, кодировка UTF-8/кириллица и чтение MR через API работают без ошибок.
3. **Этап 2 — Пилот на 2–3 разработчиках:**
   - Убрать `--dry-run`, оставить `--fail-on never` и `allow_failure: true`.
   - Расширить `PREREVIEW_PILOT_USERS = /^(user1|user2|user3)$/`.
   - Собрать обратную связь по составу правил в `inline` / `summary` / `ignore` и лимиту `maxInlineComments`.
4. **Этап 3 — Выкатка на всю команду:**
   - Убрать ограничение по `$GITLAB_USER_LOGIN` в `rules:`.
   - При необходимости перевести `--fail-on` в `error` (или `inline`), убрать `allow_failure: true` и включить *«All threads must be resolved»* в настройках MR.
