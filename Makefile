.PHONY: up down api web test test-api test-web lint

up:
	docker compose up -d postgres redis prometheus

down:
	docker compose down

api:
	go run ./apps/api

web:
	cd apps/web && npm run dev

test-api:
	go test ./... -v

test-web:
	cd apps/web && npm test -- --run

test: test-api test-web
