# Mock Jira для локального стенда

Лёгкий mock-сервер Jira Server / Data Center REST API v2/v3 для локальной отладки `prereviewcal gitlab-mr` и команды **Create GitLab Merge Request…** в VS Code.

## Поддерживаемые эндпоинты

- `GET /rest/api/2/issue/<KEY>?fields=summary` (и `/rest/api/3/issue/<KEY>`) — проверяет `Authorization: Bearer <JIRA_MOCK_TOKEN>` (если токен задан) и возвращает `{"key": "...", "fields": {"summary": "..."}}`.
- `GET /mock/issues` — выводит текущий словарь задач.
- `PUT /mock/issues/<KEY>` с телом `{"summary": "..."}` — добавляет или обновляет задачу в памяти без перезапуска контейнера.
- `GET /health` — проверка готовности.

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
Invoke-RestMethod -Uri "http://127.0.0.1:8090/rest/api/2/issue/NAV-45678?fields=summary" `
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
$env:PREREVIEWCAL_GITLAB_TOKEN = "<ваш_токен_gitlab>"
.\prereviewcal.exe gitlab-mr --dry-run
```
