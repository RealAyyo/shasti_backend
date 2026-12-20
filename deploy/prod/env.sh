#!/bin/sh
# Generate once in the project directory. A failed or concurrent run must
# never overwrite the credentials for an existing PostgreSQL volume.
set -eu
umask 077
file=.env.prod
if [ -L "$file" ]; then
    echo "$file must not be a symlink" >&2
    exit 1
fi
if [ -f "$file" ]; then
    chmod 600 "$file"
    exit 0
fi
tmp=$(mktemp .env.prod.XXXXXXXX)
trap 'rm -f -- "$tmp"' EXIT
for key in POSTGRES_ADMIN_PASSWORD SHASTI_DB_PASSWORD PROD_CENTRIFUGO_API_KEY PROD_CENTRIFUGO_SECRET; do
    value=$(openssl rand -hex 32)
    printf '%s=%s\n' "$key" "$value" >>"$tmp"
done
cat >>"$tmp" <<'ENV'

# Use an unused private /28. First three octets only.
PROD_NET_PREFIX=172.29.231

# Native mobile clients normally omit Origin. Set exact HTTPS origins if needed.
PROD_ALLOWED_ORIGINS=
MIN_BUILD_IOS=1
MIN_BUILD_ANDROID=1

# Set these only after enabling SMTP with a valid TLS certificate.
REVIEW_LOGIN_ENABLED=true
PROD_SMTP_ADDR=
PROD_SMTP_FROM=
PROD_SMTP_USERNAME=
PROD_SMTP_PASSWORD=
ENV
ln "$tmp" "$file"
