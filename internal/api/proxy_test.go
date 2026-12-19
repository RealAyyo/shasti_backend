package api

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/auth"
)

func TestДовериеТолькоЯвнымПодсетям(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Peer", r.RemoteAddr)
	})
	for _, invalid := range []string{
		"not-a-network", "10.0.0.1", "10.0.0.1/24", "10.0.0.0/33", "10.0.0.0/24,",
		"10.0.0.0/24,bad", "0.0.0.0/0", "::/0", "2001:db8::1/64", "::ffff:192.0.2.1/128",
	} {
		if _, err := TrustedProxy(next, invalid); err == nil {
			t.Errorf("accepted invalid subnet list %q", invalid)
		}
	}

	for _, tc := range []struct{ cidrs, peer, expected string }{
		{"", "192.0.2.1:42", "192.0.2.1:42"},
		{"192.0.2.1/32", "192.0.2.1:42", "198.51.100.1:0"},
		{"192.0.2.1/32", "192.0.2.2:42", "192.0.2.2:42"},
		{"::1/128", "[::1]:42", "198.51.100.1:0"},
		{"::1/128", "[::2]:42", "[::2]:42"},
		{"192.0.2.1/32", "192.0.2.1:99999", "192.0.2.1:99999"},
		{"192.0.2.1/32", "192.0.2.1", "192.0.2.1"},
	} {
		h, err := TrustedProxy(next, tc.cidrs)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Real-IP", "198.51.100.1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := w.Header().Get("Peer"); got != tc.expected {
			t.Errorf("config %q, peer %q: got %q, want %q", tc.cidrs, tc.peer, got, tc.expected)
		}
	}
}

func TestТолькоОдинАдресОтДоверенногоПрокси(t *testing.T) {
	var observed string
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { observed = r.RemoteAddr })
	h, err := TrustedProxy(next, "192.0.2.0/24, 2001:db8:1::/48")
	if err != nil {
		t.Fatal(err)
	}

	rng := rand.New(rand.NewPCG(123, 456))
	var counts [7]int
	for run := range 1000 {
		peer := fmt.Sprintf("192.0.2.%d:%d", rng.IntN(256), rng.IntN(65536))
		ip := fmt.Sprintf("198.51.100.%d", rng.IntN(256))
		values := []string{ip}
		want := peer
		kind := rng.IntN(len(counts))
		counts[kind]++
		switch kind {
		case 0:
			want = ip + ":0"
		case 1:
			peer = fmt.Sprintf("[2001:db8:1:%x::a]:8080", rng.IntN(65536))
			last := 1 + rng.IntN(65535)
			values = []string{fmt.Sprintf("2001:0DB8:0002::%04X", last)}
			want = fmt.Sprintf("[2001:db8:2::%x]:0", last)
		case 2:
			peer = "[::ffff:192.0.2.10]:4123"
			values = []string{"::ffff:" + ip}
			want = ip + ":0"
		case 3:
			peer = fmt.Sprintf("192.0.3.%d:80", rng.IntN(256))
			want = peer
		case 4:
			values = append(values, "203.0.113.1")
		case 5:
			bad := []string{"", ip + ":8080", ip + ",203.0.113.1", "fe80::1%en0", "unknown", "[::1]"}
			values = []string{bad[rng.IntN(len(bad))]}
		case 6:
			values = nil
		}
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", "203.0.113.177")
		for _, value := range values {
			r.Header.Add("X-Real-IP", value)
		}
		observed = ""
		h.ServeHTTP(httptest.NewRecorder(), r)
		if observed != want || r.RemoteAddr != peer {
			t.Fatalf("seed 123/456, run %d, peer %q, headers %q: got %q, want %q, original %q", run, peer, values, observed, want, r.RemoteAddr)
		}
	}
	t.Logf("IPv4, IPv6, mapped, untrusted, duplicate, malformed, missing: %v", counts)
}

func TestЛимитПочтыУчитываетКлиентаЗаПрокси(t *testing.T) {
	// Invalid bodies exercise the real request limiter before mail and SQL.
	h, err := TrustedProxy(Handler(nil, auth.New(nil, nil), nil, nil), "192.0.2.1/32")
	if err != nil {
		t.Fatal(err)
	}
	check := func(peer, ip string, status int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/v1/auth/request-code", strings.NewReader("{}"))
		r.RemoteAddr = peer
		r.Header.Set("X-Real-IP", ip)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("peer %s, client %s: got %d, want %d", peer, ip, w.Code, status)
		}
	}
	for i := range 10 {
		check("192.0.2.1:5000", "2001:db8::1", http.StatusBadRequest)
		check("192.0.2.2:5000", fmt.Sprintf("198.51.100.%d", i), http.StatusBadRequest)
	}
	check("192.0.2.1:5001", "2001:0db8::1", http.StatusTooManyRequests)
	check("192.0.2.1:5001", "2001:db8::2", http.StatusBadRequest)
	check("192.0.2.2:5001", "198.51.100.100", http.StatusTooManyRequests)
}
