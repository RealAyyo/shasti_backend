package push

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestОтправкаПриглашенияИОтветыПровайдера(t *testing.T) {
	for _, test := range []struct {
		code int
		body string
		want error
	}{{200, "{}", nil}, {503, "{}", ErrRetry}, {404, `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`, errGone}} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			var payload struct {
				Message struct {
					Token   string
					Data    map[string]string
					Android struct{ TTL string }
					APNS    struct{ Headers map[string]string }
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			m := payload.Message
			if r.Method != "POST" || m.Token != "device" || m.Data["invite_id"] != "invite" || m.Android.TTL == "" || m.APNS.Headers["apns-expiration"] == "" {
				t.Error("некорректное уведомление")
			}
			w.WriteHeader(test.code)
			_, _ = w.Write([]byte(test.body))
		}))
		err := dispatch(t.Context(), server.Client(), server.URL, Message{"device", "invite", time.Now().Add(time.Minute)})
		if !errors.Is(err, test.want) {
			t.Error(test.code, err)
		}
		if err := dispatch(t.Context(), server.Client(), server.URL, Message{"device", "invite", time.Now().Add(-time.Minute)}); err != nil {
			t.Error(err)
		}
		server.Close()
		if calls != 1 {
			t.Fatal(calls)
		}
	}
}
