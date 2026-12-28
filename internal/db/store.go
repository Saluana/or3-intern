package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"

	"or3-intern/internal/scope"
)

// MemoryKind classifies the content type of a memory_notes row.
type MemoryKind = string

const (
	MemoryKindNote       MemoryKind = "note"
	MemoryKindSummary    MemoryKind = "summary"
	MemoryKindFact       MemoryKind = "fact"
	MemoryKindPreference MemoryKind = "preference"
	MemoryKindGoal       MemoryKind = "goal"
	MemoryKindProcedure  MemoryKind = "procedure"
	MemoryKindEpisode    MemoryKind = "episode"
	MemoryKindDecision   MemoryKind = "decision"
	MemoryKindWarning    MemoryKind = "warning"
	MemoryKindArtifact   MemoryKind = "artifact_summary"
	MemoryKindFile       MemoryKind = "file_summary"
)

// MemoryStatus tracks the lifecycle state of a memory_notes row.
type MemoryStatus = string

const (
	MemoryStatusActive     MemoryStatus = "active"
	MemoryStatusStale      MemoryStatus = "stale"
	MemoryStatusSuperseded MemoryStatus = "superseded"
)

// maxImportance caps the importance value stored on a memory note.
const maxImportance = 1.0

type Message struct {
	ID          int64
	SessionKey  string
	Role        string
	Content     string
	PayloadJSON string
	CreatedAt   int64
}

type ConsolidationMessage struct {
	ID      int64
	Role    string
	Content string
}

type ContextCompaction struct {
	ScopeKey        string
	SessionKey      string
	Summary         string
	CutoffMessageID int64
	MessageRefsJSON string
	CreatedAt       int64
	UpdatedAt       int64
}

// TypedNoteInput holds the data for a single typed memory note write.
type TypedNoteInput struct {
	Text             string
	Summary          string
	Embedding        []byte
	EmbedFingerprint string
	SourceMsgID      sql.NullInt64
	SourceArtifactID string
	Tags             string
	Kind             string
	Status           string
	Importance       float64
	Confidence       float64
	UpdatedAt        int64
	ExpiresAt        int64
	SupersedesID     int64
}

type ConsolidationWrite struct {
	SessionKey string
	ScopeKey   string
	// Primary summary note (optional).
	NoteText         string
	Embedding        []byte
	EmbedFingerprint string
	SourceMsgID      sql.NullInt64
	NoteTags         string
	NoteKind         string // defaults to MemoryKindSummary when NoteText is set
	// Additional typed notes (facts, preferences, goals, procedures).
	ExtraNotes    []TypedNoteInput
	CanonicalKey  string
	CanonicalText string
	CursorMsgID   int64
}

func (d *DB) EnsureSession(ctx context.Context, key string) error {
	now := NowMS()
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO sessions(key, created_at, updated_at) VALUES(?,?,?)
		 ON CONFLICT(key) DO UPDATE SET updated_at=excluded.updated_at`,
		key, now, now)
	return err
}

func (d *DB) AppendMessage(ctx context.Context, sessionKey, role, content string, payload any) (int64, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = tx.Rollback()
	}()
	id, err := appendMessageTx(ctx, tx, sessionKey, role, content, payload)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

const (
	defaultMessageHistoryLimit = 40
	maxMessageHistoryLimit     = 500
)

func clampMessageHistoryLimit(limit int) int {
	if limit <= 0 {
		return defaultMessageHistoryLimit
	}
	if limit > maxMessageHistoryLimit {
		return maxMessageHistoryLimit
	}
	return limit
}

func (d *DB) GetLastMessages(ctx context.Context, sessionKey string, limit int) ([]Message, error) {
	limit = clampMessageHistoryLimit(limit)
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, session_key, role, content, payload_json, created_at
		 FROM messages WHERE session_key=? ORDER BY id DESC LIMIT ?`, sessionKey, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionKey, &m.Role, &m.Content, &m.PayloadJSON, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	// reverse to chronological
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	// align so first is user (best-effort)
	for len(out) > 0 && out[0].Role != "user" {
		out = out[1:]
	}
	return out, rows.Err()
}

func (d *DB) UpsertContextCompaction(ctx context.Context, row ContextCompaction) error {
	scopeKey := strings.TrimSpace(row.ScopeKey)
	if scopeKey == "" {
		return fmt.Errorf("scope key required")
	}
	sessionKey := strings.TrimSpace(row.SessionKey)
	if sessionKey == "" {
		sessionKey = scopeKey
	}
	refs := strings.TrimSpace(row.MessageRefsJSON)
	if refs == "" {
		refs = "[]"
	}
	now := NowMS()
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO context_compactions(
		scope_key, session_key, summary, cutoff_message_id, message_refs_json, created_at, updated_at
	) VALUES(?,?,?,?,?,?,?)
	ON CONFLICT(scope_key) DO UPDATE SET
		session_key=excluded.session_key,
		summary=excluded.summary,
		cutoff_message_id=excluded.cutoff_message_id,
		message_refs_json=excluded.message_refs_json,
		updated_at=excluded.updated_at`,
		scopeKey, sessionKey, strings.TrimSpace(row.Summary), row.CutoffMessageID, refs, now, now)
	return err
}

func (d *DB) GetContextCompaction(ctx context.Context, scopeKey string) (ContextCompaction, bool, error) {
	scopeKey = strings.TrimSpace(scopeKey)
	if scopeKey == "" {
		return ContextCompaction{}, false, nil
	}
	var row ContextCompaction
	err := d.SQL.QueryRowContext(ctx, `SELECT scope_key, session_key, summary, cutoff_message_id, message_refs_json, created_at, updated_at
		FROM context_compactions WHERE scope_key=?`, scopeKey).Scan(
		&row.ScopeKey, &row.SessionKey, &row.Summary, &row.CutoffMessageID, &row.MessageRefsJSON, &row.CreatedAt, &row.UpdatedAt)
	if err == sql.ErrNoRows {
		return ContextCompaction{}, false, nil
	}
	if err != nil {
		return ContextCompaction{}, false, err
	}
	return row, true, nil
}

func (d *DB) GetPinned(ctx context.Context, sessionKey string) (map[string]string, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT key, content FROM memory_pinned
		 WHERE session_key IN (?, ?)
		 ORDER BY CASE WHEN session_key=? THEN 1 ELSE 0 END, key`,
		scope.GlobalMemoryScope, sessionKey, sessionKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, c string
		if err := rows.Scan(&k, &c); err != nil {
			return nil, err
		}
		out[k] = c
	}
	return out, rows.Err()
}

func (d *DB) GetPinnedValueExact(ctx context.Context, sessionKey, key string) (string, bool, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	row := d.SQL.QueryRowContext(ctx,
		`SELECT content FROM memory_pinned WHERE session_key=? AND key=?`,
		sessionKey, key)
	var out string
	if err := row.Scan(&out); err != nil {
		if err == sql.ErrNoRows {
			return "", false, nil
		}
		return "", false, err
	}
	return out, true, nil
}

func (d *DB) GetPinnedValue(ctx context.Context, sessionKey, key string) (string, bool, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	if sessionKey == scope.GlobalMemoryScope {
		return d.GetPinnedValueExact(ctx, scope.GlobalMemoryScope, key)
	}
	out, ok, err := d.GetPinnedValueExact(ctx, sessionKey, key)
	if err != nil {
		return "", false, err
	}
	if ok {
		return out, true, nil
	}
	return d.GetPinnedValueExact(ctx, scope.GlobalMemoryScope, key)
}

func (d *DB) UpsertPinned(ctx context.Context, sessionKey, key, content string) error {
	sessionKey = normalizeMemorySession(sessionKey)
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO memory_pinned(session_key, key, content, updated_at) VALUES(?,?,?,?)
		 ON CONFLICT(session_key, key) DO UPDATE SET content=excluded.content, updated_at=excluded.updated_at`,
		sessionKey, key, content, NowMS())
	return err
}

type execContexter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func normalizeTypedNoteInput(input TypedNoteInput) TypedNoteInput {
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		kind = MemoryKindNote
	}
	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = MemoryStatusActive
	}
	importance := input.Importance
	if importance < 0 {
		importance = 0
	} else if importance > maxImportance {
		importance = maxImportance
	}
	confidence := input.Confidence
	if confidence < 0 {
		confidence = 0
	} else if confidence > 1 {
		confidence = 1
	}
	updatedAt := input.UpdatedAt
	if updatedAt <= 0 {
		updatedAt = NowMS()
	}
	emb := input.Embedding
	if emb == nil {
		emb = make([]byte, 0)
	}
	return TypedNoteInput{
		Text:             input.Text,
		Summary:          strings.TrimSpace(input.Summary),
		Embedding:        emb,
		EmbedFingerprint: normalizeStoredEmbeddingFingerprint(emb, input.EmbedFingerprint),
		SourceMsgID:      input.SourceMsgID,
		SourceArtifactID: strings.TrimSpace(input.SourceArtifactID),
		Tags:             input.Tags,
		Kind:             kind,
		Status:           status,
		Importance:       importance,
		Confidence:       confidence,
		UpdatedAt:        updatedAt,
		ExpiresAt:        input.ExpiresAt,
		SupersedesID:     input.SupersedesID,
	}
}

func insertMemoryNoteTypedExec(ctx context.Context, execer execContexter, sessionKey string, input TypedNoteInput) (int64, error) {
	res, err := execer.ExecContext(ctx,
		`INSERT INTO memory_notes(
			session_key, text, summary, embedding, embed_fingerprint, source_message_id, source_artifact_id, tags,
			created_at, updated_at, expires_at, supersedes_id, kind, status, importance, confidence
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sessionKey, input.Text, input.Summary, input.Embedding, input.EmbedFingerprint, input.SourceMsgID, input.SourceArtifactID, input.Tags,
		NowMS(), input.UpdatedAt, input.ExpiresAt, sql.NullInt64{Int64: input.SupersedesID, Valid: input.SupersedesID > 0},
		input.Kind, input.Status, input.Importance, input.Confidence)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, nil
}

// InsertMemoryNote inserts a plain (untyped) memory note. It is a convenience
// wrapper around InsertMemoryNoteTyped that uses safe defaults for the new metadata fields.
func (d *DB) InsertMemoryNote(ctx context.Context, sessionKey, text string, embedding []byte, sourceMsgID sql.NullInt64, tags string) (int64, error) {
	return d.InsertMemoryNoteTyped(ctx, sessionKey, TypedNoteInput{
		Text:             text,
		Embedding:        embedding,
		EmbedFingerprint: "",
		SourceMsgID:      sourceMsgID,
		Tags:             tags,
		Kind:             MemoryKindNote,
		Status:           MemoryStatusActive,
	})
}

// InsertMemoryNoteTyped inserts a memory note with explicit metadata fields.
func (d *DB) InsertMemoryNoteTyped(ctx context.Context, sessionKey string, input TypedNoteInput) (int64, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	input = normalizeTypedNoteInput(input)
	if err := d.validateMemoryEmbeddingProfile(ctx, input.Embedding, input.EmbedFingerprint); err != nil {
		return 0, err
	}
	id, err := insertMemoryNoteTypedExec(ctx, d.SQL, sessionKey, input)
	if err != nil {
		return 0, err
	}
	if err := d.indexMemoryNoteVector(ctx, id, sessionKey, input.Text, input.Embedding); err != nil {
		_, _ = d.SQL.ExecContext(ctx, `DELETE FROM memory_notes WHERE id=?`, id)
		return 0, err
	}
	return id, nil
}

func (d *DB) UpdateMemoryNoteTyped(ctx context.Context, noteID int64, input TypedNoteInput) error {
	input = normalizeTypedNoteInput(input)
	if err := d.validateMemoryEmbeddingProfile(ctx, input.Embedding, input.EmbedFingerprint); err != nil {
		return err
	}
	var sessionKey string
	if err := d.SQL.QueryRowContext(ctx, `SELECT session_key FROM memory_notes WHERE id=?`, noteID).Scan(&sessionKey); err != nil {
		return err
	}
	res, err := d.SQL.ExecContext(ctx,
		`UPDATE memory_notes SET
			text=?, summary=?, embedding=?, embed_fingerprint=?, source_message_id=?, source_artifact_id=?, tags=?,
			updated_at=?, expires_at=?, supersedes_id=?, kind=?, status=?, importance=?, confidence=?
		 WHERE id=?`,
		input.Text, input.Summary, input.Embedding, input.EmbedFingerprint, input.SourceMsgID, input.SourceArtifactID, input.Tags,
		input.UpdatedAt, input.ExpiresAt, sql.NullInt64{Int64: input.SupersedesID, Valid: input.SupersedesID > 0},
		input.Kind, input.Status, input.Importance, input.Confidence, noteID)
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return sql.ErrNoRows
	}
	return d.indexMemoryNoteVector(ctx, noteID, sessionKey, input.Text, input.Embedding)
}

func normalizeStoredEmbeddingFingerprint(embedding []byte, fingerprint string) string {
	if len(embedding) < 4 || len(embedding)%4 != 0 {
		return ""
	}
	return strings.TrimSpace(fingerprint)
}

func (d *DB) validateMemoryEmbeddingDims(ctx context.Context, embedding []byte) error {
	return d.validateMemoryEmbeddingProfile(ctx, embedding, "")
}

func (d *DB) validateMemoryEmbeddingProfile(ctx context.Context, embedding []byte, fingerprint string) error {
	if len(embedding) < 4 || len(embedding)%4 != 0 {
		return nil
	}
	want := len(embedding) / 4
	dims, err := d.MemoryVectorDims(ctx)
	if err != nil {
		return err
	}
	if dims == 0 {
		return d.EnsureMemoryVecIndexWithProfile(ctx, want, fingerprint)
	}
	if dims != want {
		return fmt.Errorf("memory vector dims mismatch: have %d want %d", dims, want)
	}
	if strings.TrimSpace(fingerprint) != "" {
		have, err := d.MemoryVectorFingerprint(ctx)
		if err != nil {
			return err
		}
		if strings.TrimSpace(have) == "" {
			return fmt.Errorf("memory embedding fingerprint mismatch: have %q want %q", "unknown", fingerprint)
		}
		if have != strings.TrimSpace(fingerprint) {
			return fmt.Errorf("memory embedding fingerprint mismatch: have %q want %q", have, fingerprint)
		}
	}
	return nil
}

func (d *DB) setMemoryNoteVectorDirty(ctx context.Context, noteID int64, dirty bool) error {
	if d == nil || noteID <= 0 {
		return nil
	}
	flag := 0
	if dirty {
		flag = 1
	}
	_, err := d.SQL.ExecContext(ctx, `UPDATE memory_notes SET vector_index_dirty=? WHERE id=?`, flag, noteID)
	return err
}

func (d *DB) indexMemoryNoteVector(ctx context.Context, noteID int64, sessionKey, text string, embedding []byte) error {
	if len(embedding) < 4 || len(embedding)%4 != 0 {
		return nil
	}
	if err := d.upsertMemoryVec(ctx, noteID, sessionKey, text, embedding); err != nil {
		dims, _ := d.MemoryVectorDims(ctx)
		fingerprint, _ := d.MemoryVectorFingerprint(ctx)
		log.Printf("memory vector upsert failed: note_id=%d scope_key=%q dims=%d fingerprint=%q err=%v", noteID, sessionKey, dims, fingerprint, err)
		SetLastVectorIndexError(err)
		_ = d.setMemoryNoteVectorDirty(ctx, noteID, true)
		return fmt.Errorf("memory vector index: %w", err)
	}
	return d.setMemoryNoteVectorDirty(ctx, noteID, false)
}

func (d *DB) markMemoryNoteVectorDirtyBestEffort(ctx context.Context, noteID int64, sessionKey, text string, embedding []byte, err error) {
	if len(embedding) < 4 || len(embedding)%4 != 0 {
		return
	}
	dims, _ := d.MemoryVectorDims(ctx)
	fingerprint, _ := d.MemoryVectorFingerprint(ctx)
	log.Printf("memory vector upsert failed: note_id=%d scope_key=%q dims=%d fingerprint=%q err=%v", noteID, sessionKey, dims, fingerprint, err)
	SetLastVectorIndexError(err)
	_ = d.setMemoryNoteVectorDirty(ctx, noteID, true)
}

func (d *DB) upsertMemoryVec(ctx context.Context, noteID int64, sessionKey, text string, embedding []byte) error {
	if d == nil || d.VecSQL == nil {
		return fmt.Errorf("memory vector index unavailable")
	}
	if len(embedding) < 4 || len(embedding)%4 != 0 {
		return nil
	}
	dims, err := d.MemoryVectorDims(ctx)
	if err != nil {
		return err
	}
	if dims == 0 {
		if err := d.EnsureMemoryVecIndexWithDim(ctx, len(embedding)/4); err != nil {
			return err
		}
		dims, err = d.MemoryVectorDims(ctx)
		if err != nil {
			return err
		}
	}
	if dims != len(embedding)/4 {
		return fmt.Errorf("memory vector dims mismatch: have %d want %d", dims, len(embedding)/4)
	}
	_, err = d.VecSQL.ExecContext(ctx,
		`INSERT OR REPLACE INTO memory_vec(note_id, session_key, embedding, text) VALUES(?,?,?,?)`,
		noteID, sessionKey, embedding, text)
	return err
}

type MemoryNoteRow struct {
	ID               int64
	SessionKey       string
	Text             string
	Summary          string
	Embedding        []byte
	SourceMessageID  sql.NullInt64
	SourceArtifactID sql.NullString
	Tags             string
	CreatedAt        int64
	UpdatedAt        int64
	ExpiresAt        int64
	SupersedesID     sql.NullInt64
	Kind             string
	Status           string
	Importance       float64
	Confidence       float64
	UseCount         int
	LastUsedAt       int64
}

func (d *DB) StreamMemoryNotes(ctx context.Context, sessionKey string) (*sql.Rows, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	return d.SQL.QueryContext(ctx,
		`SELECT id, text, embedding, source_message_id, tags, created_at FROM memory_notes
		 WHERE session_key IN (?, ?)`,
		scope.GlobalMemoryScope, sessionKey)
}

func (d *DB) StreamMemoryNotesScopeLimit(ctx context.Context, sessionKey string, limit int) (*sql.Rows, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	if limit <= 0 {
		return d.SQL.QueryContext(ctx,
			`SELECT id, text, embedding, source_message_id, tags, created_at
			 FROM memory_notes WHERE session_key=?`,
			sessionKey)
	}
	return d.SQL.QueryContext(ctx,
		`SELECT id, text, embedding, source_message_id, tags, created_at
		 FROM memory_notes WHERE session_key=? ORDER BY id DESC LIMIT ?`,
		sessionKey, limit)
}

func (d *DB) StreamMemoryNotesLimit(ctx context.Context, sessionKey string, limit int) (*sql.Rows, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	if limit <= 0 {
		return d.StreamMemoryNotes(ctx, sessionKey)
	}
	return d.SQL.QueryContext(ctx,
		`SELECT id, text, embedding, source_message_id, tags, created_at
		 FROM memory_notes WHERE session_key IN (?, ?) ORDER BY id DESC LIMIT ?`,
		scope.GlobalMemoryScope, sessionKey, limit)
}

type FTSCandidate struct {
	ID         int64
	Text       string
	Rank       float64
	CreatedAt  int64
	Kind       string
	Status     string
	Importance float64
	Confidence float64
	ExpiresAt  int64
	UseCount   int
	LastUsedAt int64
}

type VecCandidateRow struct {
	ID         int64
	Text       string
	Distance   float64
	CreatedAt  int64
	Kind       string
	Status     string
	Importance float64
	Confidence float64
	ExpiresAt  int64
	UseCount   int
	LastUsedAt int64
}

func (d *DB) SearchMemoryVectors(ctx context.Context, sessionKey string, queryVec []byte, k int) ([]VecCandidateRow, error) {
	if d == nil || k <= 0 || len(queryVec) == 0 {
		return nil, nil
	}
	scopes := []string{scope.GlobalMemoryScope}
	if trimmed := strings.TrimSpace(sessionKey); trimmed != "" && trimmed != scope.GlobalMemoryScope {
		scopes = append(scopes, normalizeMemorySession(trimmed))
	}
	seen := make(map[int64]struct{}, k*len(scopes))
	out := make([]VecCandidateRow, 0, k*len(scopes))
	for _, memoryScope := range scopes {
		rows, err := d.SearchVecScope(ctx, memoryScope, queryVec, k)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			rows, err = d.SearchVecScopeFallback(ctx, memoryScope, queryVec, k)
			if err != nil {
				return nil, err
			}
		}
		for _, row := range rows {
			if _, ok := seen[row.ID]; ok {
				continue
			}
			seen[row.ID] = struct{}{}
			out = append(out, row)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Distance != out[j].Distance {
			return out[i].Distance < out[j].Distance
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > k {
		out = out[:k]
	}
	return out, nil
}

func (d *DB) SearchVecScope(ctx context.Context, sessionKey string, queryVec []byte, k int) ([]VecCandidateRow, error) {
	if d == nil || d.VecSQL == nil {
		return nil, nil
	}
	if k <= 0 || len(queryVec) == 0 {
		return nil, nil
	}
	dims, err := d.MemoryVectorDims(ctx)
	if err != nil {
		return nil, err
	}
	if dims == 0 || len(queryVec) != dims*4 {
		return nil, nil
	}
	rows, err := d.VecSQL.QueryContext(ctx,
		`SELECT memory_vec.note_id, memory_vec.text, distance,
		        memory_notes.created_at, memory_notes.kind, memory_notes.status,
		        memory_notes.importance, memory_notes.confidence, memory_notes.expires_at,
		        memory_notes.use_count, memory_notes.last_used_at
		 FROM memory_vec
		 JOIN memory_notes ON memory_notes.id = memory_vec.note_id
		 WHERE memory_vec.embedding MATCH ? AND memory_vec.k = ? AND memory_vec.session_key = ?
		 ORDER BY distance`,
		queryVec, k, normalizeMemorySession(sessionKey))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVecCandidateRows(rows)
}

func (d *DB) SearchVecScopeFallback(ctx context.Context, sessionKey string, queryVec []byte, k int) ([]VecCandidateRow, error) {
	if d == nil || d.VecSQL == nil {
		return nil, nil
	}
	if k <= 0 || len(queryVec) == 0 || len(queryVec)%4 != 0 {
		return nil, nil
	}
	rows, err := d.VecSQL.QueryContext(ctx,
		`SELECT id, text, vec_distance_cosine(embedding, ?) AS distance,
		        created_at, kind, status, importance, confidence, expires_at, use_count, last_used_at
		 FROM memory_notes
		 WHERE session_key=? AND typeof(embedding)='blob' AND length(embedding)=?
		   AND embed_fingerprint = COALESCE(
		       (SELECT NULLIF(embed_fingerprint, '') FROM memory_vec_meta WHERE id=1),
		       embed_fingerprint)
		 ORDER BY distance ASC
		 LIMIT ?`,
		queryVec, normalizeMemorySession(sessionKey), len(queryVec), k)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanVecCandidateRows(rows)
}

func scanVecCandidateRows(rows *sql.Rows) ([]VecCandidateRow, error) {
	var out []VecCandidateRow
	for rows.Next() {
		var item VecCandidateRow
		var distance sql.NullFloat64
		if err := rows.Scan(
			&item.ID, &item.Text, &distance, &item.CreatedAt,
			&item.Kind, &item.Status, &item.Importance, &item.Confidence, &item.ExpiresAt, &item.UseCount, &item.LastUsedAt,
		); err != nil {
			return nil, err
		}
		if !distance.Valid {
			continue
		}
		item.Distance = distance.Float64
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DB) SearchFTS(ctx context.Context, sessionKey, query string, k int) ([]FTSCandidate, error) {
	sessionKey = normalizeMemorySession(sessionKey)
	// bm25 lower is better; invert
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT memory_fts.rowid, memory_fts.text, bm25(memory_fts) as rank,
		        memory_notes.created_at, memory_notes.kind, memory_notes.status,
		        memory_notes.importance, memory_notes.confidence, memory_notes.expires_at,
		        memory_notes.use_count, memory_notes.last_used_at
		 FROM memory_fts
		 JOIN memory_notes ON memory_notes.id = memory_fts.rowid
		 WHERE memory_fts MATCH ? AND memory_notes.session_key IN (?, ?)
		 ORDER BY rank LIMIT ?`,
		query, scope.GlobalMemoryScope, sessionKey, k)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FTSCandidate
	for rows.Next() {
		var c FTSCandidate
		if err := rows.Scan(
			&c.ID, &c.Text, &c.Rank, &c.CreatedAt,
			&c.Kind, &c.Status, &c.Importance, &c.Confidence, &c.ExpiresAt, &c.UseCount, &c.LastUsedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetConsolidationRange returns (lastConsolidatedID, oldestActiveID).
// oldestActiveID is the minimum ID among the last historyMax messages,
// or 0 if there are no messages in the session.
// Messages older than oldestActiveID (and newer than lastConsolidatedID)
// may be eligible for consolidation.
func (d *DB) GetConsolidationRange(ctx context.Context, sessionKey string, historyMax int) (lastConsolidatedID int64, oldestActiveID int64, err error) {
	row := d.SQL.QueryRowContext(ctx,
		`SELECT last_consolidated_msg_id FROM sessions WHERE key=?`, sessionKey)
	if scanErr := row.Scan(&lastConsolidatedID); scanErr != nil {
		if errors.Is(scanErr, sql.ErrNoRows) {
			// Session row not found yet → nothing to consolidate.
			return 0, 0, nil
		}
		return 0, 0, scanErr
	}

	// Oldest ID in the active window (last historyMax messages).
	// If the total number of messages is < historyMax, MIN returns NULL → 0.
	activeRow := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(id), 0) FROM
		 (SELECT id FROM messages WHERE session_key=? ORDER BY id DESC LIMIT ?)`,
		sessionKey, historyMax)
	if scanErr := activeRow.Scan(&oldestActiveID); scanErr != nil {
		return lastConsolidatedID, 0, scanErr
	}
	return lastConsolidatedID, oldestActiveID, nil
}

// GetMessagesForConsolidation returns messages with afterID < id < beforeID
// in chronological order. Used to build the window to summarize.
func (d *DB) GetMessagesForConsolidation(ctx context.Context, sessionKey string, afterID, beforeID int64) ([]Message, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, session_key, role, content, payload_json, created_at
		 FROM messages WHERE session_key=? AND id > ? AND id < ?
		 ORDER BY id ASC`,
		sessionKey, afterID, beforeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionKey, &m.Role, &m.Content, &m.PayloadJSON, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) GetConsolidationMessages(ctx context.Context, sessionKey string, afterID, beforeID int64, limit int) ([]ConsolidationMessage, error) {
	if beforeID <= 0 {
		beforeID = math.MaxInt64
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, role, content
		 FROM messages WHERE session_key=? AND id > ? AND id < ?
		 ORDER BY id ASC LIMIT ?`,
		sessionKey, afterID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ConsolidationMessage, 0, limit)
	for rows.Next() {
		var m ConsolidationMessage
		if err := rows.Scan(&m.ID, &m.Role, &m.Content); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetLastConsolidatedID records the highest message ID that has been
// consolidated into memory notes for this session.
func (d *DB) SetLastConsolidatedID(ctx context.Context, sessionKey string, id int64) error {
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE sessions SET last_consolidated_msg_id=? WHERE key=?`, id, sessionKey)
	return err
}

func (d *DB) WriteConsolidation(ctx context.Context, w ConsolidationWrite) (int64, error) {
	if err := d.validateMemoryEmbeddingProfile(ctx, w.Embedding, w.EmbedFingerprint); err != nil {
		return 0, err
	}
	for _, en := range w.ExtraNotes {
		if err := d.validateMemoryEmbeddingProfile(ctx, en.Embedding, en.EmbedFingerprint); err != nil {
			return 0, err
		}
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	scopeKey := normalizeMemorySession(w.ScopeKey)
	var noteID int64

	// Write the primary summary note if one is provided.
	if strings.TrimSpace(w.NoteText) != "" {
		kind := strings.TrimSpace(w.NoteKind)
		if kind == "" {
			kind = MemoryKindSummary
		}
		primary := normalizeTypedNoteInput(TypedNoteInput{
			Text:             w.NoteText,
			Summary:          w.NoteText,
			Embedding:        w.Embedding,
			EmbedFingerprint: w.EmbedFingerprint,
			SourceMsgID:      w.SourceMsgID,
			Tags:             w.NoteTags,
			Kind:             kind,
			Status:           MemoryStatusActive,
			Importance:       0,
		})
		if err := d.validateMemoryEmbeddingProfile(ctx, primary.Embedding, primary.EmbedFingerprint); err != nil {
			return 0, err
		}
		nid, err := insertMemoryNoteTypedExec(ctx, tx, scopeKey, primary)
		if err != nil {
			return 0, err
		}
		noteID = nid
	}

	// Write any additional typed notes (facts, preferences, goals, procedures).
	type extraNoteID struct {
		id   int64
		text string
		emb  []byte
	}
	extraIDs := make([]extraNoteID, 0, len(w.ExtraNotes))
	for _, en := range w.ExtraNotes {
		if strings.TrimSpace(en.Text) == "" {
			continue
		}
		en = normalizeTypedNoteInput(en)
		if err := d.validateMemoryEmbeddingProfile(ctx, en.Embedding, en.EmbedFingerprint); err != nil {
			return noteID, err
		}
		eid, err := insertMemoryNoteTypedExec(ctx, tx, scopeKey, en)
		if err != nil {
			return noteID, err
		}
		extraIDs = append(extraIDs, extraNoteID{id: eid, text: en.Text, emb: en.Embedding})
	}

	if strings.TrimSpace(w.CanonicalKey) != "" {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO memory_pinned(session_key, key, content, updated_at) VALUES(?,?,?,?)
			 ON CONFLICT(session_key, key) DO UPDATE SET content=excluded.content, updated_at=excluded.updated_at`,
			scopeKey, w.CanonicalKey, w.CanonicalText, NowMS())
		if err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE sessions SET last_consolidated_msg_id=? WHERE key=?`, w.CursorMsgID, w.SessionKey)
	if err != nil {
		return 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if affected == 0 {
		return 0, sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	// Update vector index outside the transaction; mark rows dirty on failure.
	if noteID > 0 {
		emb := normalizeTypedNoteInput(TypedNoteInput{Embedding: w.Embedding}).Embedding
		if err := d.upsertMemoryVec(ctx, noteID, scopeKey, w.NoteText, emb); err != nil {
			d.markMemoryNoteVectorDirtyBestEffort(ctx, noteID, scopeKey, w.NoteText, emb, err)
		} else {
			_ = d.setMemoryNoteVectorDirty(ctx, noteID, false)
		}
	}
	for _, en := range extraIDs {
		if err := d.upsertMemoryVec(ctx, en.id, scopeKey, en.text, en.emb); err != nil {
			d.markMemoryNoteVectorDirtyBestEffort(ctx, en.id, scopeKey, en.text, en.emb, err)
		} else {
			_ = d.setMemoryNoteVectorDirty(ctx, en.id, false)
		}
	}
	return noteID, nil
}

type MemoryNoteReembedRow struct {
	ID         int64
	SessionKey string
	Text       string
	Embedding  []byte
}

// ListMemoryNotesForReembed returns all note IDs and source text for bulk
// embedding regeneration.
func (d *DB) ListMemoryNotesForReembed(ctx context.Context) ([]MemoryNoteReembedRow, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, session_key, text FROM memory_notes ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryNoteReembedRow
	for rows.Next() {
		var item MemoryNoteReembedRow
		if err := rows.Scan(&item.ID, &item.SessionKey, &item.Text); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ReplaceMemoryNoteEmbedding updates a note's stored embedding blob and
// fingerprint without enforcing the current vector index profile. Callers
// should rebuild the vec index after a bulk re-embed pass.
func (d *DB) ReplaceMemoryNoteEmbedding(ctx context.Context, noteID int64, embedding []byte, fingerprint string) error {
	if embedding == nil {
		embedding = make([]byte, 0)
	}
	now := NowMS()
	_, err := d.SQL.ExecContext(ctx, `UPDATE memory_notes SET embedding=?, embed_fingerprint=?, vector_index_dirty=1, embedding_updated_at=? WHERE id=?`, embedding, normalizeStoredEmbeddingFingerprint(embedding, fingerprint), now, noteID)
	return err
}

// StagedMemoryEmbedding is a pending embedding update applied atomically.
type StagedMemoryEmbedding struct {
	ID        int64
	Embedding []byte
}

// ApplyStagedMemoryEmbeddings writes staged embeddings in one transaction.
func (d *DB) ApplyStagedMemoryEmbeddings(ctx context.Context, fingerprint string, staged []StagedMemoryEmbedding) error {
	if len(staged) == 0 {
		return nil
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()
	for _, item := range staged {
		emb := item.Embedding
		if emb == nil {
			emb = make([]byte, 0)
		}
		now := NowMS()
		if _, err := tx.ExecContext(ctx,
			`UPDATE memory_notes SET embedding=?, embed_fingerprint=?, vector_index_dirty=1, embedding_updated_at=? WHERE id=?`,
			emb, normalizeStoredEmbeddingFingerprint(emb, fingerprint), now, item.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListDirtyMemoryNotes returns note ids/text needing vector index repair.
func (d *DB) ListDirtyMemoryNotes(ctx context.Context, limit int) ([]MemoryNoteReembedRow, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT id, session_key, text, embedding FROM memory_notes
		 WHERE vector_index_dirty=1 AND typeof(embedding)='blob' AND length(embedding) >= 4
		 ORDER BY id ASC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MemoryNoteReembedRow
	for rows.Next() {
		var item MemoryNoteReembedRow
		if err := rows.Scan(&item.ID, &item.SessionKey, &item.Text, &item.Embedding); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// CountDirtyMemoryNotes reports rows flagged for vector index repair.
func (d *DB) CountDirtyMemoryNotes(ctx context.Context) (int, error) {
	row := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_notes WHERE vector_index_dirty=1`)
	var count int
	if err := row.Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// RepairDirtyMemoryVectors indexes notes flagged dirty without a full rebuild.
func (d *DB) RepairDirtyMemoryVectors(ctx context.Context, limit int) (int, error) {
	rows, err := d.ListDirtyMemoryNotes(ctx, limit)
	if err != nil {
		return 0, err
	}
	repaired := 0
	for _, row := range rows {
		if err := d.upsertMemoryVec(ctx, row.ID, row.SessionKey, row.Text, row.Embedding); err != nil {
			return repaired, err
		}
		if err := d.setMemoryNoteVectorDirty(ctx, row.ID, false); err != nil {
			return repaired, err
		}
		repaired++
	}
	return repaired, nil
}

func (d *DB) ResetSessionHistory(ctx context.Context, sessionKey string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE session_key=?`, sessionKey); err != nil {
		return err
	}
	now := NowMS()
	if _, err := tx.ExecContext(ctx,
		`UPDATE sessions SET last_consolidated_msg_id=0, updated_at=? WHERE key=?`,
		now, sessionKey); err != nil {
		return err
	}
	return tx.Commit()
}

// TouchMemoryNotes increments use_count and sets last_used_at for the given
// note IDs that belong to the resolved scope (global or session). It is
// best-effort: callers should not treat errors as fatal.
func (d *DB) TouchMemoryNotes(ctx context.Context, scopeKey string, ids []int64, usedAt int64) error {
	if len(ids) == 0 {
		return nil
	}
	scopeKey = normalizeMemorySession(scopeKey)
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+2)
	args = append(args, usedAt)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	args = append(args, scope.GlobalMemoryScope, scopeKey)
	// Placeholders are generated internally as literal "?" strings – not from
	// user input – so this concatenation is safe from SQL injection.
	q := `UPDATE memory_notes SET use_count=use_count+1, last_used_at=?
	      WHERE id IN (` + strings.Join(placeholders, ",") + `)
	      AND session_key IN (?,?)`
	_, err := d.SQL.ExecContext(ctx, q, args...)
	return err
}

// UpdateMemoryNoteLifecycle updates lifecycle metadata without deleting rows.
func (d *DB) UpdateMemoryNoteLifecycle(ctx context.Context, noteID int64, status string, supersedesID int64, expiresAt int64) error {
	status = strings.TrimSpace(status)
	if status == "" {
		status = MemoryStatusActive
	}
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE memory_notes
		 SET status=?, updated_at=?, supersedes_id=?, expires_at=?
		 WHERE id=?`,
		status, NowMS(), sql.NullInt64{Int64: supersedesID, Valid: supersedesID > 0}, expiresAt, noteID)
	return err
}

func (d *DB) MarkMemoryNoteUsed(ctx context.Context, noteID int64, usedAt int64) error {
	if usedAt <= 0 {
		usedAt = NowMS()
	}
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE memory_notes SET use_count=use_count+1, last_used_at=?, updated_at=? WHERE id=?`,
		usedAt, usedAt, noteID)
	return err
}

// staleMemoryAgeMS is the minimum age (7 days in milliseconds) before a
// never-used summary or episode note may be marked stale by cleanup.
const staleMemoryAgeMS = 7 * 24 * 60 * 60 * 1000

// cleanupStaleBatchLimit caps how many rows may be marked stale in a single
// cleanup pass to keep the write bounded and safe for single-process SQLite.
const cleanupStaleBatchLimit = 50

// CleanupStaleMemoryNotes marks old, never-used summary and episode notes in
// the given scope as stale. It returns the number of rows updated. Only rows
// that are still active, have use_count=0, and were created more than
// staleMemoryAgeMS milliseconds before nowMS are eligible. At most
// cleanupStaleBatchLimit rows are touched per call.
func (d *DB) CleanupStaleMemoryNotes(ctx context.Context, scopeKey string, nowMS int64, limit int) (int, error) {
	scopeKey = normalizeMemorySession(scopeKey)
	if limit <= 0 {
		limit = cleanupStaleBatchLimit
	}
	cutoff := nowMS - staleMemoryAgeMS
	res, err := d.SQL.ExecContext(ctx,
		`UPDATE memory_notes
		 SET status=?
		 WHERE id IN (
		   SELECT id FROM memory_notes
		   WHERE session_key=? AND kind IN (?,?) AND status=? AND use_count=0
		         AND created_at < ?
		   ORDER BY created_at ASC
		   LIMIT ?
		 )`,
		MemoryStatusStale,
		scopeKey,
		MemoryKindSummary, MemoryKindEpisode,
		MemoryStatusActive,
		cutoff,
		limit,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func ensureSessionTx(ctx context.Context, tx *sql.Tx, key string) error {
	now := NowMS()
	_, err := tx.ExecContext(ctx,
		`INSERT INTO sessions(key, created_at, updated_at) VALUES(?,?,?)
		 ON CONFLICT(key) DO UPDATE SET updated_at=excluded.updated_at`,
		key, now, now)
	return err
}

func appendMessageTx(ctx context.Context, tx *sql.Tx, sessionKey, role, content string, payload any) (int64, error) {
	if err := ensureSessionTx(ctx, tx, sessionKey); err != nil {
		return 0, err
	}
	var pb []byte
	var err error
	if payload == nil {
		pb = []byte("{}")
	} else {
		pb, err = json.Marshal(payload)
		if err != nil {
			return 0, fmt.Errorf("marshal message payload: %w", err)
		}
	}
	now := NowMS()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO messages(session_key, role, content, payload_json, created_at) VALUES(?,?,?,?,?)`,
		sessionKey, role, content, string(pb), now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET updated_at=? WHERE key=?`, now, sessionKey); err != nil {
		return id, err
	}
	return id, nil
}

func normalizeMemorySession(sessionKey string) string {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return scope.GlobalMemoryScope
	}
	return sessionKey
}

// LinkSession links a physical session key to a logical scope key.
// If scopeKey is empty, the sessionKey itself is used.
func (d *DB) LinkSession(ctx context.Context, sessionKey, scopeKey string, meta map[string]any) error {
	if strings.TrimSpace(sessionKey) == "" {
		return fmt.Errorf("sessionKey required")
	}
	if strings.TrimSpace(scopeKey) == "" {
		scopeKey = sessionKey
	}
	metaJSON, err := marshalJSONMap(meta)
	if err != nil {
		return err
	}
	_, err = d.SQL.ExecContext(ctx,
		`INSERT INTO session_links(session_key, scope_key, linked_at, metadata_json) VALUES(?,?,?,?)
         ON CONFLICT(session_key) DO UPDATE SET scope_key=excluded.scope_key, linked_at=excluded.linked_at, metadata_json=excluded.metadata_json`,
		sessionKey, scopeKey, NowMS(), metaJSON)
	return err
}

// ResolveScopeKey returns the logical scope key for a physical session key.
// If no link exists, it returns the session key itself.
func (d *DB) ResolveScopeKey(ctx context.Context, sessionKey string) (string, error) {
	row := d.SQL.QueryRowContext(ctx,
		`SELECT scope_key FROM session_links WHERE session_key=?`, sessionKey)
	var scopeKey string
	if err := row.Scan(&scopeKey); err != nil {
		if err == sql.ErrNoRows {
			return sessionKey, nil
		}
		return sessionKey, err
	}
	return scopeKey, nil
}

// ListScopeSessions returns all physical session keys linked to the given scope key.
func (d *DB) ListScopeSessions(ctx context.Context, scopeKey string) ([]string, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT session_key FROM session_links WHERE scope_key=? ORDER BY linked_at ASC`, scopeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sk string
		if err := rows.Scan(&sk); err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

// GetLastMessagesScoped reads history for all sessions linked under the same scope
// as sessionKey, ordered by message id ascending, up to limit messages.
func (d *DB) GetLastMessagesScoped(ctx context.Context, sessionKey string, limit int) ([]Message, error) {
	limit = clampMessageHistoryLimit(limit)
	scopeKey, err := d.ResolveScopeKey(ctx, sessionKey)
	if err != nil {
		return nil, err
	}
	linked, err := d.ListScopeSessions(ctx, scopeKey)
	if err != nil {
		return nil, err
	}
	if len(linked) == 0 {
		return d.GetLastMessages(ctx, sessionKey, limit)
	}
	// build IN clause; always include the physical session key itself
	allKeys := linked
	found := false
	for _, k := range linked {
		if k == sessionKey {
			found = true
			break
		}
	}
	if !found {
		allKeys = append(allKeys, sessionKey)
	}
	// build placeholders
	placeholders := make([]string, len(allKeys))
	args := make([]any, len(allKeys)+1)
	for i, k := range allKeys {
		placeholders[i] = "?"
		args[i] = k
	}
	args[len(allKeys)] = limit
	q := `SELECT id, session_key, role, content, payload_json, created_at
          FROM messages WHERE session_key IN (` + strings.Join(placeholders, ",") + `)
          ORDER BY id DESC LIMIT ?`
	rows, err := d.SQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionKey, &m.Role, &m.Content, &m.PayloadJSON, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// reverse to chronological
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	// align so first is user
	for len(out) > 0 && out[0].Role != "user" {
		out = out[1:]
	}
	return out, nil
}
