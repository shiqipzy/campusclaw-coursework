GO ?= go
NPM ?= npm
PYTHON ?= python3
PROJECT ?= campusclaw_check
PORT ?= 18083
COMPOSE = docker compose -p $(PROJECT) -f compose.yaml -f compose.test.yaml

.PHONY: check check-security build check-unit check-coursework

check: check-unit check-coursework

check-unit:
	$(GO) vet ./...
	$(GO) test -cover ./...
	$(NPM) --prefix frontend ci --ignore-scripts
	$(NPM) --prefix frontend run build

check-coursework:
	@if [ "$(PROJECT)" = campusclaw_live ] || [ "$(PORT)" = 18084 ]; then echo 'Use a separate Compose project and port for tests that create data.'; exit 1; fi
	WEB_PORT=$(PORT) $(COMPOSE) up -d --build --wait --scale embeddings=0
	$(PYTHON) apitest/coursework.py --project $(PROJECT) --base-url http://127.0.0.1:$(PORT)

check-security:
	gitleaks git --redact
	gitleaks dir --redact frontend/dist
	govulncheck ./...
	$(NPM) --prefix frontend audit --audit-level=high

build:
	APP_REVISION=$$(git rev-parse HEAD) docker compose build
