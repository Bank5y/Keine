package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// Analysis is a valid answer: the three allParts of an exploration
// document that an analysis writes.
type Analysis struct {
	Title       string `json:"title"`
	Concept     string `json:"concept"`
	Explanation string `json:"explanation"`
}

// Delta is a piece of a section as it streams in. One with Reset (and no
// text) throws away what streamed so far: the model wrote a draft, then
// went on to look something up.
type Delta struct {
	Part  Part   `json:"section"`
	Text  string `json:"text"`
	Reset bool   `json:"reset,omitempty"`
}

// Activity is a step of a run the reader sees in progress (ADR 0008): only
// its kind, target and status, and why it failed; the words are the front
// end's. Kind is a tool's name, or "thinking" while the model reasons (the
// reasoning itself never leaves the server).
type Activity struct {
	ID     string         `json:"id"`
	Kind   string         `json:"kind"`
	Target string         `json:"target,omitempty"`
	Status ActivityStatus `json:"status"`
	Reason Category       `json:"reason,omitempty"`
	// OwnKey: a failed web call ran on the reader's own key, so the reader
	// is told why (no balance, a bad key) rather than only that it failed.
	OwnKey bool `json:"ownKey,omitempty"`
}

// Meta is what a run records in its turn's metadata besides the answer
// (ADR 0008): the source list, the capabilities that went off during the
// run, and the web requests the services bill.
type Meta struct {
	Sources []WebSource `json:"sources"`
	// Degraded are the web capabilities turned off during the run (an
	// account failure, two passing ones in a row): the reader is told the
	// run got no web results, which never goes into the document.
	Degraded []string `json:"degraded,omitempty"`
	Searches int      `json:"searches"`
	// Usage is what the run's model calls used together, Estimated set
	// when some of it was worked out locally (a call cut short, or one the
	// provider did not report); Charged is false when no call cost
	// anything (ADR 0010).
	Usage     Usage `json:"-"`
	Estimated bool  `json:"-"`
	Charged   bool  `json:"-"`
	// Steps are the run's calls that made tool calls; Remedies the calls
	// that asked again for an answer that was not valid. keine-eval
	// reports them.
	Steps    int `json:"-"`
	Remedies int `json:"-"`
	// Kind is the selection kind an analysis named (#233), unknown when it
	// named none; "" for other turns.
	Kind SelectionKind `json:"-"`
}

type ActivityStatus string

const (
	ActivityThinking                = "thinking"
	ActivityRunning  ActivityStatus = "running"
	ActivityDone     ActivityStatus = "done"
	ActivityFailed   ActivityStatus = "failed"
)

// Sink is where a run sends what the reader sees while it goes. An error
// from any callback (the reader went away) stops the run. File is optional.
type Sink struct {
	Delta    func(Delta) error
	Activity func(Activity) error
	File     func(FileProgress) error
}

// Run error codes, as the reader's stream reports them.
const (
	CodeProviderError     = "provider_error"
	CodeRateLimited       = "rate_limited"
	CodeTimeout           = "timeout"
	CodeMalformedOutput   = "malformed_output"
	CodeOutputTruncated   = "output_truncated"
	CodeThinkingExhausted = "thinking_exhausted"
	// CodeOwnModelError: the reader's own model failed (ADR 0010); the run
	// does not fall back to the site's.
	CodeOwnModelError = "own_model_error"
)

// RunError ends a run that could not finish. Kept tells whether the reader
// already saw some of the answer, which stays on screen.
type RunError struct {
	Code  string
	Kept  bool
	Cause error
}

func (e *RunError) Error() string {
	if e.Cause != nil {
		return e.Code + ": " + e.Cause.Error()
	}
	return e.Code
}

// The fixed numbers of a run (#118).
const (
	// output tokens an analysis may write, with thinking off and on
	maxTokens         = 4096
	maxTokensThinking = 8192
	// MaxSteps is how many model calls with tools a run makes before the
	// one that has to answer.
	MaxSteps = 6
	// FollowupMaxSteps is the step limit for an exploration dialogue turn (#294).
	FollowupMaxSteps = 30
	// MaxParallel is how many tool calls of one step are carried out in an
	// analysis or inquiry run.
	MaxParallel = 5
	// FollowupMaxParallel is how many tool calls of one step are carried out in
	// an exploration dialogue turn.
	FollowupMaxParallel = 8
	// DefaultDeadline ends a run; at three quarters of it (the soft
	// deadline) the run stops looking things up and answers.
	DefaultDeadline = 120 * time.Second
	// FollowupDeadline is the total time limit of an exploration dialogue
	// turn (#294); it wraps up when FollowupWrapUp remains.
	FollowupDeadline = 600 * time.Second
	FollowupWrapUp   = 60 * time.Second
)

var (
	toolTimeout = 15 * time.Second
	// a model call that sends nothing for this long, at its start or in
	// the middle, failed to connect
	idleTimeout = 30 * time.Second
	// before the second try of a tool that failed for a while
	toolBackoff = 300 * time.Millisecond
)

// What the run tells the model along the way.
const (
	remedyFormat          = "上一次答复不合格：%s。请只按 <exp_title>/<exp_concept>/<exp_explanation> 格式重新作答，标签外不要写任何文字。"
	lastStepNote          = "还剩 1 次查询。之后必须直接作答。"
	stepsUsedNote         = "查询次数已用完。请不要再调用工具，根据已有资料直接作答。"
	followupLastStepNote  = "还剩最后 1 步工具调用机会（如要完成文件写入或修改请在本步完成），之后必须直接用文字作答。"
	followupStepsUsedNote = "工具调用步数已用完。请不要再调用工具，根据已有资料直接用文字作答。"
	disallowedToolNote    = "本轮工具调用次数已用完，本次调用未执行。请不要再调用任何工具，直接根据已有资料用文字总结当前进展并回答读者。"
	dsmlRemedyNote        = "请不要在回复正文中输出工具调用标签；请直接用自然语言回答读者，不要再调用工具。"
	softNote              = "时间快到了。请不要再调用工具，根据已有资料直接作答。"
	tooManyCallsFormat    = "本步最多 %d 个工具调用，这个调用没有执行；需要的话请在下一步再调用。"
	internalNote          = "工具内部出错，这次调用没有结果。"
	transientNote         = "这次调用暂时失败了，没有结果。"
	brokenFormat          = "本次运行%s不可用，请依据已有资料作答，不要编造来源。"
	// searchFirst asks again for an analysis of a standalone entity that
	// did not search first (#233)
	searchFirst       = "你判断选中内容是 standalone（独立实体）。作答前必须先调用 web_search 核实要写的事实，然后再按格式完整作答。"
	unknownFormat     = "没有名为 %s 的工具。可用的工具：%s。"
	truncatedToolNote = "输出达到上限，本次工具调用因长度截断导致参数不完整，未执行该操作，也没有写入文件。请将内容拆分为更短的片段，先用 write_file 写入前半部分，再用 write_file(append: true) 分段追加，或用 edit_file 局部修改。"
)

// Run is what an analysis runs with besides its messages.
type Run struct {
	Turn  Turn
	Tools []Tool
	// Web is how the run reaches the web on the Keine tool route; nil when
	// it does not (the turn's model searches no web, or searches it
	// itself). Its tools come after Tools.
	Web *WebRoute
	// Now tells the time the deadlines are kept by (default: the system
	// clock).
	Now func() time.Time
	// Deadline ends the run (default DefaultDeadline).
	Deadline time.Duration
	// IdleTimeout fails a model call that sends nothing for this long
	// (default idleTimeout = 30s).
	IdleTimeout time.Duration
	// Cite numbers the web sources the run finds, in an exploration
	// dialogue (ADR 0013); nil elsewhere.
	Cite *Citations
	// Spent hears what the run has used so far, for a caller who stops the
	// run (by cancelling it) once it costs too much: after each model call,
	// and while a call writes, with that call worked out from its messages
	// and what it wrote so far.
	Spent func(Usage)
}

// errRunDeadline is what cancels a run whose time is up.
var errRunDeadline = errors.New("run deadline")

// errSearchFirst cuts off a call whose answer names a standalone entity
// before the run searched (#233), only while the reader has seen none of
// it (the kind comes first and is never streamed).
var errSearchFirst = errors.New("standalone entity answered before a search")

// Analyze runs an analysis on the turn's model and passes each piece of
// the answer to out as it streams, with an activity for each tool call and
// while the model reasons. It returns the valid answer, a *RunError, or
// the context's error when the run was cancelled.
//
// The loop (ADR 0008): the answer is the first call that makes no tool
// calls. A call that makes some has them carried out (at most MaxParallel,
// at once) and their results passed back for the next call. After MaxSteps
// such calls, or once the soft deadline passed, the run makes one call
// that keeps the tools declared but may not use them. A draft that
// streamed before tool calls is thrown away with a reset; in plain
// dialogue/inquiry runs streamed prose before tool calls is preserved and
// separated from subsequent steps so nothing vanishes mid-turn.
//
// The reasoning of a call goes back to the model with the run's later
// calls, as it was, and nowhere else.
//
// A call that fails before anything streamed (rate limit, unavailable) is
// tried once more. An invalid answer that has not streamed is asked for
// once more with what was wrong; one that has streamed ends the run.
//
// With a web route, web_search (and web_fetch) are among the tools; on the
// provider route, the calls declare the provider's own, and each of its
// steps is an activity too. The meta returned, on failure too, lists what
// either found.
func prepareRun(run Run, out Sink, plain bool) *analysisRun {
	if run.Now == nil {
		run.Now = time.Now
	}
	if run.Deadline <= 0 {
		run.Deadline = DefaultDeadline
	}
	var web *Web
	if run.Web != nil {
		web = newWeb(*run.Web)
		run.Tools = append(slices.Clip(run.Tools), web.Tools()...)
	}
	r := newAnalysisRun(run, out)
	r.web = web
	r.plain = plain
	return r
}

func Analyze(ctx context.Context, run Run, msgs []Message, out Sink) (Analysis, Meta, error) {
	r := prepareRun(run, out, false)
	c, err := r.loop(ctx, msgs)
	if err != nil {
		return Analysis{}, r.meta(), err
	}
	m := r.meta()
	m.Kind = KindOf(c.parser.get(PartKind))
	return c.parser.parts(), m, nil
}

// Inquire runs a free-form inquiry about a selection, streaming Markdown directly
// without fixed analysis tags or structured format checks.
func Inquire(ctx context.Context, run Run, msgs []Message, out Sink) (string, Meta, error) {
	r := prepareRun(run, out, true)
	_, err := r.loop(ctx, msgs)
	if err != nil {
		return "", r.meta(), err
	}
	return strings.TrimSpace(r.text.String()), r.meta(), nil
}

// meta is what the run found, the searches billed (on the Keine tool
// route by the search services, on the provider route in the usage of the
// calls) and which capabilities went off.
func (r *analysisRun) meta() Meta {
	m := Meta{Sources: []WebSource{}}
	if r.web != nil {
		m.Sources, m.Searches = r.web.Sources(), r.web.Searches()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	m.Searches += r.providerSearches
	m.Usage, m.Estimated, m.Charged = r.usage, r.estimated, r.charged
	m.Steps, m.Remedies = r.steps, r.remedies
	// a citation may name a page its search found under another title
	type place struct {
		url  string
		kind WebSourceKind
	}
	seen := map[place]bool{}
	for _, s := range m.Sources {
		seen[place{s.URL, s.Kind}] = true
	}
	for _, s := range r.provided {
		if p := (place{s.URL, s.Kind}); !seen[p] {
			seen[p] = true
			if r.run.Cite != nil {
				s.N = r.run.Cite.number(s.URL)
			}
			m.Sources = append(m.Sources, s)
		}
	}
	if r.web == nil {
		return m
	}
	for _, name := range []string{ToolWebSearch, ToolWebFetch} {
		if b, ok := r.breakers[name]; ok && b.off {
			m.Degraded = append(m.Degraded, name)
		}
	}
	return m
}

func (r *analysisRun) loop(ctx context.Context, msgs []Message) (called, error) {
	run := r.run
	runCtx, cancel := context.WithTimeoutCause(ctx, run.Deadline, errRunDeadline)
	defer cancel()
	specs := make([]ToolSpec, len(run.Tools))
	for i, t := range run.Tools {
		specs[i] = t.Spec()
	}
	tools := len(specs) > 0 || run.Turn.ProviderWeb
	answering := !tools // no more tool calls from here
	retried, remedied, thinkingOff := false, false, false
	timeout := func(cause error) error {
		return &RunError{Code: CodeTimeout, Kept: r.streamed, Cause: cause}
	}
	for {
		if r.past(run.Deadline) {
			return called{}, timeout(errRunDeadline)
		}
		if !answering && r.past(r.softDeadline) {
			answering = true
			msgs = appendMessages(msgs, Message{Role: RoleUser, Content: softNote})
		}
		req := Request{Model: run.Turn.Model, Messages: msgs, Tools: specs, MaxTokens: r.maxTokens(), Thinking: run.Turn.Thinking && !thinkingOff, ProviderWeb: run.Turn.ProviderWeb}
		if r.cut != nil {
			// it goes on from all the answer wrote so far
			req.Messages = appendMessages(msgs, Message{Role: RoleAssistant, Content: r.cut.raw, Prefix: true})
		}
		// once in a run, an answer may still be sent back to search first
		r.mayAskSearch = !answering && !r.askedSearch && r.searchUsable()
		if tools {
			req.ToolChoice = "auto"
			if answering || r.cut != nil {
				req.ToolChoice = "none"
			}
		}
		c, err := r.call(runCtx, req)
		if errors.Is(err, errSearchFirst) {
			r.askedSearch = true
			msgs = appendMessages(msgs,
				Message{Role: RoleAssistant, Content: c.raw, Reasoning: c.reasoning},
				Message{Role: RoleUser, Content: searchFirst})
			continue
		}
		if err != nil {
			switch {
			case ctx.Err() != nil:
				return called{}, ctx.Err()
			case errors.Is(err, errRunDeadline) || errors.Is(context.Cause(runCtx), errRunDeadline):
				return called{}, timeout(err)
			}
			var re *RunError
			if errors.As(err, &re) {
				return called{}, err
			}
			cat := CategoryOf(err)
			// 429, 5xx and connection errors (a connection timing out among
			// them), before the reader saw anything or the continuation of a
			// cut-off answer added anything
			wroteNothing := !r.streamed ||
				(r.plain && c.raw == "" && len(c.toolCalls) == 0 && (c.fileStreams == nil || len(c.fileStreams.order) == 0)) ||
				(r.cut != nil && c.raw == r.cut.raw)
			if wroteNothing && !retried && (cat == ErrRateLimited || cat == ErrUnavailable || cat == ErrTimeout) {
				retried = true
				continue
			}
			return called{}, &RunError{Code: runCode(cat), Kept: r.streamed, Cause: err}
		}
		if len(c.toolCalls) > 0 && !answering {
			r.steps++
			if err := r.beforeToolStep(); err != nil {
				return called{}, err
			}
			msgs = appendMessages(msgs, Message{Role: RoleAssistant, Content: c.raw, Reasoning: c.reasoning, ToolCalls: c.toolCalls, Native: c.result.Native})
			if c.result.Finish == FinishLength {
				// Tool call cut off at the output cap: intercept without executing
				// so no partial file is written, and guide chunked writes (#295).
				r.failStreamedFiles(c.fileStreams, "输出达到上限，将分段续写")
				for _, tc := range c.toolCalls {
					msgs = append(msgs, Message{Role: RoleTool, ToolCallID: tc.ID, Content: truncatedToolNote})
				}
			} else {
				msgs = append(msgs, r.execute(runCtx, c.toolCalls, c.fileStreams)...)
			}
			if ctx.Err() != nil {
				return called{}, ctx.Err()
			}
			switch {
			case r.steps == r.maxSteps-1:
				msgs = append(msgs, Message{Role: RoleUser, Content: r.lastStepPrompt()})
			case r.steps >= r.maxSteps:
				answering = true
				msgs = append(msgs, Message{Role: RoleUser, Content: r.stepsUsedPrompt()})
			}
			continue
		}
		if len(c.toolCalls) > 0 && answering {
			// A provider that keeps tool_choice="auto" on wrap-up turns (e.g.
			// DeepSeek to keep its server DSML parser enabled) may still return
			// a tool call; reject it without executing and ask once more for a
			// plain text reply.
			r.failStreamedFiles(c.fileStreams, "本轮工具调用次数已用完，未执行")
			if !remedied {
				if err := r.beforeToolStep(); err != nil {
					return called{}, err
				}
				msgs = appendMessages(msgs, Message{Role: RoleAssistant, Content: c.raw, Reasoning: c.reasoning, ToolCalls: c.toolCalls, Native: c.result.Native})
				for _, tc := range c.toolCalls {
					msgs = append(msgs, Message{Role: RoleTool, ToolCallID: tc.ID, Content: disallowedToolNote})
				}
				remedied = true
				r.remedies++
				continue
			}
		}
		if c.result.Finish == FinishLength && strings.TrimSpace(c.raw) == "" && run.Turn.Thinking {
			if req.Thinking && !thinkingOff {
				// thinking exhausted the output cap with zero text: retry once without thinking (#294)
				thinkingOff = true
				continue
			}
			return c, &RunError{Code: CodeThinkingExhausted, Kept: r.streamed, Cause: errors.New("output exhausted with empty reply")}
		}
		if r.long && c.result.Finish == FinishLength && r.continues < MaxContinues && strings.TrimSpace(c.raw) != "" && r.fits(msgs, c.raw) {
			// cut off at the cap: the next call goes on from there (#169)
			r.continues++
			r.cut = &c
			continue
		}
		r.cut = nil
		if r.plain {
			// If a model leaked raw DSML tool markup into plain text and left
			// no usable prose after stripping, retry once cleanly without
			// appending the poisoned DSML text into conversation history.
			if c.sawDSML && strings.TrimSpace(c.raw) == "" {
				if !remedied {
					if err := r.beforeToolStep(); err != nil {
						return called{}, err
					}
					remedied = true
					r.remedies++
					answering = true
					msgs = appendMessages(msgs, Message{Role: RoleUser, Content: dsmlRemedyNote})
					continue
				}
				return called{}, &RunError{Code: CodeMalformedOutput, Kept: r.streamed, Cause: errors.New("raw DSML tool markup in reply")}
			}
			// a reply is Markdown as written: it is whole unless cut short
			switch {
			case c.result.Finish == FinishLength:
				return c, &RunError{Code: CodeOutputTruncated, Kept: r.streamed}
			case strings.TrimSpace(c.raw) == "" && strings.TrimSpace(r.text.String()) == "":
				return c, &RunError{Code: CodeMalformedOutput, Kept: false, Cause: errors.New("empty reply")}
			}
			if r.linker != nil {
				// within the run's deadline, after the answer (ADR 0011)
				r.links = r.link(runCtx, msgs, c, r.linker)
			}
			return c, nil
		}
		problems := r.form.check(c.raw, c.parser)
		if c.result.Finish == FinishLength {
			problems = append([]string{"答复太长，被截断了"}, problems...)
		}
		if len(problems) == 0 {
			return c, nil
		}
		if r.streamed || remedied {
			code := CodeMalformedOutput
			if c.result.Finish == FinishLength {
				code = CodeOutputTruncated
			}
			return called{}, &RunError{Code: code, Kept: r.streamed, Cause: errors.New(strings.Join(problems, "; "))}
		}
		remedied = true
		r.remedies++
		answering = true
		msgs = appendMessages(msgs,
			Message{Role: RoleAssistant, Content: c.raw, Reasoning: c.reasoning, Native: c.result.Native},
			Message{Role: RoleUser, Content: fmt.Sprintf(r.form.remedy, strings.Join(problems, "；"))})
	}
}

// fits tells whether a call going on from the cut-off answer still fits
// the model's window: it sends what the answer wrote so far, and may
// write as much again as the call before.
func (r *analysisRun) fits(msgs []Message, answer string) bool {
	window := r.run.Turn.ContextWindow
	if window <= 0 {
		window = DefaultContextWindow
	}
	return EstimateMessages(msgs)+EstimateTokens(answer)+r.maxTokens() <= window
}

func (r *analysisRun) maxTokens() int {
	if r.outputCap > 0 {
		return r.outputCap
	}
	if r.long {
		return r.run.Turn.LongOutput()
	}
	if r.run.Turn.Thinking {
		return r.form.maxThinking
	}
	return r.form.maxTokens
}

// appendMessages appends to a copy, so the caller's slice is never written.
func appendMessages(msgs []Message, more ...Message) []Message {
	return append(msgs[:len(msgs):len(msgs)], more...)
}

type analysisRun struct {
	run   Run
	start time.Time
	tools map[string]Tool
	// mu keeps what goes to the reader in order while tools run at once,
	// and guards the breakers
	mu  sync.Mutex
	out Sink
	// streamed: the reader sees some of an answer
	streamed bool
	// plain: the answer is Markdown that streams as it is written (a
	// follow-up turn), not an analysis's tagged parts; text is what of it
	// the reader sees
	plain        bool
	plainNeedSep bool
	text         strings.Builder
	// linker, on the turn a node forks with, links the answer to the
	// course (ADR 0011); links are what it linked
	linker Linker
	links  []CourseLink
	// quiet: the call under way is the linking step's, which the reader
	// sees only as its activity
	quiet bool
	// form is the shape of a tagged answer (an analysis's by default)
	form *tagForm
	// long: the answer is a long output (a concept extraction, a report):
	// a call may write the model's max output, and one cut off at it is
	// continued, at most MaxContinues times (#169)
	long bool
	// maxSteps, maxParallel, softDeadline and outputCap override the run's
	// defaults (set by Followup for exploration dialogue turns, #294).
	maxSteps     int
	maxParallel  int
	softDeadline time.Duration
	outputCap    int
	// cut is the answer so far of a long output that was cut off, which
	// the next call goes on from; continues counts those calls
	cut       *called
	continues int
	// calls and toolRuns number the activities
	calls, toolRuns int
	// steps are the calls that made tool calls; remedies the calls that
	// asked again for an answer that was not valid
	steps, remedies int
	breakers        map[string]*breaker
	// web is the run's web tools, nil without a web route
	web *Web
	// provided are the sources the provider's own search found, or the
	// answer cited, in order; providerSearches the searches it billed
	provided         []WebSource
	providerSearches int
	// usage is what the calls used so far; estimated, some of it worked
	// out locally; charged, some call cost anything
	usage              Usage
	estimated, charged bool
	// searched: the run called web_search (or the provider searched),
	// guarded by mu as tools run at once; askedSearch: an answer was sent
	// back to search first, which happens once; mayAskSearch: the call
	// under way may still be (#233). The last two are the loop's own.
	searched, askedSearch, mayAskSearch bool
}

// searchUsable tells whether the run can still search and has not: the
// web is declared, and web_search is not off for the run.
func (r *analysisRun) searchUsable() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.searched || (r.web == nil && !r.run.Turn.ProviderWeb) {
		return false
	}
	b, ok := r.breakers[ToolWebSearch]
	return !ok || !b.off
}

// partClosed hears of each part of an analysis read to its end: one that
// names a standalone entity cuts the call off while the run may still ask
// for a search, nothing has reached the reader, and no search ran (the
// provider's own may have, in this very call). It runs on the loop's
// goroutine, as the call's events do.
func (r *analysisRun) partClosed(part Part, text string) error {
	if part != PartKind || !r.mayAskSearch || r.streamed || KindOf(text) != KindStandalone {
		return nil
	}
	r.mu.Lock()
	searched := r.searched
	r.mu.Unlock()
	if searched {
		return nil
	}
	return errSearchFirst
}

// markSearched notes that the run searched the web.
func (r *analysisRun) markSearched() {
	r.mu.Lock()
	r.searched = true
	r.mu.Unlock()
}

// breaker is how a tool fared in this run (#117): it is off after an
// account failure or two transient ones in a row.
type breaker struct {
	failures int
	off      bool
}

func newAnalysisRun(run Run, out Sink) *analysisRun {
	r := &analysisRun{
		run:          run,
		start:        run.Now(),
		tools:        map[string]Tool{},
		breakers:     map[string]*breaker{},
		form:         analysisForm,
		maxSteps:     MaxSteps,
		maxParallel:  MaxParallel,
		softDeadline: run.Deadline * 3 / 4,
	}
	for _, t := range run.Tools {
		r.tools[t.Spec().Name] = t
		r.breakers[t.Spec().Name] = &breaker{}
	}
	r.out = Sink{
		Delta: func(d Delta) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			return out.Delta(d)
		},
		Activity: func(a Activity) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			return out.Activity(a)
		},
	}
	if out.File != nil {
		r.out.File = func(f FileProgress) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			return out.File(f)
		}
	}
	return r
}

func (r *analysisRun) workspace() *Workspace {
	for _, t := range r.run.Tools {
		if wt, ok := t.(workspaceFileTool); ok {
			return wt.workspace()
		}
	}
	return nil
}

func (r *analysisRun) nextToolID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.toolRuns++
	return fmt.Sprintf("tool-%d", r.toolRuns)
}

func (r *analysisRun) emitFile(f FileProgress) error {
	if r.quiet || r.out.File == nil {
		return nil
	}
	return r.out.File(f)
}

// past tells whether d has passed since the run started.
func (r *analysisRun) past(d time.Duration) bool { return r.run.Now().Sub(r.start) >= d }

func (r *analysisRun) reset() error {
	r.streamed = false
	r.plainNeedSep = false
	r.text.Reset()
	return r.out.Delta(Delta{Reset: true})
}

// beforeToolStep transitions from a call that emitted tool calls (or a
// retriable plain DSML step) into the next step. Tagged analyses discard any
// partial draft with a reset so two tagged documents never concatenate; plain
// dialogue/inquiry runs preserve visible streamed prose so text never vanishes
// mid-turn, clearing only invisible whitespace and inserting a clean paragraph
// break before the next step's prose.
func (r *analysisRun) beforeToolStep() error {
	if !r.streamed {
		return nil
	}
	if !r.plain || strings.TrimSpace(r.text.String()) == "" {
		return r.reset()
	}
	r.plainNeedSep = true
	return nil
}

func plainSeparator(prev string) string {
	switch {
	case prev == "", strings.HasSuffix(prev, "\n\n"):
		return ""
	case strings.HasSuffix(prev, "\n"):
		return "\n"
	default:
		return "\n\n"
	}
}

// sinkError wraps a failure to pass something on to the reader (who went
// away), so it is not taken for the model's.
type sinkError struct{ err error }

func (e sinkError) Error() string { return e.err.Error() }

func (r *analysisRun) lastStepPrompt() string {
	if r.plain {
		return followupLastStepNote
	}
	return lastStepNote
}

func (r *analysisRun) stepsUsedPrompt() string {
	if r.plain {
		return followupStepsUsedNote
	}
	return stepsUsedNote
}

// called is what one model call wrote.
type called struct {
	raw, reasoning string
	parser         *tagParser
	toolCalls      []ToolCall
	fileStreams    *fileStreamTracker
	sawDSML        bool
	result         Result
}

// call makes one model call, streaming the tagged parts as it goes. A
// call that continues a cut-off answer (r.cut) goes on with its parser,
// and returns the whole answer.
func (r *analysisRun) call(ctx context.Context, req Request) (called, error) {
	// raw is the answer, fresh what this call wrote of it
	var raw, fresh, reasoning strings.Builder
	var toolCalls []ToolCall
	var p *tagParser
	if r.cut != nil {
		raw.WriteString(r.cut.raw)
		p = r.cut.parser
	}
	r.calls++
	think := Activity{ID: fmt.Sprintf("thinking-%d", r.calls), Kind: ActivityThinking}
	activity := func(status ActivityStatus) error {
		think.Status = status
		if r.quiet {
			return nil
		}
		return r.out.Activity(think)
	}
	// while the call writes, what it costs so far is worked out locally
	var asked int64
	if r.run.Spent != nil {
		asked = int64(EstimateMessages(req.Messages))
	}
	if p == nil {
		p = newFormParser(r.form, func(s Part, text string) error {
			r.streamed = true
			if err := r.out.Delta(Delta{Part: s, Text: text}); err != nil {
				return sinkError{err}
			}
			return nil
		})
		p.onClose = r.partClosed
	}
	fileStreams := newFileStreamTracker(
		r.workspace(),
		r.run.Now,
		r.nextToolID,
		func(a Activity) error {
			if r.quiet {
				return nil
			}
			if err := r.out.Activity(a); err != nil {
				return sinkError{err}
			}
			return nil
		},
		func(f FileProgress) error {
			if err := r.emitFile(f); err != nil {
				return sinkError{err}
			}
			return nil
		},
	)
	var dsml *dsmlStreamFilter
	if r.plain && !r.quiet {
		dsml = newDSMLStreamFilter()
	}
	emitPlain := func(s string) error {
		if s == "" {
			return nil
		}
		if r.plainNeedSep {
			s = strings.TrimLeft(s, "\r\n")
			if s == "" {
				return nil
			}
			sep := plainSeparator(r.text.String())
			r.plainNeedSep = false
			if sep != "" {
				r.text.WriteString(sep)
				if err := r.out.Delta(Delta{Text: sep}); err != nil {
					return sinkError{err}
				}
			}
		}
		raw.WriteString(s)
		r.streamed = true
		r.text.WriteString(s)
		if err := r.out.Delta(Delta{Text: s}); err != nil {
			return sinkError{err}
		}
		return nil
	}
	res, err := r.stream(ctx, req, func(e Event) error {
		if r.past(r.run.Deadline) {
			return errRunDeadline
		}
		if ctx.Err() != nil {
			// cancelled while the model writes (the reader's credits ran
			// out): nothing more goes out
			return context.Cause(ctx)
		}
		switch e.Kind {
		case EventReasoning:
			if think.Status == "" {
				if err := activity(ActivityRunning); err != nil {
					return sinkError{err}
				}
			}
			reasoning.WriteString(e.Text)
		case EventText:
			if think.Status == ActivityRunning {
				if err := activity(ActivityDone); err != nil {
					return sinkError{err}
				}
			}
			fresh.WriteString(e.Text)
			defer r.peek(asked, fresh.String())
			if r.quiet {
				raw.WriteString(e.Text)
				return nil
			}
			if r.plain {
				if e.Text == "" {
					return nil
				}
				return emitPlain(dsml.Feed(e.Text))
			}
			raw.WriteString(e.Text)
			return p.feed(e.Text)
		case EventToolDelta:
			if think.Status == ActivityRunning {
				if err := activity(ActivityDone); err != nil {
					return sinkError{err}
				}
			}
			return fileStreams.feed(e.ToolDelta)
		case EventToolCall:
			toolCalls = append(toolCalls, *e.ToolCall)
		case EventWeb:
			r.addProvided(e.Sources)
			w := e.Web
			if w == nil {
				return nil
			}
			if w.Kind == ToolWebSearch {
				r.markSearched()
			}
			if err := r.out.Activity(Activity{ID: "web-" + w.ID, Kind: w.Kind, Target: w.Target, Status: w.Status, Reason: w.Reason}); err != nil {
				return sinkError{err}
			}
		case EventSources:
			r.addProvided(e.Sources)
		}
		return nil
	})
	if err == nil && dsml != nil {
		if derr := emitPlain(dsml.Flush()); derr != nil {
			err = derr
		}
	}
	if err == nil {
		if ferr := fileStreams.flushAll(); ferr != nil {
			err = ferr
		}
	}
	r.spend(req, res.Usage, fresh.String()+reasoning.String(), len(toolCalls) > 0)
	if se, ok := errors.AsType[sinkError](err); ok {
		return called{}, se.err
	}
	if err == nil && res.Usage.Searches != nil {
		r.mu.Lock()
		r.providerSearches += int(*res.Usage.Searches)
		r.mu.Unlock()
	}
	if err == nil && think.Status == ActivityRunning {
		// it thought to the end: the activity ends with the call
		if aerr := activity(ActivityDone); aerr != nil {
			return called{}, aerr
		}
	}
	sawDSML := dsml != nil && dsml.SawDSML()
	return called{raw: raw.String(), reasoning: reasoning.String(), parser: p, toolCalls: toolCalls, fileStreams: fileStreams, sawDSML: sawDSML, result: res}, err
}

// spend adds what a call used to the run's usage: as the provider
// reported it, or, for a call that wrote something without a report (cut
// short), worked out from its messages and what it wrote. A call that
// failed before writing anything costs nothing.
func (r *analysisRun) spend(req Request, u Usage, wrote string, calledTools bool) {
	r.mu.Lock()
	switch {
	case u.reported():
		r.usage.Add(u)
		r.charged = true
	case wrote != "" || calledTools:
		in, out := int64(EstimateMessages(req.Messages)), int64(EstimateTokens(wrote))
		r.usage.Add(Usage{Input: &in, Output: &out})
		r.estimated, r.charged = true, true
	}
	total := r.usage
	r.mu.Unlock()
	if r.run.Spent != nil {
		r.run.Spent(total)
	}
}

// peek tells Spent what the run has used with the call that is writing,
// worked out from its messages and what it wrote so far.
func (r *analysisRun) peek(asked int64, wrote string) {
	if r.run.Spent == nil {
		return
	}
	out := int64(EstimateTokens(wrote))
	r.mu.Lock()
	total := r.usage
	r.mu.Unlock()
	total.Add(Usage{Input: &asked, Output: &out})
	r.run.Spent(total)
}

// addProvided notes sources of the provider's own search.
func (r *analysisRun) addProvided(sources []WebSource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.provided = append(r.provided, sources...)
}

// errIdle cancels a model call that went quiet.
var errIdle = errors.New("model call idle")

// stream makes the adapter's call, failing it as a connection failure when
// the model sends nothing for idleTimeout.
func (r *analysisRun) stream(ctx context.Context, req Request, emit func(Event) error) (Result, error) {
	timeout := r.run.IdleTimeout
	if timeout <= 0 {
		timeout = idleTimeout
	}
	callCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(timeout, func() { cancel(errIdle) })
	defer idle.Stop()
	res, err := r.run.Turn.Adapter.Stream(callCtx, req, func(e Event) error {
		idle.Reset(timeout)
		return emit(e)
	})
	if err != nil && ctx.Err() == nil && errors.Is(context.Cause(callCtx), errIdle) {
		// a connection failure, not the run's deadline (#118)
		return res, &Error{Category: ErrUnavailable, Detail: fmt.Sprintf("no event for %s", timeout)}
	}
	return res, err
}

// execute carries out a step's tool calls, at most MaxParallel of them and
// at once, and answers each in order.
func (r *analysisRun) execute(ctx context.Context, calls []ToolCall, streams *fileStreamTracker) []Message {
	out := make([]Message, len(calls))
	var wg sync.WaitGroup
	limit := r.maxParallel
	if limit <= 0 {
		limit = MaxParallel
	}
	for i, c := range calls {
		out[i] = Message{Role: RoleTool, ToolCallID: c.ID}
		var fs *fileStreamState
		if streams != nil {
			fs = streams.claim(c)
		}
		if i >= limit {
			out[i].Content = fmt.Sprintf(tooManyCallsFormat, limit)
			if fs != nil {
				r.failStreamedFile(fs, "单步工具调用过多，未执行")
			}
			continue
		}
		id := ""
		if fs != nil {
			id = fs.callID
		} else {
			id = r.nextToolID()
		}
		wg.Go(func() { out[i].Content = r.runTool(ctx, id, c, fs) })
	}
	wg.Wait()
	return out
}

func (r *analysisRun) failStreamedFiles(streams *fileStreamTracker, reason string) {
	if streams == nil {
		return
	}
	for _, fs := range streams.order {
		r.failStreamedFile(fs, reason)
	}
}

func (r *analysisRun) failStreamedFile(fs *fileStreamState, reason string) {
	if fs == nil || fs.closed {
		return
	}
	fs.closed = true
	if !r.quiet {
		_ = r.out.Activity(Activity{ID: fs.callID, Kind: fs.tool, Target: fs.path, Status: ActivityFailed, Reason: ErrInvalidRequest})
	}
	_ = r.emitFile(FileProgress{
		CallID: fs.callID,
		Tool:   fs.tool,
		Path:   fs.path,
		Op:     fs.op,
		Append: fs.append,
		Status: ActivityFailed,
		Error:  reason,
	})
}

// runTool answers one tool call. A failure never ends the run: it becomes
// what the model is told (#117).
func (r *analysisRun) runTool(ctx context.Context, id string, c ToolCall, fs *fileStreamState) string {
	t, ok := r.tools[c.Name]
	if !ok {
		r.failStreamedFile(fs, "工具不可用")
		names := make([]string, 0, len(r.run.Tools))
		for _, t := range r.run.Tools {
			names = append(names, t.Spec().Name)
		}
		return fmt.Sprintf(unknownFormat, c.Name, strings.Join(names, "、"))
	}
	b := r.breakers[c.Name]
	r.mu.Lock()
	off := b.off
	r.mu.Unlock()
	if off {
		r.failStreamedFile(fs, "工具暂时不可用")
		return offNote(c.Name)
	}
	if c.Name == ToolWebSearch {
		r.markSearched()
	}
	target := safeTarget(t, c.Arguments)
	if target == "" && fs != nil {
		target = fs.path
	}
	act := Activity{ID: id, Kind: c.Name, Target: target, Status: ActivityRunning}
	if fs == nil || !fs.started || target != fs.path {
		_ = r.out.Activity(act)
	}
	res, terr := r.attempt(ctx, t, c.Arguments)
	if terr != nil && terr.Failure == FailureTransient && ctx.Err() == nil {
		select {
		case <-time.After(toolBackoff):
			res, terr = r.attempt(ctx, t, c.Arguments)
		case <-ctx.Done():
		}
	}
	r.mu.Lock()
	switch {
	case terr == nil:
		b.failures = 0
	case terr.Failure == FailureAccount:
		b.off = true
	case terr.Failure == FailureTransient:
		b.failures++
		b.off = b.failures >= 2
	}
	r.mu.Unlock()
	if terr == nil {
		act.Status = ActivityDone
		_ = r.out.Activity(act)
		if fs != nil {
			fs.closed = true
		}
		r.emitFileDone(id, c, target, fs)
		return res
	}
	act.Status, act.Reason = ActivityFailed, terr.Reason
	act.OwnKey = r.web.ownKeyFailure(c.Name)
	_ = r.out.Activity(act)
	if fs != nil {
		fs.closed = true
	}
	r.emitFileFailed(id, c, target, fs, terr)
	switch terr.Failure {
	case FailureInvalid:
		return terr.Message
	case FailureTransient:
		return transientNote
	case FailureAccount:
		return offNote(c.Name)
	}
	logToolFailure(c.Name, terr)
	return internalNote
}

func (r *analysisRun) emitFileDone(id string, c ToolCall, target string, fs *fileStreamState) {
	if !isFileWriteTool(c.Name) || r.out.File == nil {
		return
	}
	ws := r.workspace()
	if ws == nil {
		return
	}
	snap, ok := ws.Snapshot(target)
	if !ok {
		return
	}
	_ = r.emitFile(FileProgress{
		CallID:   id,
		Tool:     c.Name,
		Path:     snap.Path,
		Op:       snap.Op,
		Append:   isWriteAppend(c.Name, c.Arguments, fs),
		Status:   ActivityDone,
		Content:  snap.Content,
		ByteSize: snap.ByteSize,
		Lines:    CountLines(snap.Content),
	})
}

func (r *analysisRun) emitFileFailed(id string, c ToolCall, target string, fs *fileStreamState, terr *ToolError) {
	if !isFileWriteTool(c.Name) || r.out.File == nil {
		return
	}
	op := "create"
	if c.Name == ToolEditFile {
		op = "update"
	} else if ws := r.workspace(); ws != nil && target != "" && ws.HasFile(target) {
		op = "update"
	} else if fs != nil && fs.op != "" {
		op = fs.op
	}
	msg := ""
	if terr != nil {
		msg = terr.Message
	}
	_ = r.emitFile(FileProgress{
		CallID: id,
		Tool:   c.Name,
		Path:   target,
		Op:     op,
		Append: isWriteAppend(c.Name, c.Arguments, fs),
		Status: ActivityFailed,
		Error:  msg,
	})
}

func isWriteAppend(tool, args string, fs *fileStreamState) bool {
	if tool != ToolWriteFile {
		return false
	}
	if fs != nil && fs.append {
		return true
	}
	var a struct {
		Append bool `json:"append"`
	}
	if json.Unmarshal([]byte(args), &a) == nil {
		return a.Append
	}
	return false
}

// attempt calls a tool once, within toolTimeout, turning a panic into an
// internal failure.
func (r *analysisRun) attempt(ctx context.Context, t Tool, args string) (res string, terr *ToolError) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			res, terr = "", &ToolError{Failure: FailureInternal, Reason: ReasonInternal, Cause: fmt.Errorf("panic: %v", p)}
		}
	}()
	res, err := t.Execute(ctx, args)
	if err != nil {
		return "", toolErrorOf(err)
	}
	return res, nil
}

// safeTarget is the call's target, or none when working it out panics.
func safeTarget(t Tool, args string) (target string) {
	defer func() {
		if p := recover(); p != nil {
			target = ""
		}
	}()
	return t.Target(args)
}

// offNote is what a call to a tool that is off for the run is answered:
// the capability by name, so the model answers without it.
func offNote(tool string) string {
	name, ok := capabilityNames[tool]
	if !ok {
		name = " " + tool + " "
	}
	return fmt.Sprintf(brokenFormat, name)
}

func runCode(c Category) string {
	switch c {
	case ErrRateLimited:
		return CodeRateLimited
	case ErrTimeout:
		return CodeTimeout
	}
	return CodeProviderError
}
