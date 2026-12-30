COMPOSE_TEST = docker compose -f compose.test.yaml
PKG ?= ./...
RUN ?=

.PHONY: up down test-go test-web

up:
	docker compose up -d --build --wait

down:
	docker compose down

# Removes the test containers afterwards and keeps the exit status of the tests.
test-go:
	$(COMPOSE_TEST) run --rm go-test $(PKG) $(if $(RUN),-run '$(RUN)'); \
	status=$$?; $(COMPOSE_TEST) down; exit $$status

# Type check, tests and a production build of the web app.
test-web:
	$(COMPOSE_TEST) run --rm --build --no-deps web-test
