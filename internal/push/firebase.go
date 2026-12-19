package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"
	oauthjwt "golang.org/x/oauth2/jwt"
)

// Firebase uses only a local service account and fixed Google endpoints.
func Firebase(ctx context.Context, path string) (Sender, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var key struct {
		Type       string `json:"type"`
		Project    string `json:"project_id"`
		Email      string `json:"client_email"`
		PrivateKey string `json:"private_key"`
		KeyID      string `json:"private_key_id"`
	}
	if json.Unmarshal(raw, &key) != nil || key.Type != "service_account" || key.Email == "" || !regexp.MustCompile("^[a-z0-9-]+$").MatchString(key.Project) {
		return nil, errors.New("invalid Firebase service account")
	}
	if _, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(key.PrivateKey)); err != nil {
		return nil, errors.New("invalid Firebase private key")
	}
	conf := oauthjwt.Config{Email: key.Email, PrivateKey: []byte(key.PrivateKey), PrivateKeyID: key.KeyID, Scopes: []string{"https://www.googleapis.com/auth/firebase.messaging"}, TokenURL: "https://oauth2.googleapis.com/token"}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	tokenHTTP := &http.Client{Timeout: 4 * time.Second, CheckRedirect: noRedirect}
	client := conf.Client(context.WithValue(ctx, oauth2.HTTPClient, tokenHTTP))
	client.Timeout = 5 * time.Second
	client.CheckRedirect = noRedirect
	endpoint := "https://fcm.googleapis.com/v1/projects/" + key.Project + "/messages:send"
	return func(m Message) error { return dispatch(ctx, client, endpoint, m) }, nil
}

func dispatch(ctx context.Context, client *http.Client, endpoint string, m Message) error {
	ttl := int(time.Until(m.Expires).Seconds())
	if ttl <= 0 {
		return nil
	}
	payload := map[string]any{"message": map[string]any{
		"token":        m.Token,
		"notification": map[string]string{"title": "SHASTI", "body": "Вас приглашают сыграть"},
		"data":         map[string]string{"type": "invite", "invite_id": m.InviteID, "expires_at": m.Expires.UTC().Format(time.RFC3339Nano)},
		"android":      map[string]any{"ttl": strconv.Itoa(ttl) + "s", "notification": map[string]string{"tag": m.InviteID}},
		"apns":         map[string]any{"headers": map[string]string{"apns-expiration": strconv.FormatInt(m.Expires.Unix(), 10), "apns-collapse-id": m.InviteID}},
	}}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return ErrRetry
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16384))
	if err != nil {
		return ErrRetry
	}
	if res.StatusCode == http.StatusOK {
		return nil
	}
	// The minimum quota backoff exceeds the useful lifetime of this invite.
	if res.StatusCode >= 500 {
		wait := res.Header.Get("Retry-After")
		if wait == "" {
			return ErrRetry
		}
		if seconds, err := strconv.Atoi(wait); err == nil && seconds >= 0 && seconds < ttl {
			return &retryAfter{time.Duration(seconds) * time.Second}
		}
		if at, err := http.ParseTime(wait); err == nil && at.Before(m.Expires) {
			return &retryAfter{time.Until(at)}
		}
	}
	var result struct {
		Error struct {
			Details []struct {
				Code string `json:"errorCode"`
			}
		}
	}
	if json.Unmarshal(data, &result) == nil {
		for _, detail := range result.Error.Details {
			if detail.Code == "UNREGISTERED" {
				return errGone
			}
		}
	}
	return fmt.Errorf("FCM HTTP %d", res.StatusCode)
}
