.PHONY: build docker-up docker-down docker-down-v docker-logs docker-logs-app \
        docker-logs-nginx docker-ps test-health test-products test-product \
        test-order test-get-order test-all load

# ── Build ─────────────────────────────────────────────────────────────────────

build:
	CGO_ENABLED=1 GOOS=linux go build -o app .

# ── Docker ────────────────────────────────────────────────────────────────────

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down

docker-down-v:
	docker compose down -v

docker-logs:
	docker compose logs -f

docker-logs-app:
	docker compose logs -f app

docker-logs-nginx:
	docker compose logs -f nginx

docker-ps:
	docker compose ps

# ── Tests (via nginx port 80) ─────────────────────────────────────────────────

BASE ?= http://localhost

test-health:
	curl -s $(BASE)/health | python3 -m json.tool

test-products:
	curl -s $(BASE)/products | python3 -m json.tool

test-product:
	curl -s $(BASE)/products/P001 | python3 -m json.tool

test-order:
	curl -s -X POST $(BASE)/orders \
	  -H "Content-Type: application/json" \
	  -d '{"customer_id":"USR-001","customer_tier":"gold","product_id":"P001","quantity":2,"payment_method":"credit_card"}' \
	  | python3 -m json.tool

test-get-order:
	@echo "Usage: make test-get-order ORDER_ID=ORD-123456"
	curl -s $(BASE)/orders/$(ORDER_ID) | python3 -m json.tool

test-all:
	./test.sh

load:
	./test.sh load
