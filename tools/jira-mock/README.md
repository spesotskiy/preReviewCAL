# Mock Jira для локального стенда

Лёгкий mock-сервер Jira Server / Data Center REST API v2/v3 для локальной отладки `prereviewcal gitlab-mr`, команды **Create GitLab Merge Request…** в VS Code и пакетной проверки статусов задач.

## Поддерживаемые эндпоинты

- `GET /rest/api/2/issue/<KEY>?fields=summary,status,resolution` (и `/rest/api/3/issue/<KEY>`) — проверяет `Authorization: Bearer <JIRA_MOCK_TOKEN>` (если токен задан) и возвращает:

  ```json
  {
    "key": "NAV-10001",
    "fields": {
      "summary": "Тестовая задача для отладки PreReviewCAL MR",
      "status": { "name": "Closed", "statusCategory": { "key": "done" } },
      "resolution": { "name": "Done" }
    }
  }
  ```

  Если `resolution` пустой, возвращается `"resolution": null`. Несуществующая задача — `404`.

- `POST /rest/api/2/search` (и `/rest/api/3/search`) — пакетный поиск по JQL вида `key in (NAV-1,NAV-2)`. Требует Bearer-токен. Тело запроса поддерживает `startAt`, `maxResults` (по умолчанию 50) и `validateQuery`:
  - `validateQuery: true` — если какой-либо ключ не найден, возвращается `400` (как строгий JQL-парсер Jira);
  - `validateQuery: false`, `"none"` или отсутствие поля — возвращаются только найденные задачи.

  Ответ: `{"startAt":0,"maxResults":100,"total":2,"issues":[...]}`. JQL, отличный от `key in (...)`, возвращает `400`.

- `GET /mock/issues` — выводит текущий словарь задач в расширенном формате (см. ниже).
- `PUT /mock/issues/<KEY>` — добавляет или обновляет задачу в памяти без перезапуска контейнера. Тело:
  - `{"summary": "...", "status": "Closed", "resolution": "Done"}` — все поля необязательны, кроме `summary` для новой задачи;
  - `{"summary": "..."}` — совместимый вариант: меняется только название, статус и resolution сохраняются;
  - `"resolution": ""` — сбрасывает resolution.
- `GET /health` — проверка готовности.

## Формат `issues.json`

Файл задаётся переменной `JIRA_MOCK_ISSUES` или флагом `-issues`. Каждая запись может быть одной из двух форм.

Простая строка (прежний формат). Статус по умолчанию — `In Progress`, resolution пустой:

```json
{
  "NAV-45678": "Проверка кредитного лимита при проведении заказа"
}
```

Расширенный объект:

```json
{
  "NAV-45678": { "summary": "...", "status": "In Progress", "resolution": "" },
  "NAV-10001": { "summary": "...", "status": "Closed", "resolution": "Done" },
  "NAV-20400": { "summary": "...", "status": "Cancelled", "resolution": "Won't Do" }
}
```

Категория статуса (`statusCategory.key`) вычисляется по имени статуса:

| Статус | Категория |
|--------|-----------|
| `To Do`, `Open`, `Backlog`, `New` | `new` |
| `Done`, `Closed`, `Resolved`, `Cancelled`, `Canceled`, `Rejected` | `done` |
| любой другой | `indeterminate` |

Ключи нечувствительны к регистру. Пример файла — `issues.example.json`.

## Подключение к `docker-compose.yml` стенда

Скопируйте `tools/jira-mock/` (переименовав `issues.example.json` в `issues.json`) и добавьте сервис в `docker-compose.yml`:

```yaml
  jira-mock:
    build: ./jira-mock
    container_name: gitlab-lab-jira-mock
    restart: unless-stopped
    networks:
      - gitlab-net
    ports:
      - "127.0.0.1:8090:8090"
    environment:
      JIRA_MOCK_TOKEN: "jira-lab-token"
      JIRA_MOCK_ISSUES: "/data/issues.json"
```

Запуск:

```powershell
docker compose up -d --build jira-mock
```

Проверка:

```powershell
Invoke-RestMethod -Uri "http://127.0.0.1:8090/rest/api/2/issue/NAV-45678?fields=summary,status,resolution" `
  -Headers @{ Authorization = "Bearer jira-lab-token" }
```

Пакетный поиск:

```powershell
$body = '{"jql":"key in (NAV-45678,NAV-10001)","maxResults":100,"validateQuery":false}'
Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:8090/rest/api/2/search" `
  -ContentType "application/json" -Body $body `
  -Headers @{ Authorization = "Bearer jira-lab-token" }
```

## Настройка локального проекта

В `.prereviewcal.local.json`:

```json
{
  "navSync": {
    "databaseAlias": "NAV_DEV"
  },
  "gitlab": {
    "baseUrl": "http://localhost:8080"
  },
  "jira": {
    "baseUrl": "http://127.0.0.1:8090"
  }
}
```

Переменные окружения:

```powershell
$env:JIRA_TOKEN = "jira-lab-token"
$env:GITLAB_TOKEN = "<ваш_токен_gitlab>"
.\prereviewcal.exe gitlab-mr --dry-run
```

## Запуск тестов

```powershell
go test ./tools/jira-mock/... -count=1
```
