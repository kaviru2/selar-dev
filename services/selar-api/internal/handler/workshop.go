// workshop.go — HTTP handlers for the formative design workshop
// (docs/WORKSHOP.md). Everything is behind WORKSHOP_ENABLED (default off):
// while it is off every route here answers 404 and GET /api/users/me is
// unchanged.
//
// Participant routes (/api/workshop/...) act only on the caller's own record.
// Facilitator routes (/api/admin/workshop/...) use the shared users.role
// admin check. The step order, timer and lock are enforced on the server;
// the console only renders what the state endpoint returns.
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/selar-dev/selar-api/internal/middleware"
	"github.com/selar-dev/selar-api/internal/model"
	"github.com/selar-dev/selar-api/internal/store"
	"github.com/selar-dev/selar-api/internal/workshop"
)

// WorkshopConfig configures the workshop module.
type WorkshopConfig struct {
	Enabled bool
	// Gap is how long after Day 1 the follow-up opens (WORKSHOP_GAP_DAYS).
	Gap time.Duration
	// Now is overridable in tests.
	Now func() time.Time
}

// MaxWorkshopPhotoBytes bounds one photo (the console resizes to ~2000 px JPEG).
const MaxWorkshopPhotoBytes = 6 << 20

// SetWorkshopConfig enables or disables the module.
func (h *Handler) SetWorkshopConfig(c WorkshopConfig) {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Gap < 0 {
		c.Gap = 7 * 24 * time.Hour
	}
	h.workshop = &c
}

// WorkshopEnabled reports the kill-switch state.
func (h *Handler) WorkshopEnabled() bool { return h.workshop != nil && h.workshop.Enabled }

func (h *Handler) workshopNow() time.Time { return h.workshop.Now().UTC() }

// workshopGate answers 404 for every workshop route while the module is off.
func (h *Handler) workshopGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.WorkshopEnabled() {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// MountWorkshopPublic registers the unauthenticated GET /workshop/info, which
// the console uses to show the join page and to learn whether the module is
// on (404 when off). It carries study wording only, never keys or data.
func (h *Handler) MountWorkshopPublic(r chi.Router) {
	r.With(h.workshopGate).Get("/workshop/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, workshopInfoFrom(workshop.Load()))
	})
}

// MountWorkshop registers participant and facilitator routes on the
// authenticated /api router. Call it before r.Route("/admin", ...) so the
// kill switch answers before the shared admin gate.
func (h *Handler) MountWorkshop(r chi.Router) {
	r.Route("/workshop", func(r chi.Router) {
		r.Use(h.workshopGate)
		r.Get("/state", h.WorkshopState)
		r.Post("/join", h.WorkshopJoin)
		r.Post("/step", h.WorkshopStep)
		r.Post("/photos", h.WorkshopUploadPhoto)
		r.Get("/photos/{id}", h.WorkshopServePhoto)
		r.Post("/withdraw", h.WorkshopWithdraw)
	})
	r.Route("/admin/workshop", func(r chi.Router) {
		r.Use(h.workshopGate)
		r.Use(middleware.RequireAdmin(h.RoleLookup()))
		r.Get("/overview", h.WorkshopAdminOverview)
		r.Get("/participants/{code}", h.WorkshopAdminParticipant)
		r.Post("/participants/{code}/photos", h.WorkshopAdminUploadPhoto)
		r.Post("/participants/{code}/mode", h.WorkshopAdminSetMode)
		r.Get("/photos/{id}", h.WorkshopAdminServePhoto)
		r.Post("/unlock", h.WorkshopAdminUnlock)
		r.Get("/scoring", h.WorkshopAdminScoring)
		r.Put("/answers", h.WorkshopAdminGrade)
		r.Get("/requirements", h.WorkshopAdminRequirements)
		r.Post("/requirements", h.WorkshopAdminAddRequirement)
		r.Post("/requirements/{id}/vote", h.WorkshopAdminVoteRequirement)
		r.Delete("/requirements/{id}", h.WorkshopAdminDeleteRequirement)
		r.Get("/export/{name}", h.WorkshopAdminExport)
	})
}

// currentUserView adds workshop_restricted to GET /api/users/me, only while
// the module is on and only for workshop participants.
type currentUserView struct {
	*model.User
	WorkshopRestricted bool `json:"workshop_restricted"`
}

// workshopRestricted decides whether the app shell must send the user to
// /workshop. Chosen policy: every account with a workshop record stays in the
// workshop area while the module is enabled, including after the debrief
// (they are excluded from the main study and should not use SELAR itself).
func (h *Handler) workshopRestricted(ctx context.Context, userID string) bool {
	if !h.WorkshopEnabled() || h.store == nil {
		return false
	}
	_, err := h.store.GetWorkshopParticipantByUser(ctx, userID)
	if err != nil && !errors.Is(err, store.ErrWorkshopNotParticipant) {
		log.Printf("workshop restriction lookup failed: %v", err)
	}
	return err == nil
}

// ---------------------------------------------------------------- participant

type workshopInfo struct {
	Title          string   `json:"title"`
	ContentVersion string   `json:"content_version"`
	ContentStatus  string   `json:"content_status"`
	Consent        []string `json:"consent"`
	Audio          string   `json:"audio"`
	Screen         string   `json:"screen"`
	Contact        string   `json:"contact"`
}

func workshopInfoFrom(c *workshop.Content) workshopInfo {
	return workshopInfo{Title: c.StudyTitle, ContentVersion: c.Version, ContentStatus: c.Status, Consent: c.ConsentText,
		Audio: c.AudioConsentText, Screen: c.MainStudyScreen, Contact: c.TeamContact}
}

func (h *Handler) workshopParticipant(w http.ResponseWriter, r *http.Request) (*store.WorkshopParticipant, bool) {
	userID, ok := authenticatedUser(w, r)
	if !ok {
		return nil, false
	}
	p, err := h.store.GetWorkshopParticipantByUser(r.Context(), userID)
	if errors.Is(err, store.ErrWorkshopNotParticipant) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Please complete the consent page first."})
		return nil, false
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return nil, false
	}
	return p, true
}

// WorkshopState returns what the participant sees right now. Content for
// earlier steps (in particular the reading) is never re-sent.
func (h *Handler) WorkshopState(w http.ResponseWriter, r *http.Request) {
	userID, ok := authenticatedUser(w, r)
	if !ok {
		return
	}
	c := workshop.Load()
	p, err := h.store.GetWorkshopParticipantByUser(r.Context(), userID)
	if errors.Is(err, store.ErrWorkshopNotParticipant) {
		writeJSON(w, http.StatusOK, map[string]any{"participant": false, "info": workshopInfoFrom(c)})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	state, err := h.workshopStateFor(r.Context(), c, p)
	if err != nil {
		log.Printf("workshop state for %s failed: %v", p.Code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"participant": true, "info": workshopInfoFrom(c), "state": state})
}

type workshopState struct {
	Code      string          `json:"code"`
	Day       int             `json:"day"`
	Steps     []workshop.Step `json:"steps"`
	StepIndex int             `json:"step_index"`
	StepID    string          `json:"step_id,omitempty"`
	Payload   map[string]any  `json:"payload,omitempty"`
	Waiting   bool            `json:"waiting,omitempty"`
	OpensAt   *time.Time      `json:"opens_at,omitempty"`
	Finished  bool            `json:"finished,omitempty"`
	Withdrawn bool            `json:"withdrawn,omitempty"`
}

func (h *Handler) workshopStateFor(ctx context.Context, c *workshop.Content, p *store.WorkshopParticipant) (*workshopState, error) {
	steps := c.StepsFor(p.Phase)
	s := &workshopState{Code: p.Code, Day: p.Phase, Steps: steps, StepIndex: p.Step}
	if p.WithdrawnAt != nil {
		s.Withdrawn, s.Finished = true, true
		return s, nil
	}
	if p.Phase == 1 && p.Step >= len(steps) {
		if !workshop.Day7Open(p.Day1DoneAt, p.Day7UnlockedAt != nil, h.workshop.Gap, h.workshopNow()) {
			opens := p.Day1DoneAt.Add(h.workshop.Gap)
			s.Waiting, s.OpensAt = true, &opens
			return s, nil
		}
		if err := h.store.OpenWorkshopDay7(ctx, p.ID, h.workshopNow()); err != nil {
			return nil, err
		}
		fresh, err := h.store.GetWorkshopParticipantByUser(ctx, p.UserID)
		if err != nil {
			return nil, err
		}
		return h.workshopStateFor(ctx, c, fresh)
	}
	if p.Phase == 7 && p.Step >= len(steps) {
		s.Finished = true
		return s, nil
	}
	s.StepID = steps[p.Step].ID
	payload, err := h.workshopPayload(ctx, c, p, s.StepID)
	if err != nil {
		return nil, err
	}
	s.Payload = payload
	return s, nil
}

func (h *Handler) workshopPayload(ctx context.Context, c *workshop.Content, p *store.WorkshopParticipant, stepID string) (map[string]any, error) {
	formats := c.Reading.Versions[p.ReadingVersion]
	reflect1 := func() (map[string]any, error) {
		return h.store.GetWorkshopResponse(ctx, p.ID, 1, "reflect1")
	}
	switch stepID {
	case "about":
		return map[string]any{"subjects": c.About.Subjects, "materials": c.About.Materials, "revision_methods": c.About.RevisionMethods}, nil
	case "draw":
		has, err := h.store.HasWorkshopUpload(ctx, p.ID, "drawing")
		return map[string]any{"task": c.DrawTask, "has_photo": has}, err
	case "read":
		started := p.ReadStartedAt
		if started == nil {
			t, err := h.store.StartWorkshopReading(ctx, p.ID, h.workshopNow())
			if err != nil {
				return nil, err
			}
			started = &t
			_ = h.store.LogWorkshopEvent(ctx, p.ID, "reading_started", nil)
		}
		left := float64(c.ReadingSeconds) - h.workshopNow().Sub(*started).Seconds()
		if left <= 0 {
			return map[string]any{"expired": true}, nil
		}
		var parts []map[string]any
		for _, key := range workshop.PartOrder {
			part := c.Reading.Parts[key]
			item := map[string]any{"key": key, "heading": part.Heading, "format": formats[key]}
			// Only the participant's own format is sent.
			if formats[key] == "paragraph" {
				item["text"] = part.Paragraph
			} else {
				item["points"], item["figure"] = part.Points, part.Figure
			}
			parts = append(parts, item)
		}
		return map[string]any{"title": c.Reading.Title, "parts": parts, "seconds_left": int(math.Ceil(left)), "total_seconds": c.ReadingSeconds}, nil
	case "quiz1":
		return map[string]any{"questions": workshop.PublicQuestions(c.QuestionsFor(1, p.Day1Set))}, nil
	case "quiz7":
		return map[string]any{"questions": workshop.PublicQuestions(c.QuestionsFor(7, p.Day1Set))}, nil
	case "reflect1":
		halves := []map[string]string{}
		for _, key := range workshop.PartOrder {
			halves = append(halves, map[string]string{"key": key, "heading": c.Reading.Parts[key].Heading})
		}
		return map[string]any{"halves": halves}, nil
	case "map":
		has, err := h.store.HasWorkshopUpload(ctx, p.ID, "map")
		return map[string]any{"has_photo": has}, err
	case "week":
		prior, err := reflect1()
		var prediction any
		if prior != nil {
			prediction = prior["prediction"]
		}
		return map[string]any{"prediction": prediction}, err
	case "connect":
		prior, err := reflect1()
		reminded := ""
		if prior != nil {
			reminded, _ = prior["reminded"].(string)
		}
		return map[string]any{"questions": c.ConnectionQuestions, "reminded": reminded}, err
	case "load":
		halves := []map[string]string{}
		for _, key := range workshop.PartOrder {
			halves = append(halves, map[string]string{"key": key, "heading": c.Reading.Parts[key].Heading, "format": formats[key]})
		}
		return map[string]any{"halves": halves}, nil
	case "redesign":
		drawing, err := h.store.LatestWorkshopUpload(ctx, p.ID, "drawing")
		if err != nil {
			return nil, err
		}
		has, err := h.store.HasWorkshopUpload(ctx, p.ID, "redesign")
		out := map[string]any{"drawing_id": nil, "has_photo": has}
		if drawing != nil {
			out["drawing_id"] = drawing.ID
		}
		return out, err
	case "recall":
		return map[string]any{}, nil
	case "debrief":
		return map[string]any{"contact": c.TeamContact}, nil
	}
	return map[string]any{}, nil
}

var workshopGroupPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{0,20}$`)

type workshopJoinRequest struct {
	Consent    []bool `json:"consent"`
	Audio      bool   `json:"audio"`
	OtherStudy string `json:"other_study"`
	Faculty    string `json:"faculty"`
	Year       string `json:"year"`
	Group      string `json:"group"`
	Name       string `json:"name"`
	Phone      string `json:"phone"`
}

// WorkshopScreenOutMessage is shown to anyone already in another study by the team.
const WorkshopScreenOutMessage = "Thank you! Because you are part of another study by this team, we can't include you in this workshop."

// WorkshopJoin records consent and creates the participant record.
func (h *Handler) WorkshopJoin(w http.ResponseWriter, r *http.Request) {
	userID, ok := authenticatedUser(w, r)
	if !ok {
		return
	}
	var req workshopJoinRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	c := workshop.Load()
	switch req.OtherStudy {
	case "no":
	case "yes":
		writeJSON(w, http.StatusForbidden, map[string]any{"error": WorkshopScreenOutMessage, "screened_out": true})
		return
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please answer the question about other studies."})
		return
	}
	if len(req.Consent) != len(c.ConsentText) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "All consent boxes must be ticked to take part"})
		return
	}
	for _, v := range req.Consent {
		if !v {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "All consent boxes must be ticked to take part"})
			return
		}
	}
	group := strings.TrimSpace(req.Group)
	faculty := trimRunes(req.Faculty, 100)
	year := strings.TrimSpace(req.Year)
	if !workshopGroupPattern.MatchString(group) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "The group code should be letters and numbers only, like G1"})
		return
	}
	if faculty == "" || !oneOf(year, "1", "2", "3", "4", "Other") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Please tell us your faculty and year of study"})
		return
	}
	p, err := h.store.JoinWorkshop(r.Context(), store.WorkshopJoin{
		UserID: userID, Group: strings.ToUpper(group), Faculty: faculty, Year: year,
		ConsentVersion: c.Version, ConsentItems: c.ConsentText, AudioConsent: req.Audio,
		Name: trimRunes(req.Name, 120), Phone: trimRunes(req.Phone, 40),
		ArmFor:  func(seq int) (string, string) { a := workshop.ArmFor(seq); return a.Version, a.Day1Set },
		CodeFor: workshop.CodeFor,
	})
	if errors.Is(err, store.ErrWorkshopAlreadyJoined) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "You are already registered. Refresh the page to continue."})
		return
	}
	if err != nil {
		log.Printf("workshop join failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"code": p.Code})
}

type workshopStepRequest struct {
	StepID string         `json:"step_id"`
	Data   workshop.Input `json:"data"`
}

// WorkshopStep stores the current step and moves on. Any other step id is
// rejected with 409, so steps cannot be skipped or revisited.
func (h *Handler) WorkshopStep(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopParticipant(w, r)
	if !ok {
		return
	}
	var req workshopStepRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<17)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	c := workshop.Load()
	state, err := h.workshopStateFor(r.Context(), c, p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	if state.Waiting || state.Finished || req.StepID != state.StepID {
		writeJSON(w, http.StatusConflict, map[string]string{"error": store.ErrWorkshopStepClosed.Error()})
		return
	}
	if state.Day != p.Phase { // Day 7 was just opened by workshopStateFor
		if p, err = h.store.GetWorkshopParticipantByUser(r.Context(), p.UserID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
			return
		}
	}
	if req.Data == nil {
		req.Data = workshop.Input{}
	}
	data, answers, err := c.Validate(state.StepID, req.Data, workshop.StepContext{
		Day1Set: p.Day1Set, ReadStartedAt: p.ReadStartedAt, Now: h.workshopNow(), ReadingSeconds: c.ReadingSeconds,
		HasUpload: func(kind string) bool {
			has, _ := h.store.HasWorkshopUpload(r.Context(), p.ID, kind)
			return has
		},
	})
	var vErr *workshop.ValidationError
	if errors.As(err, &vErr) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": vErr.Message})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid step"})
		return
	}
	sub := store.WorkshopStepSubmission{ParticipantID: p.ID, Day: p.Phase, Step: p.Step, StepID: state.StepID,
		LastStep: p.Step == len(state.Steps)-1, Data: data, Now: h.workshopNow()}
	for _, a := range answers {
		sub.Answers = append(sub.Answers, store.WorkshopAnswerInput{QuestionID: a.QuestionID, Answer: a.Answer, Confidence: a.Confidence, Auto: a.Auto})
	}
	if state.StepID == "debrief" && data["keepData"] == false {
		sub.Withdraw = true
	}
	locators, err := h.store.SubmitWorkshopStep(r.Context(), sub)
	if errors.Is(err, store.ErrWorkshopStepClosed) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		log.Printf("workshop step %s for %s failed: %v", state.StepID, p.Code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	h.deleteWorkshopObjects(r.Context(), locators)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// WorkshopWithdraw removes the caller's study data at any point.
func (h *Handler) WorkshopWithdraw(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopParticipant(w, r)
	if !ok {
		return
	}
	locators, err := h.store.WithdrawWorkshop(r.Context(), p.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	h.deleteWorkshopObjects(r.Context(), locators)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) deleteWorkshopObjects(ctx context.Context, locators []string) {
	for _, l := range locators {
		if err := h.storage.Delete(ctx, l); err != nil {
			log.Printf("workshop photo cleanup failed: %v", err)
		}
	}
}

// WorkshopUploadPhoto stores a photo for the participant's current photo step.
func (h *Handler) WorkshopUploadPhoto(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopParticipant(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	spec, known := workshop.UploadKinds[kind]
	if !known {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown photo type"})
		return
	}
	steps := workshop.Load().StepsFor(p.Phase)
	if p.WithdrawnAt != nil || p.Phase != spec.Day || p.Step >= len(steps) || steps[p.Step].ID != spec.Step {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Photos for this step are not open now"})
		return
	}
	h.storeWorkshopPhoto(w, r, p, kind, "participant")
}

func (h *Handler) storeWorkshopPhoto(w http.ResponseWriter, r *http.Request, p *store.WorkshopParticipant, kind, by string) {
	body, contentType, err := readWorkshopPhoto(w, r)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errPhotoTooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	id := uuid.NewString()
	ext := map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp"}[contentType]
	// Stored under the account's upload prefix so account deletion removes it.
	key := fmt.Sprintf("users/%s/uploads/workshop/%s.%s", p.UserID, id, ext)
	locator, err := h.storage.Put(r.Context(), key, bytes.NewReader(body), int64(len(body)), contentType)
	if err != nil {
		log.Printf("workshop photo store failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not save the photo"})
		return
	}
	u := &store.WorkshopUpload{ID: id, ParticipantID: p.ID, Day: workshop.UploadKinds[kind].Day, Kind: kind,
		Locator: locator, ContentType: contentType, SizeBytes: len(body), UploadedBy: by}
	if err := h.store.AddWorkshopUpload(r.Context(), u); err != nil {
		_ = h.storage.Delete(r.Context(), locator)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not save the photo"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

var errPhotoTooLarge = errors.New("The photo is too large (6 MB at most)")

// readWorkshopPhoto reads the raw request body (or a multipart "file") and
// checks size and that the bytes really are JPEG, PNG or WebP.
func readWorkshopPhoto(w http.ResponseWriter, r *http.Request) ([]byte, string, error) {
	var src io.Reader = http.MaxBytesReader(w, r.Body, MaxWorkshopPhotoBytes+1<<16)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(MaxWorkshopPhotoBytes); err != nil {
			return nil, "", errPhotoTooLarge
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, "", errors.New("Choose a photo to upload")
		}
		defer file.Close()
		src = file
	}
	body, err := io.ReadAll(io.LimitReader(src, MaxWorkshopPhotoBytes+1))
	if err != nil {
		return nil, "", errPhotoTooLarge
	}
	if len(body) > MaxWorkshopPhotoBytes {
		return nil, "", errPhotoTooLarge
	}
	if len(body) == 0 {
		return nil, "", errors.New("Choose a photo to upload")
	}
	switch ct := http.DetectContentType(body); ct {
	case "image/jpeg", "image/png", "image/webp":
		return body, ct, nil
	}
	return nil, "", errors.New("The photo must be a JPEG, PNG or WebP image")
}

// WorkshopServePhoto serves one of the caller's own photos only.
func (h *Handler) WorkshopServePhoto(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopParticipant(w, r)
	if !ok {
		return
	}
	h.serveWorkshopPhoto(w, r, p.ID)
}

func (h *Handler) serveWorkshopPhoto(w http.ResponseWriter, r *http.Request, participantID string) {
	id := chi.URLParam(r, "id")
	if _, err := uuid.Parse(id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	u, err := h.store.GetWorkshopUpload(r.Context(), id, participantID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	h.serveObject(w, r, u.Locator, u.ContentType, "private, no-store")
}

// ---------------------------------------------------------------- facilitator

func pctOf(n, total int) *int {
	if total == 0 {
		return nil
	}
	v := int(math.Round(100 * float64(n) / float64(total)))
	return &v
}

// WorkshopSummaryRow is one participant in the dashboard and summary.csv.
type WorkshopSummaryRow struct {
	Code               string     `json:"code"`
	Group              string     `json:"group"`
	ReadingVersion     string     `json:"reading_version"`
	Day1Set            string     `json:"day1_set"`
	Faculty            string     `json:"faculty"`
	Year               string     `json:"year"`
	Current            string     `json:"current"`
	RegisteredAt       time.Time  `json:"registered_at"`
	Day1DoneAt         *time.Time `json:"day1_done_at"`
	Day7UnlockedAt     *time.Time `json:"day7_unlocked_at"`
	Day7StartedAt      *time.Time `json:"day7_started_at"`
	Day7DoneAt         *time.Time `json:"day7_done_at"`
	GapDays            *float64   `json:"gap_days"`
	Day1Pct            *int       `json:"day1_pct"`
	Day7Pct            *int       `json:"day7_pct"`
	Day7AskedDay1Pct   *int       `json:"day7_asked_day1_pct"`
	Day7NotAskedPct    *int       `json:"day7_not_asked_pct"`
	Day7ParagraphPct   *int       `json:"day7_paragraph_pct"`
	Day7PointsPct      *int       `json:"day7_points_pct"`
	Prediction         *int       `json:"prediction"`
	PredictionDiff     *int       `json:"prediction_diff"`
	Day7MeanConfidence *int       `json:"day7_mean_confidence"`
	Unconfirmed        int        `json:"unconfirmed"`
	AudioConsent       bool       `json:"audio_consent"`
	Day7Mode           string     `json:"day7_mode"`
	Withdrawn          bool       `json:"withdrawn"`
}

func (h *Handler) workshopSummary(ctx context.Context) ([]WorkshopSummaryRow, error) {
	c := workshop.Load()
	people, err := h.store.ListWorkshopParticipants(ctx)
	if err != nil {
		return nil, err
	}
	answers, err := h.store.ListWorkshopAnswers(ctx, "", false)
	if err != nil {
		return nil, err
	}
	byCode := map[string][]store.WorkshopAnswer{}
	for _, a := range answers {
		byCode[a.Code] = append(byCode[a.Code], a)
	}
	responses, err := h.store.ListWorkshopResponses(ctx, "")
	if err != nil {
		return nil, err
	}
	predictions := map[string]*int{}
	for _, r := range responses {
		if r.Day == 1 && r.Step == "reflect1" {
			if f, ok := r.Data["prediction"].(float64); ok {
				v := int(f)
				predictions[r.Code] = &v
			}
		}
	}
	rows := []WorkshopSummaryRow{}
	for _, p := range people {
		row := WorkshopSummaryRow{Code: p.Code, Group: p.Group, ReadingVersion: p.ReadingVersion, Day1Set: p.Day1Set,
			Faculty: p.Faculty, Year: p.Year, RegisteredAt: p.CreatedAt, Day1DoneAt: p.Day1DoneAt, Day7UnlockedAt: p.Day7UnlockedAt,
			Day7StartedAt: p.Day7StartedAt, Day7DoneAt: p.Day7DoneAt, AudioConsent: p.AudioConsent, Withdrawn: p.WithdrawnAt != nil,
			Prediction: predictions[p.Code]}
		if p.Day7Mode != nil {
			row.Day7Mode = *p.Day7Mode
		}
		steps := c.StepsFor(p.Phase)
		switch {
		case p.WithdrawnAt != nil:
			row.Current = "withdrawn"
		case p.Phase == 1 && p.Step >= len(steps):
			row.Current = "waiting for day 7"
		case p.Phase == 7 && p.Step >= len(steps):
			row.Current = "done"
		default:
			row.Current = fmt.Sprintf("day %d: %s", p.Phase, steps[p.Step].ID)
		}
		if p.Day1DoneAt != nil && p.Day7StartedAt != nil {
			g := math.Round(p.Day7StartedAt.Sub(*p.Day1DoneAt).Hours()/24*10) / 10
			row.GapDays = &g
		}
		formats := c.Reading.Versions[p.ReadingVersion]
		type tally struct{ ok, n int }
		var d1, d7, asked, notAsked, para, points tally
		confSum, confN := 0, 0
		for _, a := range byCode[p.Code] {
			q, _ := c.QuestionByID(a.QuestionID)
			correct := a.AutoCorrect
			if a.FinalCorrect != nil {
				correct = *a.FinalCorrect
			} else {
				row.Unconfirmed++
			}
			add := func(t *tally) {
				t.n++
				if correct {
					t.ok++
				}
			}
			if a.Day == 1 {
				add(&d1)
				continue
			}
			add(&d7)
			if q.Set == p.Day1Set {
				add(&asked)
			} else {
				add(&notAsked)
			}
			if formats[q.Part] == "paragraph" {
				add(&para)
			} else {
				add(&points)
			}
			if a.Confidence != nil {
				confSum += *a.Confidence
				confN++
			}
		}
		row.Day1Pct, row.Day7Pct = pctOf(d1.ok, d1.n), pctOf(d7.ok, d7.n)
		row.Day7AskedDay1Pct, row.Day7NotAskedPct = pctOf(asked.ok, asked.n), pctOf(notAsked.ok, notAsked.n)
		row.Day7ParagraphPct, row.Day7PointsPct = pctOf(para.ok, para.n), pctOf(points.ok, points.n)
		if confN > 0 {
			m := int(math.Round(float64(confSum) / float64(confN)))
			row.Day7MeanConfidence = &m
		}
		if row.Prediction != nil && row.Day7Pct != nil {
			d := *row.Day7Pct - *row.Prediction
			row.PredictionDiff = &d
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// WorkshopAdminOverview returns the participant table.
func (h *Handler) WorkshopAdminOverview(w http.ResponseWriter, r *http.Request) {
	rows, err := h.workshopSummary(r.Context())
	if err != nil {
		log.Printf("workshop overview failed: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load workshop"})
		return
	}
	c := workshop.Load()
	writeJSON(w, http.StatusOK, map[string]any{"rows": rows, "gap_days": h.workshop.Gap.Hours() / 24,
		"content_version": c.Version, "content_status": c.Status, "steps": map[string]any{"day1": c.Steps.Day1, "day7": c.Steps.Day7}})
}

func (h *Handler) workshopByCode(w http.ResponseWriter, r *http.Request) (*store.WorkshopParticipant, bool) {
	code := strings.ToUpper(strings.TrimSpace(chi.URLParam(r, "code")))
	p, err := h.store.GetWorkshopParticipantByCode(r.Context(), code)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "participant not found"})
		return nil, false
	}
	return p, true
}

type workshopAnswerView struct {
	store.WorkshopAnswer
	Question  string `json:"question"`
	Key       string `json:"key"`
	Set       string `json:"set"`
	Part      string `json:"part"`
	Format    string `json:"format"`
	AskedDay1 bool   `json:"asked_day1"`
}

func (h *Handler) answerViews(ctx context.Context, participantID string, pendingOnly bool) ([]workshopAnswerView, error) {
	c := workshop.Load()
	answers, err := h.store.ListWorkshopAnswers(ctx, participantID, pendingOnly)
	if err != nil {
		return nil, err
	}
	people, err := h.store.ListWorkshopParticipants(ctx)
	if err != nil {
		return nil, err
	}
	arm := map[string]*store.WorkshopParticipant{}
	for _, p := range people {
		arm[p.Code] = p
	}
	out := []workshopAnswerView{}
	for _, a := range answers {
		q, _ := c.QuestionByID(a.QuestionID)
		p := arm[a.Code]
		out = append(out, workshopAnswerView{WorkshopAnswer: a, Question: q.Text, Key: q.Key, Set: q.Set, Part: q.Part,
			Format: c.Reading.Versions[p.ReadingVersion][q.Part], AskedDay1: q.Set == p.Day1Set})
	}
	return out, nil
}

// WorkshopAdminParticipant returns one participant's full record.
func (h *Handler) WorkshopAdminParticipant(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopByCode(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	responses, err1 := h.store.ListWorkshopResponses(ctx, p.ID)
	answers, err2 := h.answerViews(ctx, p.ID, false)
	uploads, err3 := h.store.ListWorkshopUploads(ctx, p.ID)
	events, err4 := h.store.ListWorkshopEvents(ctx, p.ID)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		log.Printf("workshop participant %s failed: %v", p.Code, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load participant"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"participant": p, "responses": responses, "answers": answers, "uploads": uploads, "events": events})
}

// WorkshopAdminServePhoto serves any participant photo to a facilitator.
func (h *Handler) WorkshopAdminServePhoto(w http.ResponseWriter, r *http.Request) {
	h.serveWorkshopPhoto(w, r, "")
}

// WorkshopAdminUploadPhoto stores a photo on a participant's behalf.
func (h *Handler) WorkshopAdminUploadPhoto(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopByCode(w, r)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	if _, known := workshop.UploadKinds[kind]; !known {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown photo type"})
		return
	}
	if p.WithdrawnAt != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "This participant has withdrawn"})
		return
	}
	h.storeWorkshopPhoto(w, r, p, kind, "facilitator")
}

// WorkshopAdminSetMode records in-person vs remote for Day 7.
func (h *Handler) WorkshopAdminSetMode(w http.ResponseWriter, r *http.Request) {
	p, ok := h.workshopByCode(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body)
	var mode *string
	if oneOf(body.Mode, "in_person", "remote") {
		mode = &body.Mode
	} else if body.Mode != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mode must be in_person or remote"})
		return
	}
	if err := h.store.SetWorkshopMode(r.Context(), p.Code, mode); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to set mode"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// WorkshopAdminUnlock opens Day 7 early for one code, one group or everyone.
func (h *Handler) WorkshopAdminUnlock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code  string `json:"code"`
		Group string `json:"group"`
		All   bool   `json:"all"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	code, group := strings.ToUpper(strings.TrimSpace(body.Code)), strings.ToUpper(strings.TrimSpace(body.Group))
	if code == "" && group == "" && !body.All {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "give a code, a group, or all"})
		return
	}
	n, err := h.store.UnlockWorkshopDay7(r.Context(), code, group, body.All)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to unlock"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"unlocked": n})
}

// WorkshopAdminScoring lists answers with keys for confirmation.
func (h *Handler) WorkshopAdminScoring(w http.ResponseWriter, r *http.Request) {
	views, err := h.answerViews(r.Context(), "", r.URL.Query().Get("pending") == "1")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load answers"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"answers": views})
}

// WorkshopAdminGrade confirms, overrides or (null) clears a decision.
func (h *Handler) WorkshopAdminGrade(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code       string `json:"code"`
		Day        int    `json:"day"`
		QuestionID string `json:"question_id"`
		Correct    *bool  `json:"correct"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || (body.Day != 1 && body.Day != 7) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	err := h.store.GradeWorkshopAnswer(r.Context(), strings.ToUpper(body.Code), body.Day, body.QuestionID, body.Correct, middleware.GetUserID(r.Context()))
	if errors.Is(err, store.ErrWorkshopNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "answer not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// WorkshopTheories are the tags allowed on the requirements board.
var WorkshopTheories = []string{"transience", "schema", "cognitive_load", "other"}

// WorkshopAdminRequirements returns the board.
func (h *Handler) WorkshopAdminRequirements(w http.ResponseWriter, r *http.Request) {
	rows, err := h.store.ListWorkshopRequirements(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requirements": rows})
}

var workshopSourcesPattern = regexp.MustCompile(`^(P[0-9]{2,}(\s*,\s*P[0-9]{2,})*)?$`)

// WorkshopAdminAddRequirement adds a line to the board.
func (h *Handler) WorkshopAdminAddRequirement(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text    string `json:"text"`
		Theory  string `json:"theory"`
		Sources string `json:"sources"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	text := trimRunes(body.Text, 500)
	sources := strings.ToUpper(strings.TrimSpace(body.Sources))
	if text == "" || !oneOf(body.Theory, WorkshopTheories...) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Write the requirement and pick a theory"})
		return
	}
	if len(sources) > 300 || !workshopSourcesPattern.MatchString(sources) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Sources must be participant codes, like P03, P07"})
		return
	}
	row, err := h.store.AddWorkshopRequirement(r.Context(), text, body.Theory, sources)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save"})
		return
	}
	writeJSON(w, http.StatusCreated, row)
}

func requirementID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return 0, false
	}
	return id, true
}

// WorkshopAdminVoteRequirement adds +1 or -1.
func (h *Handler) WorkshopAdminVoteRequirement(w http.ResponseWriter, r *http.Request) {
	id, ok := requirementID(w, r)
	if !ok {
		return
	}
	var body struct {
		Delta int `json:"delta"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || (body.Delta != 1 && body.Delta != -1) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "delta must be 1 or -1"})
		return
	}
	if err := h.store.VoteWorkshopRequirement(r.Context(), id, body.Delta); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// WorkshopAdminDeleteRequirement removes a line.
func (h *Handler) WorkshopAdminDeleteRequirement(w http.ResponseWriter, r *http.Request) {
	id, ok := requirementID(w, r)
	if !ok {
		return
	}
	if err := h.store.DeleteWorkshopRequirement(r.Context(), id); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func fmtInt(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

// WorkshopAdminExport streams the CSV exports. Study exports carry
// participant codes only; contacts.csv is the only file with email, name or phone.
func (h *Handler) WorkshopAdminExport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := chi.URLParam(r, "name")
	var header []string
	var rows [][]string
	switch name {
	case "summary.csv":
		summary, err := h.workshopSummary(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "export failed"})
			return
		}
		header = []string{"code", "group", "reading_version", "day1_set", "faculty", "year", "current", "registered_at", "day1_done_at",
			"day7_unlocked_at", "day7_started_at", "day7_done_at", "gap_days", "day1_pct", "day7_pct", "day7_asked_day1_pct", "day7_not_asked_pct",
			"day7_paragraph_pct", "day7_points_pct", "prediction", "prediction_diff", "day7_mean_confidence", "unconfirmed_answers",
			"audio_consent", "day7_mode", "withdrawn"}
		for _, s := range summary {
			gap := ""
			if s.GapDays != nil {
				gap = strconv.FormatFloat(*s.GapDays, 'f', 1, 64)
			}
			rows = append(rows, []string{s.Code, s.Group, s.ReadingVersion, s.Day1Set, s.Faculty, s.Year, s.Current, fmtTime(&s.RegisteredAt),
				fmtTime(s.Day1DoneAt), fmtTime(s.Day7UnlockedAt), fmtTime(s.Day7StartedAt), fmtTime(s.Day7DoneAt), gap, fmtInt(s.Day1Pct), fmtInt(s.Day7Pct),
				fmtInt(s.Day7AskedDay1Pct), fmtInt(s.Day7NotAskedPct), fmtInt(s.Day7ParagraphPct), fmtInt(s.Day7PointsPct), fmtInt(s.Prediction),
				fmtInt(s.PredictionDiff), fmtInt(s.Day7MeanConfidence), strconv.Itoa(s.Unconfirmed), strconv.FormatBool(s.AudioConsent), s.Day7Mode,
				strconv.FormatBool(s.Withdrawn)})
		}
	case "answers.csv":
		views, err := h.answerViews(ctx, "", false)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "export failed"})
			return
		}
		header = []string{"code", "day", "question_id", "set", "part", "format", "asked_day1", "answer", "confidence", "auto_correct", "final_correct", "confirmed"}
		for _, a := range views {
			final := a.AutoCorrect
			if a.FinalCorrect != nil {
				final = *a.FinalCorrect
			}
			rows = append(rows, []string{a.Code, strconv.Itoa(a.Day), a.QuestionID, a.Set, a.Part, a.Format, strconv.FormatBool(a.AskedDay1),
				a.Answer, fmtInt(a.Confidence), strconv.FormatBool(a.AutoCorrect), strconv.FormatBool(final), strconv.FormatBool(a.FinalCorrect != nil)})
		}
	case "responses.csv":
		responses, err := h.store.ListWorkshopResponses(ctx, "")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "export failed"})
			return
		}
		header = []string{"code", "day", "step", "data_json", "submitted_at"}
		for _, x := range responses {
			raw, _ := json.Marshal(x.Data)
			rows = append(rows, []string{x.Code, strconv.Itoa(x.Day), x.Step, string(raw), fmtTime(&x.SubmittedAt)})
		}
	case "requirements.csv":
		reqs, err := h.store.ListWorkshopRequirements(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "export failed"})
			return
		}
		header = []string{"id", "text", "theory", "sources", "votes", "created_at"}
		for _, x := range reqs {
			rows = append(rows, []string{strconv.FormatInt(x.ID, 10), x.Text, x.Theory, x.Sources, strconv.Itoa(x.Votes), fmtTime(&x.CreatedAt)})
		}
	case "contacts.csv":
		contacts, err := h.store.ListWorkshopContacts(ctx)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "export failed"})
			return
		}
		header = []string{"code", "group", "email", "name", "phone"}
		for _, x := range contacts {
			rows = append(rows, []string{x.Code, x.Group, x.Email, x.Name, x.Phone})
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	out := startCSV(w, "workshop-"+name)
	_ = out.Write(header)
	for _, row := range rows {
		for i := range row {
			row[i] = csvCell(row[i])
		}
		_ = out.Write(row)
	}
	out.Flush()
}

func trimRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
