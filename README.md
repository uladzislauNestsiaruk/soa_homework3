# Flight Booking System — gRPC + Redis

Распределённая система бронирования авиабилетов из двух микросервисов, взаимодействующих по gRPC, с кешированием в Redis.

## Архитектура

```
Client (REST) → Booking Service → (gRPC) → Flight Service
                      ↓                          ↓
                 PostgreSQL               PostgreSQL + Redis Sentinel
```

- **Booking Service** — REST API для клиентов, управление бронированиями. Порт `8080`.
- **Flight Service** — gRPC API для межсервисного взаимодействия, управление рейсами и местами. Порт `50051`.
- **Redis Sentinel** — кластер из мастера, реплики и 3 сентинелов для отказоустойчивого кеширования.

## Быстрый старт

```bash
docker-compose up --build
```

Все сервисы, базы данных и Redis поднимаются одной командой. Миграции применяются автоматически при старте каждого сервиса.

## ER-диаграмма (3NF)

```mermaid
erDiagram
    FLIGHTS {
        bigserial id PK
        varchar(10) flight_number
        varchar(100) airline
        varchar(3) origin
        varchar(3) destination
        timestamptz departure_time
        timestamptz arrival_time
        int total_seats "CHECK > 0"
        int available_seats "CHECK >= 0, <= total_seats"
        decimal(10_2) price "CHECK > 0"
        varchar(20) status "SCHEDULED|DEPARTED|CANCELLED|COMPLETED"
        timestamptz created_at
        timestamptz updated_at
    }

    SEAT_RESERVATIONS {
        bigserial id PK
        bigint flight_id FK
        varchar(100) booking_id UK
        int seat_count "CHECK > 0"
        varchar(20) status "ACTIVE|RELEASED|EXPIRED"
        timestamptz created_at
        timestamptz updated_at
    }

    BOOKINGS {
        uuid id PK
        varchar(100) user_id
        bigint flight_id
        varchar(200) passenger_name
        varchar(200) passenger_email
        int seat_count "CHECK > 0"
        decimal(10_2) total_price "CHECK > 0"
        varchar(20) status "CONFIRMED|CANCELLED"
        timestamptz created_at
        timestamptz updated_at
    }

    FLIGHTS ||--o{ SEAT_RESERVATIONS : "has"
    BOOKINGS ||--|| SEAT_RESERVATIONS : "corresponds to"
```

**3NF обоснование:**
- Каждая таблица имеет первичный ключ.
- Все неключевые атрибуты зависят только от первичного ключа (нет частичных зависимостей).
- Нет транзитивных зависимостей — данные аэропортов хранятся как IATA-коды (атомарные значения), данные пассажира неразрывно связаны с бронированием.
- `UNIQUE(flight_number, departure_time::date)` — комбинация номера рейса и даты вылета уникальна.
- `booking_id` в `seat_reservations` уникален — одному бронированию соответствует ровно одна резервация.
- CHECK-ограничения: `total_seats > 0`, `available_seats >= 0`, `available_seats <= total_seats`, `price > 0`, `seat_count > 0`, `total_price > 0`.

## REST API (Booking Service)

### Поиск рейсов

```
GET /flights?origin=SVO&destination=LED&date=2026-04-01
```

Параметры `origin` и `destination` обязательны, `date` опционален. Возвращает рейсы со статусом `SCHEDULED`.

**Пример:**
```bash
curl "http://localhost:8080/flights?origin=SVO&destination=LED&date=2026-04-01"
```

### Получение рейса

```
GET /flights/{id}
```

**Пример:**
```bash
curl http://localhost:8080/flights/1
```

### Создание бронирования

```
POST /bookings
```

**Тело запроса:**
```json
{
  "user_id": "user123",
  "flight_id": 1,
  "passenger_name": "Иванов Иван",
  "passenger_email": "ivanov@example.com",
  "seat_count": 2
}
```

**Флоу:**
1. `GetFlight` — получить информацию о рейсе и цену.
2. `ReserveSeats` — атомарно зарезервировать места.
3. Зафиксировать `total_price = seat_count * flight.price`.
4. Создать бронирование со статусом `CONFIRMED`.

**Пример:**
```bash
curl -X POST http://localhost:8080/bookings \
  -H "Content-Type: application/json" \
  -d '{"user_id":"user1","flight_id":1,"passenger_name":"Иванов Иван","passenger_email":"ivan@example.com","seat_count":2}'
```

### Получение бронирования

```
GET /bookings/{id}
```

### Отмена бронирования

```
POST /bookings/{id}/cancel
```

Освобождает зарезервированные места через `ReleaseReservation`, меняет статус на `CANCELLED`.

### Список бронирований пользователя

```
GET /bookings?user_id=user123
```

## gRPC API (Flight Service)

Контракт определён в `proto/flight/flight.proto`.

| Метод              | Описание                                       |
|--------------------|-------------------------------------------------|
| SearchFlights      | Поиск рейсов по маршруту и дате                |
| GetFlight          | Получение рейса по ID                           |
| ReserveSeats       | Резервирование мест (атомарно)                 |
| ReleaseReservation | Отмена резервации (возврат мест)               |

**gRPC error codes:**
- `NOT_FOUND` — рейс или резервация не найдены.
- `RESOURCE_EXHAUSTED` — недостаточно свободных мест.
- `INVALID_ARGUMENT` — невалидные параметры запроса.
- `FAILED_PRECONDITION` — рейс не в статусе SCHEDULED.
- `UNAUTHENTICATED` — отсутствует или невалидный API-ключ.

## Реализованные требования

### 1-4 балла — базовая архитектура

1. **gRPC-контракт Flight Service** — `.proto` файл с `Timestamp`, `enum` для статусов, стандартными gRPC error codes. Кодогенерация через `protoc`.
2. **ER-диаграмма в 3NF** — три сущности с CHECK-ограничениями и уникальными индексами.
3. **PostgreSQL + реализация** — две отдельные БД, миграции через `golang-migrate`, полная реализация REST и gRPC API.
4. **Межсервисное взаимодействие** — Booking Service вызывает Flight Service по gRPC (GetFlight → ReserveSeats → create booking).

### 5-7 баллов — транзакции, аутентификация, кеширование

5. **Транзакционная целостность:**
   - `ReserveSeats`: `SELECT FOR UPDATE` + уменьшение `available_seats` + создание `SeatReservation` в одной транзакции.
   - `ReleaseReservation`: возврат мест + обновление статуса в одной транзакции.
   - Booking Service: если `ReserveSeats` упал — бронирование не создаётся. Если создание записи в БД упало — вызывается `ReleaseReservation`.

6. **Аутентификация (API Key):**
   - API-ключ передаётся в gRPC metadata (`x-api-key`).
   - Flight Service проверяет ключ через server-side interceptor.
   - При невалидном ключе — `UNAUTHENTICATED`.
   - Ключ конфигурируется через переменную окружения `API_KEY`.

7. **Redis кеширование (Cache-Aside):**
   - Кешируются: данные рейса (`flight:{id}`, TTL 7 мин), результаты поиска (`search:{origin}:{destination}:{date}`, TTL 7 мин).
   - При мутациях (`ReserveSeats`, `ReleaseReservation`) кеш инвалидируется.
   - Логи `CACHE HIT`/`CACHE MISS`/`CACHE INVALIDATED`.

### 8-10 баллов — отказоустойчивость

8. **Retry с exponential backoff:**
   - Максимум 3 попытки.
   - Backoff: 100ms → 200ms → 400ms.
   - Retry только для `UNAVAILABLE`, `DEADLINE_EXCEEDED`.
   - Без retry для `INVALID_ARGUMENT`, `NOT_FOUND`, `RESOURCE_EXHAUSTED`.
   - **Идемпотентность** `ReserveSeats`: `booking_id` как ключ идемпотентности. Повторный вызов с тем же `booking_id` возвращает существующую резервацию.

9. **Redis Sentinel:**
   - Redis Master + Replica + 3 Sentinel (кворум 2).
   - Приложение использует `redis.NewFailoverClient` с поддержкой Sentinel.

10. **Circuit Breaker:**
    - Реализован как gRPC `UnaryClientInterceptor`.
    - Три состояния: `CLOSED` → `OPEN` → `HALF_OPEN`.
    - При `OPEN` — клиент получает `503 Service Unavailable` без реального вызова.
    - Параметры из env: `CB_FAILURE_THRESHOLD` (порог ошибок, default 5), `CB_TIMEOUT` (таймаут, default 15s).
    - В логах видны переходы между состояниями.

## Структура проекта

```
├── docker-compose.yml
├── go.mod
├── proto/
│   └── flight/
│       └── flight.proto          # gRPC контракт
├── flight-service/
│   ├── Dockerfile
│   ├── cmd/main.go               # Точка входа
│   ├── internal/
│   │   ├── server/server.go      # gRPC server реализация
│   │   ├── repository/repository.go  # PostgreSQL репозиторий
│   │   ├── cache/redis.go        # Redis Cache-Aside
│   │   └── interceptor/auth.go   # gRPC auth interceptor
│   └── migrations/
│       ├── 000001_init.up.sql
│       ├── 000001_init.down.sql
│       ├── 000002_seed.up.sql    # Тестовые данные
│       └── 000002_seed.down.sql
├── booking-service/
│   ├── Dockerfile
│   ├── cmd/main.go               # Точка входа
│   ├── internal/
│   │   ├── handler/handler.go    # REST handlers
│   │   ├── grpcclient/client.go  # gRPC клиент к Flight Service
│   │   ├── repository/repository.go  # PostgreSQL репозиторий
│   │   └── middleware/
│   │       ├── circuitbreaker.go # Circuit Breaker interceptor
│   │       └── retry.go          # Retry interceptor
│   └── migrations/
│       ├── 000001_init.up.sql
│       └── 000001_init.down.sql
└── README.md
```

## Переменные окружения

### Flight Service

| Переменная           | Default                                           | Описание                    |
|----------------------|---------------------------------------------------|-----------------------------|
| DATABASE_URL         | postgres://flight:flight@flight-db:5432/flight... | PostgreSQL connection string |
| GRPC_PORT            | 50051                                             | Порт gRPC сервера           |
| API_KEY              | supersecretkey                                    | API-ключ для аутентификации |
| REDIS_SENTINEL_ADDRS | redis-sentinel-1:26379,...                        | Адреса Sentinel             |
| REDIS_MASTER_NAME    | mymaster                                          | Имя Redis master            |
| MIGRATIONS_PATH      | file:///migrations                                | Путь к миграциям            |

### Booking Service

| Переменная           | Default                      | Описание                      |
|----------------------|------------------------------|-------------------------------|
| DATABASE_URL         | postgres://booking:...       | PostgreSQL connection string   |
| HTTP_PORT            | 8080                         | Порт HTTP сервера             |
| FLIGHT_SERVICE_ADDR  | flight-service:50051         | Адрес Flight Service          |
| API_KEY              | supersecretkey               | API-ключ для аутентификации   |
| CB_FAILURE_THRESHOLD | 5                            | Порог ошибок Circuit Breaker  |
| CB_TIMEOUT           | 15s                          | Таймаут Circuit Breaker       |
| RETRY_MAX_ATTEMPTS   | 3                            | Макс. попыток retry           |
| RETRY_BASE_DELAY     | 100ms                        | Базовая задержка retry        |

## Тестовые данные

При старте автоматически добавляются тестовые рейсы:

| Рейс    | Маршрут     | Дата       | Мест | Цена    |
|---------|-------------|------------|------|---------|
| SU1234  | SVO → LED   | 2026-04-01 | 180  | 5500.00 |
| SU1235  | LED → SVO   | 2026-04-01 | 180  | 5500.00 |
| S72001  | DME → LED   | 2026-04-01 | 160  | 4800.00 |
| DP405   | VKO → LED   | 2026-04-01 | 189  | 2990.00 |
| SU1500  | SVO → AER   | 2026-04-02 | 200  | 7200.00 |
| N4101   | SVO → AER   | 2026-04-02 | 180  | 6500.00 |

## Примеры использования

```bash
# Поиск рейсов SVO → LED на 2026-04-01
curl "http://localhost:8080/flights?origin=SVO&destination=LED&date=2026-04-01"

# Получить рейс по ID
curl http://localhost:8080/flights/1

# Создать бронирование
curl -X POST http://localhost:8080/bookings \
  -H "Content-Type: application/json" \
  -d '{"user_id":"user1","flight_id":1,"passenger_name":"Иванов Иван","passenger_email":"ivan@example.com","seat_count":2}'

# Посмотреть бронирование (подставить ID из ответа выше)
curl http://localhost:8080/bookings/<booking-id>

# Отменить бронирование
curl -X POST http://localhost:8080/bookings/<booking-id>/cancel

# Список бронирований пользователя
curl "http://localhost:8080/bookings?user_id=user1"
```

## Технологии

- **Go 1.22** — язык реализации
- **gRPC + Protocol Buffers** — межсервисное взаимодействие
- **PostgreSQL 16** — хранение данных (отдельная БД для каждого сервиса)
- **Redis 7 + Sentinel** — отказоустойчивое кеширование
- **golang-migrate** — миграции БД
- **Docker + Docker Compose** — контейнеризация и оркестрация
