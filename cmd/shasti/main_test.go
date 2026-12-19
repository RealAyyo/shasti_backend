package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestГотовностьТолькоПослеУспешнойПроверкиБазы(t *testing.T) {
	for _, status := range []int{200, 201, 203, 204, 205, 301, 404, 500, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/health" {
					t.Errorf("unexpected probe %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			if err := healthcheck(server.URL); (err == nil) != (status == 204) {
				t.Fatalf("status %d: %v", status, err)
			}
		})
	}
	if err := healthcheck("http://[invalid"); err == nil {
		t.Fatal("invalid destination reported healthy")
	}
}
