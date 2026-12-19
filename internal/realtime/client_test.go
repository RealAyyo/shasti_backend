package realtime

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const signingKey = "test-key-not-for-production-12345"

func TestPersonalToken(t *testing.T) {
	client := New("http://gateway/api", "test-api-key", signingKey)
	t.Run("токен открывает только канал своей сессии на пять минут", func(t *testing.T) {
		random := rand.New(rand.NewPCG(42, 17))
		for range 1000 {
			id := fmt.Sprintf("ce551772-8191-4adf-92a3-%012x", random.Uint64()>>16)
			now := time.Unix(1_800_000_000+random.Int64N(1_000_000), 0)
			raw, err := client.Token(id, now)
			if err != nil {
				t.Fatal(err)
			}
			claims := jwt.MapClaims{}
			_, err = jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) {
				return []byte(signingKey), nil
			}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(func() time.Time { return now }))
			if err != nil {
				t.Fatal(err)
			}
			if claims["sub"] != id || !reflect.DeepEqual(claims["channels"], []any{"user:" + id}) ||
				claims["exp"] != float64(now.Unix()+300) {
				t.Fatalf("player %s, now %v, claims %v", id, now, claims)
			}
		}
	})
	t.Run("пустой идентификатор и подмена канала недопустимы", func(t *testing.T) {
		for _, id := range []string{"", "a#b", "room:1", "*", "both,users"} {
			if _, err := client.Token(id, time.Now()); err == nil {
				t.Fatalf("accepted player ID %q", id)
			}
		}
	})
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestPublish(t *testing.T) {
	client := New("http://gateway/api/", "test-api-key", signingKey)
	t.Run("пачка сохраняет адресатов и порядок, подтверждается только целиком", func(t *testing.T) {
		random := rand.New(rand.NewPCG(42, 17))
		var counts [5]int
		for run := range 1000 {
			events := make([]Event, 2+random.IntN(5))
			replies := make([]string, len(events))
			for i := range events {
				id := fmt.Sprintf("ce551772-8191-4adf-92a3-%012x", random.IntN(3))
				events[i] = Event{PlayerID: id, Data: json.RawMessage(fmt.Sprintf(`{"seq":%d}`, i))}
				replies[i] = `{"publish":{}}`
			}
			outcome := random.IntN(len(counts))
			counts[outcome]++
			status := http.StatusOK
			switch outcome {
			case 1:
				status = http.StatusUnauthorized
			case 2:
				replies[random.IntN(len(events))] = `{"error":{"code":102,"message":"unknown channel"}}`
			case 3:
				replies = replies[:len(replies)-1]
			case 4:
				replies[random.IntN(len(events))] = `{}`
			}
			calls := 0
			client.http.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				defer req.Body.Close()
				if req.Method != "POST" || req.URL.String() != "http://gateway/api/batch" ||
					req.Header.Get("X-API-Key") != "test-api-key" || req.Header.Get("Content-Type") != "application/json" {
					t.Fatal("invalid batch endpoint or headers")
				}
				var batch struct {
					Commands []struct {
						Publish struct {
							Channel string
							Data    json.RawMessage
						}
					}
					Parallel bool
				}
				if err := json.NewDecoder(req.Body).Decode(&batch); err != nil || len(batch.Commands) != len(events) || batch.Parallel {
					t.Fatalf("invalid batch at run %d: %v", run, err)
				}
				for i, event := range events {
					publish := batch.Commands[i].Publish
					if publish.Channel != "user:"+event.PlayerID || string(publish.Data) != string(event.Data) {
						t.Fatalf("run %d: event %+v published as %+v", run, event, publish)
					}
				}
				body := `{"replies":[` + strings.Join(replies, ",") + `]}`
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			err := client.Publish(t.Context(), events)
			if calls != 1 || (err == nil) != (outcome == 0) {
				t.Fatalf("seed 42/17, run %d, status %d, replies %v, calls %d, error %v", run, status, replies, calls, err)
			}
		}
		t.Logf("success, HTTP error, partial error, short batch, missing ack: %v", counts)
	})
	t.Run("пустой список или некорректное событие не отправляются", func(t *testing.T) {
		client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected HTTP call")
			return nil, nil
		})
		if err := client.Publish(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if err := client.Publish(t.Context(), []Event{{Data: json.RawMessage(`{}`)}}); err == nil {
			t.Fatal("accepted empty player ID")
		}
	})
}
