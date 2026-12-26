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

.PHONY: admin-key
admin-key: env
	@set -eu; test ! -L .env; chmod 600 .env; \
		if ! grep -q '^ADMIN_KEY=' .env; then \
			key=$$(openssl rand -hex 32); printf '\nADMIN_KEY=%s\n' "$$key" >> .env; \
		fi

down:
	docker compose down

test:
	go test -race ./...

integration: env
	sh deploy/local.sh integration

load: env
	sh deploy/local.sh load

PROD = docker compose -p shasti_prod --env-file .env.prod -f compose.prod.yaml $(if $(wildcard secrets/firebase.json),-f compose.fcm.yaml) $(if $(wildcard secrets/mail/enabled),-f compose.mail.yaml)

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

.PHONY: mail-prepare mail-up mail-logs

mail-prepare:
	@sh deploy/mail/prepare.sh

mail-up:
	@test -s secrets/mail/dkim.key && test -s secrets/mail/smtp.crt || { echo "Run make mail-prepare first"; exit 1; }
	@touch secrets/mail/enabled
	$(MAKE) prod-check
	$(MAKE) mail-start

.PHONY: mail-start
mail-start:
	$(PROD) up -d --build postfix
	$(PROD) up -d api

mail-logs:
	$(PROD) logs --tail=80 -f postfix
