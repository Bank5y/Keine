package course

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/auth"
)

// TurnFile is the metadata of one virtual workspace file created or updated in
// a turn (#295), returned on Turn.Files.
type TurnFile struct {
	ID        int64     `json:"id"`
	TurnID    int64     `json:"turnId"`
	Path      string    `json:"path"`
	ByteSize  int       `json:"byteSize"`
	Lines     int       `json:"lines"`
	Op        string    `json:"op"`
	CreatedAt time.Time `json:"createdAt"`
}

// ExplorationFile is a persisted workspace file snapshot with its text content.
type ExplorationFile struct {
	TurnFile
	Content string `json:"content"`
}

// NewTurnFile is a workspace file snapshot to persist alongside a turn.
type NewTurnFile struct {
	Path     string
	Content  string
	ByteSize int
	Op       string
}

// WorkspaceSnapshot is a file resolved along a node's ancestor chain.
type WorkspaceSnapshot struct {
	Path    string
	Content string
}

// WorkspaceAt resolves the visible virtual workspace files at the end of
// chainTurnIDs (ordered from the exploration's root turn down to the current
// turn), taking the latest snapshot for each path along the chain (#295).
// It also returns all distinct paths stored across the exploration so the
// per-exploration file limit holds across forked branches.
func (s *Service) WorkspaceAt(ctx context.Context, viewer auth.User, explorationID int64, chainTurnIDs []int64) ([]WorkspaceSnapshot, []string, error) {
	if len(chainTurnIDs) == 0 {
		return nil, nil, nil
	}
	order := make(map[int64]int, len(chainTurnIDs))
	for i, id := range chainTurnIDs {
		order[id] = i
	}
	rows, err := s.db.Query(ctx, `SELECT f.turn_id, f.path, f.content
		FROM exploration_files f
		JOIN explorations e ON e.id = f.exploration_id
		WHERE f.exploration_id = $1 AND e.user_id = $2
		ORDER BY f.turn_id ASC`, explorationID, viewer.ID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type entry struct {
		pos     int
		content string
	}
	latest := map[string]entry{}
	seenPaths := map[string]bool{}
	for rows.Next() {
		var turnID int64
		var p, content string
		if err := rows.Scan(&turnID, &p, &content); err != nil {
			return nil, nil, err
		}
		seenPaths[p] = true
		pos, ok := order[turnID]
		if !ok {
			continue
		}
		if prev, exists := latest[p]; !exists || pos >= prev.pos {
			latest[p] = entry{pos: pos, content: content}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	out := make([]WorkspaceSnapshot, 0, len(latest))
	for p, e := range latest {
		out = append(out, WorkspaceSnapshot{Path: p, Content: e.content})
	}
	allPaths := make([]string, 0, len(seenPaths))
	for p := range seenPaths {
		allPaths = append(allPaths, p)
	}
	return out, allPaths, nil
}

// ExplorationFile returns one persisted file snapshot of the viewer's exploration.
func (s *Service) ExplorationFile(ctx context.Context, viewer auth.User, explorationID, fileID int64) (ExplorationFile, error) {
	var f ExplorationFile
	err := s.db.QueryRow(ctx, `SELECT f.id, f.turn_id, f.path, f.content, f.byte_size, f.op, f.created_at
		FROM exploration_files f
		JOIN explorations e ON e.id = f.exploration_id
		WHERE f.id = $1 AND f.exploration_id = $2 AND e.user_id = $3`, fileID, explorationID, viewer.ID).
		Scan(&f.ID, &f.TurnID, &f.Path, &f.Content, &f.ByteSize, &f.Op, &f.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExplorationFile{}, ErrFileNotFound
	}
	if err != nil {
		return ExplorationFile{}, err
	}
	f.Lines = countFileLines(f.Content)
	return f, nil
}

func insertTurnFiles(ctx context.Context, tx pgx.Tx, explorationID, turnID int64, files []NewTurnFile) ([]TurnFile, error) {
	out := make([]TurnFile, 0, len(files))
	for _, f := range files {
		op := f.Op
		if op == "" {
			op = "create"
		}
		tf := TurnFile{TurnID: turnID, Path: f.Path, ByteSize: f.ByteSize, Lines: countFileLines(f.Content), Op: op}
		if err := tx.QueryRow(ctx, `INSERT INTO exploration_files (exploration_id, turn_id, path, content, byte_size, op)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`,
			explorationID, turnID, f.Path, f.Content, f.ByteSize, op).Scan(&tf.ID, &tf.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, tf)
	}
	return out, nil
}

func loadExplorationFiles(ctx context.Context, q querier, explorationID int64) (map[int64][]TurnFile, error) {
	rows, err := q.Query(ctx, `SELECT id, turn_id, path, byte_size, content, op, created_at
		FROM exploration_files WHERE exploration_id = $1 ORDER BY id`, explorationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byTurn := map[int64][]TurnFile{}
	for rows.Next() {
		var tf TurnFile
		var content string
		if err := rows.Scan(&tf.ID, &tf.TurnID, &tf.Path, &tf.ByteSize, &content, &tf.Op, &tf.CreatedAt); err != nil {
			return nil, err
		}
		tf.Lines = countFileLines(content)
		byTurn[tf.TurnID] = append(byTurn[tf.TurnID], tf)
	}
	return byTurn, rows.Err()
}

func countFileLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
}
