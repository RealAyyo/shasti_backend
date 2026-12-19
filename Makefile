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
