# 论文正文渲染问题记录

论文正文是清洗后的 arXiv LaTeXML HTML（ADR 0018）。这里记录读论文时遇到的渲染问题：现象、原因和处理办法。以后遇到新问题，按同样的格式往下加。

## 先判断问题出在哪一层

| 层 | 位置 | 改了之后已存的正文怎么办 |
| --- | --- | --- |
| 清洗（服务端，抓取时运行一次） | `internal/paper/clean.go` | 正文抓取后就冻结了。清洗改动如果要作用到已存的正文，就把 `paper.Cleaning` 加一：服务启动后会按原来的版本重新抓取、清洗，只有文字和图片都没变时才替换（`internal/paper/reclean.go`） |
| 切句 | `internal/paper/sentences.go` | `paper.Marking` 加一：启动时重新切句，文字不变 |
| 样式 | `web/src/styles.css` 中 `.paper-text` 的规则 | 无需处理，刷新页面即生效 |
| 正文以外的界面（目录、标题、卡片、探索对话） | `web/src` 下的组件；TeX 转 MathML 在 `web/src/lib/tex.ts` | 同上 |

排查时先对照三个东西：arXiv 的原始 HTML（`https://arxiv.org/html/<id>v<n>`）、已存的正文（`paper_texts.html`）、论文的 LaTeX 源码（`https://arxiv.org/e-print/<id>v<n>`）。论文本来是什么样子，以源码为准。arXiv 自己的 HTML 也有失真的地方，比如表头单元格一律加粗。

复现：`scripts/demo/run.sh` 起一个演示实例，把 arXiv 的原始 HTML 存成文件，再运行 `scripts/demo/load-paper.sh <文件>`。脚本会用工作区里的清洗器处理这篇论文，替换演示实例里 ReAct 的正文，然后打印阅读页的地址。

## 问题记录

### 表格单元格不该加粗的地方加粗了（6b3aa6e）

- **现象**：表格里每一行的行标签都是粗体，而论文里只有表头是粗体。
- **原因**：LaTeXML 会把它猜出来的行标签、列标签都写成 `th`（`ltx_guessed_headers`），浏览器默认把 `th` 显示成粗体。
- **处理**：样式表里设 `.paper-text :where(th) { font-weight: inherit; }`，粗细只看论文自己写的 `ltx_font_bold`。

### 有色文字丢了颜色（6b3aa6e）

- **现象**：Reflexion 对比表里绿色的 ✓、红色的 ✗ 显示成了黑色。
- **原因**：清洗时把内联样式全部去掉了。
- **处理**：保留带色相的十六进制文字颜色，写成 `--ltx-fg-color`。灰色和黑色不保留，否则在暗色页面上会看不见。

### 段落里的表格被挤成一行（a2ef1b6）

- **现象**：ReAct 附录 C.1 里的提示词表格挤成了一串行内文字，翻译时整张表还被当成一句话。
- **原因**：minipage 里的表格被 LaTeXML 用 `span.ltx_tabular / ltx_tr / ltx_td` 输出，浏览器把这些 span 当作行内元素排版；切句时又把整张表算进了一句。
- **处理**：样式表里把这几个 span 设成 `display: table` / `table-row` / `table-cell`。切句时跳过这类表格，单元格里自己的段落单独切句（`Marking` 2）。

### 算法、代码行之间多出空行（b71abc1）

- **现象**：算法和代码清单的每一行上面都空了一行。
- **原因**：LaTeXML 在每行前面写了换行和缩进，`white-space: pre` 把它们原样显示了出来。
- **处理**：`.ltx_listingline` 改为 `nowrap`，只有 `.ltx_lst_space` 保留空格。算法改用正文字体，上下加线，和论文排版一致。

### 表格行底色丢失（Coordination Avoidance 表 2、表 3）

- **现象**：论文用浅灰色底标出 ℐ-confluent 的行，阅读页上没有显示这些底色。
- **原因**：源码中写的是 `\rowcolor{yesgray}`（`gray 0.92`），LaTeXML 输出成 `style="--ltx-bg-color:#EBEBEB"`，写在 `tr` 上，每个单元格的文字 span 上又写了一遍。清洗时只保留了带色相的文字颜色，底色被去掉了。
- **处理**：清洗时保留底色（`keptStyle`）：
  - 灰色存为深浅 `--ltx-bg-shade: N%`（比白色深多少，最多 30%），样式表用 `color-mix(var(--text) N%, transparent)` 画出来。这样亮色页面上是浅灰，暗色页面上是浅一层的底，两种主题下都看得清。最多 30% 是为了防止黑底白字的情况：白色文字作为灰色不会被保留，如果底色全黑，文字就看不见了。
  - 有色相的底色存为 `--ltx-bg-color`，亮色主题下原样显示，暗色主题下只用 25% 的浓度（`light-dark()`）。
  - 白色底色不保留。和外层元素相同的底色也不再重复保留，否则半透明的底色叠两层会变深。
  - 已存的正文通过 `Cleaning` 2 重新清洗。

### `\fbox` 框住的表格没有边框（Coordination Avoidance 6.2）

- **现象**：New-Order 性能剖析那张表没有外框。
- **原因**：源码中是 `\fbox{\begin{tabular}…}`，LaTeXML 输出 `ltx_framed ltx_framed_rectangle`，样式表里没有这个类的规则。
- **处理**：`.ltx_framed_rectangle` 加 1px 边框和内边距，`.ltx_framed_underline` 加下边线。

### 附录里的公式比正文小，部分公式显示成 TeX 原文，还出现 “OPEN”（Coordination Avoidance 附录 C）

- **现象**：
  1. 证明里的公式比周围的文字小一圈。
  2. 有些整行公式显示成灰底的 `$I_{s}(D)=\{max(r\in D)…$`，还被挤成很窄的一列。
  3. 公式里出现字面的 “OPEN”。
- **原因**：
  1. 附录是用 `\footnotesize` 排的。LaTeXML 对文字写了 `font-size:70%`，对公式写了 `mathsize="0.700em"`。清洗时去掉了文字的字号，却保留了公式的字号，所以公式比文字小。
  2. 作者的 TeX 里括号不配对（比如 `I_{u}(\{x_{a}=1\}\rightarrow true`），LaTeXML 无法解析这些公式，给它们标上 `ltx_math_unparsed`，但仍然按记号输出了完整、可以显示的 MathML。清洗时把所有 unparsed 公式一律替换成了 TeX 原文。
  3. 括号不配对时，LaTeXML 会补一个占位的 `<mo fence="true">OPEN</mo>` 或 `CLOSE`。parsed 的公式也会这样补。
- **处理**：
  1. 公式的 `mathsize` 和文字字号一起去掉。小于 1 的相对 `minsize`/`maxsize`（同一个字号）也去掉。`\big` 括号的 1.2em 保留。
  2. unparsed 的公式照常显示 LaTeXML 输出的 MathML。只有里面带 `merror` 或 `ltx_ERROR` 的（比如 LaTeXML 不认识的宏）才换成 TeX 原文。
  3. 所有公式里的 `OPEN` / `CLOSE` 占位符都删掉，和 PDF 一致（PDF 里那个括号本来就缺）。
  - 已存的正文通过 `Cleaning` 2 重新清洗。重新清洗不会改变文字（公式按 alttext 计），译文也保留：发给模型的文字没变的单元，只把译文里的公式标记换成新的。

### 重新清洗后，译文视图里有几段一直不出来

- **现象**：paper 30 重新清洗后，原文视图已经正确，译文视图里却有几段一直显示为待翻译。
- **原因**：原来显示成 TeX 原文的公式，重新清洗后变成了公式占位符，这几个单元发给模型的文字随之改变，被标为待翻译，整份译文也被重新放进队列。但重新清洗是在启动之后、由抓取线程在后台完成的，而翻译线程只在启动时和收到通知时检查队列，没有人通知它，这些单元就一直没有被处理。
- **处理**：每重新清洗完一篇正文，抓取线程都会通知翻译线程（`translateSoon`）。翻译线程使用的通道改为在抓取线程启动前创建。
- **相关问题**：重新清洗时，只要有一次连不上 arXiv（超时），整轮就停下，要等到下一次抓取请求或重启才会继续，后面的论文都卡在旧版本。现在遇到连不上时，一分钟后会自动接着处理（`Options.RecleanRetry`）。

### 目录里的公式显示成 TeX 原文

- **现象**：目录里显示 `4.1 $\mathcal{I}$-confluence: …`。
- **原因**：大纲的标题取自 `PlainText`，公式写成 `$TeX$`。目录直接把它当纯文本显示了。
- **处理**：目录项和右侧标签用 `MathText` 渲染（遵循 Pandoc 的 `$…$` 规则，`$5` 这种金额不会被当成公式）。
- **附带问题**：KaTeX 把 `\mathcal{I}` 输出成 `<mi mathvariant="script">I</mi>`，而 Chromium（MathML Core）不支持 `mathvariant`，结果显示成普通的斜体 I。`texToMathML` 现在把 `\mathcal`、`\mathbb`、`\mathbf`、`\mathfrak`、`\mathsf`、`\mathtt` 的拉丁字母和数字换成 Unicode 数学字母（ℐ、ℝ、𝐱…），包括 Unicode 早年收录、不在连续区段里的那些字母，和 LaTeXML 输出的正文一致。助手回复里的公式也会因此受益。

### 译文视图的目录里，公式显示成乱码

- **现象**：切到译文视图后，目录里显示 `4.1 ℐ\mathcal{I}-汇合：…`。
- **原因**：译文视图的目录取的是标题译文（`headingTitles` → `plainTitle`）。`plainTitle` 直接去掉了 HTML 标签，于是 `<math>` 里的符号文字（ℐ）和它的 TeX 注释（`\mathcal{I}`）连在了一起。
- **处理**：去标签之前，先把 `<math alttext="…">…</math>` 换成 `$alttext$`，和原文目录的写法一致，再交给 `MathText` 渲染。

### 整行公式被放进带滚动条的盒子，被挤窄（Coordination Avoidance 附录 C）

- **现象**：附录里的每个整行公式都带一个上下滚动条，有的还被挤成窄条、需要左右滚动；arXiv 上则是居中完整显示。
- **原因**：
  1. 整行公式（`math[display=block]`）设了 `overflow-x: auto`。CSS 规定只给一个方向设 auto 时，另一个方向也会变成 auto，于是高括号、大花括号伸出公式盒子的几像素字形就产生了上下滚动条。图表外框（`.ltx_figure`）也有同样的问题。
  2. 在 `align`、`equation` 这类公式表格里，滚动容器的最小内容宽度为 0，所以公式所在的单元格被两侧各 50% 的占位单元格挤窄，公式只好在窄条里滚动。
  3. 公式表格本身被设成了 `display: block`，以便手机上能横向滚动。但这样一来，表格的行会被一个按内容收缩的匿名表格包住，不再占满整栏，原本靠占位单元格实现的居中失效，公式都靠左了。而且 LaTeXML 在公式组的**行**上也写了 `ltx_equation`，这条规则连行都变成了滚动块。
- **处理**：
  1. 清洗时把每个公式表格（`table.ltx_equation` / `ltx_equationgroup`）包进 `div.ltx_eqn_scroll`（`wrapEquations`）。表格保持占满整栏，所以公式居中、编号在右、`align` 的各列对齐，和 arXiv 一致；只有比栏宽的公式（手机上）由外面的盒子横向滚动。盒子设了 `overflow-y: hidden` 并留出上下内边距，不会出现上下滚动条。
  2. 表格单元格里的整行公式不再自己滚动（`overflow: visible`）。单独的整行公式和图表外框只横向滚动。
  3. CSS 不能同时做到"表格占满整栏"和"表格自己能滚动"：试过 `display: flex` 来居中，但占位单元格的 50% 会把匿名表格撑宽，公式组反而溢出近 300px。所以改为由清洗器加一层外框。已存的正文通过 `Cleaning` 3 重新清洗。

### 探索对话里，用户的气泡中公式显示成 TeX 原文

- **现象**：在论文上选中公式后发起探索，用户气泡里显示的是 `「$\mathcal{\hat{A}}=\mathcal{A}\cup\mathcal{L}$」`。
- **原因**：论文里选中的文字按标注的引用方式保存，公式会写成 `$TeX$`。助手的回复、标题和概念都用 `MathText` 渲染公式，但用户的问题没有：气泡里的"选中片段"、问题本身的文字和引用标签都是按纯文本显示的。另外，长引用的标签只保留开头 7 个字符，如果引用以公式开头，就会截出半截 TeX。
- **处理**：选中片段、问题文字和引用标签都改用 `MathText` 渲染。生成标签时，公式作为一个整体保留，不会被截断（`quoteTag`）。这个修复同时作用于探索对话的弹窗和整页视图。
- **附带问题**：KaTeX 把 `\hat`、`\tilde` 写成 ASCII 的 `^`、`~`。MathML 字体把这两个字符按整字高度绘制，于是 `\hat{A}` 的帽子会飘在字母上方。`texToMathML` 现在把作为重音的 `^`、`~` 换成真正的重音符号 ˆ（U+02C6）和 ˜（U+02DC）。

### 表 1 表头不够粗（Coordination Avoidance 3 System Model，待确认）

- **现象**：反馈说表格缺少粗体。
- **排查**：源码是 `\hline\textbf{Property} & \textbf{Effect}`，只有表头加粗。已存的正文里表头带 `ltx_font_bold`，演示实例中也显示为粗体。行标签（Global validity 等）在论文里不是粗体，只有在 arXiv 的 HTML 里才因为 `th` 而显示成粗体（见本文第一条）。
- **结论**：暂未改动。如果指的是阅读字体（比如霞鹜文楷）的粗体不明显，需要另外处理字体。

## 有意不保留的

- **文字字号**（`font-size:70%` 等）：正文统一字号。表 3 的描述列在论文里是小字，阅读页上是正常字号。
