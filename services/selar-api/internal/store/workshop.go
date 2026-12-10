// workshop.go — Postgres access for the formative design workshop
// (migration 026, docs/WORKSHOP.md). Step order and validation rules live in
// internal/workshop; this file only persists them.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrWorkshopNotParticipant means the account has not consented.
	ErrWorkshopNotParticipant = errors.New("not a workshop participant")
	// ErrWorkshopAlreadyJoined means the account already has a participant record.
	ErrWorkshopAlreadyJoined = errors.New("already registered for the workshop")
	// ErrWorkshopNotFound means no participant, answer, upload or requirement matched.
	ErrWorkshopNotFound = errors.New("not found")
)

// WorkshopParticipant is one consenting account.
type WorkshopParticipant struct {
	ID             string     `json:"-"`
	UserID         string     `json:"-"`
	Seq            int        `json:"-"`
	Code           string     `json:"code"`
	Group          string     `json:"group"`
	ReadingVersion string     `json:"reading_version"`
	Day1Set        string     `json:"day1_set"`
	Faculty        string     `json:"faculty"`
	Year           string     `json:"year"`
	ConsentVersion string     `json:"consent_version"`
	ConsentedAt    time.Time  `json:"consented_at"`
	AudioConsent   bool       `json:"audio_consent"`
	Phase          int        `json:"phase"`
	Step           int        `json:"step"`
	ReadStartedAt  *time.Time `json:"read_started_at"`
	Day1DoneAt     *time.Time `json:"day1_done_at"`
	Day7UnlockedAt *time.Time `json:"day7_unlocked_at"`
	Day7StartedAt  *time.Time `json:"day7_started_at"`
	Day7DoneAt     *time.Time `json:"day7_done_at"`
	Day7Mode       *string    `json:"day7_mode"`
	WithdrawnAt    *time.Time `json:"withdrawn_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

const workshopParticipantColumns = `id, user_id, seq, code, group_label, reading_version, day1_set, faculty,
	year_of_study, consent_version, consented_at, audio_consent, phase, step, read_started_at, day1_done_at,
	day7_unlocked_at, day7_started_at, day7_done_at, day7_mode, withdrawn_at, created_at`

func scanWorkshopParticipant(row pgx.Row) (*WorkshopParticipant, error) {
	p := &WorkshopParticipant{}
	err := row.Scan(&p.ID, &p.UserID, &p.Seq, &p.Code, &p.Group, &p.ReadingVersion, &p.Day1Set, &p.Faculty,
		&p.Year, &p.ConsentVersion, &p.ConsentedAt, &p.AudioConsent, &p.Phase, &p.Step, &p.ReadStartedAt, &p.Day1DoneAt,
		&p.Day7UnlockedAt, &p.Day7StartedAt, &p.Day7DoneAt, &p.Day7Mode, &p.WithdrawnAt, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrWorkshopNotParticipant
	}
	return p, err
}

// WorkshopJoin is the consent-page submission, already validated.
type WorkshopJoin struct {
	UserID         string
	Group          string
	Faculty        string
	Year           string
	ConsentVersion string
	ConsentItems   []string
	AudioConsent   bool
	Name           string
	Phone          string
	// ArmFor maps the allocated sequence number to (reading version, day-1 set).
	ArmFor  func(seq int) (string, string)
	CodeFor func(seq int) string
}

// JoinWorkshop allocates the next code and arm, records consent and marks the
// account as excluded from the main study, all in one transaction.
func (s *Store) JoinWorkshop(ctx context.Context, in WorkshopJoin) (*WorkshopParticipant, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workshop_participants WHERE user_id = $1)`, in.UserID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrWorkshopAlreadyJoined
	}
	var seq int
	// The single-row counter serialises allocation, so codes and the arm
	// rotation have no gaps or duplicates under concurrent registrations.
	if err := tx.QueryRow(ctx, `UPDATE workshop_counter SET next = next + 1 RETURNING next - 1`).Scan(&seq); err != nil {
		return nil, err
	}
	version, set := in.ArmFor(seq)
	items, _ := json.Marshal(in.ConsentItems)
	p, err := scanWorkshopParticipant(tx.QueryRow(ctx, `INSERT INTO workshop_participants
		(user_id, seq, code, group_label, reading_version, day1_set, faculty, year_of_study, consent_version, consent_items, audio_consent)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING `+workshopParticipantColumns,
		in.UserID, seq, in.CodeFor(seq), in.Group, version, set, in.Faculty, in.Year, in.ConsentVersion, items, in.AudioConsent))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workshop_contacts (participant_id, name, phone) VALUES ($1,$2,$3)`, p.ID, in.Name, in.Phone); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET study_exclusion = 'design_workshop' WHERE id = $1`, in.UserID); err != nil {
		return nil, err
	}
	if err := insertWorkshopEvent(ctx, tx, p.ID, "consented", map[string]any{"group": in.Group, "audio": in.AudioConsent}); err != nil {
		return nil, err
	}
	return p, tx.Commit(ctx)
}

// WithdrawWorkshop removes a participant's study data on request.
func (s *Store) WithdrawWorkshop(ctx context.Context, participantID string) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var withdrawn *time.Time
	if err := tx.QueryRow(ctx, `SELECT withdrawn_at FROM workshop_participants WHERE id = $1 FOR UPDATE`, participantID).Scan(&withdrawn); err != nil {
		return nil, err
	}
	if withdrawn != nil {
		return nil, nil
	}
	locators, err := withdrawWorkshopTx(ctx, tx, participantID)
	if err != nil {
		return nil, err
	}
	return locators, tx.Commit(ctx)
}

func insertWorkshopEvent(ctx context.Context, q pgx.Tx, participantID, kind string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, _ := json.Marshal(detail)
	_, err := q.Exec(ctx, `INSERT INTO workshop_events (participant_id, kind, detail) VALUES ($1,$2,$3)`, participantID, kind, raw)
	return err
}

// LogWorkshopEvent records a timeline entry outside a transaction.
func (s *Store) LogWorkshopEvent(ctx context.Context, participantID, kind string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, _ := json.Marshal(detail)
	var id any
	if participantID != "" {
		id = participantID
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO workshop_events (participant_id, kind, detail) VALUES ($1,$2,$3)`, id, kind, raw)
	return err
}

// GetWorkshopParticipantByUser returns the caller's record.
func (s *Store) GetWorkshopParticipantByUser(ctx context.Context, userID string) (*WorkshopParticipant, error) {
	return scanWorkshopParticipant(s.pool.QueryRow(ctx, `SELECT `+workshopParticipantColumns+` FROM workshop_participants WHERE user_id = $1`, userID))
}

// GetWorkshopParticipantByCode is the facilitator lookup.
func (s *Store) GetWorkshopParticipantByCode(ctx context.Context, code string) (*WorkshopParticipant, error) {
	p, err := scanWorkshopParticipant(s.pool.QueryRow(ctx, `SELECT `+workshopParticipantColumns+` FROM workshop_participants WHERE code = $1`, code))
	if errors.Is(err, ErrWorkshopNotParticipant) {
		return nil, ErrWorkshopNotFound
	}
	return p, err
}

// ListWorkshopParticipants returns everyone in code order.
func (s *Store) ListWorkshopParticipants(ctx context.Context) ([]*WorkshopParticipant, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+workshopParticipantColumns+` FROM workshop_participants ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*WorkshopParticipant
	for rows.Next() {
		p, err := scanWorkshopParticipant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// StartWorkshopReading stamps the server-side reading start once.
// now comes from the handler clock so the 6-minute timer is testable.
func (s *Store) StartWorkshopReading(ctx context.Context, participantID string, now time.Time) (time.Time, error) {
	var started time.Time
	err := s.pool.QueryRow(ctx, `UPDATE workshop_participants SET read_started_at = COALESCE(read_started_at, $2)
		WHERE id = $1 RETURNING read_started_at`, participantID, now).Scan(&started)
	return started, err
}

// OpenWorkshopDay7 moves a participant who finished Day 1 into Day 7.
func (s *Store) OpenWorkshopDay7(ctx context.Context, participantID string, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE workshop_participants SET phase = 7, step = 0, day7_started_at = $2
		WHERE id = $1 AND phase = 1 AND day1_done_at IS NOT NULL AND withdrawn_at IS NULL`, participantID, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		if err := insertWorkshopEvent(ctx, tx, participantID, "day7_started", nil); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// WorkshopAnswer is a stored quiz answer.
type WorkshopAnswer struct {
	Code         string     `json:"code"`
	Day          int        `json:"day"`
	QuestionID   string     `json:"question_id"`
	Answer       string     `json:"answer"`
	Confidence   *int       `json:"confidence"`
	AutoCorrect  bool       `json:"auto_correct"`
	FinalCorrect *bool      `json:"final_correct"`
	GradedAt     *time.Time `json:"graded_at"`
}

// WorkshopStepSubmission is one validated step.
type WorkshopStepSubmission struct {
	ParticipantID string
	Day           int
	Step          int
	StepID        string
	LastStep      bool
	Data          map[string]any
	Answers       []WorkshopAnswerInput
	Withdraw      bool
	// Now is the handler clock (completion timestamps drive the Day 7 lock).
	Now time.Time
}

// WorkshopAnswerInput is one answer to insert.
type WorkshopAnswerInput struct {
	QuestionID string
	Answer     string
	Confidence *int
	Auto       bool
}

// ErrWorkshopStepClosed means the submitted step is not the current one.
var ErrWorkshopStepClosed = errors.New("That step is not open. Refresh the page.")

// SubmitWorkshopStep stores a step and advances exactly one position. The row
// lock plus the (phase, step) check make "no going back / no skipping" hold
// even for concurrent or replayed submissions.
func (s *Store) SubmitWorkshopStep(ctx context.Context, in WorkshopStepSubmission) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var phase, step int
	var withdrawn *time.Time
	if err := tx.QueryRow(ctx, `SELECT phase, step, withdrawn_at FROM workshop_participants WHERE id = $1 FOR UPDATE`,
		in.ParticipantID).Scan(&phase, &step, &withdrawn); err != nil {
		return nil, err
	}
	if withdrawn != nil || phase != in.Day || step != in.Step {
		return nil, ErrWorkshopStepClosed
	}
	raw, _ := json.Marshal(in.Data)
	if _, err := tx.Exec(ctx, `INSERT INTO workshop_responses (participant_id, day, step, data) VALUES ($1,$2,$3,$4)`,
		in.ParticipantID, in.Day, in.StepID, raw); err != nil {
		return nil, err
	}
	for _, a := range in.Answers {
		if _, err := tx.Exec(ctx, `INSERT INTO workshop_answers (participant_id, day, question_id, answer, confidence, auto_correct)
			VALUES ($1,$2,$3,$4,$5,$6)`, in.ParticipantID, in.Day, a.QuestionID, a.Answer, a.Confidence, a.Auto); err != nil {
			return nil, err
		}
	}
	done := ""
	if in.LastStep && in.Day == 1 {
		done = ", day1_done_at = $2"
	} else if in.LastStep && in.Day == 7 {
		done = ", day7_done_at = $2"
	}
	args := []any{in.ParticipantID}
	if done != "" {
		args = append(args, in.Now)
	}
	if _, err := tx.Exec(ctx, `UPDATE workshop_participants SET step = step + 1`+done+` WHERE id = $1`, args...); err != nil {
		return nil, err
	}
	if err := insertWorkshopEvent(ctx, tx, in.ParticipantID, "step_done", map[string]any{"day": in.Day, "step": in.StepID}); err != nil {
		return nil, err
	}
	var locators []string
	if in.Withdraw {
		if locators, err = withdrawWorkshopTx(ctx, tx, in.ParticipantID); err != nil {
			return nil, err
		}
	}
	return locators, tx.Commit(ctx)
}

// withdrawWorkshopTx deletes the participant's study data, keeping only the
// code, group, arm and timestamps so codes are never reused and the
// counterbalancing record stays intact. It returns photo locators to delete.
func withdrawWorkshopTx(ctx context.Context, tx pgx.Tx, participantID string) ([]string, error) {
	rows, err := tx.Query(ctx, `DELETE FROM workshop_uploads WHERE participant_id = $1 RETURNING locator`, participantID)
	if err != nil {
		return nil, err
	}
	var locators []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			rows.Close()
			return nil, err
		}
		locators = append(locators, l)
	}
	rows.Close()
	for _, q := range []string{
		`DELETE FROM workshop_responses WHERE participant_id = $1`,
		`DELETE FROM workshop_answers WHERE participant_id = $1`,
		`DELETE FROM workshop_contacts WHERE participant_id = $1`,
		`UPDATE workshop_participants SET withdrawn_at = now(), faculty = '', year_of_study = '' WHERE id = $1`,
	} {
		if _, err := tx.Exec(ctx, q, participantID); err != nil {
			return nil, err
		}
	}
	return locators, insertWorkshopEvent(ctx, tx, participantID, "withdrawn", nil)
}

// GetWorkshopResponse returns one stored step, or nil.
func (s *Store) GetWorkshopResponse(ctx context.Context, participantID string, day int, step string) (map[string]any, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT data FROM workshop_responses WHERE participant_id = $1 AND day = $2 AND step = $3`,
		participantID, day, step).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

// WorkshopUpload is a stored photo.
type WorkshopUpload struct {
	ID            string    `json:"id"`
	ParticipantID string    `json:"-"`
	Code          string    `json:"code,omitempty"`
	Day           int       `json:"day"`
	Kind          string    `json:"kind"`
	Locator       string    `json:"-"`
	ContentType   string    `json:"content_type"`
	SizeBytes     int       `json:"size_bytes"`
	UploadedBy    string    `json:"uploaded_by"`
	CreatedAt     time.Time `json:"created_at"`
}

// AddWorkshopUpload records a stored photo.
func (s *Store) AddWorkshopUpload(ctx context.Context, u *WorkshopUpload) error {
	if err := s.pool.QueryRow(ctx, `INSERT INTO workshop_uploads (id, participant_id, day, kind, locator, content_type, size_bytes, uploaded_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at`, u.ID, u.ParticipantID, u.Day, u.Kind, u.Locator, u.ContentType, u.SizeBytes, u.UploadedBy).
		Scan(&u.CreatedAt); err != nil {
		return err
	}
	return s.LogWorkshopEvent(ctx, u.ParticipantID, "photo_uploaded", map[string]any{"kind": u.Kind, "by": u.UploadedBy})
}

// HasWorkshopUpload reports whether a participant has a photo of a kind.
func (s *Store) HasWorkshopUpload(ctx context.Context, participantID, kind string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workshop_uploads WHERE participant_id = $1 AND kind = $2)`, participantID, kind).Scan(&ok)
	return ok, err
}

// LatestWorkshopUpload returns the newest photo of a kind, or nil.
func (s *Store) LatestWorkshopUpload(ctx context.Context, participantID, kind string) (*WorkshopUpload, error) {
	u := &WorkshopUpload{}
	err := s.pool.QueryRow(ctx, `SELECT id, participant_id, day, kind, locator, content_type, size_bytes, uploaded_by, created_at
		FROM workshop_uploads WHERE participant_id = $1 AND kind = $2 ORDER BY created_at DESC LIMIT 1`, participantID, kind).
		Scan(&u.ID, &u.ParticipantID, &u.Day, &u.Kind, &u.Locator, &u.ContentType, &u.SizeBytes, &u.UploadedBy, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// GetWorkshopUpload returns a photo. A non-empty participantID restricts the
// lookup to that participant's own photos.
func (s *Store) GetWorkshopUpload(ctx context.Context, id, participantID string) (*WorkshopUpload, error) {
	u := &WorkshopUpload{}
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.participant_id, p.code, u.day, u.kind, u.locator, u.content_type, u.size_bytes, u.uploaded_by, u.created_at
		FROM workshop_uploads u JOIN workshop_participants p ON p.id = u.participant_id
		WHERE u.id = $1 AND ($2 = '' OR u.participant_id::text = $2)`, id, participantID).
		Scan(&u.ID, &u.ParticipantID, &u.Code, &u.Day, &u.Kind, &u.Locator, &u.ContentType, &u.SizeBytes, &u.UploadedBy, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrWorkshopNotFound
	}
	return u, err
}

// ListWorkshopUploads returns a participant's photos, oldest first.
func (s *Store) ListWorkshopUploads(ctx context.Context, participantID string) ([]WorkshopUpload, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, day, kind, content_type, size_bytes, uploaded_by, created_at
		FROM workshop_uploads WHERE participant_id = $1 ORDER BY created_at`, participantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkshopUpload{}
	for rows.Next() {
		var u WorkshopUpload
		if err := rows.Scan(&u.ID, &u.Day, &u.Kind, &u.ContentType, &u.SizeBytes, &u.UploadedBy, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// WorkshopResponse is a stored step for the facilitator view and export.
type WorkshopResponse struct {
	Code        string         `json:"code"`
	Day         int            `json:"day"`
	Step        string         `json:"step"`
	Data        map[string]any `json:"data"`
	SubmittedAt time.Time      `json:"submitted_at"`
}

// ListWorkshopResponses returns stored steps (all participants when participantID is "").
func (s *Store) ListWorkshopResponses(ctx context.Context, participantID string) ([]WorkshopResponse, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.code, r.day, r.step, r.data, r.submitted_at
		FROM workshop_responses r JOIN workshop_participants p ON p.id = r.participant_id
		WHERE $1 = '' OR r.participant_id::text = $1 ORDER BY p.seq, r.day, r.submitted_at`, participantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkshopResponse{}
	for rows.Next() {
		var r WorkshopResponse
		var raw []byte
		if err := rows.Scan(&r.Code, &r.Day, &r.Step, &raw, &r.SubmittedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &r.Data)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListWorkshopAnswers returns answers (all participants when participantID is "").
// With pendingOnly, only answers without a facilitator decision are returned.
func (s *Store) ListWorkshopAnswers(ctx context.Context, participantID string, pendingOnly bool) ([]WorkshopAnswer, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.code, a.day, a.question_id, a.answer, a.confidence, a.auto_correct, a.final_correct, a.graded_at
		FROM workshop_answers a JOIN workshop_participants p ON p.id = a.participant_id
		WHERE ($1 = '' OR a.participant_id::text = $1) AND (NOT $2 OR a.final_correct IS NULL)
		ORDER BY p.seq, a.day, length(a.question_id), a.question_id`, participantID, pendingOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkshopAnswer{}
	for rows.Next() {
		var a WorkshopAnswer
		var conf *int16
		if err := rows.Scan(&a.Code, &a.Day, &a.QuestionID, &a.Answer, &conf, &a.AutoCorrect, &a.FinalCorrect, &a.GradedAt); err != nil {
			return nil, err
		}
		if conf != nil {
			c := int(*conf)
			a.Confidence = &c
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GradeWorkshopAnswer stores (or with nil clears) the facilitator decision.
func (s *Store) GradeWorkshopAnswer(ctx context.Context, code string, day int, questionID string, correct *bool, graderID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE workshop_answers a SET final_correct = $4,
		graded_by = CASE WHEN $4::boolean IS NULL THEN NULL ELSE $5::uuid END,
		graded_at = CASE WHEN $4::boolean IS NULL THEN NULL ELSE now() END
		FROM workshop_participants p WHERE p.id = a.participant_id AND p.code = $1 AND a.day = $2 AND a.question_id = $3`,
		code, day, questionID, correct, graderID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrWorkshopNotFound
	}
	return nil
}

// UnlockWorkshopDay7 opens Day 7 early for one code, a group, or (both
// empty) everyone who finished Day 1. It returns how many were unlocked.
func (s *Store) UnlockWorkshopDay7(ctx context.Context, code, group string, all bool) (int64, error) {
	where := `day1_done_at IS NOT NULL AND day7_unlocked_at IS NULL AND withdrawn_at IS NULL`
	var args []any
	switch {
	case code != "":
		where += ` AND code = $1`
		args = append(args, code)
	case group != "":
		where += ` AND group_label = $1`
		args = append(args, group)
	case !all:
		return 0, ErrWorkshopNotFound
	}
	rows, err := s.pool.Query(ctx, `UPDATE workshop_participants SET day7_unlocked_at = now() WHERE `+where+` RETURNING id`, args...)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		_ = s.LogWorkshopEvent(ctx, id, "day7_unlocked", map[string]any{"scope": map[bool]string{true: "one", false: "group"}[code != ""]})
	}
	return int64(len(ids)), rows.Err()
}

// SetWorkshopMode records whether Day 7 was in person or remote.
func (s *Store) SetWorkshopMode(ctx context.Context, code string, mode *string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE workshop_participants SET day7_mode = $2 WHERE code = $1`, code, mode)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrWorkshopNotFound
	}
	return nil
}

// WorkshopEvent is a timeline entry.
type WorkshopEvent struct {
	Kind   string         `json:"kind"`
	Detail map[string]any `json:"detail"`
	At     time.Time      `json:"at"`
}

// ListWorkshopEvents returns a participant's timeline.
func (s *Store) ListWorkshopEvents(ctx context.Context, participantID string) ([]WorkshopEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT kind, detail, at FROM workshop_events WHERE participant_id = $1 ORDER BY at, id`, participantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkshopEvent{}
	for rows.Next() {
		var e WorkshopEvent
		var raw []byte
		if err := rows.Scan(&e.Kind, &raw, &e.At); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// WorkshopRequirement is one line of the "Requirement finalised list".
type WorkshopRequirement struct {
	ID        int64     `json:"id"`
	Text      string    `json:"text"`
	Theory    string    `json:"theory"`
	Sources   string    `json:"sources"`
	Votes     int       `json:"votes"`
	CreatedAt time.Time `json:"created_at"`
}

// ListWorkshopRequirements returns the board, most votes first.
func (s *Store) ListWorkshopRequirements(ctx context.Context) ([]WorkshopRequirement, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, text, theory, sources, votes, created_at FROM workshop_requirements ORDER BY votes DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkshopRequirement{}
	for rows.Next() {
		var r WorkshopRequirement
		if err := rows.Scan(&r.ID, &r.Text, &r.Theory, &r.Sources, &r.Votes, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddWorkshopRequirement adds a line with one vote.
func (s *Store) AddWorkshopRequirement(ctx context.Context, text, theory, sources string) (*WorkshopRequirement, error) {
	r := &WorkshopRequirement{}
	err := s.pool.QueryRow(ctx, `INSERT INTO workshop_requirements (text, theory, sources, votes) VALUES ($1,$2,$3,1)
		RETURNING id, text, theory, sources, votes, created_at`, text, theory, sources).
		Scan(&r.ID, &r.Text, &r.Theory, &r.Sources, &r.Votes, &r.CreatedAt)
	return r, err
}

// VoteWorkshopRequirement adds delta (+1 or -1) to a line.
func (s *Store) VoteWorkshopRequirement(ctx context.Context, id int64, delta int) error {
	if delta != 1 && delta != -1 {
		return fmt.Errorf("delta must be 1 or -1")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE workshop_requirements SET votes = votes + $2 WHERE id = $1`, id, delta)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrWorkshopNotFound
	}
	return err
}

// DeleteWorkshopRequirement removes a line.
func (s *Store) DeleteWorkshopRequirement(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM workshop_requirements WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrWorkshopNotFound
	}
	return err
}

// WorkshopContact is a row of the separate contacts export.
type WorkshopContact struct {
	Code  string
	Group string
	Email string
	Name  string
	Phone string
}

// ListWorkshopContacts returns contacts for participants who have not withdrawn.
func (s *Store) ListWorkshopContacts(ctx context.Context) ([]WorkshopContact, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.code, p.group_label, u.email, COALESCE(c.name, ''), COALESCE(c.phone, '')
		FROM workshop_participants p JOIN users u ON u.id = p.user_id
		LEFT JOIN workshop_contacts c ON c.participant_id = p.id
		WHERE p.withdrawn_at IS NULL ORDER BY p.seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkshopContact
	for rows.Next() {
		var c WorkshopContact
		if err := rows.Scan(&c.Code, &c.Group, &c.Email, &c.Name, &c.Phone); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
