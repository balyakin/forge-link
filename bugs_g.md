# ForgeLink v1 - Выявленные несоответствия и баги

## 1. Зависимости и сборка (Build & Modules)
- **Баг:** При выполнении `go build ./...` и `go test ./...` возникает ошибка `missing go.sum entry` для `gopkg.in/yaml.v3`, `modernc.org/sqlite`, `github.com/go-chi/chi/v5` и `github.com/spf13/cobra`. 
- **Ожидаемое поведение:** Все зависимости должны быть корректно зафиксированы в `go.mod` и `go.sum` (необходим `go mod tidy`).

## 2. Архитектура и циклические импорты (Import Cycle & Layer Boundaries)
- **Баг:** Проект не собирается из-за циклического импорта: `cmd/forgelink` -> `internal/cli` -> `internal/app` -> `internal/db` -> `internal/queue` -> `internal/db`.
- **Причина:** В файле `internal/queue/worker.go` интерфейс `Store` напрямую зависит от типов пакета `db` (`db.DeliveryFilter`, `db.Pagination`, `db.DeliveryPage`, `db.StatusReport`, `db.AuditEntry`). В свою очередь пакет `internal/db` импортирует `internal/queue` для возврата объектов типа `queue.Delivery`.
- **Ожидаемое поведение:** Согласно п. 7.1 ТЗ, интерфейсы `DeliveryStore`, `EventStore` и `AuditStore` должны быть определены в слое приложения (или очереди), а пакет `db` должен их реализовывать. Интерфейс `Store` в `queue` не должен зависеть от типов пакета `db`.

## 3. Обработка неизвестных и невалидных событий Webhook
- **Баг:** В `internal/app/app.go` в методе обработки вебхуков, если `events.Normalize` возвращает ошибку (например, когда не удалось определить owner/name репозитория), система сразу возвращает ошибку HTTP 400. При этом событие **не сохраняется** в базе данных.
- **Ожидаемое поведение:** Согласно п. 10.6 ТЗ: *"If owner/name cannot be determined, store the event as failed validation and return HTTP 400 with invalid_request."* И согласно п. 10.5: неизвестные события также должны сохраняться со статусом `ignored`.

## 4. Логирование редиректов HTTP клиента
- **Баг:** Политика редиректов HTTP-клиента в адаптерах (`internal/adapters/adapter.go`) ограничивает количество редиректов до 3-х, но **не логирует** конечный хост (final host) в `ResponseSummary` или `RequestSummary`, как того требует ТЗ.
- **Ожидаемое поведение:** П. 20 ТЗ: *"Default: allow up to 3 redirects for Vercel/Netlify/DigitalOcean only if Go default does; log final host but not secret URL query."* `doJSON` фиксирует только первоначальный URL.

## 5. Экранирование ответов от Generic Webhook
- **Баг:** Адаптер `generic_webhook` при ошибке (HTTP 4xx/5xx) возвращает до 2048 байт ответа провайдера в `ResponseSummary` без дополнительного скрытия (redaction).
- **Ожидаемое поведение:** Согласно п. 13.1 ТЗ: *"Non-2xx returns error with redacted response summary."*
