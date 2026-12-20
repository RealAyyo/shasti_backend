package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/arena"
	"github.com/RealAyyo/shasti_backend/internal/auth"
)

func TestПоддержкаБезАвторизации(t *testing.T) {
	h := Handler(nil, auth.New(nil, nil), arena.New(nil), nil)
	for _, tc := range []struct{ path, lang, remove, faq string }{
		{"/support", "ru", "Удалить навсегда", "Частые вопросы"},
		{"/support?lang=en", "en", "Delete permanently", "Frequently asked questions"},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		if w.Code != 200 || w.Header().Get("Content-Language") != tc.lang {
			t.Fatal(tc.path, w.Code)
		}
		for _, part := range []string{tc.remove, tc.faq, "mailto:i@shasti.ru", "/v1/privacy-policy/" + tc.lang, "/support?lang=en", "<details>"} {
			if !strings.Contains(w.Body.String(), part) {
				t.Fatal(tc.path, part)
			}
		}
	}
}
