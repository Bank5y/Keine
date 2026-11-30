// Command intent-demo is a throwaway prototype (PROTOTYPE, not for main)
// for #233: it runs the analysis of selections from a Keine deployment's
// courses several ways and writes a blind page (blind.html) to compare
// them, with a score and a note box per group, saved in the browser and
// exported as JSON.
//
//   - baseline: the analysis-4 prompt as it is
//   - inline:   v2, one call; the model names the kind of the selection
//     (standalone, contextual, hybrid, unknown) in <exp_kind> first, then
//     writes by that kind's strategy (strategies.md)
//   - inline3:  v3, the search required of every kind (web.md), and the
//     standalone strategy that weighs how much the lesson says of it
//     (strategies_v3.md)
//   - inline4:  v4, the one #233 takes: v3 with the search required only of
//     a standalone entity (web_v4.md); see inlineSystemV4
//   - plugin:   a classifier call first (classify.md); its kind picks the
//     one strategy put into the analysis prompt
//
// Only the analysis is touched; the dialogue after it is not. It reads
// the database and course files with keine's environment
// (KEINE_DATABASE_URL, KEINE_MASTER_KEY, KEINE_DATA_DIR) and pins nothing:
//
//	go run ./cmd/intent-demo -cases cmd/intent-demo/cases.yaml -variants baseline,inline4 -runs 2
//	go run ./cmd/intent-demo -print-prompts
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"go.yaml.in/yaml/v3"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/assistant/adapters"
	"github.com/Bank5y/keine/internal/assistant/search"
	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/config"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/db"
	"github.com/Bank5y/keine/internal/lessonctx"
	"github.com/Bank5y/keine/internal/secret"
)

var (
	//go:embed prompts/base.md
	basePrompt string
	//go:embed prompts/kinds.md
	kindsText string
	//go:embed prompts/strategies.md
	strategiesText string
	//go:embed prompts/classify.md
	classifyPrompt string
	//go:embed prompts/strategies_v3.md
	strategiesV3 string
	//go:embed prompts/web.md
	webText string
	//go:embed prompts/web_v4.md
	webV4 string
)

var kinds = []string{"standalone", "contextual", "hybrid", "unknown"}

var kindNames = map[string]string{"standalone": "独立实体", "contextual": "上下文概念", "hybrid": "兼具", "unknown": "未知"}

// strategies are the explanation rules of each kind, by kind.
func strategies() map[string]string { return strategiesOf(strategiesText) }

func strategiesOf(text string) map[string]string {
	out := map[string]string{}
	for _, block := range strings.Split(text, "@@")[1:] {
		name, body, _ := strings.Cut(block, "\n")
		out[strings.TrimSpace(name)] = strings.TrimRight(body, "\n")
	}
	return out
}

func fill(s string, kv ...string) string { return strings.NewReplacer(kv...).Replace(s) }

func withStyle(s string) string {
	return strings.TrimSpace(s) + "\n\n" + assistant.DefaultStyle.Text
}

func inlineSystem() string { return inlineSystemOf(strategiesText, "") }

// inlineSystemV3 is v2 with the web required (when the turn has it) and
// the standalone strategy that weighs how much the lesson says.
func inlineSystemV3(web bool) string {
	w := ""
	if web {
		w = strings.TrimRight(webText, "\n")
	}
	return inlineSystemOf(strategiesV3, w)
}

// inlineSystemV4 is v3 with the search required only of a standalone
// entity, left out of a contextual concept and up to the model otherwise.
func inlineSystemV4(web bool) string {
	w := ""
	if web {
		w = strings.TrimRight(webV4, "\n")
	}
	return inlineSystemOf(strategiesV3, w)
}

func inlineSystemOf(text, web string) string {
	st := strategiesOf(text)
	var b strings.Builder
	for _, k := range kinds {
		fmt.Fprintf(&b, "  - 类别是 %s（%s）时：\n", k, kindNames[k])
		for _, line := range strings.Split(st[k], "\n") {
			b.WriteString("  " + line + "\n")
		}
	}
	return withStyle(fill(basePrompt,
		"{{WEB}}", web,
		"{{KIND}}", "作答前先判断选中内容属于哪一类，再按这一类的写法写概念解释。\n\n"+strings.TrimSpace(kindsText),
		"{{KIND_TAG}}", "<exp_kind>类别的英文名</exp_kind>\n",
		"{{STRATEGY}}", strings.TrimRight(b.String(), "\n"),
		"{{KIND_EXCEPT}}", "（<exp_kind> 除外）"))
}

func pluginSystem(kind string) string {
	return withStyle(fill(basePrompt,
		"{{WEB}}\n", "",
		"{{KIND}}\n\n", "",
		"{{KIND_TAG}}", "",
		"{{STRATEGY}}", strategies()[kind],
		"{{KIND_EXCEPT}}", ""))
}

type Case struct {
	ID     string `yaml:"id" json:"id"`
	Expect string `yaml:"expect" json:"expect"`
	Course int64  `yaml:"course" json:"course"`
	Lesson string `yaml:"lesson" json:"lesson"`
	Quote  string `yaml:"quote" json:"quote"`
	Prefix string `yaml:"prefix" json:"prefix,omitempty"`
	Suffix string `yaml:"suffix" json:"suffix,omitempty"`
}

type Result struct {
	Case    string `json:"case"`
	Variant string `json:"variant"`
	Attempt int    `json:"attempt"`
	// Kind is what the variant decided ("" for the baseline); Reason the
	// classifier's.
	Kind     string             `json:"kind,omitempty"`
	Reason   string             `json:"reason,omitempty"`
	Analysis assistant.Analysis `json:"analysis"`
	Raw      string             `json:"raw"`
	Error    string             `json:"error,omitempty"`
	Problems []string           `json:"problems,omitempty"`
	// Ms is the whole run, FirstMs until the first character, ClassifyMs
	// the classifier call (plugin only).
	Ms, FirstMs, ClassifyMs int64
	Steps                   int `json:"steps"`
	InTok, OutTok           int64
	Chars                   int      `json:"chars"`
	System                  string   `json:"system"`
	Searches                int      `json:"searches"`
	Tools                   []string `json:"tools"`
	Sources                 []string `json:"sources"`
}

func main() {
	casesFile := flag.String("cases", "cases.yaml", "")
	out := flag.String("out", "", "output folder")
	runs := flag.Int("runs", 1, "")
	parallel := flag.Int("parallel", 6, "")
	only := flag.String("only", "", "")
	variantsFlag := flag.String("variants", "baseline,inline,plugin", "")
	printPrompts := flag.Bool("print-prompts", false, "")
	rerender := flag.String("rerender", "", "a results.json to write blind.html from again")
	flag.Parse()
	if *rerender != "" {
		raw, err := os.ReadFile(*rerender)
		if err != nil {
			panic(err)
		}
		var d struct {
			Model   string
			Cases   []Case
			Results []Result
		}
		if err := json.Unmarshal(raw, &d); err != nil {
			panic(err)
		}
		for i, r := range d.Results {
			if r.Variant == "inline" || r.Variant == "inline3" {
				d.Results[i].Kind = "(missing)"
				if m := kindTag.FindStringSubmatch(r.Raw); m != nil {
					d.Results[i].Kind = kindOf(m[1])
				}
			}
		}
		fixed, _ := json.MarshalIndent(map[string]any{"model": d.Model, "cases": d.Cases, "results": d.Results}, "", "  ")
		dir := filepath.Dir(*rerender)
		_ = os.WriteFile(*rerender, fixed, 0o644)
		_ = os.WriteFile(filepath.Join(dir, "blind.html"), blind(d.Cases, d.Results, d.Model, filepath.Base(dir)), 0o644)
		return
	}
	if *printPrompts {
		fmt.Println("===== inline =====\n" + inlineSystem())
		for _, k := range kinds {
			fmt.Println("===== plugin:" + k + " =====\n" + pluginSystem(k))
		}
		fmt.Println("===== classify =====\n" + fill(classifyPrompt, "{{KIND}}", strings.TrimSpace(kindsText)))
		return
	}
	if err := run(*casesFile, *out, *runs, *parallel, *only, strings.Split(*variantsFlag, ",")); err != nil {
		fmt.Fprintln(os.Stderr, "intent-demo:", err)
		os.Exit(1)
	}
}

type prepared struct {
	c      Case
	viewer auth.User
	p      course.Passage
	msgs   []assistant.Message
}

func run(casesFile, out string, runs, parallel int, only string, variants []string) error {
	raw, err := os.ReadFile(casesFile)
	if err != nil {
		return err
	}
	var cases []Case
	if err := yaml.Unmarshal(raw, &cases); err != nil {
		return err
	}
	if only != "" {
		want := strings.Split(only, ",")
		cases = slices.DeleteFunc(cases, func(c Case) bool { return !slices.Contains(want, c.ID) })
	}
	ctx := context.Background()
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	box, err := secret.NewBox(cfg.MasterKey)
	if err != nil {
		return err
	}
	courses := course.NewService(pool, cfg.OpenStore())
	turn, err := assistant.NewModels(pool, box, adapters.For, search.For).ForTurn(ctx, assistant.TurnAnalysis)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "model %s, %d cases × %d variants × %d runs\n", turn.DisplayName, len(cases), len(variants), runs)

	var preps []prepared
	for _, c := range cases {
		pr, err := prepare(ctx, courses, turn, c)
		if err != nil {
			return fmt.Errorf("case %s: %w", c.ID, err)
		}
		preps = append(preps, pr)
	}

	type job struct {
		pr      prepared
		variant string
		attempt int
	}
	var jobs []job
	for _, pr := range preps {
		for a := 1; a <= runs; a++ {
			for _, v := range variants {
				jobs = append(jobs, job{pr, v, a})
			}
		}
	}
	results := make([]Result, len(jobs))
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = runOne(ctx, courses, turn, j.pr, j.variant, j.attempt)
			r := results[i]
			fmt.Fprintf(os.Stderr, "%-14s %-8s #%d kind=%-10s %5.1fs %s\n", r.Case, r.Variant, r.Attempt, r.Kind, float64(r.Ms)/1000, r.Error)
		})
	}
	wg.Wait()

	if out == "" {
		out = filepath.Join(".", "out")
	}
	dir := filepath.Join(out, time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	js, _ := json.MarshalIndent(map[string]any{"model": turn.DisplayName, "cases": cases, "results": results}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "results.json"), js, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "blind.html"), blind(cases, results, turn.DisplayName, filepath.Base(dir)), 0o644); err != nil {
		return err
	}
	fmt.Println(dir)
	return nil
}

func prepare(ctx context.Context, courses *course.Service, turn assistant.Turn, c Case) (prepared, error) {
	viewer, err := courses.Uploader(ctx, c.Course)
	if err != nil {
		return prepared{}, err
	}
	detail, err := courses.Get(ctx, viewer, c.Course)
	if err != nil {
		return prepared{}, err
	}
	lessonID, ok := detail.LessonID(c.Lesson)
	if !ok {
		return prepared{}, fmt.Errorf("no lesson %s", c.Lesson)
	}
	p, err := courses.Passage(ctx, viewer, c.Course, lessonID, anchor.Quote{Exact: c.Quote, Prefix: c.Prefix, Suffix: c.Suffix})
	if err != nil {
		return prepared{}, err
	}
	msgs, _, err := lessonctx.AnalysisMessages(p, c.Quote, assistant.LengthRelated, assistant.LimitsOf(turn))
	if err != nil {
		return prepared{}, err
	}
	return prepared{c: c, viewer: viewer, p: p, msgs: msgs}, nil
}

var kindTag = regexp.MustCompile(`<exp_kind>\s*([^<]+?)\s*</exp_kind>`)

// kindOf reads a kind written by its English or Chinese name.
func kindOf(s string) string {
	for k, n := range kindNames {
		if strings.Contains(s, k) || strings.Contains(s, n) {
			return k
		}
	}
	return "(unreadable: " + s + ")"
}

func runOne(ctx context.Context, courses *course.Service, turn assistant.Turn, pr prepared, variant string, attempt int) Result {
	res := Result{Case: pr.c.ID, Variant: variant, Attempt: attempt}
	start := time.Now()
	msgs := slices.Clone(pr.msgs)
	switch variant {
	case "inline":
		msgs[0].Content = inlineSystem()
	case "inline3":
		msgs[0].Content = inlineSystemV3(turn.Web != nil || turn.ProviderWeb)
	case "inline4":
		msgs[0].Content = inlineSystemV4(turn.Web != nil || turn.ProviderWeb)
	case "plugin":
		t0 := time.Now()
		kind, reason, u, err := classify(ctx, turn, pr)
		res.ClassifyMs = time.Since(t0).Milliseconds()
		if err != nil {
			res.Error = "classify: " + err.Error()
			kind = "unknown"
		}
		res.Kind, res.Reason = kind, reason
		addUsage(&res, u)
		msgs[0].Content = pluginSystem(kind)
	}
	res.System = msgs[0].Content
	rec := &recorder{Adapter: turn.Adapter}
	t := turn
	t.Adapter = rec
	var first time.Time
	sink := assistant.Sink{
		Delta: func(d assistant.Delta) error {
			if first.IsZero() && d.Text != "" {
				first = time.Now()
			}
			return nil
		},
		Activity: func(assistant.Activity) error { return nil },
	}
	run := assistant.Run{Turn: t, Tools: assistant.CourseTools(lessonctx.NewLibrary(courses, pr.viewer, pr.p.Course)), Web: t.Web}
	a, meta, err := assistant.Analyze(ctx, run, msgs, sink)
	res.Ms = time.Since(start).Milliseconds()
	res.FirstMs = -1
	if !first.IsZero() {
		res.FirstMs = first.Sub(start).Milliseconds()
	}
	res.Raw = rec.last()
	if err != nil && res.Error == "" {
		res.Error = err.Error()
	}
	if a == (assistant.Analysis{}) {
		a, _ = assistant.CheckAnalysis(res.Raw)
	}
	_, res.Problems = assistant.CheckAnalysis(res.Raw)
	res.Analysis = a
	res.Chars = utf8.RuneCountInString(a.Explanation)
	res.Steps = meta.Steps
	addUsage(&res, meta.Usage)
	res.Searches, res.Tools = meta.Searches, rec.toolNames()
	for _, src := range meta.Sources {
		res.Sources = append(res.Sources, src.Title+" "+src.URL)
	}
	if strings.HasPrefix(variant, "inline") {
		res.Kind = "(missing)"
		if m := kindTag.FindStringSubmatch(res.Raw); m != nil {
			res.Kind = kindOf(m[1])
		}
	}
	return res
}

func addUsage(r *Result, u assistant.Usage) {
	if u.Input != nil {
		r.InTok += *u.Input
	}
	if u.CacheRead != nil {
		r.InTok += *u.CacheRead
	}
	if u.Output != nil {
		r.OutTok += *u.Output
	}
}

// classify is the plugin's first call: the kind of the selection, from the
// course, where it sits and the text around it.
func classify(ctx context.Context, turn assistant.Turn, pr prepared) (kind, reason string, u assistant.Usage, err error) {
	md := pr.p.Lesson.Markdown
	from, to := back(md, pr.p.Start, 600), forward(md, pr.p.End, 600)
	around := md[from:pr.p.Start] + assistant.SelectedOpen + md[pr.p.Start:pr.p.End] + assistant.SelectedClose + md[pr.p.End:to]
	path := append([]string{pr.p.Chapter, pr.p.Lesson.Title}, pr.p.Headings...)
	user := fmt.Sprintf("## 课程\n%s\n\n## 选中的原文\n位置：%s\n「%s」\n\n## 选中处前后的正文（选中处用 %s 标出）\n%s",
		pr.p.Course.Title, strings.Join(path, " › "), pr.c.Quote, assistant.SelectedOpen, around)
	req := assistant.Request{Model: turn.Model, MaxTokens: 300, Messages: []assistant.Message{
		{Role: assistant.RoleSystem, Content: fill(classifyPrompt, "{{KIND}}", strings.TrimSpace(kindsText))},
		{Role: assistant.RoleUser, Content: user},
	}}
	var text strings.Builder
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := turn.Adapter.Stream(cctx, req, func(e assistant.Event) error {
		if e.Kind == assistant.EventText {
			text.WriteString(e.Text)
		}
		return nil
	})
	if err != nil {
		return "", "", res.Usage, err
	}
	s := strings.TrimSpace(text.String())
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "```json"), "```"), "```")
	var v struct{ Kind, Reason string }
	if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &v); err != nil || !slices.Contains(kinds, v.Kind) {
		return "unknown", "无法解析: " + s, res.Usage, nil
	}
	return v.Kind, v.Reason, res.Usage, nil
}

func back(s string, i, n int) int {
	j := max(i-n, 0)
	for j < i && !utf8.RuneStart(s[j]) {
		j++
	}
	return j
}

func forward(s string, i, n int) int {
	j := min(i+n, len(s))
	for j > i && j < len(s) && !utf8.RuneStart(s[j]) {
		j--
	}
	return j
}

type recorder struct {
	assistant.Adapter
	mu    sync.Mutex
	texts []string
	tools []string
}

func (r *recorder) toolNames() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.tools)
}

func (r *recorder) Stream(ctx context.Context, req assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
	var b strings.Builder
	res, err := r.Adapter.Stream(ctx, req, func(e assistant.Event) error {
		if e.Kind == assistant.EventText {
			b.WriteString(e.Text)
		}
		if e.Kind == assistant.EventToolCall {
			r.mu.Lock()
			r.tools = append(r.tools, e.ToolCall.Name)
			r.mu.Unlock()
		}
		return emit(e)
	})
	r.mu.Lock()
	r.texts = append(r.texts, b.String())
	r.mu.Unlock()
	return res, err
}

func (r *recorder) last() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.texts) == 0 {
		return ""
	}
	return r.texts[len(r.texts)-1]
}

// ---- blind page ----

var md = goldmark.New(goldmark.WithExtensions(extension.GFM))

func render(s string) template.HTML {
	var b bytes.Buffer
	if err := md.Convert([]byte(s), &b); err != nil {
		return template.HTML("<pre>" + template.HTMLEscapeString(s) + "</pre>")
	}
	return template.HTML(b.String())
}

var variantNames = map[string]string{"baseline": "基线（analysis-4 原样）", "inline": "灌入提示词 v2", "inline3": "灌入提示词 v3（强制搜索）", "inline4": "灌入提示词 v4（按类别搜索）", "plugin": "插件（先分类再注入）"}

type group struct {
	Case    Case
	Attempt int
	Sides   []Result
}

func blind(cases []Case, results []Result, model, runID string) []byte {
	rnd := rand.New(rand.NewSource(time.Now().UnixNano()))
	var groups []group
	for _, c := range cases {
		for a := 1; ; a++ {
			var sides []Result
			for _, r := range results {
				if r.Case == c.ID && r.Attempt == a {
					sides = append(sides, r)
				}
			}
			if len(sides) == 0 {
				break
			}
			rnd.Shuffle(len(sides), func(i, j int) { sides[i], sides[j] = sides[j], sides[i] })
			groups = append(groups, group{c, a, sides})
		}
	}
	// classification accuracy against the expected kind, per variant
	type acc struct {
		Variant      string
		Right, Total int
		AvgMs        float64
		AvgChars     int
	}
	var accs []acc
	for _, v := range []string{"baseline", "inline", "inline3", "plugin"} {
		a := acc{Variant: variantNames[v]}
		var ms, chars, n int64
		for _, r := range results {
			if r.Variant != v {
				continue
			}
			n++
			ms += r.Ms
			chars += int64(r.Chars)
			if v != "baseline" {
				a.Total++
				for _, c := range cases {
					if c.ID == r.Case && c.Expect == r.Kind {
						a.Right++
					}
				}
			}
		}
		if n == 0 {
			continue
		}
		a.AvgMs, a.AvgChars = float64(ms)/float64(n)/1000, int(chars/n)
		accs = append(accs, a)
	}
	var buf bytes.Buffer
	err := page.Execute(&buf, map[string]any{"Groups": groups, "Model": model, "Accs": accs, "Now": time.Now().Format("2006-01-02 15:04"), "Run": runID, "Mermaid": mermaidJS()})
	if err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// mermaidJS is the front end's mermaid, found by walking up from here to a
// folder whose web/node_modules has it ("" when none does).
func mermaidJS() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		p := filepath.Join(dir, "web", "node_modules", "mermaid", "dist", "mermaid.min.js")
		if _, err := os.Stat(p); err == nil {
			return "file://" + p
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
}

var page = template.Must(template.New("p").Funcs(template.FuncMap{
	"letter": func(i int) string { return string(rune('A' + i)) },
	"md":     render,
	"vname":  func(v string) string { return variantNames[v] },
	"kname": func(k string) string {
		if n, ok := kindNames[k]; ok {
			return k + "·" + n
		}
		return k
	},
	"secs": func(ms int64) string { return fmt.Sprintf("%.1fs", float64(ms)/1000) },
}).Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>分析意图识别 · 盲测</title>
<style>
:root { --bg:#f6f2ec; --surface:#fffdf9; --text:#2a2622; --muted:#7a7068; --line:#e2d9cd; --brand:#b23a2c; }
@media (prefers-color-scheme: dark) { :root { --bg:#1d1b19; --surface:#262320; --text:#ece6dd; --muted:#a39a90; --line:#3a3530; --brand:#e0735f; } }
body { margin:0; background:var(--bg); color:var(--text); font:15px/1.7 system-ui,"PingFang SC","Noto Sans CJK SC",sans-serif; }
header { position:sticky; top:0; z-index:1; display:flex; gap:16px; align-items:center; padding:12px 24px; background:var(--surface); border-bottom:1px solid var(--line); }
header h1 { margin:0; font-size:17px; } header p { margin:0; color:var(--muted); font-size:13px; flex:1; }
button { font:inherit; padding:6px 14px; border:1px solid var(--brand); background:var(--brand); color:#fff; border-radius:4px; cursor:pointer; }
main { max-width:1500px; margin:0 auto; padding:16px 24px 48px; }
section { margin:28px 0; } section h2 { font-size:15px; margin:0 0 4px; }
.quote { color:var(--muted); font-size:13px; margin:0 0 10px; }
.sides { display:grid; grid-template-columns:repeat(auto-fit,minmax(340px,1fr)); gap:16px; }
article { background:var(--surface); border:1px solid var(--line); border-radius:6px; padding:14px 16px; min-width:0; }
article h3 { margin:0 0 4px; font-size:14px; color:var(--muted); } article h4 { margin:4px 0; font-size:17px; }
.concept { font-weight:500; } .body { overflow-wrap:anywhere; } .body > :first-child { margin-top:0; }
.body p, .body ul, .body ol { margin:6px 0; } .body ul, .body ol { padding-left:20px; }
.body code { font:13px/1.5 ui-monospace,Menlo,monospace; background:var(--bg); padding:1px 4px; border-radius:3px; }
.body pre { background:var(--bg); border:1px solid var(--line); border-radius:4px; padding:8px 10px; overflow-x:auto; } .body pre code { background:none; padding:0; }
.body table { border-collapse:collapse; font-size:13px; } .body th, .body td { border:1px solid var(--line); padding:4px 8px; }
.error { color:var(--brand); }
.hidden { display:none; } body.revealed .hidden { display:block; } body.revealed span.hidden { display:inline; }
.version { color:var(--brand); }
.detail { color:var(--muted); font-size:12px; border-top:1px dashed var(--line); margin-top:10px; padding-top:8px; }
button.ghost { background:none; color:var(--brand); }
textarea.note { width:100%; box-sizing:border-box; margin-top:10px; font:13px/1.5 system-ui,"PingFang SC",sans-serif; padding:6px 8px; border:1px solid var(--line); border-radius:4px; background:var(--surface); color:var(--text); resize:vertical; }
#notes li { margin:4px 0; white-space:pre-wrap; }
.score { margin-top:10px; font-size:13px; color:var(--muted); } .score select { font:inherit; }
table.sum { border-collapse:collapse; margin:8px 0 0; font-size:14px; } table.sum td, table.sum th { border:1px solid var(--line); padding:4px 10px; text-align:left; }
</style></head><body>
<header><h1>分析意图识别 · 盲测</h1>
<p>{{.Now}} · 模型 {{.Model}} · 每组版本顺序已打乱。评分和注释自动保存在本机浏览器，读完再揭示，最后点导出。</p>
<button type="button" id="export" class="ghost">导出</button>
<button type="button" id="reveal">揭示版本</button></header>
<main>
<div class="hidden">
<h2>汇总</h2>
<table class="sum"><tr><th>方式</th><th>分类命中（对照我预想的类别）</th><th>平均耗时</th><th>平均正文字数</th></tr>
{{range .Accs}}<tr><td>{{.Variant}}</td><td>{{if .Total}}{{.Right}} / {{.Total}}{{else}}—{{end}}</td><td>{{printf "%.1f" .AvgMs}}s</td><td>{{.AvgChars}}</td></tr>{{end}}
</table>
<div id="tally"></div>
<h2>注释</h2><ul id="notes"></ul>
</div>
{{range $g := .Groups}}
<section data-key="{{$g.Case.ID}}#{{$g.Attempt}}" data-case="{{$g.Case.ID}}" data-attempt="{{$g.Attempt}}">
<h2>{{$g.Case.ID}} <span class="hidden">· 预想类别 {{kname $g.Case.Expect}}</span></h2>
<p class="quote">选区：「{{$g.Case.Quote}}」 · 课程 {{$g.Case.Course}} / {{$g.Case.Lesson}} · 第 {{$g.Attempt}} 次</p>
<div class="sides">
{{range $i, $s := $g.Sides}}
<article data-variant="{{$s.Variant}}">
<h3>版本 {{letter $i}} <span class="hidden version">{{vname $s.Variant}}</span></h3>
{{if $s.Error}}<p class="error">运行出错：{{$s.Error}}</p>{{end}}
<h4>{{$s.Analysis.Title}}</h4>
<p class="concept">{{$s.Analysis.Concept}}</p>
<div class="body">{{md $s.Analysis.Explanation}}</div>
<div class="score">评分 <select><option value="">—</option><option>1</option><option>2</option><option>3</option><option>4</option><option>5</option></select></div>
<div class="detail hidden">
{{if $s.Kind}}判断类别：<b>{{kname $s.Kind}}</b>{{if $s.Reason}}（{{$s.Reason}}）{{end}}<br>{{end}}
耗时 {{secs $s.Ms}} · 首字 {{secs $s.FirstMs}}{{if $s.ClassifyMs}} · 其中分类 {{secs $s.ClassifyMs}}{{end}} · 工具步数 {{$s.Steps}} · 搜索 {{$s.Searches}} 次{{if $s.Tools}}（{{range $j, $t := $s.Tools}}{{if $j}}、{{end}}{{$t}}{{end}}）{{end}} · 正文 {{$s.Chars}} 字 · token 入 {{$s.InTok}} / 出 {{$s.OutTok}}
{{range $s.Sources}}<div>来源：{{.}}</div>{{end}}
{{range $s.Problems}}<div class="error">格式问题：{{.}}</div>{{end}}
</div>
</article>
{{end}}
</div>
<textarea class="note" rows="3" placeholder="这一组的注释（各版本写在一起，例如：A 过度防御；B 更好）"></textarea>
</section>
{{end}}
</main>
{{if .Mermaid}}<script src="{{.Mermaid}}"></script>{{end}}
<script>
if (window.mermaid) {
  mermaid.initialize({ startOnLoad:false, theme: matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'default' });
  document.querySelectorAll('code.language-mermaid').forEach((code, i) => {
    mermaid.render('dg' + i, code.textContent).then(({ svg }) => { const d = document.createElement('div'); d.innerHTML = svg; code.parentElement.replaceWith(d); }).catch(() => document.getElementById('ddg' + i)?.remove());
  });
}
const names = { baseline: '基线', inline: '灌入 v2', inline3: '灌入 v3', plugin: '插件' };
function tally() {
  const sum = {}, n = {};
  document.querySelectorAll('article').forEach(a => {
    const v = a.querySelector('select').value; if (!v) return;
    const k = a.dataset.variant; sum[k] = (sum[k] || 0) + Number(v); n[k] = (n[k] || 0) + 1;
  });
  document.getElementById('tally').textContent = '你的评分：' + Object.keys(names).filter(k => n[k]).map(k => names[k] + ' 平均 ' + (sum[k] / n[k]).toFixed(2) + '（' + n[k] + ' 份）').join('；');
}
const KEY = 'keine-intent-blind-{{.Run}}';
const secs = [...document.querySelectorAll('section')];
function save() {
  const st = {};
  secs.forEach(s => { st[s.dataset.key] = { note: s.querySelector('textarea').value, scores: [...s.querySelectorAll('article select')].map(x => x.value) }; });
  localStorage.setItem(KEY, JSON.stringify(st));
}
(function load() {
  const st = JSON.parse(localStorage.getItem(KEY) || '{}');
  secs.forEach(s => { const v = st[s.dataset.key]; if (!v) return; s.querySelector('textarea').value = v.note || ''; s.querySelectorAll('article select').forEach((x, i) => { x.value = (v.scores || [])[i] || ''; }); });
})();
document.addEventListener('change', save);
document.addEventListener('input', e => { if (e.target.matches('textarea')) save(); });
function notes() {
  const ul = document.getElementById('notes'); ul.innerHTML = '';
  secs.forEach(s => { const t = s.querySelector('textarea').value.trim(); if (!t) return;
    const map = [...s.querySelectorAll('article')].map((a, i) => String.fromCharCode(65 + i) + '=' + (names[a.dataset.variant] || a.dataset.variant)).join(' ');
    const li = document.createElement('li'); li.textContent = s.dataset.key + '（' + map + '）：' + t; ul.appendChild(li); });
}
document.getElementById('export').addEventListener('click', () => {
  const rows = secs.map(s => ({ case: s.dataset.case, attempt: Number(s.dataset.attempt), note: s.querySelector('textarea').value,
    sides: [...s.querySelectorAll('article')].map((a, i) => ({ side: String.fromCharCode(65 + i), variant: a.dataset.variant, score: a.querySelector('select').value })) }));
  const l = document.createElement('a'); l.href = URL.createObjectURL(new Blob([JSON.stringify(rows, null, 2)], { type: 'application/json' }));
  l.download = 'intent-blind-v2-scores.json'; l.click();
});
document.getElementById('reveal').addEventListener('click', e => {
  const on = document.body.classList.toggle('revealed');
  e.currentTarget.textContent = on ? '隐藏版本' : '揭示版本';
  if (on) { tally(); notes(); }
});
</script></body></html>`))
