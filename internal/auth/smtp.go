package auth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"time"
)

// SMTP uses implicit TLS on port 465 and STARTTLS on other ports.
type SMTP struct {
	Addr, From, Username, Password string
	AllowPlaintext                 bool // Only for local development with a mail catcher.
}

func (s SMTP) SendCode(ctx context.Context, email, code string) error {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", s.Addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	var wire net.Conn = conn
	if port == "465" {
		wire = tls.Client(conn, cfg)
	}
	client, err := smtp.NewClient(wire, host)
	if err != nil {
		return err
	}
	defer client.Close()
	if port != "465" {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(cfg); err != nil {
				return err
			}
		} else if !s.AllowPlaintext || s.Username != "" {
			return errors.New("SMTP relay requires TLS")
		}
	}
	if s.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.Username, s.Password, host)); err != nil {
			return err
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return err
	}
	if err := client.Rcpt(email); err != nil {
		return err
	}
	data, err := client.Data()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(data, "From: %s\r\nTo: %s\r\nSubject: SHASTI\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\nКод входа в SHASTI: %s\r\nКод действует 10 минут. Никому его не сообщайте.\r\n", from.String(), email, code)
	if err != nil {
		return err
	}
	if err = data.Close(); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}
