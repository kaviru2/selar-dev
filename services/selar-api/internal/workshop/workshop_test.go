package workshop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestContentIsMarkedDraftAndComplete(t *testing.T) {
	c := Load()
	if !strings.Contains(c.Status, "DRAFT") || !strings.Contains(c.Status, "ethics") {
		t.Fatalf("content must stay marked DRAFT pending ethics approval, got %q", c.Status)
	}
	if len(c.ConsentText) != 5 || c.AudioConsentText == "" || c.MainStudyScreen == "" {
		t.Fatal("five consent items, the audio item and the screen-out question are required")
	}
	if c.ReadingSeconds != 360 {
		t.Fatalf("reading timer = %d s, want 6 minutes", c.ReadingSeconds)
	}
	var a, b int
	for _, q := range c.Questions {
		if q.Set == "A" {
			a++
		} else {
			b++
		}
	}
	if a != 6 || b != 6 {
		t.Fatalf("sets A/B = %d/%d, want 6/6", a, b)
	}
	got := []string{}
	for _, s := range c.Steps.Day1 {
		got = append(got, s.ID)
	}
	if strings.Join(got, ",") != "about,draw,read,quiz1,reflect1" {
		t.Fatalf("day 1 steps = %v", got)
	}
	got = nil
	for _, s := range c.Steps.Day7 {
		got = append(got, s.ID)
	}
	if strings.Join(got, ",") != "recall,map,quiz7,week,connect,load,redesign,debrief" {
		t.Fatalf("day 7 steps = %v", got)
	}
}

func TestArmsRotateThroughAllFourCells(t *testing.T) {
	seen := map[Arm]int{}
	for seq := 1; seq <= 8; seq++ {
		seen[ArmFor(seq)]++
	}
	if len(seen) != 4 {
		t.Fatalf("arms used = %v", seen)
	}
	for arm, n := range seen {
		if n != 2 {
			t.Fatalf("arm %v used %d times in 8, want 2", arm, n)
		}
	}
	if ArmFor(1) != ArmFor(5) || CodeFor(1) != "P01" || CodeFor(12) != "P12" || CodeFor(100) != "P100" {
		t.Fatal("rotation or codes are wrong")
	}
}

func TestPublicQuestionsNeverCarryKeys(t *testing.T) {
	c := Load()
	raw, _ := json.Marshal(PublicQuestions(c.Questions))
	for _, q := range c.Questions {
		if strings.Contains(string(raw), q.Key) {
			t.Fatalf("answer key %q leaked", q.Key)
		}
	}
	if strings.Contains(string(raw), "keywords") || strings.Contains(string(raw), `"key"`) {
		t.Fatalf("public questions leak fields: %s", raw)
	}
}

func TestAutoScoreIsKeywordHint(t *testing.T) {
	q, _ := Load().QuestionByID("q1")
	if !AutoScore(q, "Crushed BLUE clay") || AutoScore(q, "") || AutoScore(q, "stone") {
		t.Fatal("keyword hint is wrong")
	}
}

func TestDay7OpensAfterGapOrUnlock(t *testing.T) {
	done := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	gap := 7 * 24 * time.Hour
	if Day7Open(nil, true, gap, done) {
		t.Fatal("never open before Day 1 is done")
	}
	if Day7Open(&done, false, gap, done.Add(gap-time.Minute)) {
		t.Fatal("must stay locked before the gap")
	}
	if !Day7Open(&done, false, gap, done.Add(gap)) || !Day7Open(&done, true, gap, done) {
		t.Fatal("must open after the gap or when unlocked")
	}
}

func TestParseGapDays(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 7 * 24 * time.Hour, "3": 3 * 24 * time.Hour, "0.5": 12 * time.Hour, "0": 0} {
		got, err := ParseGapDays(raw)
		if err != nil || got != want {
			t.Fatalf("%q -> %v %v", raw, got, err)
		}
	}
	for _, bad := range []string{"-1", "x", "NaN", "999"} {
		if _, err := ParseGapDays(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func decode(t *testing.T, s string) Input {
	var in Input
	if err := json.Unmarshal([]byte(s), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestUntouchedSlidersAreRejected(t *testing.T) {
	c := Load()
	ctx := StepContext{Now: time.Now(), ReadingSeconds: 360, Day1Set: "A"}
	for _, body := range []string{
		`{"harderHalf":"build","effort":5,"reminded":"","prediction":null}`,
		`{"harderHalf":"build","effort":5}`,
		`{"harderHalf":"build","effort":null,"prediction":40}`,
		`{"harderHalf":"build","effort":5,"prediction":40.5}`,
		`{"harderHalf":"build","effort":10,"prediction":40}`,
	} {
		if _, _, err := c.Validate("reflect1", decode(t, body), ctx); err == nil {
			t.Fatalf("reflect1 %s must be rejected", body)
		}
	}
	data, _, err := c.Validate("reflect1", decode(t, `{"harderHalf":"build","effort":5,"prediction":0}`), ctx)
	if err != nil || data["prediction"] != 0 {
		t.Fatalf("a deliberate 0%% is valid: %v %v", data, err)
	}
	answers := map[string]any{}
	for _, q := range c.Questions {
		answers[q.ID] = map[string]any{"answer": "x", "confidence": 50}
	}
	answers["q12"] = map[string]any{"answer": "x", "confidence": nil}
	raw, _ := json.Marshal(map[string]any{"answers": answers})
	if _, _, err := c.Validate("quiz7", decode(t, string(raw)), ctx); err == nil {
		t.Fatal("a Day 7 answer without a touched confidence slider must be rejected")
	}
}

func TestQuiz1ScoresOnlyTheParticipantsSet(t *testing.T) {
	c := Load()
	_, answers, err := c.Validate("quiz1", decode(t, `{"answers":{"q1":{"answer":"clay"},"q2":{"answer":"soak"}}}`),
		StepContext{Day1Set: "A", Now: time.Now(), ReadingSeconds: 360})
	if err != nil || len(answers) != 6 {
		t.Fatalf("answers=%d err=%v", len(answers), err)
	}
	for _, a := range answers {
		q, _ := c.QuestionByID(a.QuestionID)
		if q.Set != "A" || a.Confidence != nil {
			t.Fatalf("unexpected answer %+v", a)
		}
		if a.QuestionID == "q1" && !a.Auto {
			t.Fatal("q1 should auto-score")
		}
	}
}

func TestPhotoStepsNeedPhotoOrFacilitatorTick(t *testing.T) {
	c := Load()
	none := StepContext{HasUpload: func(string) bool { return false }}
	if _, _, err := c.Validate("draw", decode(t, `{"features":"a map"}`), none); err == nil {
		t.Fatal("draw without photo must be rejected")
	}
	if _, _, err := c.Validate("draw", decode(t, `{"features":"a map","facilitatorWillPhotograph":true}`), none); err != nil {
		t.Fatal(err)
	}
	have := StepContext{HasUpload: func(k string) bool { return k == "redesign" }}
	if _, _, err := c.Validate("redesign", decode(t, `{}`), have); err != nil {
		t.Fatal(err)
	}
}

func TestReadingTimeIsServerMeasured(t *testing.T) {
	c := Load()
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	data, _, _ := c.Validate("read", decode(t, `{"secondsSpent":1}`), StepContext{ReadStartedAt: &start, Now: start.Add(2 * time.Minute), ReadingSeconds: 360})
	if data["secondsSpent"] != 120 || data["endedBy"] != "participant" {
		t.Fatalf("got %v", data)
	}
	data, _, _ = c.Validate("read", Input{}, StepContext{ReadStartedAt: &start, Now: start.Add(9 * time.Minute), ReadingSeconds: 360})
	if data["secondsSpent"] != 360 || data["endedBy"] != "timer" {
		t.Fatalf("got %v", data)
	}
}
