package api

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http/httptest"
	"testing"
)

func TestМинимальнаяСборка(t *testing.T) {
	t.Setenv("MIN_BUILD_IOS", "500")
	t.Setenv("MIN_BUILD_ANDROID", "1")
	h := Handler(nil, nil, nil, nil)
	rng := rand.New(rand.NewPCG(12, 21))
	for i := range 1000 {
		build := 1 + rng.IntN(1000)
		platform, minBuild := "ios", 500
		if i%2 == 0 {
			platform, minBuild = "android", 1
		}
		if i == 1 {
			build = 500
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/v1/version?platform=%s&build=%d", platform, build), nil))
		var out struct {
			Clocks     bool  `json:"turn_clocks"`
			Blitz      *bool `json:"blitz"`
			Formations bool  `json:"formations"`
			Min        int   `json:"min_build"`
			Required   bool  `json:"update_required"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || !out.Clocks || out.Blitz != nil || !out.Formations || out.Min != minBuild || out.Required != (build < minBuild) {
			t.Fatal(build, w.Body.String())
		}
	}
	for _, query := range []string{"", "platform=web&build=1", "platform=ios&build=0", "platform=android&build=1.5"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/version?"+query, nil))
		if w.Code != 400 {
			t.Fatal(query, w.Code)
		}
	}
}
