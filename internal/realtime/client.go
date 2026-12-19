// Package realtime delivers committed notifications to personal Centrifugo channels.
package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const TokenTTL = 5 * time.Minute

type Event struct {
	WatchID  string
	PlayerID string
	Data     json.RawMessage
}

type Client struct {
	batchURL string
	apiKey   string
	secret   []byte
	http     *http.Client
}

// New expects a server-side API base URL including the /api prefix.
func New(apiURL, apiKey, secret string) *Client {
	return &Client{
		batchURL: strings.TrimRight(apiURL, "/") + "/batch",
		apiKey:   apiKey,
		secret:   []byte(secret),
		http: &http.Client{
			Timeout: 3 * time.Second,
			// A redirect must not forward X-API-Key to another endpoint.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

var playerUUID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func channel(playerID string) (string, error) {
	if !playerUUID.MatchString(playerID) {
		return "", errors.New("invalid player UUID")
	}
	return "user:" + playerID, nil
}

func (c *Client) Token(playerID string, now time.Time) (string, error) {
	name, err := channel(playerID)
	if err != nil {
		return "", err
	}
	if len(c.secret) < 32 {
		return "", errors.New("Centrifugo signing key requires at least 32 bytes")
	}

	claims := jwt.MapClaims{
		"sub":      playerID,
		"channels": []string{name},
		"iat":      now.Unix(),
		"exp":      now.Add(TokenTTL).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(c.secret)
}

func (c *Client) WatchToken(playerID, gameID string, now time.Time) (string, error) {
	if !playerUUID.MatchString(playerID) || !playerUUID.MatchString(gameID) || len(c.secret) < 32 {
		return "", errors.New("invalid subscription parameters")
	}
	claims := jwt.MapClaims{"sub": playerID, "channel": "watch:" + gameID, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(c.secret)
}

type publication struct {
	Channel string          `json:"channel"`
	Data    json.RawMessage `json:"data"`
}

type command struct {
	Publish publication `json:"publish"`
}

// Publish preserves input order. A retry after partial success can produce
// duplicates, so consumers must deduplicate using the ID in the event data.
func (c *Client) Publish(ctx context.Context, events []Event) error {
	if len(events) == 0 {
		return nil
	}

	commands := make([]command, len(events))
	for i, event := range events {
		name, err := channel(event.PlayerID)
		if err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
		if event.WatchID != "" {
			if !playerUUID.MatchString(event.WatchID) {
				return errors.New("invalid watch channel")
			}
			name = "watch:" + event.WatchID
		}
		commands[i].Publish = publication{Channel: name, Data: event.Data}
	}
	data, err := json.Marshal(map[string][]command{"commands": commands})
	if err != nil {
		return fmt.Errorf("encode Centrifugo batch: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.batchURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("post Centrifugo batch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Centrifugo batch HTTP status %d", resp.StatusCode)
	}
	return checkReplies(resp.Body, len(events))
}

func checkReplies(body io.Reader, expected int) error {
	var result struct {
		Replies []struct {
			Publish *struct{} `json:"publish"`
			Error   *struct {
				Code int `json:"code"`
			} `json:"error"`
		} `json:"replies"`
	}
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return fmt.Errorf("decode Centrifugo batch: %w", err)
	}
	if len(result.Replies) != expected {
		return fmt.Errorf("Centrifugo acknowledged %d of %d commands", len(result.Replies), expected)
	}
	for i, reply := range result.Replies {
		if reply.Error != nil {
			return fmt.Errorf("Centrifugo publish %d failed with code %d", i, reply.Error.Code)
		}
		if reply.Publish == nil {
			return fmt.Errorf("missing Centrifugo publish reply at %d", i)
		}
	}
	return nil
}
