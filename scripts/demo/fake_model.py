"""A stand-in OpenAI-compatible model endpoint for the demo (scripts/demo/run.sh).

POST <url>/chat/completions streams a reply as Server-Sent Events: a short one
to the connection test (a request declaring only connection_check), so it
passes. An analysis first looks up the course (search_course and read_lesson
at once, so the popover shows its progress), then, with the results back,
streams some reasoning and a tagged analysis a few characters at a time; a
follow-up turn of the exploration dialogue gets a Markdown answer instead. The key "bad" gets a 401, to show
the failed-test state.

    python3 scripts/demo/fake_model.py 18999
"""
import gzip, html, http.server, json, os, pathlib, re, sys, time, urllib.parse

REPLY = ["这是", "演示用的", "模型回复。"]

ANALYSIS = """<exp_title>Agent（智能体）</exp_title>
<exp_concept>这一讲里把目标拆成步骤、逐步调用模型和工具完成的程序，和「一个提示词做完所有事」相对。</exp_concept>
<exp_explanation>
Agent 在这一讲里是一种把控制流写在代码里的做法：程序围绕一个目标，先拆出步骤，每一步只调用一次模型或工具，再根据结果决定继续、重试还是换一条路。

**基本做法：**

- planner 先给出完整的步骤列表，每一步写明要用的工具。
- executor 按顺序执行，不再做选择，整个过程可以完整重放。

**和单个提示词的区别：**

- 单个提示词指望模型一次想清楚，出错时很难定位是哪一步。
- Agent 每一步都有输入和输出，更容易调试和评估。

```mermaid
flowchart TD
  A["目标"] --> B["规划步骤"]
  B --> C["执行一步"]
  C --> D{"成功？"}
  D -- "是" --> E["下一步"]
  D -- "否" --> F["重试或回退"]
```
</exp_explanation>"""


# a follow-up turn of the exploration dialogue answers in plain Markdown
FOLLOWUP = """在文中的最小实现里，planner 的输出本身就带着工具名：每一步是 `{tool, args}`，executor 只负责按名字找到工具并执行，**不再做选择**。

这样选择权集中在规划阶段，执行阶段没有分支，整个过程可以完整重放。代价是 planner 必须在开始前就知道全部工具；下一讲的「动态规划」会让 executor 在失败后把结果交回 planner 重新规划。"""


# a paper's analysis writes its formulas in TeX, as the prompt asks
PAPER_ANALYSIS = r"""<exp_title>大 $N$ 极限（$N \to \infty$）</exp_title>
<exp_concept>规范群 $SU(N)$ 的秩趋于无穷、而 't Hooft 耦合 $\lambda = g_{YM}^2 N$ 保持不变的极限。</exp_concept>
<exp_explanation>
在这个极限下，只有平面图贡献主导项，非平面图按 $1/N^2$ 压低：

$$
Z = \sum_{g=0}^{\infty} N^{2-2g} f_g(\lambda)
$$

其中 $g$ 是图的亏格，$a_i * b_i$ 这样的乘积里的星号不会被当成强调。弦耦合满足 $g_s \sim \lambda / N$，所以 $N \to \infty$ 对应自由弦。
</exp_explanation>"""

# a follow-up on a paper (#253) names the paper's tasks, so its answer is
# linked to the sections that report them
PAPER_FOLLOWUP = """ReAct 把推理和动作交替写进同一条轨迹：模型先想下一步，再调用工具，读到观察结果后接着想。

在 HotpotQA 和 FEVER 上，它靠 Wikipedia API 查证据，幻觉比只用 CoT 少；在 ALFWorld 和 WebShop 这样的交互式决策任务上，它比只做动作的 Act 基线成功率高得多。"""

# an exploration report (#160) answers in four tagged parts, with no tools
REPORT = """<rep_title>Agent 的规划与执行</rep_title>
<rep_summary>Agent 以大模型为核心，围绕一个目标自己决定下一步。它把目标拆成步骤，由 planner 规划、executor 执行。选择权集中在规划阶段，执行过程可以完整重放。</rep_summary>
<rep_body>
## 原理

Agent 是和「把所有逻辑塞进一个提示词」相对的做法：控制流写在代码里，每一步只做一件事，更容易调试和评估。

## 机制

planner 的输出本身带着工具名，每一步是 `{tool, args}`；executor 只按名字找到工具并执行，不再做选择。

```mermaid
flowchart TD
  A["目标"] --> B["planner 规划"]
  B --> C["executor 执行一步"]
  C --> D{"成功？"}
  D -- "是" --> E["下一步"]
  D -- "否" --> B
```

## 取舍

planner 必须在开始前就知道全部工具；失败后把结果交回 planner 重新规划，可以弥补这一点。
</rep_body>
<rep_points>
- Agent 把目标拆成步骤，逐步执行
- 规划和执行分开，选择权集中在规划阶段
- 执行阶段没有分支，过程可以完整重放
</rep_points>"""


def chunk(delta, finish=None):
    return "data: " + json.dumps({"choices": [{"index": 0, "delta": delta, "finish_reason": finish}]}, ensure_ascii=False) + "\n\n"


# arXiv stand-in (KEINE_ARXIV_MIRROR): OAI-PMH answers from the recorded
# records in internal/paper/testdata; any other id is not on arXiv.
ROOT = pathlib.Path(__file__).resolve().parents[2]
ARXIV = ROOT / "internal" / "paper" / "testdata"
# the recorded HTML: ReAct from arXiv, Maldacena's paper only from ar5iv
PAGES = {"/arxiv/html/2210.03629v3": "react-v3.html.gz", "/arxiv/ar5iv/html/hep-th/9711200": "ar5iv-hep-th-9711200.html.gz"}


class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        u = urllib.parse.urlparse(self.path)
        if u.path == "/arxiv/oai":
            ident = urllib.parse.parse_qs(u.query).get("identifier", [""])[0].removeprefix("oai:arXiv.org:")
            f = ARXIV / ("raw-" + ident.replace("/", "-") + ".xml")
            self.reply("text/xml", (f if f.is_file() else ARXIV / "raw-missing.xml").read_bytes())
        elif u.path.startswith("/ecdict/"):
            f = ROOT / "internal" / "dict" / "testdata" / u.path.removeprefix("/ecdict/")
            if f.is_file():
                self.reply("text/plain; charset=utf-8", f.read_bytes())
            else:
                self.send_error(404)
        elif u.path == "/wordnet/english-wordnet-2025-json.zip":
            f = ROOT / "internal" / "dict" / "testdata" / "wordnet-oewn.zip"
            self.reply("application/zip", f.read_bytes()) if f.is_file() else self.send_error(404)
        elif u.path == "/wordnet/omw-cmn-2.0.tar.xz":
            f = ROOT / "internal" / "dict" / "testdata" / "omw-cmn-sample.tar.xz"
            self.reply("application/x-xz", f.read_bytes()) if f.is_file() else self.send_error(404)
        elif u.path in PAGES:
            self.reply("text/html; charset=utf-8", gzip.decompress((ARXIV / "html" / PAGES[u.path]).read_bytes()))
        elif u.path.startswith("/arxiv/html/") and u.path.count("/") > 3:
            # an image of a page: a placeholder, named after the file
            name = html.escape(u.path.rsplit("/", 1)[-1])
            self.reply("image/svg+xml", (f'<svg xmlns="http://www.w3.org/2000/svg" width="548" height="300"><rect width="548" height="300" fill="#e8e6df"/>'
                                         f'<text x="274" y="155" font-size="20" text-anchor="middle" fill="#666">{name}</text></svg>').encode())
        else:
            self.send_error(404)

    def reply(self, ctype, body):
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        if self.path.endswith("/embeddings"):
            self.embeddings(req)
            return
        if not self.path.endswith("/chat/completions"):
            self.send_error(404)
            return
        if self.headers.get("Authorization", "").endswith(" bad"):
            self.send_response(401)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(b'{"error":{"message":"invalid key"}}')
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        tools = [t["function"]["name"] for t in req.get("tools") or []]
        if "建立概念索引" in (req["messages"][0].get("content") or ""):
            self.concepts(req)
            return
        if "摘要树" in (req["messages"][0].get("content") or ""):
            self.summary(req)
            return
        if "论文词典" in (req["messages"][0].get("content") or ""):
            self.explain(req)
            return
        # a selection's translation (#258); a paper's analysis also speaks of 选中了一段文字
        if "请把它译成简体中文" in (req["messages"][0].get("content") or ""):
            self.plain(req, "（演示译文）我们表明，大 N 极限下这些共形场论包含超引力的一个扇区。")
            return
        # a paper's difficulty assessment (#289)
        if "难度评估员" in (req["messages"][0].get("content") or ""):
            self.assess(req)
            return
        # a paper's translated title (#288); its prompt is also a 论文翻译's
        if "原标题的下方" in (req["messages"][0].get("content") or ""):
            self.title(req)
            return
        if "论文翻译" in (req["messages"][0].get("content") or ""):
            self.translate(req)
            return
        if "<rep_title>" in (req["messages"][0].get("content") or ""):
            time.sleep(0.4)
            for i in range(0, len(REPORT), 4):
                self.wfile.write(chunk({"content": REPORT[i:i + 4]}).encode())
                self.wfile.flush()
                time.sleep(0.03)
            self.wfile.write((chunk({}, "stop") + "data: [DONE]\n\n").encode())
            return
        if tools == ["link_course"]:
            self.link(req)
            return
        if tools != ["connection_check"] and not any(m.get("role") == "tool" for m in req.get("messages", [])):
            self.look_up(req)
            return
        if tools != ["connection_check"]:
            time.sleep(0.4)
            # reasoning first, as a thinking model streams it: the popover shows 正在思考
            for part in ["读者选中了 Agent，", "先给标准含义，", "再结合这一讲。"]:
                self.wfile.write(chunk({"reasoning_content": part}).encode())
                self.wfile.flush()
                time.sleep(0.5)
            # only the analysis's system prompt asks for the tagged format
            followup = "<exp_title>" not in (req["messages"][0].get("content") or "")
            paper = "read_section" in tools
            text = (PAPER_FOLLOWUP if paper else FOLLOWUP) if followup else (PAPER_ANALYSIS if paper else ANALYSIS)
            for i in range(0, len(text), 4):
                self.wfile.write(chunk({"content": text[i:i + 4]}).encode())
                self.wfile.flush()
                time.sleep(0.02)
            self.wfile.write((chunk({}, "stop") + "data: [DONE]\n\n").encode())
            return
        body = "".join(chunk({"content": t}) for t in REPLY) + chunk({}, "stop")
        usage = {"prompt_tokens": 120, "completion_tokens": 8, "prompt_tokens_details": {"cached_tokens": 64}}
        body += "data: " + json.dumps({"choices": [], "usage": usage}) + "\n\ndata: [DONE]\n\n"
        self.wfile.write(body.encode())

    failed_once = set()

    def concepts(self, req):
        """A concept index extraction: one concept for each section of the lesson, named by its heading.
        The first extraction of 短期记忆 answers no JSON, so the demo shows a partial index and its retry."""
        lesson = req["messages"][-1]["content"]
        if "短期记忆" in lesson.split("## 小节目录", 1)[0] and "l07" not in Handler.failed_once:
            Handler.failed_once.add("l07")
            body = chunk({"content": "这一讲没有概念可言。"}) + chunk({}, "stop") + "data: [DONE]\n\n"
            self.wfile.write(body.encode())
            return
        toc = lesson.split("## 小节目录", 1)[-1].split("## 全文", 1)[0]
        found = []
        for line in toc.splitlines():
            if line.startswith("- "):
                h = line[2:].strip()
                if h == "小结":
                    continue
                # a lesson's own heading "07｜短期记忆与上下文窗口" names the concept 短期记忆与上下文窗口
                name, _, alias = h.split("｜")[-1].partition("：")
                found.append({"name": name, "aliases": [alias] if alias else [], "section": h,
                              "role": "define" if "｜" in h else "use", "summary": f"这一讲里「{h}」一节讲的内容。"})
        title = lesson.split("## 这一讲", 1)[-1].split("## 小节目录", 1)[0].strip()
        reply = {"summary": f"{title}：这一讲的要点。", "concepts": found}
        body = chunk({"content": json.dumps(reply, ensure_ascii=False)}) + chunk({}, "stop")
        usage = {"prompt_tokens": 900, "completion_tokens": 120}
        body += "data: " + json.dumps({"choices": [], "usage": usage}) + "\n\ndata: [DONE]\n\n"
        self.wfile.write(body.encode())

    def plain(self, req, text):
        """One plain reply, a little slowly."""
        time.sleep(0.5)
        body = chunk({"content": text}) + chunk({}, "stop")
        body += "data: " + json.dumps({"choices": [], "usage": {"prompt_tokens": 300, "completion_tokens": 60}}) + "\n\ndata: [DONE]\n\n"
        self.wfile.write(body.encode())

    def explain(self, req):
        """A word or phrase explained (#277): a proper noun when it is capitalised, else a dictionary entry."""
        sel = req["messages"][1]["content"].split("## 选中的文字\n", 1)[1].split("\n", 1)[0].strip()
        if sel[:1].isupper():
            out = {"kind": "entity", "entity": {"name": "通常不译", "category": "模型", "intro": "演示用的一句话简介：一个大语言模型。"}}
        else:
            out = {"kind": "word", "phonetics": [{"region": "uk", "symbol": "dɪˈmɑːnstreɪt"}], "senses": [{"pos": "v.", "means": ["证明", "演示", "表明"]}, {"pos": "n.", "means": ["（演示用的）示例"]}],
                   "forms": [{"name": "过去式", "words": ["demonstrated"]}], "relations": [{"type": "synonym", "words": ["show", "prove"]}, {"type": "hypernym", "words": ["inform"]}],
                   "contextual": f"演示：「{sel}」在本句中指作者用实验表明某个结论成立。"}
        self.plain(req, json.dumps(out, ensure_ascii=False))

    def assess(self, req):
        """A paper's difficulty assessment: Maldacena's hard, any other middling; from the text one higher in length."""
        asked = req["messages"][-1]["content"]
        hard = "Large N" in asked
        text = "## 正文" in asked
        def s(n, reason):
            return {"score": n, "reason": reason}
        out = {
            "overall": s(5, "需要弦论与共形场论的扎实背景，推导密集") if hard else s(3, "思路直观，但要熟悉大模型提示方法和几类基准任务"),
            "math": s(5, "大量超引力与共形场论的推导") if hard else s(1, "几乎没有公式"),
            "prerequisites": s(5, "要先懂 D 膜、AdS 空间与 N=4 超杨-米尔斯理论") if hard else s(3, "要了解思维链提示和强化学习式的决策任务"),
            "abstraction": s(5, "对偶的核心思想高度反直觉") if hard else s(2, "推理与行动交替，概念直观"),
            "experiments": s(1, "纯理论，没有实验") if hard else s(3, "四个基准、多种提示设置，复现要调用大模型 API"),
            "length": s(4 if text else 3, "正文约两万词，公式密集" if text else "据附注约二十页") if hard else s(3 if text else 2, "正文约九千词，附录有大量提示示例" if text else "篇幅中等"),
        }
        self.plain(req, json.dumps(out, ensure_ascii=False))

    def title(self, req):
        """A paper's title in Chinese: the sample papers' by hand, any other as 〔译名〕 and its title."""
        title = req["messages"][-1]["content"].split("## 标题\n", 1)[-1].split("\n\n## 摘要", 1)[0]
        known = {"ReAct": "ReAct：在语言模型中协同推理与行动", "The Large N Limit": "超共形场论与超引力的大 N 极限"}
        self.plain(req, next((v for k, v in known.items() if title.startswith(k)), "〔译名〕" + title))

    def translate(self, req):
        """A batch of a paper's full translation: each sentence as 〔译〕 and its text, placeholders kept,
        a little slowly so the card shows the progress (DEMO_TRANSLATE_DELAY seconds a batch, to see the
        units on their way)."""
        asked = req["messages"][-1]["content"].split("## 要翻译的句子\n", 1)[-1]
        items = [{"id": s["id"], "text": "〔译〕" + s["text"]} for s in json.loads(asked)]
        time.sleep(float(os.environ.get("DEMO_TRANSLATE_DELAY", "0.3")))
        body = chunk({"content": json.dumps(items, ensure_ascii=False)}) + chunk({}, "stop")
        usage = {"prompt_tokens": 1500, "completion_tokens": 1800}
        body += "data: " + json.dumps({"choices": [], "usage": usage}) + "\n\ndata: [DONE]\n\n"
        self.wfile.write(body.encode())

    def embeddings(self, req):
        """An OpenAI-compatible embeddings API: each text's character pairs hashed into 64 slots."""
        data = []
        for i, text in enumerate(req.get("input") or []):
            v = [0.0] * 64
            for a, b in zip(text, text[1:]):
                v[hash(a + b) % 64] += 1
            data.append({"index": i, "embedding": v})
        body = json.dumps({"data": data, "usage": {"prompt_tokens": 8 * len(data)}}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def summary(self, req):
        """A summary of the concept index's tree: names the parts it covers."""
        asked = req["messages"][-1]["content"]
        parts = [line[4:] for line in asked.splitlines() if line.startswith("### ")]
        what = "这一章" if "一章：" in asked else "这门课程"
        text = f"{what}依次讲了{'、'.join(parts[:4])}{'等' if len(parts) > 4 else ''}，从概念讲到做法，最后落到工程上的取舍。"
        body = chunk({"content": text}) + chunk({}, "stop")
        body += "data: " + json.dumps({"choices": [], "usage": {"prompt_tokens": 400, "completion_tokens": 60}}) + "\n\ndata: [DONE]\n\n"
        self.wfile.write(body.encode())

    def link(self, req):
        """The linking step (ADR 0011): links the first two candidates offered."""
        offered = re.findall(r"^\[(s\d+)\]", req["messages"][-1].get("content") or "", re.M)[:2]
        links = [{"section": s, "note": "这里讲的内容能帮读者把回答里的说法和原处对上。"} for s in offered]
        time.sleep(0.6)
        call = {"index": 0, "id": "call_link", "type": "function", "function": {"name": "link_course", "arguments": json.dumps({"links": links}, ensure_ascii=False)}}
        self.wfile.write((chunk({"tool_calls": [call]}) + chunk({}, "tool_calls") + "data: [DONE]\n\n").encode())
        self.wfile.flush()

    def look_up(self, req):
        """Calls two tools at once: on a course a search and a read of another
        lesson, on a paper a search and a read of a section."""
        tools = [t["function"]["name"] for t in req.get("tools") or []]
        if "read_section" in tools:
            calls = [("search_paper", {"query": "ALFWorld"}), ("read_section", {"section": "S3.SS1"})]
        else:
            context = "".join(m.get("content") or "" for m in req["messages"] if m["role"] == "user")
            here = re.search(r"本讲 \[([^\]]+)\]", context)
            others = [k for k in re.findall(r"^  - .* \[([^\]]+)\]$", context, re.M) if not here or k != here.group(1)]
            calls = [("search_course", {"query": "Agent"})]
            if others:
                calls.append(("read_lesson", {"lesson": others[0]}))
        time.sleep(0.6)
        for i, (name, args) in enumerate(calls):
            call = {"index": i, "id": f"call_{i}", "type": "function", "function": {"name": name, "arguments": json.dumps(args, ensure_ascii=False)}}
            self.wfile.write(chunk({"tool_calls": [call]}).encode())
        self.wfile.write((chunk({}, "tool_calls") + "data: [DONE]\n\n").encode())
        self.wfile.flush()

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
