package handler

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/selar-dev/selar-api/internal/analytics"
	"github.com/selar-dev/selar-api/internal/middleware"
	"github.com/selar-dev/selar-api/internal/storage"
	"github.com/selar-dev/selar-api/internal/store"
	"github.com/selar-dev/selar-api/internal/workshop"
)

// Synthetic image bytes: only the magic numbers matter for type detection.
var (
	fakePNG  = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 64)...)
	fakeJPEG = append([]byte("\xff\xd8\xff\xe0"), bytes.Repeat([]byte{1}, 64)...)
)

type workshopFixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	router http.Handler
	h      *Handler
	mu     sync.Mutex
	now    time.Time
	root   string
	users  []string
}

func (f *workshopFixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *workshopFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

// newWorkshopFixture builds the same route layout as cmd/server.
func newWorkshopFixture(t *testing.T, enabled bool, adminEmail string) *workshopFixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires TEST_DATABASE_URL")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	f := &workshopFixture{t: t, pool: pool, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), root: t.TempDir()}
	t.Cleanup(func() {
		for _, id := range f.users {
			_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, id)
		}
		_, _ = pool.Exec(context.Background(), `DELETE FROM workshop_requirements WHERE text LIKE 'ITEST %'`)
		pool.Close()
	})
	auth := middleware.NewAuth("workshop-integration-secret")
	h := New(store.New(pool))
	h.SetAuth(auth)
	h.SetStorage(&storage.Local{Root: f.root})
	h.SetAdminEmails(analytics.ParseEmailList(adminEmail))
	h.SetWorkshopConfig(WorkshopConfig{Enabled: enabled, Gap: 7 * 24 * time.Hour, Now: f.clock})
	r := chi.NewRouter()
	r.Post("/auth/register", h.Register)
	h.MountWorkshopPublic(r)
	r.Route("/api", func(r chi.Router) {
		r.Use(auth.Verify)
		r.Get("/users/me", h.GetCurrentUser)
		h.MountWorkshop(r)
		r.Route("/admin", func(r chi.Router) {
			r.Use(middleware.RequireAdmin(h.RoleLookup()))
			h.MountAdmin(r)
		})
	})
	f.router, f.h = r, h
	return f
}

func (f *workshopFixture) do(method, path, token string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *workshopFixture) upload(path, token string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *workshopFixture) register(email string) string {
	f.t.Helper()
	w := f.do(http.MethodPost, "/auth/register", "", map[string]any{"email": email, "password": "correct-horse-1"})
	if w.Code != http.StatusCreated {
		f.t.Fatalf("register %s: %d %s", email, w.Code, w.Body.String())
	}
	var resp struct {
		Token string `json:"token"`
		User  struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	f.users = append(f.users, resp.User.ID)
	return resp.Token
}

func mustStatus(t *testing.T, w *httptest.ResponseRecorder, want int, what string) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("%s: status %d, want %d; body %s", what, w.Code, want, w.Body.String())
	}
}

type stateResp struct {
	Participant bool `json:"participant"`
	State       struct {
		Code      string         `json:"code"`
		Day       int            `json:"day"`
		StepIndex int            `json:"step_index"`
		StepID    string         `json:"step_id"`
		Payload   map[string]any `json:"payload"`
		Waiting   bool           `json:"waiting"`
		Finished  bool           `json:"finished"`
		Withdrawn bool           `json:"withdrawn"`
	} `json:"state"`
}

func (f *workshopFixture) state(token string) (stateResp, string) {
	f.t.Helper()
	w := f.do(http.MethodGet, "/api/workshop/state", token, nil)
	mustStatus(f.t, w, http.StatusOK, "state")
	var s stateResp
	_ = json.Unmarshal(w.Body.Bytes(), &s)
	return s, w.Body.String()
}

func (f *workshopFixture) step(token, id string, data map[string]any) *httptest.ResponseRecorder {
	return f.do(http.MethodPost, "/api/workshop/step", token, map[string]any{"step_id": id, "data": data})
}

func validJoin(group string) map[string]any {
	return map[string]any{"consent": []bool{true, true, true, true, true}, "audio": true, "other_study": "no",
		"faculty": "Computing", "year": "2", "group": group, "name": "Synthetic Student", "phone": "000"}
}

func answersFor(qs []workshop.Question, withConfidence bool) map[string]any {
	out := map[string]any{}
	for _, q := range qs {
		item := map[string]any{"answer": q.Keywords[0]}
		if withConfidence {
			item["confidence"] = 70
		}
		out[q.ID] = item
	}
	return out
}

func (f *workshopFixture) completeDay1(token string, withPhoto bool) {
	f.t.Helper()
	mustStatus(f.t, f.step(token, "about", map[string]any{"subject": "Computer science / IT", "materials": []string{"Slides"}}), http.StatusOK, "about")
	if withPhoto {
		mustStatus(f.t, f.upload("/api/workshop/photos?kind=drawing", token, fakePNG), http.StatusCreated, "drawing photo")
		mustStatus(f.t, f.step(token, "draw", map[string]any{"features": "map of ideas"}), http.StatusOK, "draw")
	} else {
		mustStatus(f.t, f.step(token, "draw", map[string]any{"features": "map", "facilitatorWillPhotograph": true}), http.StatusOK, "draw")
	}
	f.state(token) // opens the reading
	f.advance(2 * time.Minute)
	mustStatus(f.t, f.step(token, "read", map[string]any{"tookNotes": true}), http.StatusOK, "read")
	s, _ := f.state(token)
	var set []workshop.Question
	for _, q := range s.State.Payload["questions"].([]any) {
		qq, _ := workshop.Load().QuestionByID(q.(map[string]any)["id"].(string))
		set = append(set, qq)
	}
	mustStatus(f.t, f.step(token, "quiz1", map[string]any{"answers": answersFor(set, false)}), http.StatusOK, "quiz1")
	mustStatus(f.t, f.step(token, "reflect1", map[string]any{"harderHalf": "build", "effort": 6, "reminded": "irrigation tanks at home", "prediction": 40}), http.StatusOK, "reflect1")
}

// TestIntegrationWorkshopFullJourney covers register -> consent -> all of
// Day 1 -> locked -> unlock -> all of Day 7 -> exports, plus the negative
// cases (skipping, keys leaking, someone else's photo, non-admin access).
func TestIntegrationWorkshopFullJourney(t *testing.T) {
	suffix := uuid.NewString()[:8]
	adminEmail := "ws-admin-" + suffix + "@example.invalid"
	f := newWorkshopFixture(t, true, adminEmail)
	c := workshop.Load()

	admin := f.register(adminEmail)
	alice := f.register("ws-alice-" + suffix + "@example.invalid")
	bob := f.register("ws-bob-" + suffix + "@example.invalid")
	carol := f.register("ws-carol-" + suffix + "@example.invalid")
	outsider := f.register("ws-outsider-" + suffix + "@example.invalid")

	// Public info is served without a login while on, and never carries keys.
	w := f.do(http.MethodGet, "/workshop/info", "", nil)
	mustStatus(t, w, http.StatusOK, "public info")
	for _, q := range c.Questions {
		if strings.Contains(w.Body.String(), q.Key) {
			t.Fatal("public info leaks keys")
		}
	}

	// Before consent: info only, no restriction, no steps.
	s, _ := f.state(alice)
	if s.Participant {
		t.Fatal("not a participant before consent")
	}
	mustStatus(t, f.step(alice, "about", map[string]any{"subject": "Law"}), http.StatusForbidden, "step before consent")
	if strings.Contains(f.do(http.MethodGet, "/api/users/me", alice, nil).Body.String(), `"workshop_restricted":true`) {
		t.Fatal("not restricted before consent")
	}

	// Consent page validation and screen-out.
	bad := validJoin("G1")
	bad["consent"] = []bool{true, true, true, true, false}
	mustStatus(t, f.do(http.MethodPost, "/api/workshop/join", alice, bad), http.StatusBadRequest, "missing consent tick")
	other := validJoin("G1")
	other["other_study"] = "yes"
	w = f.do(http.MethodPost, "/api/workshop/join", outsider, other)
	mustStatus(t, w, http.StatusForbidden, "screen-out")
	if !strings.Contains(w.Body.String(), "screened_out") {
		t.Fatal("screen-out must be explicit")
	}
	noFaculty := validJoin("G1")
	noFaculty["faculty"] = ""
	mustStatus(t, f.do(http.MethodPost, "/api/workshop/join", alice, noFaculty), http.StatusBadRequest, "faculty required")

	codes := map[string]string{}
	for name, tok := range map[string]string{"alice": alice, "bob": bob, "carol": carol} {
		group := "G1"
		if name == "carol" {
			group = "g2"
		}
		w := f.do(http.MethodPost, "/api/workshop/join", tok, validJoin(group))
		mustStatus(t, w, http.StatusCreated, "join "+name)
		var r map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &r)
		codes[name] = r["code"]
	}
	mustStatus(t, f.do(http.MethodPost, "/api/workshop/join", alice, validJoin("G1")), http.StatusConflict, "double join")

	// Records: codes, arm rotation, exclusion marker, consent version.
	var arms []string
	rows, err := f.pool.Query(context.Background(), `SELECT p.seq, p.code, p.reading_version, p.day1_set, p.consent_version, p.group_label, u.study_exclusion
		FROM workshop_participants p JOIN users u ON u.id = p.user_id WHERE p.user_id = ANY($1) ORDER BY p.seq`, f.users)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var seq int
		var code, version, set, consent, group, exclusion string
		if err := rows.Scan(&seq, &code, &version, &set, &consent, &group, &exclusion); err != nil {
			t.Fatal(err)
		}
		want := workshop.ArmFor(seq)
		if code != workshop.CodeFor(seq) || version != want.Version || set != want.Day1Set || consent != c.Version || exclusion != "design_workshop" {
			t.Fatalf("participant row %s: v%s/%s consent=%s exclusion=%q", code, version, set, consent, exclusion)
		}
		arms = append(arms, version+set)
		_ = group
	}
	rows.Close()
	if len(arms) != 3 || arms[0] == arms[1] || arms[1] == arms[2] {
		t.Fatalf("consecutive participants must rotate arms: %v", arms)
	}
	var outsiderExcluded string
	_ = f.pool.QueryRow(context.Background(), `SELECT study_exclusion FROM users WHERE email = $1`, "ws-outsider-"+suffix+"@example.invalid").Scan(&outsiderExcluded)
	if outsiderExcluded != "" {
		t.Fatal("a screened-out user must not be marked")
	}
	if !strings.Contains(f.do(http.MethodGet, "/api/users/me", alice, nil).Body.String(), `"workshop_restricted":true`) {
		t.Fatal("a participant must be restricted to /workshop")
	}

	// Day 1 negative cases: skipping ahead and uploading out of step.
	mustStatus(t, f.step(alice, "read", nil), http.StatusConflict, "skip to reading")
	mustStatus(t, f.step(alice, "quiz1", nil), http.StatusConflict, "skip to quiz")
	mustStatus(t, f.upload("/api/workshop/photos?kind=map", alice, fakePNG), http.StatusConflict, "map photo on day 1")
	mustStatus(t, f.step(alice, "about", map[string]any{}), http.StatusBadRequest, "about without subject")

	// Alice walks Day 1 step by step, checking what is served.
	mustStatus(t, f.step(alice, "about", map[string]any{"subject": "Law"}), http.StatusOK, "about")
	mustStatus(t, f.step(alice, "about", map[string]any{"subject": "Law"}), http.StatusConflict, "replay about")
	mustStatus(t, f.step(alice, "draw", map[string]any{"features": "x"}), http.StatusBadRequest, "draw without photo")
	mustStatus(t, f.upload("/api/workshop/photos?kind=drawing", alice, []byte("GIF89a not allowed")), http.StatusBadRequest, "gif rejected")
	mustStatus(t, f.upload("/api/workshop/photos?kind=drawing", alice, append(fakeJPEG, bytes.Repeat([]byte{2}, MaxWorkshopPhotoBytes)...)), http.StatusRequestEntityTooLarge, "too large")
	w = f.upload("/api/workshop/photos?kind=drawing", alice, fakeJPEG)
	mustStatus(t, w, http.StatusCreated, "drawing upload")
	var photo map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &photo)
	aliceDrawing := photo["id"]
	mustStatus(t, f.step(alice, "draw", map[string]any{"features": "map\nquiz"}), http.StatusOK, "draw")

	s, body := f.state(alice)
	if s.State.StepID != "read" || s.State.Payload["seconds_left"] == nil {
		t.Fatalf("reading should be served with a timer: %s", body)
	}
	for _, part := range s.State.Payload["parts"].([]any) {
		p := part.(map[string]any)
		if (p["format"] == "paragraph") == (p["points"] != nil) {
			t.Fatalf("only the participant's own format may be sent: %v", p)
		}
	}
	f.advance(7 * time.Minute) // past the 6-minute server timer
	s, body = f.state(alice)
	if s.State.Payload["expired"] != true || strings.Contains(body, "rain gardens") && strings.Contains(body, "clay") {
		t.Fatalf("the reading must not be re-served after time is up: %s", body)
	}
	mustStatus(t, f.step(alice, "read", map[string]any{}), http.StatusOK, "read (timer)")
	s, body = f.state(alice)
	for _, q := range c.Questions {
		if strings.Contains(body, q.Key) {
			t.Fatalf("answer key %q leaked to the participant: %s", q.Key, body)
		}
	}
	if strings.Contains(body, "Each tank is lined") || strings.Contains(body, "keywords") {
		t.Fatalf("reading or keywords re-served after the reading step: %s", body)
	}
	if n := len(s.State.Payload["questions"].([]any)); n != 6 {
		t.Fatalf("day 1 serves %d questions, want 6", n)
	}
	var aliceSet []workshop.Question
	for _, q := range s.State.Payload["questions"].([]any) {
		qq, _ := c.QuestionByID(q.(map[string]any)["id"].(string))
		aliceSet = append(aliceSet, qq)
	}
	mustStatus(t, f.step(alice, "quiz1", map[string]any{"answers": answersFor(aliceSet, false)}), http.StatusOK, "quiz1")
	mustStatus(t, f.step(alice, "reflect1", map[string]any{"harderHalf": "share", "effort": 4, "prediction": nil}), http.StatusBadRequest, "untouched slider")
	mustStatus(t, f.step(alice, "reflect1", map[string]any{"harderHalf": "share", "effort": 4, "reminded": "village wells", "prediction": 55}), http.StatusOK, "reflect1")

	// Locked.
	s, _ = f.state(alice)
	if !s.State.Waiting {
		t.Fatal("Day 7 must be locked right after Day 1")
	}
	mustStatus(t, f.step(alice, "recall", map[string]any{"text": "tanks"}), http.StatusConflict, "day 7 while locked")
	mustStatus(t, f.step(alice, "reflect1", map[string]any{"harderHalf": "share", "effort": 4, "prediction": 50}), http.StatusConflict, "going back")

	// Bob and Carol finish Day 1 too.
	f.completeDay1(bob, false)
	f.completeDay1(carol, true)

	// Another participant's photo is invisible; non-admins cannot use admin routes.
	mustStatus(t, f.do(http.MethodGet, "/api/workshop/photos/"+aliceDrawing, bob, nil), http.StatusNotFound, "bob reads alice's photo")
	mustStatus(t, f.do(http.MethodGet, "/api/workshop/photos/"+aliceDrawing, alice, nil), http.StatusOK, "alice reads own photo")
	mustStatus(t, f.do(http.MethodGet, "/api/admin/workshop/overview", alice, nil), http.StatusForbidden, "participant on admin route")
	mustStatus(t, f.do(http.MethodPost, "/api/admin/workshop/unlock", bob, map[string]any{"all": true}), http.StatusForbidden, "participant unlock")
	mustStatus(t, f.do(http.MethodGet, "/api/admin/workshop/export/contacts.csv", outsider, nil), http.StatusForbidden, "non-admin contacts")
	mustStatus(t, f.do(http.MethodGet, "/api/admin/workshop/overview", "", nil), http.StatusUnauthorized, "anonymous admin route")

	// Facilitator: upload Bob's drawing, unlock Alice only, then group G2.
	mustStatus(t, f.upload("/api/admin/workshop/participants/"+codes["bob"]+"/photos?kind=drawing", admin, fakePNG), http.StatusCreated, "facilitator photo")
	w = f.do(http.MethodPost, "/api/admin/workshop/unlock", admin, map[string]any{"code": codes["alice"]})
	mustStatus(t, w, http.StatusOK, "unlock alice")
	if s, _ := f.state(bob); !s.State.Waiting {
		t.Fatal("unlocking one participant must not unlock others")
	}
	mustStatus(t, f.do(http.MethodPost, "/api/admin/workshop/unlock", admin, map[string]any{"group": "G2"}), http.StatusOK, "unlock group")
	if s, _ := f.state(carol); s.State.Day != 7 || s.State.StepID != "recall" {
		t.Fatalf("group unlock should open carol's Day 7: %+v", s.State)
	}
	if s, _ := f.state(bob); !s.State.Waiting {
		t.Fatal("bob is in G1 and must still wait")
	}

	// Alice: Day 7, in order, with echoes of Day 1.
	s, body = f.state(alice)
	if s.State.Day != 7 || s.State.StepID != "recall" || strings.Contains(body, "Each tank is lined") {
		t.Fatalf("day 7 must start with free recall and no reading: %s", body)
	}
	mustStatus(t, f.step(alice, "quiz7", nil), http.StatusConflict, "skip recall")
	mustStatus(t, f.step(alice, "recall", map[string]any{"text": ""}), http.StatusBadRequest, "empty recall")
	mustStatus(t, f.step(alice, "recall", map[string]any{"text": "seven tanks, blue clay, the wardan"}), http.StatusOK, "recall")
	mustStatus(t, f.upload("/api/workshop/photos?kind=map", alice, fakePNG), http.StatusCreated, "map photo")
	mustStatus(t, f.step(alice, "map", map[string]any{"note": "lines between tanks"}), http.StatusOK, "map")
	s, body = f.state(alice)
	if len(s.State.Payload["questions"].([]any)) != 12 {
		t.Fatal("day 7 serves all 12 questions")
	}
	for _, q := range c.Questions {
		if strings.Contains(body, q.Key) {
			t.Fatalf("day 7 leaks key %q", q.Key)
		}
	}
	noConf := answersFor(c.Questions, true)
	noConf["q3"] = map[string]any{"answer": "7"}
	mustStatus(t, f.step(alice, "quiz7", map[string]any{"answers": noConf}), http.StatusBadRequest, "missing confidence")
	day7 := answersFor(c.Questions, true)
	day7["q12"] = map[string]any{"answer": "no idea", "confidence": 10}
	mustStatus(t, f.step(alice, "quiz7", map[string]any{"answers": day7}), http.StatusOK, "quiz7")
	s, _ = f.state(alice)
	if s.State.StepID != "week" || s.State.Payload["prediction"] != float64(55) {
		t.Fatalf("week must echo the Day 1 prediction: %+v", s.State)
	}
	mustStatus(t, f.step(alice, "week", map[string]any{"expectedTest": "no", "day3Helper": "question", "thoughtAbout": true}), http.StatusOK, "week")
	s, _ = f.state(alice)
	if s.State.Payload["reminded"] != "village wells" {
		t.Fatalf("connect must echo what the reading reminded them of: %v", s.State.Payload)
	}
	mustStatus(t, f.step(alice, "connect", map[string]any{"c1": "walls", "c2": "2.5 months", "remindedBetter": "yes"}), http.StatusOK, "connect")
	mustStatus(t, f.step(alice, "load", map[string]any{"betterHalf": "build", "firstComes": "drawing"}), http.StatusOK, "load")
	s, _ = f.state(alice)
	if s.State.Payload["drawing_id"] != aliceDrawing {
		t.Fatalf("redesign must show the Day 1 drawing back: %v", s.State.Payload)
	}
	mustStatus(t, f.step(alice, "redesign", map[string]any{"added": "a recall check"}), http.StatusBadRequest, "redesign without photo")
	mustStatus(t, f.upload("/api/workshop/photos?kind=redesign", alice, fakeJPEG), http.StatusCreated, "green pen photo")
	mustStatus(t, f.step(alice, "redesign", map[string]any{"added": "a recall check", "oneThing": "ask me one question"}), http.StatusOK, "redesign")
	mustStatus(t, f.step(alice, "debrief", map[string]any{"keepData": true, "questions": ""}), http.StatusOK, "debrief")
	s, _ = f.state(alice)
	if !s.State.Finished {
		t.Fatal("alice should be finished")
	}
	mustStatus(t, f.step(alice, "debrief", map[string]any{"keepData": true}), http.StatusConflict, "after finish")

	// Bob: opens after the configured gap without an unlock, then withdraws at debrief.
	f.advance(7*24*time.Hour + time.Hour)
	if s, _ := f.state(bob); s.State.Day != 7 {
		t.Fatal("bob's Day 7 should open after WORKSHOP_GAP_DAYS")
	}
	mustStatus(t, f.step(bob, "recall", map[string]any{"text": "rice"}), http.StatusOK, "bob recall")
	mustStatus(t, f.step(bob, "map", map[string]any{"facilitatorWillPhotograph": true}), http.StatusOK, "bob map")
	mustStatus(t, f.step(bob, "quiz7", map[string]any{"answers": answersFor(c.Questions, true)}), http.StatusOK, "bob quiz7")
	mustStatus(t, f.step(bob, "week", map[string]any{"expectedTest": "yes", "day3Helper": "map"}), http.StatusOK, "bob week")
	mustStatus(t, f.step(bob, "connect", map[string]any{"remindedBetter": "na"}), http.StatusOK, "bob connect")
	mustStatus(t, f.step(bob, "load", map[string]any{"betterHalf": "same", "firstComes": "list"}), http.StatusOK, "bob load")
	mustStatus(t, f.step(bob, "redesign", map[string]any{"facilitatorWillPhotograph": true}), http.StatusOK, "bob redesign")
	mustStatus(t, f.step(bob, "debrief", map[string]any{"keepData": false}), http.StatusOK, "bob withdraws")
	var bobAnswers, bobUploads int
	_ = f.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM workshop_answers a WHERE a.participant_id = p.id),
		(SELECT count(*) FROM workshop_uploads u WHERE u.participant_id = p.id) FROM workshop_participants p WHERE code = $1`, codes["bob"]).Scan(&bobAnswers, &bobUploads)
	if bobAnswers != 0 || bobUploads != 0 {
		t.Fatalf("withdrawal must delete answers and photos: %d answers, %d uploads", bobAnswers, bobUploads)
	}

	// Scoring: confirm and override.
	w = f.do(http.MethodGet, "/api/admin/workshop/scoring?pending=1", admin, nil)
	mustStatus(t, w, http.StatusOK, "scoring queue")
	if !strings.Contains(w.Body.String(), `"key":"Crushed blue clay"`) {
		t.Fatal("the facilitator scoring queue shows keys")
	}
	mustStatus(t, f.do(http.MethodPut, "/api/admin/workshop/answers", admin, map[string]any{"code": codes["alice"], "day": 7, "question_id": "q12", "correct": true}), http.StatusOK, "override")
	mustStatus(t, f.do(http.MethodPut, "/api/admin/workshop/answers", admin, map[string]any{"code": codes["alice"], "day": 7, "question_id": "q1", "correct": false}), http.StatusOK, "override 2")
	mustStatus(t, f.do(http.MethodPut, "/api/admin/workshop/answers", admin, map[string]any{"code": codes["alice"], "day": 7, "question_id": "q99", "correct": false}), http.StatusNotFound, "unknown answer")

	// Overview row for Alice.
	w = f.do(http.MethodGet, "/api/admin/workshop/overview", admin, nil)
	mustStatus(t, w, http.StatusOK, "overview")
	var ov struct {
		Rows []WorkshopSummaryRow `json:"rows"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ov)
	var aliceRow *WorkshopSummaryRow
	for i := range ov.Rows {
		if ov.Rows[i].Code == codes["alice"] {
			aliceRow = &ov.Rows[i]
		}
	}
	if aliceRow == nil || aliceRow.Day7Pct == nil || *aliceRow.Day7Pct != 92 || *aliceRow.Day1Pct != 100 ||
		aliceRow.Prediction == nil || *aliceRow.PredictionDiff != 92-55 || aliceRow.Day7AskedDay1Pct == nil ||
		aliceRow.Day7ParagraphPct == nil || !aliceRow.AudioConsent || aliceRow.GapDays == nil || aliceRow.Current != "done" {
		t.Fatalf("alice summary row wrong: %+v", aliceRow)
	}

	// Participant detail, mode, requirements board.
	w = f.do(http.MethodGet, "/api/admin/workshop/participants/"+strings.ToLower(codes["alice"]), admin, nil)
	mustStatus(t, w, http.StatusOK, "detail")
	if !strings.Contains(w.Body.String(), `"kind":"drawing"`) || !strings.Contains(w.Body.String(), `"step_done"`) {
		t.Fatalf("detail should list photos and a timeline: %s", w.Body.String()[:300])
	}
	if strings.Contains(w.Body.String(), "@example.invalid") {
		t.Fatal("participant detail must not include the email")
	}
	mustStatus(t, f.do(http.MethodGet, "/api/admin/workshop/photos/"+aliceDrawing, admin, nil), http.StatusOK, "admin reads photo")
	mustStatus(t, f.do(http.MethodPost, "/api/admin/workshop/participants/"+codes["alice"]+"/mode", admin, map[string]any{"mode": "remote"}), http.StatusOK, "mode")
	mustStatus(t, f.do(http.MethodPost, "/api/admin/workshop/requirements", admin, map[string]any{"text": "ITEST recall check", "theory": "astrology", "sources": "P01"}), http.StatusBadRequest, "bad theory")
	w = f.do(http.MethodPost, "/api/admin/workshop/requirements", admin, map[string]any{"text": "ITEST recall check on reopen", "theory": "transience", "sources": codes["alice"] + ", " + codes["carol"]})
	mustStatus(t, w, http.StatusCreated, "add requirement")
	var req store.WorkshopRequirement
	_ = json.Unmarshal(w.Body.Bytes(), &req)
	mustStatus(t, f.do(http.MethodPost, "/api/admin/workshop/requirements/"+itoa(req.ID)+"/vote", admin, map[string]any{"delta": 1}), http.StatusOK, "vote")

	// Exports: study files carry codes only; contacts are separate.
	for _, name := range []string{"summary.csv", "answers.csv", "responses.csv", "requirements.csv"} {
		w = f.do(http.MethodGet, "/api/admin/workshop/export/"+name, admin, nil)
		mustStatus(t, w, http.StatusOK, name)
		if strings.Contains(w.Body.String(), "@example.invalid") || strings.Contains(w.Body.String(), "Synthetic Student") {
			t.Fatalf("%s must not contain contact details", name)
		}
		if _, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll(); err != nil {
			t.Fatalf("%s is not valid CSV: %v", name, err)
		}
	}
	if !strings.Contains(f.do(http.MethodGet, "/api/admin/workshop/export/summary.csv", admin, nil).Body.String(), codes["alice"]+",G1,") {
		t.Fatal("summary.csv should list alice by code")
	}
	w = f.do(http.MethodGet, "/api/admin/workshop/export/contacts.csv", admin, nil)
	mustStatus(t, w, http.StatusOK, "contacts")
	if !strings.Contains(w.Body.String(), "ws-alice-"+suffix) || strings.Contains(w.Body.String(), "ws-bob-"+suffix) {
		t.Fatal("contacts.csv lists active participants only (bob withdrew)")
	}
	mustStatus(t, f.do(http.MethodGet, "/api/admin/workshop/export/passwords.csv", admin, nil), http.StatusNotFound, "unknown export")
}

// TestIntegrationWorkshopScoringQueueOnlySubmittedQuizzes: the facilitator
// scoring queue (and the "N to confirm" count) holds answers only from quiz
// steps that were actually submitted and accepted. Participants who are
// mid-Day-1 before the quiz, or whose quiz submission was rejected, add
// nothing; a participant past quiz1 but still mid-Day-1 adds exactly the
// Day 1 set.
func TestIntegrationWorkshopScoringQueueOnlySubmittedQuizzes(t *testing.T) {
	suffix := uuid.NewString()[:8]
	adminEmail := "ws-q-admin-" + suffix + "@example.invalid"
	f := newWorkshopFixture(t, true, adminEmail)
	c := workshop.Load()
	admin := f.register(adminEmail)
	early := f.register("ws-q-early-" + suffix + "@example.invalid")
	reading := f.register("ws-q-reading-" + suffix + "@example.invalid")
	past := f.register("ws-q-past-" + suffix + "@example.invalid")
	day7 := f.register("ws-q-day7-" + suffix + "@example.invalid")
	codes := map[string]string{}
	for name, tok := range map[string]string{"early": early, "reading": reading, "past": past, "day7": day7} {
		w := f.do(http.MethodPost, "/api/workshop/join", tok, validJoin("Q1"))
		mustStatus(t, w, http.StatusCreated, "join "+name)
		var r map[string]string
		_ = json.Unmarshal(w.Body.Bytes(), &r)
		codes[name] = r["code"]
	}

	// early: only "about" done. reading: on the quiz step with a rejected
	// (out-of-order) and an empty-bodied submission attempt before it.
	mustStatus(t, f.step(early, "about", map[string]any{"subject": "Law"}), http.StatusOK, "early about")
	mustStatus(t, f.step(early, "quiz1", map[string]any{"answers": map[string]any{"q1": map[string]any{"answer": "clay"}}}), http.StatusConflict, "early skips to quiz")
	mustStatus(t, f.step(reading, "about", map[string]any{"subject": "Law"}), http.StatusOK, "reading about")
	mustStatus(t, f.step(reading, "draw", map[string]any{"features": "x", "facilitatorWillPhotograph": true}), http.StatusOK, "reading draw")
	f.state(reading) // opens the reading timer
	mustStatus(t, f.step(reading, "quiz1", map[string]any{"answers": map[string]any{}}), http.StatusConflict, "quiz before reading is submitted")

	// past: submitted quiz1 but still mid-Day-1 (reflect1 not done).
	mustStatus(t, f.step(past, "about", map[string]any{"subject": "Law"}), http.StatusOK, "past about")
	mustStatus(t, f.step(past, "draw", map[string]any{"features": "x", "facilitatorWillPhotograph": true}), http.StatusOK, "past draw")
	f.state(past)
	f.advance(time.Minute)
	mustStatus(t, f.step(past, "read", map[string]any{}), http.StatusOK, "past read")
	s, _ := f.state(past)
	day1N := len(s.State.Payload["questions"].([]any))
	var set []workshop.Question
	for _, q := range s.State.Payload["questions"].([]any) {
		qq, _ := c.QuestionByID(q.(map[string]any)["id"].(string))
		set = append(set, qq)
	}
	mustStatus(t, f.step(past, "quiz1", map[string]any{"answers": answersFor(set, false)}), http.StatusOK, "past quiz1")
	mustStatus(t, f.step(past, "quiz1", map[string]any{"answers": answersFor(set, false)}), http.StatusConflict, "past replays quiz1")

	// day7: finished Day 1, then sits on quiz7 with an invalid submission
	// (no confidence), which must not queue anything for Day 7.
	f.completeDay1(day7, false)
	mustStatus(t, f.do(http.MethodPost, "/api/admin/workshop/unlock", admin, map[string]any{"code": codes["day7"]}), http.StatusOK, "unlock day7")
	mustStatus(t, f.step(day7, "recall", map[string]any{"text": "tanks"}), http.StatusOK, "recall")
	mustStatus(t, f.step(day7, "map", map[string]any{"facilitatorWillPhotograph": true}), http.StatusOK, "map")
	mustStatus(t, f.step(day7, "quiz7", map[string]any{"answers": answersFor(c.QuestionsFor(7, ""), false)}), http.StatusBadRequest, "quiz7 without confidence")

	queued := map[string]map[int]int{}
	w := f.do(http.MethodGet, "/api/admin/workshop/scoring?pending=1", admin, nil)
	mustStatus(t, w, http.StatusOK, "scoring queue")
	var q struct {
		Answers []workshopAnswerView `json:"answers"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &q)
	for _, a := range q.Answers {
		if queued[a.Code] == nil {
			queued[a.Code] = map[int]int{}
		}
		queued[a.Code][a.Day]++
	}
	want := map[string]map[int]int{
		codes["early"]: nil, codes["reading"]: nil,
		codes["past"]: {1: day1N}, codes["day7"]: {1: day1N},
	}
	for name, code := range codes {
		got, exp := queued[code], want[code]
		if len(got) != len(exp) || got[1] != exp[1] || got[7] != exp[7] {
			t.Errorf("%s (%s): queued %v, want %v", name, code, got, exp)
		}
	}

	// The overview's "to confirm" count agrees with the queue per participant.
	w = f.do(http.MethodGet, "/api/admin/workshop/overview", admin, nil)
	mustStatus(t, w, http.StatusOK, "overview")
	var ov struct {
		Rows []WorkshopSummaryRow `json:"rows"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &ov)
	for _, r := range ov.Rows {
		for name, code := range codes {
			if r.Code == code && r.Unconfirmed != want[code][1]+want[code][7] {
				t.Errorf("%s overview unconfirmed = %d, want %d", name, r.Unconfirmed, want[code][1]+want[code][7])
			}
		}
	}
}

// TestIntegrationWorkshopKillSwitch: with WORKSHOP_ENABLED off every route is
// 404 (even for admins and existing participants) and /users/me is unchanged.
func TestIntegrationWorkshopKillSwitch(t *testing.T) {
	suffix := uuid.NewString()[:8]
	adminEmail := "ws-off-admin-" + suffix + "@example.invalid"
	on := newWorkshopFixture(t, true, adminEmail)
	student := on.register("ws-off-" + suffix + "@example.invalid")
	admin := on.register(adminEmail)
	mustStatus(t, on.do(http.MethodPost, "/api/workshop/join", student, validJoin("G9")), http.StatusCreated, "join while on")

	on.h.SetWorkshopConfig(WorkshopConfig{Enabled: false})
	for _, tc := range []struct{ method, path, token string }{
		{http.MethodGet, "/api/workshop/state", student},
		{http.MethodPost, "/api/workshop/join", student},
		{http.MethodPost, "/api/workshop/step", student},
		{http.MethodPost, "/api/workshop/photos?kind=drawing", student},
		{http.MethodGet, "/api/admin/workshop/overview", admin},
		{http.MethodGet, "/api/admin/workshop/export/contacts.csv", admin},
		{http.MethodGet, "/api/admin/workshop/overview", student},
		{http.MethodGet, "/workshop/info", ""},
	} {
		mustStatus(t, on.do(tc.method, tc.path, tc.token, map[string]any{}), http.StatusNotFound, "kill switch "+tc.path)
	}
	if strings.Contains(on.do(http.MethodGet, "/api/users/me", student, nil).Body.String(), "workshop_restricted") {
		t.Fatal("with the module off nobody is redirected")
	}
}
