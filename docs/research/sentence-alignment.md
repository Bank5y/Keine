# 学术英文的切句与句子对齐

调研 ticket：#237（地图 #235）。日期：2026-12-01。

要回答的问题：英文学术正文（arXiv HTML）怎么可靠地切成句子；现成切句库在 arXiv HTML 上表现如何、哪个能在 Go 服务端用；整段翻译和逐句翻译各自怎么得到译文与原句的一一对应，业内怎么做。

## 结论

1. **主要靠「先把行内元素变成原子、再切」，选哪个库是次要的。** arXiv HTML（LaTeXML 生成）里的公式 `<math>`、引用 `<cite class="ltx_cite">`、脚注 `ltx_note` 都是独立元素。切句前把公式和引用换成不透明的占位符、把脚注整个拿掉，再以 `ltx_p` 段落作为硬边界，就能消掉大部分错误。实测中 UAX #29 的错误从 30 处降到 20 处，Punkt 从 73 处降到 31 处，prose 从 56 处降到 14 处（下文表格，「仅公式占位」列对比「原子化」列）。
2. **Go 服务端的推荐做法**：用 `clipperhouse/uax29/v2/sentences`（UAX #29，纯 Go，没有依赖），后面接一层约 20 行的缩写抑制（`e.g.`、`i.e.`、`et al.`、`vs.`、`resp.`、`Fig.`、`Eq.`、`Sec.`、`No.` 等），再补一条枚举规则（句号后面跟 `(b)`、`(3)`）。在 145 段、597 句的测试集上，这样做只有 2 处多切、7 处漏切，和最好的 pySBD（3 处多切、2 处漏切）同一量级。Go 生态里另外两个现成库表现都不如它：`neurosnap/sentences` 是 Punkt，会把「Table 7. Next」这类「数字加句号」的句末判成不断句，漏切 24 处；`jdkato/prose` 在 `et al. (2019)` 处大量多切。
3. **浏览器端 `Intl.Segmenter` 和 Go 的 uax29 结果逐字节相同**，因为两者都是默认的 UAX #29 规则。V8 会丢掉 ICU 的缩写过滤扩展 `-u-ss-standard`：`resolvedOptions().locale` 返回 `"en"`，`Mr.` 后面照样断句。所以浏览器端也得自己做缩写抑制，没法拿它当「免费的 ICU」。**切句应在服务端做一次并持久化**，前端只消费句子 id，不再自己切句。
4. **翻译对齐的推荐做法是「段落作上下文，句子作单位」。** 每个段落发一次请求，请求里每个原句都用带 id 的标记包起来（`<s i="3">…</s>`，或者 BabelDOC 式的 JSON 数组），要求译文原样保留这些标记，回来后按 id 校验数量和顺序。校验不过的段落回退成逐句翻译，或者整段对齐。整段翻译加事后句对齐（bertalign 之类）没有必要：它需要句向量，对齐结果也是概率性的。
5. **业内的整页对照几乎都是段落级的。** 沉浸式翻译官方文档写的是逐段显示原文和译文。开源的同类扩展 read-frog 以 DOM 块为单位翻译，公式换成 `{{n}}` 占位。BabelDOC/PDFMathTranslate 按段落翻译，公式换成 `{v1}`，富文本换成 `<style id=…>`。Bob 是划词、截图、输入翻译工具，不做整页对照。所查资料里，没有一个公开实现做到「对照模式下悬停时句子两两高亮」，Keine 要做句级联动只能自己设计；能借的现成机制是 DeepL 的 `tag_handling=xml` 和 LLM 的占位符或标签保留。

## 一、实测：13 种切句器在 arXiv HTML 正文上的表现

### 测试集

- 论文：ReAct（https://arxiv.org/html/2210.03629v3）和 LoRA（https://arxiv.org/html/2106.09685v2）的官方 HTML。
- 取全部 `<p class="ltx_p">` 段落。ReAct 附录里的提示词和轨迹转录（`Thought 1:`、`> go to` 这类）不算正文，剔掉。剩下 145 段、约 9 万字符，含 298 处行内公式，引用中 `et al.` 出现约 260 次。
- 输入有三种形态，对应三种预处理深度：
  - **原始**：公式写成 `$LaTeX alttext$`，引用和脚注编号按页面文本保留，相当于直接取 `textContent`。
  - **仅公式占位**：公式换成 `MATH`，其余同「原始」。
  - **原子化**：公式换成 `MATH`，`<cite class="ltx_cite">` 整体换成 `CITE`，`ltx_note`（脚注编号和脚注内容）整个删掉。
- 金标准：先取所有切句器提出的断点的并集。13 个切句器一致同意的断点直接判为真。缩写后接小写、数字或括号的，判为假。剩下的约 70 处逐条人工判。最后得到 452 个段内句界、597 句。
  - 局限：如果某处真句界没有任何一个切句器提出，金标准里就没有它。因为是 13 个系统的并集，这类遗漏应该很少。
- 指标：多切 FP（切了不该切的）、漏切 FN（该切没切）、「段落全对」数（一段里所有断点都对才算）。

### 结果

| 切句器 | 运行环境 | 原始 FP/FN | 仅公式占位 FP/FN | **原子化 FP/FN** | 原子化下段落全对 |
|---|---|---|---|---|---|
| pySBD 0.3.4 | Python | 9 / 2 | 5 / 2 | **3 / 2** | 140/145 |
| uax29 + 缩写抑制（本文方案） | Go | 2 / 9 | 2 / 9 | **2 / 7** | 137/145 |
| sentence-splitter 5.1（textlint） | JS | 0 / 15 | 0 / 14 | **0 / 12** | 137/145 |
| sentencex 1.0.36（Wikimedia，Py/JS 结果相同） | Py/JS | 9 / 17 | 8 / 17 | **6 / 13** | 138/145 |
| jdkato/prose v2.0.0 | Go | 47 / 9 | 47 / 9 | **7 / 7** | 135/145 |
| sbd 1.0.19 | JS | 10 / 12 | 10 / 12 | **10 / 11** | 132/145 |
| spaCy 3.8 `senter`（en_core_web_sm） | Python | 11 / 40 | 9 / 11 | **9 / 9** | 130/145 |
| spaCy 3.8 依存句法（en_core_web_sm） | Python | 24 / 34 | 23 / 7 | **13 / 6** | 131/145 |
| spaCy `sentencizer`（纯标点规则） | Python | 174 / 42 | 175 / 11 | **13 / 9** | 130/145 |
| `Intl.Segmenter('en')`（Node 24，ICU 78.3） | 浏览器 | 20 / 9 | 21 / 9 | **13 / 7** | 130/145 |
| `Intl.Segmenter('en-u-ss-standard')` | 浏览器 | 与上一行完全相同 | | | |
| clipperhouse/uax29 v2.7.0 `sentences` | Go | 与 Intl.Segmenter 完全相同 | | | |
| neurosnap/sentences v1.1.2（Punkt） | Go | 47 / 26 | 47 / 26 | **7 / 24** | 119/145 |

在本机上，pySBD 处理全部 9 万字符耗时 0.24 秒。uax29 是纯状态机，耗时可以忽略。

### 错误类型

- **`et al. (2019)`、`vs. 33.3`、`(resp. MATH)`、`(e.g. Wikipedia)`。** UAX #29 的 SB8 规则只在句号后的第一个字母是小写时才不断句，原文是「ATerm Close* Sp* × ( ¬(OLetter | Upper | Lower | ParaSep | SATerm) )* Lower」。规范自己也承认「They cannot detect cases such as "...Mr. Jones..."; more sophisticated tailoring would be required」（UAX #29 §5）。所以接大写、数字或左括号的缩写都会被切开。`Intl.Segmenter` 和 uax29 的 13 处多切大多是这一类。把引用原子化以后，`et al.` 不再出现在文本里，这一类错误大半消失；剩下的 `e.g.`、`vs.`、`resp.`、`No.` 交给缩写表处理。
- **脚注编号粘在句号后面**，例如 `…rank".6 To further…`。除了 pySBD，其他切句器在这里不是漏切就是切错位置。删掉 `ltx_note` 后问题消失。
- **LaTeX 文本里的点号**，例如 `\{…\}_{i=1,..,N}`。pySBD 会在 `,.` 处切开。spaCy 的三种模式在 `$.` 后面系统性漏切（漏切从 7 到 11 处涨到 34 到 42 处），原因是分词器把 `$.` 当成一个 token。这说明公式绝不能以 LaTeX 文本的形式交给切句器。
- **Punkt（neurosnap）的特有问题**：`in Table 7. First`、`in Figure 4. MATH`、`factor of 0.1. We` 这种「数字加句号加大写」的位置会被判成序数词或缩写，漏切多达 24 处。英文论文里大量句子以「见 Table/Figure/Section N」结尾，所以这是硬伤。
- **枚举**：`…browser. (3) finish[answer]…`、`…CoT. (c) Acting-only…`。括号后的第一个字母是小写，SB8 规则因此不断句，UAX #29 系的切句器全部漏切。可以补一条规则：句末标点、空白、`(` 加字母或数字加 `)`，这三者依次出现时断句。
- **剩下的属于语料本身**：句首小写（原文笔误，如 `CoT. we note`），句号后缺空格（如 `efficiency.We`）。修不修都可以。
- **引号或括号内的完整句子**，如 `(e.g. "I am looking for a nightstand with drawers. It should have…")`。几乎所有切句器都会切开。可以加一条规则：处在未闭合的括号或引号中时不断句，或者干脆接受这里被切开。

### 复现

脚本在本次会话的临时目录里，没有入库。做法：用 Python 标准库 `html.parser` 抽取 `ltx_p`。Go 侧调用 `english.NewSentenceTokenizer(nil)`、`sentences.FromString`、`prose.NewDocument(..., WithTagging(false), WithExtraction(false))`；JS 侧调用 `new Intl.Segmenter(loc, {granularity:'sentence'})`、`sentence-splitter` 的 `split()`、`sbd.sentences()`；Python 侧调用 `pysbd.Segmenter(language="en", clean=False)`、spaCy 的 `sentencizer`、`senter` 和 parser。缩写抑制的逻辑是在 uax29 的输出上模拟的：上一段以缩写表中的词结尾时，与下一段合并；`et al.` 和 `etc.` 后面接大写字母时保留断点。

## 二、各候选库的要点

- **pySBD**：移植自 Ruby gem pragmatic_segmenter 的规则系统，MIT 许可，支持 22 种语言，在 Golden Rules 英文集上通过 97.92%（Sadvilkar & Neumann, *PySBD: Pragmatic Sentence Boundary Disambiguation*, NLP-OSS @ EMNLP 2020, arXiv:2010.09657；https://github.com/nipunsadvilkar/pySBD）。本次实测它最准，但只有 Python 版。Keine 服务端是 Go，为切句单独起一个 Python 进程不划算。它的规则集可以作为 Go 缩写表的参考。
- **spaCy**：`sentencizer` 只按标点切，在学术文本上多切严重。`senter` 和 parser 是统计模型，对公式文本敏感。都是 Python。
- **ICU / `Intl.Segmenter`**：实现的是 UAX #29 默认规则。ICU 本身提供缩写过滤：ICU 用户指南写道，「Filtering is enabled by the presence of the `ss` locale tag」，`en@ss=standard` 表示「Filter based on common English language abbreviations」，ICU 64 起支持英、德、西、法、意、葡（https://unicode-org.github.io/icu/userguide/boundaryanalysis/）。但实测 V8 的 `Intl.Segmenter` 不接受 `-u-ss-standard`：resolvedOptions 返回 `{"locale":"en"}`，`"Mr. Smith went home."` 仍会切成 `["Mr. ", "Smith went home. ", …]`。在 Go 里用 ICU 要走 cgo 链接 libicu，不值得。
- **clipperhouse/uax29**：纯 Go 的 UAX #29 实现（面向 Unicode 17），用官方测试集做一致性测试，提供 graphemes、words、phrases、sentences 四个包（https://github.com/clipperhouse/uax29）。API 是 `sentences.FromString(s)`，再用 `Next()` 和 `Value()` 迭代。行为和浏览器的 `Intl.Segmenter` 一致，这是额外的好处：如果前端将来真要临时切句，两边结果对得上。
- **neurosnap/sentences**：NLTK Punkt 的 Go 移植，作者自己在 Brown 语料上测得 98.95%（NLTK 是 99.21%）；README 写着「I need help maintaining this library」（https://github.com/neurosnap/sentences）。Punkt 在论文文本上的弱点见上文。
- **jdkato/prose v2**：Go 的 NLP 库，自带切句。原子化后表现不错（7/7），但它在 `et al.` 后接 `(` 时会多切，而且为了切句要引入一整套 NLP 依赖（gonum 等）。
- **SaT / wtpsplit**：神经网络切句器，sat-3l-sm 在英文上的宏 F1 为 96.5，sat-12l-sm 为 97.4。有 ONNX 版，但官方只有 Python 版，另有一个社区 Rust 移植（Frohmann et al., *Segment Any Text*, EMNLP 2024；https://github.com/segment-any-text/wtpsplit）。它的长处在于处理没有标点或标点很乱的文本，arXiv HTML 的标点是规整的，用不上，不推荐。
- **学术文本切句的文献**：Read et al., *Sentence Boundary Detection: A Long Solved Problem?*（COLING 2012 Posters）系统比较了 9 个切句系统，结论有三点。一是各系统换语料后性能下降明显，在训练语料上报出的高分偏乐观。二是把段落边界强制当作句界是「a strong and practical heuristic」。三是利用标记结构（mark-up）能显著提升切句效果（https://aclanthology.org/C12-2096/）。这和本次实测一致：HTML 结构本身就是最好的切句信号。

## 三、推荐的切句管线（Go，抓取 arXiv HTML 时做一次）

1. 以块级元素为硬边界：`ltx_p`、列表项、标题、图表标题各自独立，句子不跨块。
2. 块内把行内元素换成原子：`math` 换成私用区字符或 `MATH` 这类不含点号的占位，`cite.ltx_cite` 换成占位，`ltx_note` 抽出来另行处理（脚注本身是独立的块）。`ltx_ref`（Figure 1、Section 3）可以保持文本，因为它们不含会被误认的缩写点。代码 `<code>` 同样换成原子。
3. 对替换后的纯文本运行 `uax29/sentences`，再做后处理：
   - 缩写抑制：上一段以 `e.g.`、`i.e.`、`cf.`、`vs.`、`resp.`、`etc.`、`Fig.`、`Figs.`、`Eq.`、`Eqs.`、`Sec.`、`Tab.`、`No.`、`approx.`、`al.` 等结尾时，与下一段合并；`et al.` 和 `etc.` 后面接大写字母时保留断点。
   - 枚举断句：句末标点、空白、`(x)` 依次出现时断句。
4. 把每句的 `{块 id, 序号, 在块内的起止偏移}` 存下来（偏移基于还原后的 DOM 文本），作为翻译对齐的键。这些数据也可以给标注锚点和「上次读到的位置」使用。
5. 准确度预期：在本测试集上，段落全对率约 94%。剩下的错误多是引号内整句被切开、原文笔误。对「悬停时对应句一起高亮」来说，这些只会让一对高亮略粗或略细，不会错位。

## 四、整段翻译与逐句翻译：怎么得到一一对应

### 三种做法

| 做法 | 对应关系从哪来 | 优点 | 代价 |
|---|---|---|---|
| A 逐句翻译（每句单独作为一个翻译单元） | 天然一一对应 | 对齐零成本 | 丢上下文：代词、术语一致性、跨句连接词都会出问题。DeepL 文档明说「each text in the array is translated independently and texts do not share context with each other」（https://developers.deepl.com/docs/best-practices/working-with-context）。LLM 每次请求都要重复系统提示，成本更高 |
| B 整段翻译加事后句对齐 | 中文按 `。！？` 切句，再用 bertalign、vecalign 这类基于句向量的动态规划对齐（支持 1-1、1-多、多-1） | 译文最自然 | 需要 LaBSE 这类多语言句向量；对齐是概率性的，学术长句被译成两句中文时容易出现多对多；工程最重 |
| **C 整段翻译，句子带标记** | 请求里每句用 `<s i="n">` 包住，或者以 JSON 数组按 id 传入，要求输出保留标记 | 有上下文，对齐又是确定的 | 模型偶尔会合并或拆分句子、丢标记，需要校验和回退 |

bertalign 的出处：Liu & Zhu, *Bertalign: Improved word embedding-based sentence alignment for Chinese–English parallel corpora of literary texts*, DSH 2022；https://github.com/bfsujason/bertalign。

### C 的可行性证据（一手来源）

- **DeepL API**：`tag_handling=xml` 的说明是：API「extracts the text from the XML structure, translates it, and places the translation back into the structure」。设置 `outline_detection=0` 并配合 `splitting_tags` 后，可以精确指定哪些标签算句界；`split_sentences` 则控制引擎是否先自己切句（https://developers.deepl.com/docs/xml-and-html-handling/xml，https://developers.deepl.com/api-reference/translate）。也就是说，把每句包成一个 splitting tag，DeepL 会逐句译回原结构，同时整段请求还保有上下文。
- **BabelDOC**（PDFMathTranslate 的后继）：以段落为翻译单位，公式换成 `{v1}`，带样式的片段换成 `<style id='n'>…</style>`。提示词要求「do NOT add/remove/reorder any tags, placeholders, or tokens」。它的批量模式把多个段落放进一个 JSON 数组发出，要求「Keep the same number of paragraphs as the input… Return a JSON array of the same length」，回来后校验占位符个数（源码 `rust/pipeline_stages/src/translation/ordinary.rs`、`llm_only.rs`，https://github.com/funstory-ai/BabelDOC）。把这里的「段落数组」换成「一段内的句子数组」，就是方案 C 的 JSON 形式。
- **read-frog**（开源的沉浸式翻译类扩展）：公式等行内原子编码为 `{{n}}`，译文回来后把原元素克隆回占位符的位置。源码注释记录了一次实测：「A live probe of 739 requests (14 models across 7 vendors, 6 target languages, tokens at every sentence position…) returned `{{n}}` verbatim every time」（`src/utils/host/translate/inline-atom-tokens.ts`）。它还专门处理了 arXiv 的 LaTeXML 页面（`src/utils/host/dom/latexml-text-box.ts`）。这说明主流 LLM 保留简单占位符的可靠性很高。至于用成对标签包住整句的保留率，没有找到同等规模的公开数据，需要在 v1 实现时自测。

### 业内怎么做

- **沉浸式翻译**：官方说明是识别网页主内容区，「paragraph by paragraph」显示原文和译文（https://immersivetranslate.com/docs/usage）。没有公开的句级对齐，闭源，内部切分算法无从核实。
- **DeepL**：API 层面的机制见上文。DeepL 网页翻译器的句子悬停高亮没有公开文档。
- **BabelDOC、PDFMathTranslate、read-frog**：段落级，用占位符保护公式，见上文。
- **Bob**：只有划词、截图、输入三种翻译模式，不做整页或整篇对照（https://bobtranslate.com/）。

### 给 Keine 的建议（供 grilling ticket 决定）

- 翻译单位用段落，`ltx_p` 块内的句子以 JSON 数组 `[{"id":"p12.s3","text":"…MATH_1…CITE_2…"}]` 传入，要求返回同样长度、同样 id 的数组，并把整段原文作为上下文附上。在 LLM 的 JSON 模式下，校验比解析行内标签更简单。
- 校验规则：id 集合相同；每句的占位符集合与原句相同；译文非空。校验失败时有两种回退：一是对该段逐句重译（做法 A）；二是退化成段级对齐，悬停时整段高亮。v1 可以只做第二种。
- 中文译文不需要再切句：句子与 id 的对应在翻译时就已经确定，「转换」和「对照」两种模式都直接按 id 渲染。
- 用 DeepL 当后端时，等价做法是 `tag_handling=xml`、`outline_detection=0`、`splitting_tags=s`。

## 五、未决和风险

- 用 JSON 数组或成对标签做句级翻译时，LLM「合并相邻两句」的实际比例还没测。建议在第一个实现 PR 里拿 2 到 3 篇论文做抽样评估。
- 本次只测了两篇 ML 论文。理论、数学类论文的行内公式密度更高，还有大量 `Lemma 3.2.`、`Thm.`、`w.r.t.`，缩写表需要随之扩充。
- 两套行内元素集合需要和 #236（arXiv HTML 结构）的结论对齐：一套是作为原子的元素（`math`、`cite`、`code`、`ltx_note`、`ltx_ref`），一套是作为硬边界的块级元素。

## 来源

- UAX #29 Unicode Text Segmentation, Revision 49（Unicode 18.0）§5 Sentence Boundaries：https://www.unicode.org/reports/tr29/
- ICU User Guide, Boundary Analysis：https://unicode-org.github.io/icu/userguide/boundaryanalysis/
- pySBD：https://github.com/nipunsadvilkar/pySBD ；论文 arXiv:2010.09657
- clipperhouse/uax29：https://github.com/clipperhouse/uax29
- neurosnap/sentences：https://github.com/neurosnap/sentences
- jdkato/prose：https://github.com/jdkato/prose
- wtpsplit / SaT：https://github.com/segment-any-text/wtpsplit
- Read et al. 2012, COLING：https://aclanthology.org/C12-2096/
- DeepL API translate 参数：https://developers.deepl.com/api-reference/translate ；XML 处理：https://developers.deepl.com/docs/xml-and-html-handling/xml ；上下文：https://developers.deepl.com/docs/best-practices/working-with-context
- BabelDOC：https://github.com/funstory-ai/BabelDOC （`rust/pipeline_stages/src/translation/`）
- read-frog：https://github.com/mengxi-ream/read-frog （`src/utils/host/translate/inline-atom-tokens.ts`、`src/utils/host/translate/api/google.ts`）
- 沉浸式翻译文档：https://immersivetranslate.com/docs/usage
- Bob：https://bobtranslate.com/
- bertalign：https://github.com/bfsujason/bertalign
- 测试论文：https://arxiv.org/html/2210.03629v3 、https://arxiv.org/html/2106.09685v2
