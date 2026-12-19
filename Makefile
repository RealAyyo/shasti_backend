.PHONY: env up down test integration load

env: .env
.env:
	@umask 077; set -e; { \
		for key in POSTGRES_PASSWORD CENTRIFUGO_API_KEY CENTRIFUGO_SECRET; do \
			value=$$(openssl rand -hex 32); echo "$$key=$$value"; \
		done; \
	} > .env.tmp; mv .env.tmp .env

up: env
	docker compose up --build -d

down:
	docker compose down

test:
	go test -race ./...

integration: env
	sh deploy/local.sh integration

load: env
	sh deploy/local.sh load

PROD = docker compose -p shasti_prod --env-file .env.prod -f compose.prod.yaml $(if $(wildcard secrets/firebase.json),-f compose.fcm.yaml)

.PHONY: prod-env prod-check prod-up prod-ps prod-logs prod-backup prod-test

prod-env:
	sh deploy/prod/env.sh

prod-check:
	$(PROD) config --quiet

prod-up: prod-check
	$(PROD) up --build -d
	$(PROD) ps

prod-ps:
	$(PROD) ps -a

prod-logs:
	$(PROD) logs --tail=100 -f

prod-backup:
	$(PROD) exec -T -u postgres backup sh /opt/shasti/backup.sh once

prod-test:
	python3 tools/check-prod.py --games $(or $(GAMES),3)
