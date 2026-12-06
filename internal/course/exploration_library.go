package course

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/auth"
)

// LibraryFileType categorizes exploration workspace files for Resource Library
// filtering (#311).
type LibraryFileType string

const (
	FileTypeHTML LibraryFileType = "html"
	FileTypeSVG  LibraryFileType = "svg"
	FileTypeCode LibraryFileType = "code"
)

// ClassifyFileType maps a workspace file path to html, svg, or code (code/text).
func ClassifyFileType(filePath string) LibraryFileType {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filePath)))
	switch ext {
	case ".html", ".htm":
		return FileTypeHTML
	case ".svg":
		return FileTypeSVG
	default:
		return FileTypeCode
	}
}

// LibrarySnapshot is one persisted file snapshot inside a Resource Library group.
type LibrarySnapshot struct {
	ID        int64     `json:"id"`
	TurnID    int64     `json:"turnId"`
	NodeID    int64     `json:"nodeId"`
	NodeName  string    `json:"nodeName"`
	Path      string    `json:"path"`
	ByteSize  int       `json:"byteSize"`
	Lines     int       `json:"lines"`
	Op        string    `json:"op"`
	CreatedAt time.Time `json:"createdAt"`
}

// LibraryFileGroup aggregates all historical turn snapshots for one
// (explorationId, path) pair, showing the latest snapshot at top (#311).
type LibraryFileGroup struct {
	ExplorationID    int64             `json:"explorationId"`
	ExplorationTitle string            `json:"explorationTitle"`
	Source           ExplorationSource `json:"source"`
	CourseTitle      string            `json:"courseTitle,omitempty"`
	PaperTitle       string            `json:"paperTitle,omitempty"`
	ProjectName      string            `json:"projectName,omitempty"`
	Path             string            `json:"path"`
	FileType         LibraryFileType   `json:"fileType"`
	Latest           LibrarySnapshot   `json:"latest"`
	SnapshotCount    int               `json:"snapshotCount"`
	TotalBytes       int64             `json:"totalBytes"`
	Snapshots        []LibrarySnapshot `json:"snapshots"`
}

// LibraryFilesFilter holds optional query filters for Resource Library listing.
type LibraryFilesFilter struct {
	Query    string
	FileType LibraryFileType
	Source   ExplorationSource
}

// LibraryFilesResult bundles viewer's quota stats and filtered aggregated file groups.
type LibraryFilesResult struct {
	Storage ExplorationStorage `json:"storage"`
	Groups  []LibraryFileGroup `json:"groups"`
}

// DeleteFilesResult reports deleted snapshot count, freed bytes, and refreshed quota.
type DeleteFilesResult struct {
	DeletedFiles int                `json:"deletedFiles"`
	FreedBytes   int64              `json:"freedBytes"`
	Storage      ExplorationStorage `json:"storage"`
}

// ExplorationLibraryFiles lists all exploration files generated across viewer's
// explorations (never reports), aggregated by (explorationId, path) with newest
// snapshot first and optional keyword, file-type, and source filtering (#311).
func (s *Service) ExplorationLibraryFiles(ctx context.Context, viewer auth.User, filter LibraryFilesFilter) (LibraryFilesResult, error) {
	storage, err := s.UserExplorationStorage(ctx, viewer.ID)
	if err != nil {
		return LibraryFilesResult{}, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT f.id,
		       f.exploration_id,
		       f.turn_id,
		       n.id,
		       CASE WHEN n.kind = 'main' THEN '主节点' ELSE n.name END,
		       f.path,
		       f.byte_size,
		       f.content,
		       f.op,
		       f.created_at,
		       e.title,
		       coalesce(e.course_id, 0),
		       coalesce(c.title, ''),
		       coalesce(e.paper_id, 0),
		       coalesce(p.title, ''),
		       coalesce(e.project_id, 0),
		       coalesce(ep.name, '')
		FROM exploration_files f
		JOIN explorations e ON e.id = f.exploration_id
		JOIN exploration_turns t ON t.id = f.turn_id
		JOIN exploration_nodes n ON n.id = t.node_id
		LEFT JOIN courses c ON c.id = e.course_id
		LEFT JOIN papers p ON p.id = e.paper_id
		LEFT JOIN exploration_projects ep ON ep.id = e.project_id
		WHERE e.user_id = $1
		ORDER BY f.created_at DESC, f.id DESC`, viewer.ID)
	if err != nil {
		return LibraryFilesResult{}, err
	}
	defer rows.Close()

	type groupKey struct {
		expID int64
		path  string
	}
	groupsByKey := map[groupKey]int{}
	all := []LibraryFileGroup{}

	for rows.Next() {
		var (
			snap                                 LibrarySnapshot
			expID, courseID, paperID, projectID  int64
			content, expTitle                    string
			courseTitle, paperTitle, projectName string
		)
		if err := rows.Scan(
			&snap.ID, &expID, &snap.TurnID, &snap.NodeID, &snap.NodeName,
			&snap.Path, &snap.ByteSize, &content, &snap.Op, &snap.CreatedAt,
			&expTitle, &courseID, &courseTitle, &paperID, &paperTitle, &projectID, &projectName,
		); err != nil {
			return LibraryFilesResult{}, err
		}
		snap.Lines = countFileLines(content)
		k := groupKey{expID: expID, path: snap.Path}
		idx, ok := groupsByKey[k]
		if !ok {
			idx = len(all)
			groupsByKey[k] = idx
			all = append(all, LibraryFileGroup{
				ExplorationID:    expID,
				ExplorationTitle: expTitle,
				Source:           explorationSource(courseID, paperID, projectID),
				CourseTitle:      courseTitle,
				PaperTitle:       paperTitle,
				ProjectName:      projectName,
				Path:             snap.Path,
				FileType:         ClassifyFileType(snap.Path),
				Latest:           snap,
				Snapshots:        []LibrarySnapshot{},
			})
		}
		all[idx].Snapshots = append(all[idx].Snapshots, snap)
		all[idx].SnapshotCount++
		all[idx].TotalBytes += int64(snap.ByteSize)
	}
	if err := rows.Err(); err != nil {
		return LibraryFilesResult{}, err
	}

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	filtered := make([]LibraryFileGroup, 0, len(all))
	for _, g := range all {
		if filter.Source != "" && g.Source != filter.Source {
			continue
		}
		if filter.FileType != "" && g.FileType != filter.FileType {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(g.Path), q) &&
			!strings.Contains(strings.ToLower(g.ExplorationTitle), q) {
			continue
		}
		filtered = append(filtered, g)
	}

	return LibraryFilesResult{Storage: storage, Groups: filtered}, nil
}

// DeleteExplorationFileSnapshot deletes a single persisted snapshot belonging
// to viewer and returns the freed bytes and updated storage quota (#311).
func (s *Service) DeleteExplorationFileSnapshot(ctx context.Context, viewer auth.User, explorationID, fileID int64) (DeleteFilesResult, error) {
	var freed int64
	err := s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			DELETE FROM exploration_files f
			USING explorations e
			WHERE f.id = $1 AND f.exploration_id = $2
			  AND e.id = f.exploration_id AND e.user_id = $3
			RETURNING f.byte_size`, fileID, explorationID, viewer.ID).Scan(&freed)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrFileNotFound
		}
		return err
	})
	if err != nil {
		return DeleteFilesResult{}, err
	}
	st, err := s.UserExplorationStorage(ctx, viewer.ID)
	if err != nil {
		return DeleteFilesResult{}, err
	}
	return DeleteFilesResult{DeletedFiles: 1, FreedBytes: freed, Storage: st}, nil
}

// DeleteExplorationFilePath deletes all historical snapshots for one path
// inside viewer's exploration and returns the freed bytes and updated quota (#311).
func (s *Service) DeleteExplorationFilePath(ctx context.Context, viewer auth.User, explorationID int64, filePath string) (DeleteFilesResult, error) {
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return DeleteFilesResult{}, ErrBadInput
	}
	var deleted int
	var freed int64
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM explorations WHERE id = $1 AND user_id = $2)`, explorationID, viewer.ID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrExplorationNotFound
		}
		if err := tx.QueryRow(ctx, `
			WITH removed AS (
				DELETE FROM exploration_files
				WHERE exploration_id = $1 AND path = $2
				RETURNING byte_size
			)
			SELECT COUNT(*), COALESCE(SUM(byte_size), 0) FROM removed`,
			explorationID, filePath).Scan(&deleted, &freed); err != nil {
			return err
		}
		if deleted == 0 {
			return ErrFileNotFound
		}
		return nil
	})
	if err != nil {
		return DeleteFilesResult{}, err
	}
	st, err := s.UserExplorationStorage(ctx, viewer.ID)
	if err != nil {
		return DeleteFilesResult{}, err
	}
	return DeleteFilesResult{DeletedFiles: deleted, FreedBytes: freed, Storage: st}, nil
}
