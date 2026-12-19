#!/bin/sh
# postgres:16 runs this only while initializing an empty data directory.
# Keep shell options local even if docker-entrypoint.sh sources the script.
(
    set -eu
    case ${SHASTI_DB_PASSWORD:-} in
        ''|*[!0-9a-fA-F]*) echo "SHASTI_DB_PASSWORD must be hexadecimal" >&2; exit 1 ;;
    esac
    if [ "${#SHASTI_DB_PASSWORD}" -ne 64 ]; then
        echo "SHASTI_DB_PASSWORD must contain 64 hex digits" >&2
        exit 1
    fi

    # READ COMMITTED is sufficient: only the entrypoint accesses this
    # temporary server. Provision the role and grants in one transaction.
    psql -X -w -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -1 -f - <<'SQL'
\getenv app_password SHASTI_DB_PASSWORD
-- The CREATE ROLE below contains the secret as a SQL literal.
SET LOCAL log_min_duration_statement = -1;
SET LOCAL log_min_error_statement = 'panic';
SET LOCAL password_encryption = 'scram-sha-256';
CREATE ROLE shasti LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS
    PASSWORD :'app_password';
REVOKE ALL ON DATABASE :"DBNAME" FROM PUBLIC;
GRANT CONNECT ON DATABASE :"DBNAME" TO shasti;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO shasti;
ALTER ROLE shasti IN DATABASE :"DBNAME" SET search_path = public;
SQL
)
