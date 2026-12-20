#!/bin/sh
set -eu
test -s /keys/dkim.key
test -s /keys/smtp.key
test -s /keys/smtp.crt
openssl x509 -in /keys/smtp.crt -noout -checkend 0

# Only the API has this address on the private submission network.
api="${MAIL_PREFIX}.18"
bind="${MAIL_PREFIX}.19"
printf '%s\n' "$api" > /etc/mail-hosts
cp /keys/dkim.key /run/dkim.key
chmod 600 /run/dkim.key
chown opendkim /run/dkim.key
cat >/etc/mail-dkim.conf <<EOF
Mode s
Domain shasti.ru
Selector otp
KeyFile /run/dkim.key
InternalHosts /etc/mail-hosts
Socket inet:8891@127.0.0.1
Canonicalization relaxed/relaxed
SignatureAlgorithm rsa-sha256
UserID opendkim
RequireSafeKeys yes
EOF
opendkim -n -x /etc/mail-dkim.conf
opendkim -f -x /etc/mail-dkim.conf &
signer=$!

postconf -e "myhostname = mail.shasti.ru" "mydomain = shasti.ru" \
 'myorigin = $mydomain' 'alias_maps =' 'alias_database =' 'mydestination =' 'relay_domains =' \
 "inet_protocols = ipv4" 'inet_interfaces = all' \
 "mynetworks = $api/32" \
 'smtpd_relay_restrictions = permit_mynetworks, reject' \
 'smtpd_client_restrictions = permit_mynetworks, reject' \
 'smtpd_sender_restrictions = check_sender_access regexp:/etc/mail-senders, reject' \
 'smtpd_recipient_limit = 1' 'disable_vrfy_command = yes' \
 'smtpd_tls_security_level = encrypt' 'smtpd_tls_mandatory_protocols = >=TLSv1.2' \
 'smtpd_tls_cert_file = /keys/smtp.crt' 'smtpd_tls_key_file = /keys/smtp.key' \
 'smtp_tls_security_level = encrypt' 'smtp_tls_CAfile = /etc/ssl/certs/ca-certificates.crt' \
 'smtpd_milters = inet:127.0.0.1:8891' 'milter_default_action = tempfail' \
 'always_add_missing_headers = yes' 'maillog_file = /dev/stdout' \
 'message_size_limit = 65536' 'default_process_limit = 5' \
 'maximal_queue_lifetime = 8m' 'bounce_queue_lifetime = 0' \
 'minimal_backoff_time = 30s' 'maximal_backoff_time = 2m' 'queue_run_delay = 30s' \
 'smtp_connect_timeout = 10s' 'notify_classes ='
printf '%s\n' '/^noreply@shasti[.]ru$/ OK' >/etc/mail-senders
if postconf -M smtp/inet 2>/dev/null | grep -q smtpd; then postconf -MX smtp/inet; fi
postconf -M "$bind:25/inet=$bind:25 inet n - n - - smtpd"
postconf -M 'postlog/unix-dgram=postlog unix-dgram n - n - 1 postlogd'
postfix start-fg &
master=$!
stop_mail() {
    kill -TERM "$master" "$signer" 2>/dev/null || true
    wait || true
}
trap 'stop_mail; exit 0' TERM INT
while kill -0 "$master" && kill -0 "$signer"; do sleep 2; done
stop_mail
exit 1
