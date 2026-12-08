package assistant

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// FileProgress is a real-time progress event for a workspace file being created
// or edited during a run (via write_file / edit_file).
type FileProgress struct {
	CallID   string         `json:"callId"`
	Tool     string         `json:"tool"`
	Path     string         `json:"path,omitempty"`
	Op       string         `json:"op,omitempty"`
	Append   bool           `json:"append,omitempty"`
	Status   ActivityStatus `json:"status"`
	Delta    string         `json:"delta,omitempty"`
	Content  string         `json:"content,omitempty"`
	ByteSize int            `json:"byteSize,omitempty"`
	Lines    int            `json:"lines,omitempty"`
	Error    string         `json:"error,omitempty"`
}

const (
	fileDeltaFlushBytes    = 512
	fileDeltaFlushInterval = 60 * time.Millisecond
)

func isFileWriteTool(name string) bool {
	return name == ToolWriteFile || name == ToolEditFile
}

func couldBeFileWriteTool(name string) bool {
	return name == "" || strings.HasPrefix(ToolWriteFile, name) || strings.HasPrefix(ToolEditFile, name)
}

// fileStreamTracker follows incremental write_file / edit_file tool calls
// within one streaming model response, turning raw JSON argument fragments into
// reader-visible Activity and FileProgress events before the call completes.
type fileStreamTracker struct {
	ws           *Workspace
	now          func() time.Time
	allocID      func() string
	emitActivity func(Activity) error
	emitFile     func(FileProgress) error

	pending map[string]*pendingToolArgs
	byKey   map[string]*fileStreamState
	order   []*fileStreamState
}

type pendingToolArgs struct {
	id   string
	args strings.Builder
}

type fileStreamState struct {
	key        string
	callID     string
	toolCallID string
	tool       string

	parser  *jsonObjectStream
	rawPath strings.Builder
	path    string
	op      string
	append  bool

	streamedBytes int
	newlines      int
	lastByte      byte

	pendingDelta    strings.Builder
	hasFlushedDelta bool
	lastFlush       time.Time

	started      bool
	pathEmitted  bool
	claimed      bool
	closed       bool
	pendingError error
}

func newFileStreamTracker(
	ws *Workspace,
	now func() time.Time,
	allocID func() string,
	emitActivity func(Activity) error,
	emitFile func(FileProgress) error,
) *fileStreamTracker {
	if now == nil {
		now = time.Now
	}
	return &fileStreamTracker{
		ws:           ws,
		now:          now,
		allocID:      allocID,
		emitActivity: emitActivity,
		emitFile:     emitFile,
		pending:      map[string]*pendingToolArgs{},
		byKey:        map[string]*fileStreamState{},
	}
}

func (t *fileStreamTracker) feed(d *ToolCallDelta) error {
	if d == nil {
		return nil
	}
	key := d.Key
	if key == "" {
		key = d.ID
	}
	if key == "" {
		key = "call-0"
	}
	if fs, ok := t.byKey[key]; ok {
		if d.ID != "" && fs.toolCallID == "" {
			fs.toolCallID = d.ID
		}
		return t.feedState(fs, d.ArgsDelta)
	}
	if !isFileWriteTool(d.Name) {
		if couldBeFileWriteTool(d.Name) {
			p := t.pending[key]
			if p == nil {
				p = &pendingToolArgs{}
				t.pending[key] = p
			}
			if d.ID != "" && p.id == "" {
				p.id = d.ID
			}
			p.args.WriteString(d.ArgsDelta)
		} else {
			delete(t.pending, key)
		}
		return nil
	}

	var preArgs string
	callID := d.ID
	if p, ok := t.pending[key]; ok {
		if callID == "" {
			callID = p.id
		}
		preArgs = p.args.String()
		delete(t.pending, key)
	}

	op := "create"
	if d.Name == ToolEditFile {
		op = "update"
	}
	fs := &fileStreamState{
		key:        key,
		callID:     t.allocID(),
		toolCallID: callID,
		tool:       d.Name,
		op:         op,
	}
	fs.parser = newJSONObjectStream(
		func(field, delta string, done bool) {
			t.onStringField(fs, field, delta, done)
		},
		func(field, raw string) {
			t.onPrimitiveField(fs, field, raw)
		},
	)
	t.byKey[key] = fs
	t.order = append(t.order, fs)

	if err := t.emitStart(fs); err != nil {
		return err
	}
	if preArgs != "" {
		if err := t.feedState(fs, preArgs); err != nil {
			return err
		}
	}
	return t.feedState(fs, d.ArgsDelta)
}

func (t *fileStreamTracker) emitStart(fs *fileStreamState) error {
	if fs.started {
		return nil
	}
	fs.started = true
	if err := t.emitActivity(Activity{ID: fs.callID, Kind: fs.tool, Target: fs.path, Status: ActivityRunning}); err != nil {
		return err
	}
	return t.sendFile(FileProgress{
		CallID: fs.callID,
		Tool:   fs.tool,
		Path:   fs.path,
		Op:     fs.op,
		Append: fs.append,
		Status: ActivityRunning,
	})
}

func (t *fileStreamTracker) feedState(fs *fileStreamState, chunk string) error {
	if chunk == "" {
		return nil
	}
	fs.pendingError = nil
	fs.parser.feed(chunk)
	return fs.pendingError
}

func (t *fileStreamTracker) onStringField(fs *fileStreamState, field, delta string, done bool) {
	if fs.pendingError != nil {
		return
	}
	switch field {
	case "path":
		if delta != "" {
			fs.rawPath.WriteString(delta)
		}
		if done {
			raw := strings.TrimSpace(fs.rawPath.String())
			if cleaned, err := cleanWorkspacePath(raw); err == nil {
				fs.path = cleaned
			} else {
				fs.path = raw
			}
			fs.op = t.resolveOp(fs)
			fs.pathEmitted = true
			if err := t.emitActivity(Activity{ID: fs.callID, Kind: fs.tool, Target: fs.path, Status: ActivityRunning}); err != nil {
				fs.pendingError = err
				return
			}
			if err := t.flushDelta(fs, true); err != nil {
				fs.pendingError = err
				return
			}
		}
	case "content":
		if fs.tool != ToolWriteFile {
			return
		}
		t.handleContentDelta(fs, delta, done)
	case "new_text":
		if fs.tool != ToolEditFile {
			return
		}
		t.handleContentDelta(fs, delta, done)
	}
}

func (t *fileStreamTracker) onPrimitiveField(fs *fileStreamState, field, raw string) {
	if fs.pendingError != nil || fs.tool != ToolWriteFile || field != "append" {
		return
	}
	if strings.TrimSpace(raw) != "true" {
		return
	}
	fs.append = true
	fs.op = t.resolveOp(fs)
	if err := t.flushDelta(fs, true); err != nil {
		fs.pendingError = err
	}
}

func (t *fileStreamTracker) resolveOp(fs *fileStreamState) string {
	if fs.tool == ToolEditFile {
		return "update"
	}
	if fs.path != "" && t.ws != nil && t.ws.HasFile(fs.path) {
		return "update"
	}
	return "create"
}

func (t *fileStreamTracker) handleContentDelta(fs *fileStreamState, delta string, done bool) {
	if delta != "" {
		fs.pendingDelta.WriteString(delta)
		fs.streamedBytes += len(delta)
		fs.newlines += strings.Count(delta, "\n")
		fs.lastByte = delta[len(delta)-1]
	}
	shouldFlush := done && fs.pendingDelta.Len() > 0
	if !shouldFlush && fs.pendingDelta.Len() > 0 {
		now := t.now()
		if !fs.hasFlushedDelta || fs.pendingDelta.Len() >= fileDeltaFlushBytes || now.Sub(fs.lastFlush) >= fileDeltaFlushInterval {
			shouldFlush = true
		}
	}
	if shouldFlush {
		if err := t.flushDelta(fs, false); err != nil {
			fs.pendingError = err
		}
	}
}

func (t *fileStreamTracker) flushDelta(fs *fileStreamState, force bool) error {
	delta := fs.pendingDelta.String()
	if delta == "" && !force {
		return nil
	}
	fs.pendingDelta.Reset()
	if delta != "" {
		fs.hasFlushedDelta = true
	}
	fs.lastFlush = t.now()
	return t.sendFile(FileProgress{
		CallID:   fs.callID,
		Tool:     fs.tool,
		Path:     fs.path,
		Op:       fs.op,
		Append:   fs.append,
		Status:   ActivityRunning,
		Delta:    delta,
		ByteSize: fs.streamedBytes,
		Lines:    fs.lineCount(),
	})
}

func (t *fileStreamTracker) flushAll() error {
	for _, fs := range t.order {
		if err := t.flushDelta(fs, false); err != nil {
			return err
		}
	}
	return nil
}

func (t *fileStreamTracker) claim(tc ToolCall) *fileStreamState {
	if tc.ID != "" {
		for _, fs := range t.order {
			if !fs.claimed && fs.toolCallID == tc.ID {
				fs.claimed = true
				return fs
			}
		}
	}
	for _, fs := range t.order {
		if !fs.claimed && fs.tool == tc.Name {
			fs.claimed = true
			return fs
		}
	}
	return nil
}

func (t *fileStreamTracker) sendFile(p FileProgress) error {
	if t.emitFile == nil {
		return nil
	}
	return t.emitFile(p)
}

func (fs *fileStreamState) lineCount() int {
	if fs.streamedBytes == 0 {
		return 0
	}
	if fs.lastByte == '\n' {
		return fs.newlines
	}
	return fs.newlines + 1
}

// --- Incremental top-level JSON object scanner ---

type jsonObjPhase int

const (
	objStart jsonObjPhase = iota
	objKeyOrEnd
	objKey
	objColon
	objValue
	objStringVal
	objPrim
	objCommaOrEnd
	objSkipNested
	objDone
	objErr
)

type jsonObjectStream struct {
	phase jsonObjPhase

	onString func(key, delta string, done bool)
	onPrim   func(key, raw string)

	keyDec jsonStringDecoder
	valDec jsonStringDecoder
	keyBuf strings.Builder
	curKey string
	prim   strings.Builder

	nestDepth int
	skipInStr bool
	skipEsc   bool
}

func newJSONObjectStream(onString func(key, delta string, done bool), onPrim func(key, raw string)) *jsonObjectStream {
	return &jsonObjectStream{
		phase:    objStart,
		onString: onString,
		onPrim:   onPrim,
	}
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func (s *jsonObjectStream) feed(chunk string) {
	i := 0
	for i < len(chunk) && s.phase != objDone && s.phase != objErr {
		switch s.phase {
		case objStart:
			b := chunk[i]
			i++
			if isJSONSpace(b) {
				continue
			}
			if b == '{' {
				s.phase = objKeyOrEnd
			} else {
				s.phase = objErr
			}

		case objKeyOrEnd:
			b := chunk[i]
			i++
			if isJSONSpace(b) {
				continue
			}
			switch b {
			case '}':
				s.phase = objDone
			case '"':
				s.keyBuf.Reset()
				s.keyDec.reset()
				s.phase = objKey
			default:
				s.phase = objErr
			}

		case objKey:
			text, consumed, closed := s.keyDec.feed(chunk[i:])
			i += consumed
			if text != "" {
				s.keyBuf.WriteString(text)
			}
			if closed {
				s.curKey = s.keyBuf.String()
				s.phase = objColon
			}

		case objColon:
			b := chunk[i]
			i++
			if isJSONSpace(b) {
				continue
			}
			if b == ':' {
				s.phase = objValue
			} else {
				s.phase = objErr
			}

		case objValue:
			b := chunk[i]
			if isJSONSpace(b) {
				i++
				continue
			}
			switch b {
			case '"':
				i++
				s.valDec.reset()
				s.phase = objStringVal
			case '{', '[':
				i++
				s.nestDepth = 1
				s.skipInStr = false
				s.skipEsc = false
				s.phase = objSkipNested
			default:
				s.prim.Reset()
				s.phase = objPrim
			}

		case objStringVal:
			text, consumed, closed := s.valDec.feed(chunk[i:])
			i += consumed
			if text != "" || closed {
				s.onString(s.curKey, text, closed)
			}
			if closed {
				s.phase = objCommaOrEnd
			}

		case objPrim:
			b := chunk[i]
			if b == ',' || b == '}' || isJSONSpace(b) {
				raw := s.prim.String()
				s.prim.Reset()
				s.onPrim(s.curKey, raw)
				if b == ',' {
					i++
					s.phase = objKeyOrEnd
				} else if b == '}' {
					i++
					s.phase = objDone
				} else {
					i++
					s.phase = objCommaOrEnd
				}
			} else {
				s.prim.WriteByte(b)
				i++
			}

		case objCommaOrEnd:
			b := chunk[i]
			i++
			if isJSONSpace(b) {
				continue
			}
			switch b {
			case ',':
				s.phase = objKeyOrEnd
			case '}':
				s.phase = objDone
			default:
				s.phase = objErr
			}

		case objSkipNested:
			b := chunk[i]
			i++
			if s.skipInStr {
				if s.skipEsc {
					s.skipEsc = false
				} else if b == '\\' {
					s.skipEsc = true
				} else if b == '"' {
					s.skipInStr = false
				}
				continue
			}
			switch b {
			case '"':
				s.skipInStr = true
			case '{', '[':
				s.nestDepth++
			case '}', ']':
				s.nestDepth--
				if s.nestDepth == 0 {
					s.phase = objCommaOrEnd
				}
			}
		}
	}
}

// jsonStringDecoder incrementally decodes the body of a JSON string (after the
// opening quote) across arbitrary byte chunk boundaries without splitting
// escape sequences, UTF-16 surrogate pairs, or multi-byte UTF-8 runes.
type jsonStringDecoder struct {
	esc        bool
	uNeed      int
	uHex       [4]byte
	uPos       int
	highSurr   rune
	utf8Buf    [4]byte
	utf8Len    int
	utf8Expect int
}

func (d *jsonStringDecoder) reset() {
	*d = jsonStringDecoder{}
}

func (d *jsonStringDecoder) flushHigh(out *strings.Builder) {
	if d.highSurr != 0 {
		out.WriteRune(utf8.RuneError)
		d.highSurr = 0
	}
}

func (d *jsonStringDecoder) flushUTF8(out *strings.Builder) {
	if d.utf8Len > 0 {
		out.WriteRune(utf8.RuneError)
		d.utf8Len = 0
		d.utf8Expect = 0
	}
}

func (d *jsonStringDecoder) feed(chunk string) (string, int, bool) {
	var out strings.Builder
	for i := 0; i < len(chunk); i++ {
		b := chunk[i]

		// Finish an in-progress \uXXXX escape.
		if d.uNeed > 0 {
			d.uHex[d.uPos] = b
			d.uPos++
			d.uNeed--
			if d.uNeed == 0 {
				v, err := strconv.ParseUint(string(d.uHex[:]), 16, 32)
				if err != nil {
					d.flushHigh(&out)
					out.WriteRune(utf8.RuneError)
					continue
				}
				r := rune(v)
				if d.highSurr != 0 {
					if r >= 0xDC00 && r <= 0xDFFF {
						out.WriteRune(utf16.DecodeRune(d.highSurr, r))
						d.highSurr = 0
						continue
					}
					// Previous high surrogate was unpaired.
					out.WriteRune(utf8.RuneError)
					d.highSurr = 0
				}
				if r >= 0xD800 && r <= 0xDBFF {
					d.highSurr = r
				} else {
					out.WriteRune(r)
				}
			}
			continue
		}

		// Finish an in-progress escape sequence after '\'.
		if d.esc {
			d.esc = false
			if b == 'u' {
				d.uNeed = 4
				d.uPos = 0
				continue
			}
			d.flushHigh(&out)
			switch b {
			case '"', '\\', '/':
				out.WriteByte(b)
			case 'b':
				out.WriteByte('\b')
			case 'f':
				out.WriteByte('\f')
			case 'n':
				out.WriteByte('\n')
			case 'r':
				out.WriteByte('\r')
			case 't':
				out.WriteByte('\t')
			default:
				out.WriteByte(b)
			}
			continue
		}

		// Continue an in-progress multi-byte UTF-8 rune.
		if d.utf8Len > 0 {
			if b&0xC0 == 0x80 {
				d.utf8Buf[d.utf8Len] = b
				d.utf8Len++
				if d.utf8Len == d.utf8Expect {
					r, _ := utf8.DecodeRune(d.utf8Buf[:d.utf8Len])
					out.WriteRune(r)
					d.utf8Len = 0
					d.utf8Expect = 0
				}
				continue
			}
			// Malformed continuation: flush error and re-process current byte.
			d.flushUTF8(&out)
		}

		if b == '\\' {
			d.esc = true
			continue
		}
		if b == '"' {
			d.flushHigh(&out)
			d.flushUTF8(&out)
			return out.String(), i + 1, true
		}
		d.flushHigh(&out)
		if b < 0x80 {
			out.WriteByte(b)
			continue
		}
		// Start of a multi-byte UTF-8 sequence.
		switch {
		case b&0xE0 == 0xC0:
			d.utf8Expect = 2
		case b&0xF0 == 0xE0:
			d.utf8Expect = 3
		case b&0xF8 == 0xF0:
			d.utf8Expect = 4
		default:
			out.WriteRune(utf8.RuneError)
			continue
		}
		d.utf8Buf[0] = b
		d.utf8Len = 1
	}
	return out.String(), len(chunk), false
}
