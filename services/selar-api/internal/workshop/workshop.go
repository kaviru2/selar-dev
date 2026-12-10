// Package workshop holds the content and pure rules of the formative design
// workshop (docs/WORKSHOP.md): the versioned study content, counterbalanced
// arms, the server-enforced Day 1 / Day 7 step order, step validation and
// keyword auto-scoring. It has no database or HTTP code so the rules can be
// unit-tested on their own.
//
// All study wording lives in content.json, which is a DRAFT pending ethics
// approval (see the "status" field).
package workshop

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed content.json
var contentJSON []byte

// Step is one screen of a session.
type Step struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Question is a recall question. Key and Keywords are facilitator-only and
// must never be sent to a participant (see PublicQuestions).
type Question struct {
	ID       string   `json:"id"`
	Set      string   `json:"set"`
	Part     string   `json:"part"`
	Text     string   `json:"text"`
	Key      string   `json:"key"`
	Keywords []string `json:"keywords"`
}

// PublicQuestion is the only question shape a participant ever receives.
type PublicQuestion struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// ReadingPart is one half of the Velora reading.
type ReadingPart struct {
	Heading   string   `json:"heading"`
	Paragraph string   `json:"paragraph"`
	Points    []string `json:"points"`
	Figure    string   `json:"figure"`
}

// Content is the whole versioned content file.
type Content struct {
	Status           string   `json:"status"`
	Version          string   `json:"version"`
	StudyTitle       string   `json:"studyTitle"`
	TeamContact      string   `json:"teamContact"`
	ConsentText      []string `json:"consentText"`
	AudioConsentText string   `json:"audioConsentText"`
	MainStudyScreen  string   `json:"mainStudyScreen"`
	Steps            struct {
		Day1 []Step `json:"day1"`
		Day7 []Step `json:"day7"`
	} `json:"steps"`
	About struct {
		Subjects        []string `json:"subjects"`
		Materials       []string `json:"materials"`
		RevisionMethods []string `json:"revisionMethods"`
	} `json:"about"`
	DrawTask       string `json:"drawTask"`
	ReadingSeconds int    `json:"readingSeconds"`
	Reading        struct {
		Title    string                       `json:"title"`
		Parts    map[string]ReadingPart       `json:"parts"`
		Versions map[string]map[string]string `json:"versions"`
	} `json:"reading"`
	Questions           []Question       `json:"questions"`
	ConnectionQuestions []PublicQuestion `json:"connectionQuestions"`
}

// PartOrder is the order the two reading halves are shown in.
var PartOrder = []string{"build", "share"}

var loaded *Content

// Load returns the embedded content, parsed and validated once.
func Load() *Content {
	if loaded != nil {
		return loaded
	}
	var c Content
	if err := json.Unmarshal(contentJSON, &c); err != nil {
		panic("workshop content.json: " + err.Error())
	}
	if err := c.validate(); err != nil {
		panic("workshop content.json: " + err.Error())
	}
	loaded = &c
	return loaded
}

func (c *Content) validate() error {
	if !strings.Contains(c.Status, "DRAFT") && !strings.Contains(c.Status, "APPROVED") {
		return errors.New("status must say DRAFT or APPROVED")
	}
	if c.Version == "" || len(c.ConsentText) == 0 || c.ReadingSeconds <= 0 {
		return errors.New("version, consentText and readingSeconds are required")
	}
	if len(c.Steps.Day1) == 0 || len(c.Steps.Day7) == 0 {
		return errors.New("both sessions need steps")
	}
	seen := map[string]bool{}
	for _, q := range c.Questions {
		if seen[q.ID] || (q.Set != "A" && q.Set != "B") || c.Reading.Parts[q.Part].Heading == "" || len(q.Keywords) == 0 {
			return fmt.Errorf("question %q is invalid", q.ID)
		}
		seen[q.ID] = true
	}
	for _, v := range []string{"1", "2"} {
		for _, p := range PartOrder {
			if f := c.Reading.Versions[v][p]; f != "paragraph" && f != "points" {
				return fmt.Errorf("reading version %s part %s has no format", v, p)
			}
		}
	}
	return nil
}

// Arm is a counterbalanced condition: reading format version x Day 1 set.
type Arm struct {
	Version string
	Day1Set string
}

// Arms rotate in this order (participant 1 gets Arms[0], 5 gets Arms[0] again).
var Arms = []Arm{{"1", "A"}, {"2", "B"}, {"1", "B"}, {"2", "A"}}

// ArmFor returns the arm for the n-th participant (1-based sequence number).
func ArmFor(seq int) Arm { return Arms[(seq-1)%len(Arms)] }

// CodeFor returns the stable participant code (P01, P02, ... P100).
func CodeFor(seq int) string { return fmt.Sprintf("P%02d", seq) }

// Steps returns the step list for a session day (1 or 7).
func (c *Content) StepsFor(day int) []Step {
	if day == 7 {
		return c.Steps.Day7
	}
	return c.Steps.Day1
}

// QuestionsFor returns the Day 1 set or, for day 7, all questions.
func (c *Content) QuestionsFor(day int, set string) []Question {
	if day == 7 {
		return c.Questions
	}
	var out []Question
	for _, q := range c.Questions {
		if q.Set == set {
			out = append(out, q)
		}
	}
	return out
}

// QuestionByID looks a question up.
func (c *Content) QuestionByID(id string) (Question, bool) {
	for _, q := range c.Questions {
		if q.ID == id {
			return q, true
		}
	}
	return Question{}, false
}

// PublicQuestions strips keys and keywords.
func PublicQuestions(qs []Question) []PublicQuestion {
	out := make([]PublicQuestion, len(qs))
	for i, q := range qs {
		out[i] = PublicQuestion{ID: q.ID, Text: q.Text}
	}
	return out
}

// AutoScore is a keyword hint only; a facilitator confirms every answer.
func AutoScore(q Question, answer string) bool {
	a := strings.ToLower(strings.TrimSpace(answer))
	if a == "" {
		return false
	}
	for _, k := range q.Keywords {
		if strings.Contains(a, strings.ToLower(k)) {
			return true
		}
	}
	return false
}

// UploadKinds maps a photo kind to the session day and the step that takes it.
var UploadKinds = map[string]struct {
	Day  int
	Step string
}{
	"drawing":  {1, "draw"},
	"map":      {7, "map"},
	"redesign": {7, "redesign"},
}

// Day7Open reports whether the follow-up session is available.
func Day7Open(day1Done *time.Time, unlocked bool, gap time.Duration, now time.Time) bool {
	if day1Done == nil {
		return false
	}
	return unlocked || !now.Before(day1Done.Add(gap))
}

// ParseGapDays reads WORKSHOP_GAP_DAYS (default 7; decimals allowed, >= 0).
func ParseGapDays(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 7 * 24 * time.Hour, nil
	}
	days, err := strconv.ParseFloat(raw, 64)
	if err != nil || days < 0 || days > 365 || math.IsNaN(days) {
		return 0, errors.New("WORKSHOP_GAP_DAYS must be a number of days between 0 and 365")
	}
	return time.Duration(days * float64(24*time.Hour)), nil
}

// ValidationError is shown to the participant as-is.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func invalid(msg string) error { return &ValidationError{Message: msg} }

// Input is a decoded step submission.
type Input map[string]any

func (in Input) str(key string, max int) string {
	s, _ := in[key].(string)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		r := []rune(s)
		s = string(r[:max])
	}
	return s
}

func (in Input) boolean(key string) bool { b, _ := in[key].(bool); return b }

// intIn returns an integer in [lo, hi]; nil when absent, not a whole number or
// out of range. JSON null (an untouched slider) is therefore rejected.
func (in Input) intIn(key string, lo, hi int) *int {
	f, ok := in[key].(float64)
	if !ok || f != math.Trunc(f) || f < float64(lo) || f > float64(hi) {
		return nil
	}
	n := int(f)
	return &n
}

func (in Input) oneOf(key string, allowed ...string) string {
	s, _ := in[key].(string)
	for _, a := range allowed {
		if s == a {
			return s
		}
	}
	return ""
}

func (in Input) list(key string, allowed []string) []string {
	raw, _ := in[key].([]any)
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	out := []string{}
	for _, v := range raw {
		if s, _ := v.(string); ok[s] && len(out) < len(allowed) {
			out = append(out, s)
		}
	}
	return out
}

// AnswerInput is one submitted quiz answer.
type AnswerInput struct {
	QuestionID string
	Answer     string
	Confidence *int
	Auto       bool
}

// StepContext is what validation needs to know beyond the submission.
type StepContext struct {
	Day1Set        string
	HasUpload      func(kind string) bool
	ReadStartedAt  *time.Time
	Now            time.Time
	ReadingSeconds int
}

// Validate checks a step submission and returns the data to store plus any
// quiz answers. Errors of type *ValidationError are safe to show.
func (c *Content) Validate(stepID string, in Input, ctx StepContext) (map[string]any, []AnswerInput, error) {
	out := map[string]any{}
	needPhoto := func(kind, msg string) error {
		fac := in.boolean("facilitatorWillPhotograph")
		out["facilitatorWillPhotograph"] = fac
		if !fac && (ctx.HasUpload == nil || !ctx.HasUpload(kind)) {
			return invalid(msg)
		}
		return nil
	}
	switch stepID {
	case "about":
		out["subject"] = in.oneOf("subject", c.About.Subjects...)
		out["subjectOther"] = in.str("subjectOther", 200)
		out["materials"] = in.list("materials", c.About.Materials)
		out["revision"] = in.list("revision", c.About.RevisionMethods)
		out["studyStory"] = in.str("studyStory", 4000)
		out["forgetting"] = in.str("forgetting", 4000)
		if out["subject"] == "" {
			return nil, nil, invalid("Pick the subject you study most")
		}
	case "draw":
		out["features"] = in.str("features", 4000)
		out["firstThing"] = in.str("firstThing", 1000)
		if err := needPhoto("drawing", "Add a photo of your drawing (or tick that a facilitator will take it)"); err != nil {
			return nil, nil, err
		}
		if out["features"] == "" {
			return nil, nil, invalid("List at least one feature")
		}
	case "read":
		started := ctx.Now
		if ctx.ReadStartedAt != nil {
			started = *ctx.ReadStartedAt
		}
		secs := ctx.Now.Sub(started).Seconds()
		limit := float64(ctx.ReadingSeconds)
		out["secondsSpent"] = int(math.Round(math.Min(secs, limit)))
		if secs >= limit {
			out["endedBy"] = "timer"
		} else {
			out["endedBy"] = "participant"
		}
		out["tookNotes"] = in.boolean("tookNotes")
	case "quiz1", "quiz7":
		day := 1
		if stepID == "quiz7" {
			day = 7
		}
		raw, _ := in["answers"].(map[string]any)
		var answers []AnswerInput
		for _, q := range c.QuestionsFor(day, ctx.Day1Set) {
			item, _ := raw[q.ID].(map[string]any)
			a := Input(item).str("answer", 500)
			conf := Input(item).intIn("confidence", 0, 100)
			if day == 7 && conf == nil {
				return nil, nil, invalid(`Move the "how sure" slider for every question`)
			}
			if day == 1 {
				conf = nil
			}
			answers = append(answers, AnswerInput{QuestionID: q.ID, Answer: a, Confidence: conf, Auto: AutoScore(q, a)})
		}
		out["count"] = len(answers)
		return out, answers, nil
	case "reflect1":
		out["harderHalf"] = in.oneOf("harderHalf", "build", "share", "same")
		effort := in.intIn("effort", 1, 9)
		prediction := in.intIn("prediction", 0, 100)
		out["reminded"] = in.str("reminded", 4000)
		if out["harderHalf"] == "" || effort == nil || prediction == nil {
			return nil, nil, invalid("Please answer every question (move the slider to give your guess)")
		}
		out["effort"], out["prediction"] = *effort, *prediction
	case "recall":
		out["text"] = in.str("text", 8000)
		if out["text"] == "" {
			return nil, nil, invalid("Write anything you remember, even single words")
		}
	case "map":
		out["note"] = in.str("note", 4000)
		if err := needPhoto("map", "Add a photo of your map (or tick that a facilitator will take it)"); err != nil {
			return nil, nil, err
		}
	case "week":
		out["thoughtAbout"] = in.boolean("thoughtAbout")
		out["talked"] = in.boolean("talked")
		out["lookedUp"] = in.boolean("lookedUp")
		out["expectedTest"] = in.oneOf("expectedTest", "yes", "no", "unsure")
		out["predictionReflection"] = in.str("predictionReflection", 4000)
		out["day3Helper"] = in.oneOf("day3Helper", "question", "summary", "map", "fulltext", "other")
		out["day3Other"] = in.str("day3Other", 500)
		if out["expectedTest"] == "" || out["day3Helper"] == "" {
			return nil, nil, invalid("Please answer every question")
		}
	case "connect":
		out["c1"] = in.str("c1", 4000)
		out["c2"] = in.str("c2", 4000)
		out["remindedBetter"] = in.oneOf("remindedBetter", "yes", "no", "unsure", "na")
		out["together"] = in.str("together", 4000)
		out["alone"] = in.str("alone", 4000)
		if out["remindedBetter"] == "" {
			return nil, nil, invalid("Please answer every question")
		}
	case "load":
		out["betterHalf"] = in.oneOf("betterHalf", "build", "share", "same")
		out["firstComes"] = in.oneOf("firstComes", "words", "drawing", "list", "nothing")
		out["heavyLost"] = in.str("heavyLost", 4000)
		out["relearn"] = in.str("relearn", 4000)
		effort := in.intIn("effortNow", 1, 9)
		if out["betterHalf"] == "" || out["firstComes"] == "" {
			return nil, nil, invalid("Please answer every question")
		}
		if effort != nil {
			out["effortNow"] = *effort
		}
	case "redesign":
		out["added"] = in.str("added", 4000)
		out["useless"] = in.str("useless", 4000)
		out["oneThing"] = in.str("oneThing", 1000)
		if err := needPhoto("redesign", "Add a photo of your green-pen changes (or tick that a facilitator will take it)"); err != nil {
			return nil, nil, err
		}
	case "debrief":
		keep, present := in["keepData"].(bool)
		out["keepData"] = !present || keep
		out["questions"] = in.str("questions", 4000)
	default:
		return nil, nil, invalid("Unknown step")
	}
	return out, nil, nil
}
