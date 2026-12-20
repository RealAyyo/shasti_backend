FROM alpine:3.23
RUN apk add --no-cache postfix opendkim openssl ca-certificates netcat-openbsd
COPY start.sh /usr/local/bin/start-mail
ENTRYPOINT ["/bin/sh", "/usr/local/bin/start-mail"]
