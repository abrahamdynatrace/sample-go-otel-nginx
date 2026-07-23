# sample-go-otel-nginx

Sample Go order-service instrumented with **OpenTelemetry**, fronted by **nginx**, backed by **PostgreSQL** — designed to demonstrate distributed tracing and **request attributes** in **Dynatrace** (via OneAgent's OpenTelemetry span sensor).

## Architecture

```
Client → nginx (:80) → Go app (:8080, sample-order-service) → PostgreSQL (:5432)
```

- **nginx** — reverse proxy on `:80`, forwards W3C trace headers (`traceparent` / `tracestate` / `baggage`).
- **Go app** — business logic on `:8080`. Dynamically linked (`CGO_ENABLED=1`) so Dynatrace OneAgent can inject. Emits OpenTelemetry spans for HTTP, payment, and DB operations.
- **PostgreSQL** — order store (`orderdb`), seeded via `init.sql`.

## Prerequisites

- Docker + Docker Compose (V2 plugin recommended)
- (Optional) Dynatrace OneAgent (full-stack) on the host for tracing

## Run

```bash
docker compose up --build -d
docker compose ps
```

nginx is exposed on port **80**. The Go app is not published to the host — only nginx reaches it.

## Test

```bash
./test.sh                 # via nginx (localhost:80)
PORT=8080 ./test.sh       # bypass nginx, straight to the Go app
```

## Endpoints

| Method | Path | Description |
|---|---|---|
| GET | `/health` | Health check |
| GET | `/products` | List products |
| GET | `/products/{id}` | Get one product |
| POST | `/orders` | Create an order |
| GET | `/orders/{id}` | Get one order |

## Dynatrace notes

- Business attributes are emitted on a dedicated **`order.finalize`** span with all values set **at span start** (`trace.WithAttributes`) so OneAgent can promote them to **request attributes**.
- Enable the OneAgent **OpenTelemetry Go span sensor** (`[Opt-In]`) for in-process capture.
- OTLP network export is **off by default** (`DT_OTLP_EXPORT=false`) to avoid a duplicate UNIFIED service; the OneAgent span sensor captures spans in-process.

## Configuration (env)

| Var | Default | Purpose |
|---|---|---|
| `DB_HOST` / `DB_PORT` / `DB_USER` / `DB_PASSWORD` / `DB_NAME` | postgres / 5432 / postgres / … / orderdb | PostgreSQL connection |
| `DT_OTLP_EXPORT` | `false` | Enable OTLP network export |
| `DT_OTLP_ENDPOINT` | `http://localhost:14499` | OTLP endpoint (when export enabled) |
| `DT_API_TOKEN` | — | Direct-to-cluster token (optional) |
| `SERVICE_NAME` | sample-order-service | Service name |
| `PORT` | 8080 | App listen port |

> The PostgreSQL password in `docker-compose.yml` is a throwaway demo credential — replace it for any real deployment.
