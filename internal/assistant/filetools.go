package assistant

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

// Tool names for the exploration virtual file workspace (#295).
const (
	ToolReadFile  = "read_file"
	ToolWriteFile = "write_file"
	ToolEditFile  = "edit_file"
)

// Limits on the exploration virtual file workspace (#295).
const (
	MaxWorkspaceFileBytes = 200 * 1024
	MaxWorkspaceFiles     = 20
	maxWorkspacePathLen   = 200
)

// WorkspaceFile is one file in an exploration's virtual workspace.
type WorkspaceFile struct {
	Path    string
	Content string
}

// WorkspaceFileSummary is the metadata injected into the dialogue context so
// the assistant knows which files already exist without a directory-listing tool.
type WorkspaceFileSummary struct {
	Path     string
	ByteSize int
	Lines    int
}

// WorkspaceChange is a file created or updated during a single turn, ready to
// persist as an immutable per-turn snapshot.
type WorkspaceChange struct {
	Path     string
	Content  string
	ByteSize int
	Op       string // "create" or "update"
}

// Workspace holds the visible files for one exploration turn in memory while
// the assistant loop runs, and records every file created or modified during
// that turn. It is safe for concurrent tool execution (MaxParallel).
type Workspace struct {
	mu            sync.Mutex
	initial       map[string]bool
	allPaths      map[string]bool
	files         map[string]string
	dirty         map[string]bool
	hasQuota      bool
	usedBytes     int64
	quotaBytes    int64
	quotaProvider func(context.Context) (usedBytes, quotaBytes int64, err error)
}

// WithQuota configures per-user exploration file storage quota enforcement
// for write_file and edit_file (#299). usedBytes is the user's persisted
// snapshot byte total before this turn; quotaBytes is the user's effective
// limit (0 blocks all file writes while leaving read_file and plain text intact).
func (w *Workspace) WithQuota(usedBytes, quotaBytes int64) *Workspace {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hasQuota = true
	w.usedBytes = usedBytes
	w.quotaBytes = quotaBytes
	w.quotaProvider = nil
	return w
}

// WithQuotaProvider configures live per-user exploration file storage quota
// lookups on every write_file / edit_file call (#299), so mid-run admin quota
// updates and concurrent runs take effect immediately.
func (w *Workspace) WithQuotaProvider(fn func(context.Context) (usedBytes, quotaBytes int64, err error)) *Workspace {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hasQuota = fn != nil
	w.quotaProvider = fn
	return w
}

func (w *Workspace) loadQuota(ctx context.Context) (hasQuota bool, usedBytes, quotaBytes int64, err error) {
	w.mu.Lock()
	provider := w.quotaProvider
	hasQuota = w.hasQuota
	usedBytes = w.usedBytes
	quotaBytes = w.quotaBytes
	w.mu.Unlock()
	if provider != nil {
		usedBytes, quotaBytes, err = provider(ctx)
		if err != nil {
			return true, 0, 0, err
		}
		return true, usedBytes, quotaBytes, nil
	}
	return hasQuota, usedBytes, quotaBytes, nil
}

func (w *Workspace) checkQuotaLocked(p string, nextBytes int, hasQuota bool, usedBytes, quotaBytes int64) error {
	if !hasQuota {
		return nil
	}
	var dirtyBytes int64
	for dp := range w.dirty {
		dirtyBytes += int64(len(w.files[dp]))
	}
	current := usedBytes + dirtyBytes
	projected := current + int64(nextBytes)
	if w.dirty[p] {
		projected -= int64(len(w.files[p]))
	}
	if projected > quotaBytes {
		return Invalid(ErrInvalidRequest, fmt.Sprintf(
			"探索文件存储空间不足：当前已用 %s，本次写入后将达到 %s，超过配额上限 %s。请清理旧探索或联系管理员调整配额后再写入文件；普通纯文本对话不受影响。",
			formatByteSize(current), formatByteSize(projected), formatByteSize(quotaBytes),
		))
	}
	return nil
}

func formatByteSize(n int64) string {
	const (
		kb = 1024
		mb = 1024 * 1024
	)
	switch {
	case n >= mb:
		return fmt.Sprintf("%.2f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// NewWorkspace builds a turn's virtual workspace from the snapshots resolved
// along the node's ancestor chain. explorationPaths lists all distinct paths
// already stored across the exploration so MaxWorkspaceFiles is enforced
// exploration-wide even across sibling branches.
func NewWorkspace(initial []WorkspaceFile, explorationPaths ...string) *Workspace {
	w := &Workspace{
		initial:  make(map[string]bool, len(initial)),
		allPaths: make(map[string]bool, len(initial)+len(explorationPaths)),
		files:    make(map[string]string, len(initial)),
		dirty:    make(map[string]bool),
	}
	for _, p := range explorationPaths {
		if cleaned, err := cleanWorkspacePath(p); err == nil {
			w.allPaths[cleaned] = true
		}
	}
	for _, f := range initial {
		if p, err := cleanWorkspacePath(f.Path); err == nil {
			w.initial[p] = true
			w.allPaths[p] = true
			w.files[p] = f.Content
		}
	}
	return w
}

// Manifest returns the sorted list of files currently visible in the workspace.
func (w *Workspace) Manifest() []WorkspaceFileSummary {
	w.mu.Lock()
	defer w.mu.Unlock()
	paths := make([]string, 0, len(w.files))
	for p := range w.files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	out := make([]WorkspaceFileSummary, len(paths))
	for i, p := range paths {
		c := w.files[p]
		out[i] = WorkspaceFileSummary{Path: p, ByteSize: len(c), Lines: CountLines(c)}
	}
	return out
}

// Changes returns the sorted snapshots of files created or modified in this turn.
func (w *Workspace) Changes() []WorkspaceChange {
	w.mu.Lock()
	defer w.mu.Unlock()
	paths := make([]string, 0, len(w.dirty))
	for p := range w.dirty {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	out := make([]WorkspaceChange, len(paths))
	for i, p := range paths {
		c := w.files[p]
		op := "create"
		if w.initial[p] {
			op = "update"
		}
		out[i] = WorkspaceChange{Path: p, Content: c, ByteSize: len(c), Op: op}
	}
	return out
}

// HasFile reports whether path currently exists in the turn's workspace.
func (w *Workspace) HasFile(raw string) bool {
	p, err := cleanWorkspacePath(raw)
	if err != nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.files[p]
	return ok
}

// Snapshot returns the current content and metadata of path in the workspace.
func (w *Workspace) Snapshot(raw string) (WorkspaceChange, bool) {
	p, err := cleanWorkspacePath(raw)
	if err != nil {
		return WorkspaceChange{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	c, ok := w.files[p]
	if !ok {
		return WorkspaceChange{}, false
	}
	op := "create"
	if w.initial[p] {
		op = "update"
	}
	return WorkspaceChange{Path: p, Content: c, ByteSize: len(c), Op: op}, true
}

type workspaceFileTool interface {
	workspace() *Workspace
}

type workspaceTool struct {
	Tool
	ws *Workspace
}

func (t workspaceTool) workspace() *Workspace { return t.ws }

// Tools returns read_file, write_file and edit_file bound to this workspace.
func (w *Workspace) Tools() []Tool {
	return []Tool{w.readFileTool(), workspaceTool{Tool: w.writeFileTool(), ws: w}, workspaceTool{Tool: w.editFileTool(), ws: w}}
}

type readFileArgs struct {
	Path      string `json:"path" desc:"工作区内的相对文件路径，如 diagram.html"`
	StartLine int    `json:"start_line,omitempty" desc:"起始行号（从 1 开始，可选）"`
	EndLine   int    `json:"end_line,omitempty" desc:"结束行号（含该行，从 1 开始，可选）"`
}

func (w *Workspace) readFileTool() Tool {
	return NewTool(ToolReadFile,
		"读取当前探索工作区中已有文件的内容，可按行号范围读取。",
		func(a readFileArgs) string { return a.Path },
		func(_ context.Context, a readFileArgs) (string, error) {
			p, err := cleanWorkspacePath(a.Path)
			if err != nil {
				return "", err
			}
			w.mu.Lock()
			content, ok := w.files[p]
			w.mu.Unlock()
			if !ok {
				return "", Invalid(ErrNotFound, fmt.Sprintf("文件「%s」不存在。", p))
			}
			lines := splitLines(content)
			total := len(lines)
			if total == 0 {
				return fmt.Sprintf("文件 %s 为空（0 行）。", p), nil
			}
			start := a.StartLine
			if start == 0 {
				start = 1
			}
			end := a.EndLine
			if end == 0 {
				end = total
			}
			if start < 1 || end < start || start > total {
				return "", Invalid(ErrInvalidRequest, fmt.Sprintf("行号范围无效（start_line=%d, end_line=%d），文件共 %d 行。", a.StartLine, a.EndLine, total))
			}
			if end > total {
				end = total
			}
			var b strings.Builder
			fmt.Fprintf(&b, "文件：%s（第 %d–%d 行，共 %d 行，%d 字节）\n", p, start, end, total, len(content))
			for i := start; i <= end; i++ {
				fmt.Fprintf(&b, "%d: %s\n", i, lines[i-1])
			}
			return b.String(), nil
		})
}

type writeFileArgs struct {
	Path    string `json:"path" desc:"工作区内的相对文件路径，如 diagram.html 或 notes/summary.md"`
	Content string `json:"content" desc:"要写入的纯文本或代码内容"`
	Append  bool   `json:"append,omitempty" desc:"为 true 时追加到文件末尾（用于超长内容分段写入），默认为 false（新建或覆写）"`
}

func (w *Workspace) writeFileTool() Tool {
	return NewTool(ToolWriteFile,
		"在当前探索工作区创建或覆写纯文本/代码文件；将 append 设为 true 可向已有文件末尾分段追加内容。",
		func(a writeFileArgs) string { return a.Path },
		func(ctx context.Context, a writeFileArgs) (string, error) {
			p, err := cleanWorkspacePath(a.Path)
			if err != nil {
				return "", err
			}
			if err := validateTextContent(a.Content); err != nil {
				return "", err
			}
			hasQuota, usedBytes, quotaBytes, err := w.loadQuota(ctx)
			if err != nil {
				return "", err
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			existing, exists := w.files[p]
			if !w.allPaths[p] && len(w.allPaths) >= MaxWorkspaceFiles {
				return "", Invalid(ErrInvalidRequest, fmt.Sprintf("当前探索工作区最多只能保存 %d 个文件，请修改已有文件而不是继续新建。", MaxWorkspaceFiles))
			}
			next := a.Content
			if a.Append && exists {
				next = existing + a.Content
			}
			if len(next) > MaxWorkspaceFileBytes {
				return "", Invalid(ErrInvalidRequest, fmt.Sprintf("文件「%s」写入后大小为 %d 字节，超过单文件 %d 字节（200KB）上限，本次未写入。", p, len(next), MaxWorkspaceFileBytes))
			}
			if err := w.checkQuotaLocked(p, len(next), hasQuota, usedBytes, quotaBytes); err != nil {
				return "", err
			}
			w.files[p] = next
			w.allPaths[p] = true
			w.dirty[p] = true
			action := "已写入"
			if a.Append && exists {
				action = "已追加"
			}
			return fmt.Sprintf("%s %s（%d 字节，%d 行）。", action, p, len(next), CountLines(next)), nil
		})
}

type editFileArgs struct {
	Path    string `json:"path" desc:"工作区内的相对文件路径"`
	OldText string `json:"old_text" desc:"要替换的原文本片段（必须在文件中唯一匹配）"`
	NewText string `json:"new_text" desc:"替换后的新文本"`
}

func (w *Workspace) editFileTool() Tool {
	return NewTool(ToolEditFile,
		"对当前探索工作区中的已有文件做精确局部替换。old_text 必须在文件中完全且唯一匹配。",
		func(a editFileArgs) string { return a.Path },
		func(ctx context.Context, a editFileArgs) (string, error) {
			p, err := cleanWorkspacePath(a.Path)
			if err != nil {
				return "", err
			}
			if a.OldText == "" {
				return "", Invalid(ErrInvalidRequest, "old_text 不能为空。")
			}
			if err := validateTextContent(a.NewText); err != nil {
				return "", err
			}
			hasQuota, usedBytes, quotaBytes, err := w.loadQuota(ctx)
			if err != nil {
				return "", err
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			content, exists := w.files[p]
			if !exists {
				return "", Invalid(ErrNotFound, fmt.Sprintf("文件「%s」不存在，请先用 write_file 创建。", p))
			}
			n := strings.Count(content, a.OldText)
			if n == 0 {
				return "", Invalid(ErrInvalidRequest, fmt.Sprintf("在「%s」中未找到完全匹配的 old_text，请先调用 read_file 查看文件内容再修改。", p))
			}
			if n > 1 {
				return "", Invalid(ErrInvalidRequest, fmt.Sprintf("old_text 在「%s」中出现了 %d 次，无法唯一确定位置，请提供更多上下文。", p, n))
			}
			next := strings.Replace(content, a.OldText, a.NewText, 1)
			if len(next) > MaxWorkspaceFileBytes {
				return "", Invalid(ErrInvalidRequest, fmt.Sprintf("文件「%s」修改后大小为 %d 字节，超过单文件 %d 字节（200KB）上限，本次未修改。", p, len(next), MaxWorkspaceFileBytes))
			}
			if err := w.checkQuotaLocked(p, len(next), hasQuota, usedBytes, quotaBytes); err != nil {
				return "", err
			}
			w.files[p] = next
			w.dirty[p] = true
			return fmt.Sprintf("已修改 %s（%d 字节，%d 行）。", p, len(next), CountLines(next)), nil
		})
}

func cleanWorkspacePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", Invalid(ErrInvalidRequest, "文件路径不能为空。")
	}
	if len(p) > maxWorkspacePathLen {
		return "", Invalid(ErrInvalidRequest, "文件路径过长。")
	}
	if strings.ContainsAny(p, "\x00\r\n") || strings.ContainsRune(p, '\\') {
		return "", Invalid(ErrInvalidRequest, "文件路径包含非法字符。")
	}
	if strings.HasPrefix(p, "/") {
		return "", Invalid(ErrInvalidRequest, "文件路径必须是相对路径，不能以 / 开头。")
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", Invalid(ErrInvalidRequest, "文件路径不能越出当前工作区。")
	}
	return cleaned, nil
}

func validateTextContent(s string) error {
	if strings.ContainsRune(s, '\x00') || !utf8.ValidString(s) {
		return Invalid(ErrInvalidRequest, "工作区仅支持纯文本/代码文件，不能写入二进制或非法 UTF-8 内容。")
	}
	return nil
}

// CountLines counts the lines of a text file; a trailing newline does not add
// an extra empty line.
func CountLines(s string) int {
	if s == "" {
		return 0
	}
	return len(splitLines(s))
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// workspaceManifest formats the visible workspace files for the dialogue context.
func workspaceManifest(files []WorkspaceFileSummary) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("当前探索工作区已有文件（可用 read_file 查看，用 edit_file 局部修改）：")
	for _, f := range files {
		fmt.Fprintf(&b, "\n- %s（%d 字节，%d 行）", f.Path, f.ByteSize, f.Lines)
	}
	return b.String()
}
