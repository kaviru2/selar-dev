package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// Runs without a database: the kill switch must answer before any store use.
func TestWorkshopRoutesAre404WhenDisabled(t *testing.T) {
	for _, h := range []*Handler{New(nil), func() *Handler { h := New(nil); h.SetWorkshopConfig(WorkshopConfig{}); return h }()} {
		r := chi.NewRouter()
		r.Route("/api", func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { next.ServeHTTP(w, authed(req, testUser)) })
			})
			h.MountWorkshop(r)
		})
		for _, path := range []string{"/api/workshop/state", "/api/workshop/photos/x", "/api/admin/workshop/overview", "/api/admin/workshop/export/contacts.csv"} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != http.StatusNotFound {
				t.Fatalf("%s with the module off: %d", path, w.Code)
			}
		}
		if h.WorkshopEnabled() || h.workshopRestricted(t.Context(), testUser) {
			t.Fatal("disabled module must never restrict anyone")
		}
	}
}

func TestReadWorkshopPhotoChecksTypeAndSize(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		ok   bool
		ct   string
	}{
		{"png", fakePNG, true, "image/png"},
		{"jpeg", fakeJPEG, true, "image/jpeg"},
		{"webp", append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 32)...), true, "image/webp"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), false, ""},
		{"html", []byte("<html><body>x</body></html>"), false, ""},
		{"empty", nil, false, ""},
		{"too large", append(append([]byte{}, fakeJPEG...), make([]byte, MaxWorkshopPhotoBytes)...), false, ""},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(tc.body))
		_, ct, err := readWorkshopPhoto(w, r)
		if (err == nil) != tc.ok || ct != tc.ct {
			t.Fatalf("%s: ct=%q err=%v", tc.name, ct, err)
		}
	}
}

func TestRequirementSourcesAreCodesOnly(t *testing.T) {
	for s, ok := range map[string]bool{"": true, "P01": true, "P03, P07": true, "P03,P100": true, "Alice": false, "P1": false, "P03; drop": false} {
		if workshopSourcesPattern.MatchString(s) != ok {
			t.Fatalf("%q", s)
		}
	}
}
