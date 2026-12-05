package lookup

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Mode is the path a reader's selections are told by (#276).
type Mode string

const (
	// ModeDict: the local dictionary only, free; sentences and full
	// translations are not translated.
	ModeDict Mode = "dict"
	// ModeAPI: an external translation API using the reader's own key,
	// free of site credits, falling back to the dictionary on failure.
	ModeAPI Mode = "api"
	// ModeAI: the model, at the reader's cost, falling back to the
	// dictionary when it cannot answer. The default.
	ModeAI Mode = "ai"
)

// ErrBadMode: no such path.
var ErrBadMode = errors.New("no such lookup mode")

// ErrDictPath: what was asked for is the AI path's, and the reader is on
// the dictionary path.
var ErrDictPath = errors.New("the reader is on the dictionary path")

// Modes keeps each reader's path.
type Modes struct{ db *pgxpool.Pool }

func NewModes(db *pgxpool.Pool) *Modes { return &Modes{db: db} }

// Of is the reader's path, ModeAI unless they chose another.
func (m *Modes) Of(ctx context.Context, user int64) (Mode, error) {
	var mode Mode
	err := m.db.QueryRow(ctx, "SELECT mode FROM lookup_modes WHERE user_id = $1", user).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModeAI, nil
	}
	return mode, err
}

// Set chooses the reader's path.
func (m *Modes) Set(ctx context.Context, user int64, mode Mode) error {
	if mode != ModeDict && mode != ModeAPI && mode != ModeAI {
		return ErrBadMode
	}
	_, err := m.db.Exec(ctx, `INSERT INTO lookup_modes (user_id, mode) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET mode = EXCLUDED.mode, updated_at = now()`, user, mode)
	return err
}
