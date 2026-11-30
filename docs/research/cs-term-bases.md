# 现有的计算机 / AI 英汉术语库

调研 #239（隶属 #235）。问题是业内有没有可复用的计算机科学与 AI 英汉术语数据，各自覆盖什么、有多少条、带哪些字段、许可证是否允许自托管和二次分发、能否批量获取、最近何时更新。

调研日期：2026-12-01。每条结论都标了来源；标「实测」的是本次直接下载或调用接口得到的数字。

## 结论

| 来源 | 领域 | 条数 | 字段 | 许可证 | 批量获取 | 最近更新 | 能否作种子 |
|---|---|---|---|---|---|---|---|
| 名词委《计算机科学技术名词》第三版 / 术语在线 | 计算机全领域（12 个方面、64 个领域） | 8795 条 | 编号、中文名、英文名、释文 | 书由科学出版社出版，网站未公开使用条款或开放许可 | 否：只有网页检索，无公开 API 或下载 | 2018-12 公布 | 不能直接入库；只能人工对照或另行取得授权 |
| CCF 术语工委（CCFpedia、「术语快线」） | 计算机新词 | 每期一两个词 | 中英名、释义文章 | 未见开放许可 | 否 | 结果中最新一期是 2023-12 | 否 |
| 机器之心 Artificial-Intelligence-Terminology-Database | AI / 机器学习，另有 AI for Science 专篇 | 2442 条（实测） | 编号、英文、中文（多译以 `/` 分隔）、缩写、来源、备注 | **CC BY-NC-SA 4.0** | 是：GitHub 上的 Markdown 表格 | 数据最后一次提交 2022-02-28 | 可以用于非商业的自托管站点，须署名、相同方式共享 |
| d2l-zh `TERMINOLOGY.md` | 深度学习教材用词 | 约 138 对（实测） | 中文，英文 | Apache-2.0（仓库许可证） | 是 | 2021-10-07 | 可以，限制最少，但量小 |
| Google 机器学习术语表（中文页） | 机器学习 / LLM | 约 739 条（实测） | 术语标题，定义正文 | CC BY 4.0 | 只能抓网页 | 2026-04-11 | **不建议**：中文版是机器翻译 |
| Microsoft Terminology Collection | 微软产品与通用 IT 词汇 | 57236 条 en→zh-Hans（实测） | 英文、英文定义、简体中文、词性、地域 | 下载包内没有许可证文件，官方页没写再分发条款 | 是：TBX 文件 | 文件日期 2024-11-07 | 只建议作参考；产品化译法与学术译法不一样 |
| IATE | 欧盟术语 | — | — | — | — | — | 不适用：没有中文 |
| Wikidata | 跨领域概念 | 未统计 | 英 / 中标签、别名、QID | CC0 | 是：dump 或 SPARQL | 持续更新 | 可以用来补别名和链接，不能作为标准译名 |

**推荐的种子组合**：用**机器之心术语库**做 AI 主干，用 **d2l-zh 术语表**补充深度学习教材里的惯用译法，再按需用 **Wikidata** 补别名和概念链接。三者都能自托管，前提是站点保持非商业，并且术语数据衍生物也采用 CC BY-NC-SA 4.0（这是机器之心的要求）。如果以后可能商用，就只留 d2l-zh 和 Wikidata，机器之心那部分改由站内用户自己积累。名词委第三版应当作为「规范名」的人工核对依据，不能整批导入。

## 逐个来源

### 1. 全国科学技术名词审定委员会 / 术语在线

- **术语在线**由全国科学技术名词审定委员会主办，委托北京市电通电话技术开发有限公司搭建运营，「收录了超过80万条经专家审定的标准术语，支持中英文关键词检索」（来源：termonline.cn 首页 `<meta name="description">`，https://www.termonline.cn/ ）。
- **《计算机科学技术名词》第三版**于 2018 年 12 月由科学出版社正式出版，收词 8795 条，分 12 个方面、64 个领域，全书超过 51 万字。与前两版相比主要的变化是每条都加了简短释义。编写工作 2009 年启动，2012 年完成第一稿，2015 年完成公示稿（来源：CCF 新闻《〈计算机科学技术名词〉第三版正式出版》，https://www.ccf.org.cn/Focus/2019-02-02/660208.shtml ）。每条名词包括编号、中文名、英文名、释文四个部分（来源：名词委审定公布页 http://www.cnterm.cn/sd/xxjs/zwh/jsj/sdml/202311/t20231128_761282.html 的检索摘要；该站证书是自签名的，WebFetch 读不到原文）。ISBN 9787030594877。
- **访问与许可**：网站是 Vue 单页应用，本次没有找到公开 API 文档、用户协议或开放数据许可。第三方项目 `aschenmo/termonline-mcp`（MIT）只是拿 `https://www.termonline.cn/search?searchText=…` 页面去查（来源：该仓库 `index.js` 第 150 行），不代表官方授权。纸书的版权属于出版社。
- **结论**：权威度最高，但不能合法地整批导入或二次分发。适合在审校界面上提供「去术语在线查」的外链，或由人工逐条核对规范名。如果要批量使用，需要找名词委申请授权。

### 2. CCF 术语工作

- 第三版名词的编写团队就是 CCF 计算机术语审定工作委员会（来源：同上 CCF 新闻）。
- 术语工委持续以「术语快线」的形式发布单个新词，例如「信息流安全」（2021）、「属性级别情感分析」「自由形态界面」（2022）、「变形界面」（2023-12）。依托的众包平台 CCFpedia 地址是 http://term.ccf.org.cn （来源：ccf.org.cn 术语工委栏目，例如 https://www.ccf.org.cn/Media_list/gzwyh/jsjsysdwyh/2023-12-08/811378.shtml ）。本次 term.ccf.org.cn 连不上。
- **结论**：数据量很小，没有开放许可，也没有批量接口。可以作为新词译法的参考，不适合作种子。

### 3. 机器之心 Artificial-Intelligence-Terminology-Database

- 仓库：https://github.com/jiqizhixin/Artificial-Intelligence-Terminology-Database （约 2k star）。
- README 写的是「本术语库目前拥有专业术语约 2442 个、专项领域篇 2 篇」，专项领域是机器学习和 AI for Science。第三版起「逐领域基于权威教科书及文献，联合领域专家」扩充。实测 `data/All.md` 里有 2442 行 `AITD-xxxxx`。
- **字段**（`data/*.md` 表头）：`索引编号|英文术语|中文翻译|常用缩写|来源&扩展|备注`。多个译法写在同一格里，用 `/` 分隔，例如 `AITD-00003|Accept-Reject Sampling Method|接受-拒绝抽样法/接受-拒绝采样法`。没有定义字段，「来源」只是脚注编号或链接。
- **许可证**：`LICENSE` 是 **Creative Commons Attribution-NonCommercial-ShareAlike 4.0 International**。GitHub API 把它识别为 `NOASSERTION`，但文件正文就是 BY-NC-SA 4.0。
- **更新**：最后一次提交是 2022-02-28（`git log`），2022 年以后的 LLM 新词（RLHF、LoRA 这类）基本没有收录，需要我们自己补。
- **结论**：最适合当 AI 主干种子。格式容易解析，有稳定的 ID，可以按 `/` 拆成「首选译名 + 别名」。约束是 NC（非商业）和 SA（衍生的术语数据必须也用 BY-NC-SA 发布并署名）。

### 4. d2l-zh 术语表

- `TERMINOLOGY.md` 位于 https://github.com/d2l-ai/d2l-zh ，格式是一行一对「中文，英文」，例如 `鞍点，saddle point`。实测约 138 对。
- 仓库许可证是 Apache-2.0（`LICENSE` 文件）。这个文件最后一次修改是 2021-10-07。
- **结论**：量小但许可宽松，而且是国内深度学习读者最熟悉的教材译法，可以无顾虑地入库。

### 5. Google 机器学习术语表（中文）

- https://developers.google.com/machine-learning/glossary?hl=zh-cn ，页面上有「最后更新时间 (UTC)：2026-04-11」，实测约 739 个词条标题。正文许可证链接是 `creativecommons.org/licenses/by/4.0/`（Google 开发者站点的内容默认采用 CC BY 4.0）。
- **关键问题**：中文页正文标记为 `lang="zh-CN-x-mtfrom-en"`，也就是**从英文机器翻译**来的。实测中有「confabulation → 虚构」「accuracy → 准确性」这类译法，还有直接没翻的 `condition`。
- **结论**：英文定义可以参考，中文译名不能作为种子。

### 6. Microsoft Terminology Collection

- 官方页说它「can be used to develop localized versions of applications that integrate with Microsoft products… or serve as a base IT glossary」，提供 TBX 下载（来源：https://learn.microsoft.com/en-us/globalization/reference/microsoft-terminology ）。原来的 Language Portal 检索已经改成一个 Power BI 页面。
- 实测 `MicrosoftTermCollection.zip`（168 MB，111 个 TBX 文件，文件日期 2024-11-07）中的 `CHINESE (SIMPLIFIED).tbx` 有 57236 个 termEntry。每条包括英文术语、英文定义、zh-Hans 术语、词性、`geographicalUsage`（SGP, CHN）。
- **许可**：压缩包里只有 TBX，没有许可证文件；官方页也没写再分发条款。2010 年的博客提到 Language Portal 上有 Terms of Use，并且支持把这套术语「federation into larger terminology databases」（https://learn.microsoft.com/en-us/archive/blogs/terminology/redesigned-microsoft-language-portal-features-terminology-downloads ），但现在已经找不到那份条款原文。
- **领域偏差**：实测 `overfitting → 过度拟合`（学界通用的是「过拟合」），`Machine Learning` 底下混着「Azure 机器学习」之类的产品名。
- **结论**：作为通用 IT 和 UI 词汇的参考很好，但不适合直接用于论文翻译。由于许可证不明确，不建议再分发。

### 7. IATE

- 欧盟机构间术语库，界面和数据覆盖欧盟官方语言，首页的语言列表里没有中文（来源：https://iate.europa.eu/home ）。**不适用。**

### 8. Wikidata

- 数据采用 CC0（https://www.wikidata.org/wiki/Wikidata:Licensing ），可以通过 dump 或 SPARQL 批量取得。
- 实测（`wbgetentities`）：Q2539 machine learning → 机器学习，Q331309 overfitting → zh-hans「过拟合」，但 `zh` 标签是「過適」；Q115305900 large language model → 大型语言模型，别名里有「大语言模型」；Q6501338 attention 是心理学上的「注意」，**不是**深度学习里的注意力机制。
- **结论**：适合用来补别名、做英文到概念的消歧，以及链接到维基百科条目。标签由社区编辑，繁简混杂，同名概念容易歧义，所以不能作为首选译名。

## 现有翻译工具怎么注入术语

- **DeepL glossary**：先上传 TSV 或 CSV 格式的源词—目标词对，生成 `glossary_id`，翻译请求里带上这个 ID 就会自动套用。源语言必须是基础语言（如 `en`），目标可以是 `zh`、`zh-Hans`。单个术语表最大 10 MiB，每个词条不超过 1024 字节（来源：https://developers.deepl.com/docs/api-reference/multilingual-glossaries ）。这是确定性替换，没有上下文。
- **沉浸式翻译「AI 术语库」**（1.16.5，2025-05 上线）：可以用 CSV 自建，主要用于大模型翻译。页面里出现库中的词时，优先采用库里的译法，再结合 LLM 的翻译能力。Google、微软、DeepL 等机器翻译引擎默认不生效，因为它们用的是占位符替换，效果「生硬甚至错误」（来源：https://immersivetranslate.com/blog/ai_terms_library_launch_for_better_accuracy/ ）。另外，术语库名称可以作为领域标签交给 AI 去判断（`termsDomainWithSelf`，据该站 FAQ 的检索摘要，原页未读：https://immersivetranslate.com/en/docs/faq/ ）。
- 对 Keine 的启示：LLM 场景下通行的做法是**只把本段命中的术语**作为「必须使用的译法」放进提示词，而不是占位符替换。多译词条要附上领域或语境，让模型自己选。

## 未解决的问题

- 名词委和术语在线是否接受授权申请，以及申请的条件是什么（需要人工联系）。
- 微软术语现行的使用条款原文。
- 是否还有许可清楚的 LLM 时代（2023 年以后）英汉术语表。本次在 GitHub 上没有找到许可明确、规模可观的此类仓库。
