#!/bin/sh
set -eu
umask 077
dir=secrets/mail
mkdir -p "$dir"
chmod 700 "$dir"
# Never rotate an existing DNS key on a repeat installation.
if [ ! -e "$dir/dkim.key" ]; then
    openssl genrsa -out "$dir/dkim.key" 2048
fi
if [ ! -e "$dir/smtp.key" ]; then
    openssl genrsa -out "$dir/smtp.key" 2048
fi
if [ ! -e "$dir/smtp.crt" ] || ! openssl x509 -in "$dir/smtp.crt" -noout -checkend 2592000; then
    openssl req -new -x509 -sha256 -days 730 -key "$dir/smtp.key" \
        -subj '/CN=mail.shasti.ru' -addext 'subjectAltName=DNS:mail.shasti.ru' \
        -addext 'basicConstraints=critical,CA:FALSE' -addext 'extendedKeyUsage=serverAuth' \
        -out "$dir/smtp.crt"
fi
chmod 644 "$dir/smtp.crt"
openssl pkey -in "$dir/dkim.key" -pubout -outform DER -out "$dir/dkim.der"
echo 'TXT otp._domainkey.shasti.ru.'
printf 'v=DKIM1; k=rsa; p='
openssl base64 -A -in "$dir/dkim.der"
echo
