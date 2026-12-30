COMPOSE_EVAL = EVAL_USER=$$(id -u):$$(id -g) docker compose -f compose.eval.yaml
# Which Go tests to run, for "make test-go".
PKG ?= ./...
RUN ?=
export PKG RUN

.PHONY: up down test test-go test-web test-e2e eval

up:
	docker compose up -d --build --wait

down:
	docker compose down

# All tests, or one part of them. Each run has its own containers and removes them.
test:
	@sh scripts/test.sh

test-go:
	@sh scripts/test.sh go

# Type check, tests and a production build of the web app.
test-web:
	@sh scripts/test.sh web

# The whole flow in a browser, with the mock model.
test-e2e:
	@sh scripts/test.sh e2e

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
