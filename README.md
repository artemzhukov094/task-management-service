# Task Management Service

REST API для управления задачами и командной работой. Стек: Go, MySQL, Redis, Docker Compose. Приглашения отправляются через отдельный mock email service, защищённый circuit breaker.

## Быстрый старт

```powershell
Copy-Item .env.example .env
# Замените JWT_SECRET в .env.
docker compose up --build
```

API доступен на `http://localhost:8080`, метрики на `/metrics`, проверки состояния на `/health/live` и `/health/ready`.

Если email-сервис недоступен, участник всё равно добавляется в команду, а API отвечает `202 Accepted` с предупреждением. После трёх ошибок circuit breaker открывается на `BREAKER_TIMEOUT`, затем пропускает один half-open запрос.

## Основные endpoints

| Метод | Путь | Назначение |
|---|---|---|
| POST | `/api/v1/register` | Регистрация |
| POST | `/api/v1/login` | Получение JWT |
| POST | `/api/v1/teams` | Создание команды |
| GET | `/api/v1/teams` | Команды пользователя |
| POST | `/api/v1/teams/{id}/invite` | Добавление участника |
| POST | `/api/v1/tasks` | Создание задачи |
| GET | `/api/v1/tasks?team_id=1&status=todo&assignee_id=5&limit=20&offset=0` | Фильтрация задач |
| PUT | `/api/v1/tasks/{id}` | Изменение полей задачи с аудитом |
| GET | `/api/v1/tasks/{id}/history` | История изменений |

Защищённые endpoints принимают `Authorization: Bearer <token>`.

## Локальная разработка

```powershell
$env:JWT_SECRET = "local-dev-secret"
go test ./...
go test -cover ./internal/service
go test -tags=integration ./internal/repository
go run ./cmd/api
```

`PUT /api/v1/tasks/{id}` принимает любое непустое сочетание полей `title`, `description`, `status`, `priority`, `assignee_id`, `due_at`. Значения `null` для `assignee_id` и `due_at` снимают назначение и срок.
