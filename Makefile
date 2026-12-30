COMPOSE_TEST = docker compose -f compose.test.yaml
COMPOSE_EVAL = EVAL_USER=$$(id -u):$$(id -g) docker compose -f compose.eval.yaml
PKG ?= ./...
RUN ?=

.PHONY: up down test-go test-web eval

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

# Asks the mock or, with a key, Claude. Claude costs money and needs a yes that is
# typed behind "make eval": one in .env or in the shell would confirm every later
# run. The traps are for Ctrl-C, which must not leave the containers behind either.
override EVAL_YES :=
ifeq ($(origin EVAL_CONFIRM) $(EVAL_CONFIRM),command line yes)
override EVAL_YES := --confirm=yes
endif
eval:
	@trap '$(COMPOSE_EVAL) down' EXIT; trap 'exit 130' INT TERM; \
	$(COMPOSE_EVAL) run --rm --build eval /app/eval $(EVAL_YES)
