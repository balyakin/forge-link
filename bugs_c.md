# ForgeLink v1 — Несоответствия ТЗ и баги

> Анализ выполнен на основе сравнения `ForgeLink_TZ_v1.md` с исходным кодом.
> Критичность: 🔴 Critical / 🟠 High / 🟡 Medium / 🟢 Low

---

## 🔴 CRITICAL

### BUG-001: Циклический импорт `db` ↔ `queue` — проект не собирается

**Файлы:** `internal/db/db.go`, `internal/queue/worker.go`

`internal/db/db.go` импортирует `forgelink/internal/queue` (типы `queue.Delivery`, `queue.Attempt`, `queue.ValidateDeliveryTransition` и др.), а `internal/queue/worker.go` импортирует `forgelink/internal/db` (типы `db.DeliveryFilter`, `db.Pagination`, `db.StatusReport`, `db.AuditEntry`).

```
go build ./...:
imports forgelink/internal/db from app.go
imports forgelink/internal/queue from db.go
imports forgelink/internal/db from worker.go: import cycle not allowed
```

**ТЗ §7.1:** Границы слоёв должны исключать циклические зависимости; интерфейсы `DeliveryStore`, `EventStore`, `AuditStore` должны быть определены в пакете-потребителе, а `db` — реализовывать их. Типы фильтров и пагинации должны быть в пакете `db` или общем пакете, но не создавать цикл.

---

## 🟠 HIGH

### BUG-002: Доставки в состоянии `running` теряются после перезапуска

**Файл:** `internal/queue/worker.go`

`AcquireNextDeliveries` выбирает только `state = 'pending'`. Если процесс падает в момент, когда доставка находится в `running`, она навсегда остаётся в `running` и никогда не будет обработана повторно.

Для DigitalOcean есть `resumeDigitalOceanPolling`, но для всех остальных адаптеров (generic_webhook, vercel, netlify) такого механизма нет.

**ТЗ §21.3:** «Process restart must continue pending deliveries.» Доставки в `running` должны либо возвращаться в `pending` при старте, либо обрабатываться отдельно.

---

### BUG-003: Проверка HTTP-метода в `handleWebhook` — мёртвый код → нестандартный 405

**Файл:** `internal/server/server.go:161-164`

```go
func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {   // НИКОГДА не выполняется
        writeError(...)
```

Chi регистрирует маршрут через `r.Post(...)`, поэтому до хендлера доходят только POST-запросы. Запросы с другим методом chi отклоняет сам с HTTP 405 и plain-text телом, минуя `handleWebhook` полностью.

**ТЗ §17.4:** Все 4xx/5xx ответы должны использовать стандартный JSON-формат с полем `error.request_id`. Текущий 405 от chi возвращает `Method Not Allowed\n` без JSON.

---

### BUG-004: `payload_too_large` возвращается при любой ошибке чтения тела

**Файл:** `internal/server/server.go:184-188`

```go
body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
if err != nil {
    writeError(w, r, app.NewError("payload_too_large", "...", http.StatusRequestEntityTooLarge, nil))
    return
}
```

`io.ReadAll` может вернуть ошибку из-за разрыва соединения, таймаута и пр. — не только из-за превышения лимита. В таких случаях клиент получает 413 вместо корректного 5xx.

**Исправление:** Проверять на `*http.MaxBytesError` (Go 1.19+) перед установкой кода 413.

---

### BUG-005: `X-Forwarded-For` с невалидным IP не пишет audit-запись `invalid_forwarded_ip_header`

**Файл:** `internal/server/server.go:443-456`

```go
first := strings.TrimSpace(strings.Split(xff, ",")[0])
if ip := net.ParseIP(first); ip != nil {
    return first
}
// молчаливо игнорирует — audit-записи нет
```

**ТЗ §11.2:** «If forwarded headers are malformed, ignore them and write audit warning `invalid_forwarded_ip_header`.» Audit-запись отсутствует.

---

## 🟡 MEDIUM

### BUG-006: `doctor` показывает только количество workflow, но не warnings/blockers линтера

**Файл:** `internal/cli/doctor.go:62-63`

```go
report, _ := actionslint.Lint(".")
fmt.Fprintf(cmd.OutOrStdout(), "OK   actions workflows scanned: %d\n", len(report.Workflows))
```

Линтер выполняется, результаты вычислены, но предупреждения и блокеры не выводятся.

**ТЗ §16.3 Doctor:** «Actions workflows found and lint summary shown.» — Summary не выводится.

---

### BUG-007: `doctor --diff-from` не поддерживает Basic Auth → 401 при включённой защите

**Файл:** `internal/cli/doctor.go:94-95`

```go
resp, err := client.Get(strings.TrimRight(base, "/") + "/api/v1/config/summary")
```

GET-запрос идёт без заголовка `Authorization`. Если на экземпляре включён Basic Auth, сервер вернёт 401 и сравнение не произойдёт.

**ТЗ §16.3:** `forgelink doctor --config new.yml --diff-from http://localhost:8080` должна работать в реальных условиях. Нужна поддержка `--username` / `--password` или передача через переменную окружения.

---

### BUG-008: `--no-color` флаг объявлен но нигде не используется

**Файл:** `internal/cli/root.go:40`

```go
cmd.PersistentFlags().BoolVar(&noColor, "no-color", false, "disable ANSI colors")
```

Переменная `noColor` объявлена в `root.go` как `var noColor bool` и нигде не применяется. Никакой цветовой раскраски нет.

**ТЗ §16.3:** «Use ANSI colors only when stdout is an interactive terminal. Support `NO_COLOR` and `--no-color`.» Ни цвета, ни их отключение не реализованы.

---

### BUG-009: `events_total` в Prometheus-метриках имеет тип GAUGE вместо COUNTER

**Файл:** `internal/app/app.go:354`

```go
fmt.Fprintf(&b, "# TYPE forgelink_%s gauge\nforgelink_%s %v\n", key, key, m[key])
```

Все метрики (включая `forgelink_events_total`) объявляются как `gauge`. `events_total` — монотонно возрастающий счётчик и должен быть COUNTER.

**ТЗ §29.2:** Prometheus text exposition format предполагает корректные типы метрик.

---

### BUG-010: В Prometheus-метриках отсутствуют строки `# HELP`

**Файл:** `internal/app/app.go:349-358`

Стандарт Prometheus text format требует строки `# HELP metric_name description`. В текущей реализации они отсутствуют. Grafana и Prometheus могут отображать метрики без описания, но это нарушение формата и затрудняет импорт `examples/grafana-dashboard.json`.

---

### BUG-011: `audit export` выгружает максимум 200 записей

**Файл:** `internal/cli/audit.go:29`

```go
items, err := store.ListAudit(context.Background(), db.Pagination{Page: 1, Limit: 200})
```

Лимит жёстко зашит. При большом audit log остаток записей не выгружается. Нет пагинации через страницы, нет поддержки флага `--limit`.

**ТЗ §16.11:** «Exports audit log rows as newline-delimited JSON or a JSON array.» Подразумевается экспорт всех строк.

---

### BUG-012: Ответы на list-запросы API не содержат поле `total`

**Файл:** `internal/db/db.go` — `EventPage`, `DeliveryPage`

```go
type EventPage struct {
    Items []*events.Event `json:"items"`
    Page  int             `json:"page"`
    Limit int             `json:"limit"`
    // нет Total
}
```

Клиент не может определить общее число страниц без дополнительного запроса.

**ТЗ §17.3:** Пагинация с `?page=1&limit=50` подразумевает, что клиент должен знать, есть ли следующие страницы.

---

### BUG-013: `GlobMatch` — паттерн `src/**/file.yml` работает некорректно

**Файл:** `internal/events/filters.go:92-99`

```go
if strings.Contains(pattern, "**/") {
    parts := strings.Split(pattern, "**/")
    if len(parts) == 2 {
        if ok, _ := path.Match(parts[1], path.Base(value)); ok {
            return true
        }
    }
}
```

`strings.Split("src/**/deploy.yml", "**/")` → `["src/", "deploy.yml"]`. Часть `"src/"` игнорируется. Паттерн `src/**/deploy.yml` будет ошибочно совпадать с `any_dir/deploy.yml`, игнорируя требование `src/` в начале.

**ТЗ §12.2:** Реализация glob должна корректно поддерживать `**`.

---

### BUG-014: Отсутствует обязательный набор интеграционных тестов (§22.2)

В проекте нет интеграционных тестов, которые прямо перечислены в ТЗ:

- Forgejo push webhook → generic webhook вызван один раз → event completed
- Invalid signature → 401 → provider не вызван
- Дублирующийся delivery ID → provider вызван только один раз
- Branch mismatch → event ignored
- Provider 500 → retry scheduled
- Provider 400 → no retry, delivery failed
- Forgejo status reporter: pending → success через fake Forgejo API
- Pending delivery переживает перезапуск
- Manual replay создаёт linked delivery
- Dashboard Basic Auth защищает при включении
- Webhook endpoint возвращает 503 при недоступности SQLite
- Concurrent workers не обрабатывают одну доставку дважды
- и др. (§22.2, пункты 1-22)

---

### BUG-015: Отсутствуют fuzz-тесты `FuzzForgejoWebhook`

**ТЗ §22.2:** «Add `FuzzForgejoWebhook` for webhook JSON parsing and event normalization. Seed fuzz tests with push, tag push, pull request, ping, malformed JSON and unknown event payloads.»

Ни одного fuzz-теста в проекте нет.

---

### BUG-016: `matchDeliveries` использует `context.Background()` для audit-записей

**Файл:** `internal/app/app.go:233`

```go
_ = a.audit(context.Background(), event.ID, "system", "rule_engine", "warn", warning, ...)
```

При отмене запроса (таймаут, разрыв соединения) audit-записи всё равно будут сделаны. Проблема не в этом — здесь `context.Background()` оправдан. Но для audit-записей в `matchDeliveries` не передаётся `request_id`, который есть в контексте вышестоящего `ProcessPayload`.

**ТЗ §29.1:** Все request-scoped логи и audit должны содержать `request_id`.

---

## 🟢 LOW

### BUG-017: `config.ApplyDefaults` скрывает невалидные значения до валидации

**Файл:** `internal/config/load.go:98-112`

`ApplyDefaults` запускается ДО `Validate`. Если пользователь пишет `max_attempts: 0` или `timeout_seconds: 0`, defaults переопределяют их до валидации, и ошибка `max_attempts must be at least 1` не срабатывает — несмотря на то что `0` явно задан.

**ТЗ §8.3:** Невалидные значения должны вызывать ошибку валидации.

---

### BUG-018: `httpClient` с redirect не логирует финальный хост

**Файл:** `internal/adapters/adapter.go:104-118`

При следовании редиректам запись в `request_summary` содержит только исходный URL (`RedactURL(targetURL)`), финальный хост не логируется.

**ТЗ §20.12:** «log final host but not secret URL query.»

---

### BUG-019: `processDelivery` использует текущий `MaxAttempts` из конфига, а не из записи доставки

**Файл:** `internal/queue/worker.go:196-197`

```go
policy := PolicyFromDestination(*dest)
if retryable && attemptNumber < policy.MaxAttempts {
```

`policy.MaxAttempts` берётся из текущей конфигурации, а не из `delivery.MaxAttempts` (которое хранится в БД). Если конфиг изменился между попытками, применяется новое значение. Доставка могла быть создана с `max_attempts: 10`, а обработана с текущим `max_attempts: 3`.

---

### BUG-020: `redactEnvName` возвращает строку `VAR_NAME (env)` вместо маскировки значения

**Файл:** `internal/config/redact.go:46-50`

```go
func redactEnvName(value string) string {
    if value == "" {
        return ""
    }
    return value + " (env)"
}
```

Функция не скрывает имя переменной, а добавляет суффикс. Это не redaction — имя env-переменной остаётся видимым. Для `doctor --diff-from` это означает, что сравнение ключей будет ломаться из-за суффикса: живой инстанс вернёт `FORGEJO_TOKEN_HOME (env)`, а локальный конфиг даст то же самое — это случайно работает, но семантически неправильно.

---

### BUG-021: `simulate push` всегда устанавливает `X-Forgejo-Event: push`

**Файл:** `internal/cli/simulate.go:55-58`

```go
headers.Set("X-Forgejo-Event", "push")
headers.Set("X-Forgejo-Delivery", "simulate-"+repoID)
```

Если передать payload тег-пуша или pull_request, команда всё равно отправляет его с заголовком `push`. В normalize-логике это может быть скорректировано по `ref`, но `pull_request` события будут некорректно обработаны.

---

### BUG-022: `db prune --dry-run` не считает deliveries, attempts, status_reports

**Файл:** `internal/db/db.go:538-547`

```go
queries := map[string]string{
    "events":    "SELECT COUNT(*) FROM events WHERE received_at < ?",
    "audit_log": "SELECT COUNT(*) FROM audit_log WHERE event_id IS NULL AND created_at < ?",
}
```

В режиме `--dry-run` показывается только количество событий и orphan audit записей. Не считаются связанные deliveries, delivery_attempts и status_reports, которые будут удалены CASCADE. Пользователь не видит реального объёма удаляемых данных.

---

### BUG-023: `AcquireNextDeliveries` обходит `ValidateDeliveryTransition`

**Файл:** `internal/db/db.go:272-315`

Прямой UPDATE без вызова `ValidateDeliveryTransition` для перехода `pending → running`. При нормальных условиях это допустимо, но нарушает инвариант — в остальном коде все переходы проходят через валидацию.

---

### BUG-024: `Prune` не откатывает транзакцию при ошибке второго DELETE

**Файл:** `internal/db/db.go:556-564`

```go
if _, err := tx.ExecContext(ctx, "DELETE FROM events WHERE received_at < ?", cutoff); err != nil {
    _ = tx.Rollback()
    return nil, err
}
if _, err := tx.ExecContext(ctx, "DELETE FROM audit_log WHERE event_id IS NULL AND created_at < ?", cutoff); err != nil {
    _ = tx.Rollback()
    return nil, err
}
return counts, tx.Commit()
```

На первый взгляд корректно, но функция возвращает `counts` (посчитанные до транзакции), даже если второй DELETE падает и откатывается. `counts` становятся некорректными (показывают данные, которые не были удалены). Нужно возвращать `nil` вместо `counts` при ошибке.

---

### BUG-025: `apiReplay` не включает source IP в audit-метаданные

**Файл:** `internal/server/server.go:311-316`

```go
actorID := "local"
if user, _, ok := r.BasicAuth(); ok && user != "" {
    actorID = user
}
delivery, err := s.App.TriggerManualReplay(r.Context(), ..., app.AuditActor{Type: "api", ID: actorID}, true)
```

**ТЗ §20.23:** «For unauthenticated local API requests, use `local` as `actor_id` and include source IP in `metadata_json`.» Source IP в metadata не передаётся.

---

### BUG-026: `validate_test.go` и `adapters_test.go` запускаются, остальные пакеты не билдятся

Из-за циклического импорта (BUG-001) тесты из `internal/queue`, `internal/app`, `internal/server`, `internal/cli` не могут быть запущены. Только `events`, `config`, `webhooks`, `adapters` проходят `go test`.

**ТЗ §25 Engineering criteria:** «`go test ./...` passes» — не выполняется.

---

## Итог

| Критичность | Количество |
|-------------|-----------|
| 🔴 Critical | 1 |
| 🟠 High     | 4 |
| 🟡 Medium   | 11 |
| 🟢 Low      | 10 |
| **Итого**   | **26** |

Самый приоритетный баг — **BUG-001** (циклический импорт): без его устранения проект не собирается и все остальные баги не проверяемы на практике.
