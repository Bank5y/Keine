# 开源英汉词典与划词释义格式

调研 #238（地图 #235）。调研日期：2026-12-01。

问题：哪些英汉词典数据可以离线集成，且许可证允许自托管站点打包、对外提供？它们各有多少词条、哪些字段（音标、词性、释义、词形变化、例句、词频），用的是什么许可证？主流翻译软件（欧路、有道、Bob、沉浸式翻译、DeepL）划词时，单词、词组、专有名词、句子分别以什么格式展示？

## 结论

1. **主词库用 ECDICT。** 它是 MIT 许可，作者在 issue 里明确答复可以随商业 App 打包、离线查词，除保留 MIT 声明外没有别的要求。仓库里的 `ecdict.csv` 有 770,611 条，其中 366,599 条是词组。字段有音标、中英释义、词形变化（exchange）、BNC 与当代语料库词频、考试标签和柯林斯星级。**没有例句**（`detail` 字段只有 1 条有值），也没有美音/英音之分。剩余风险是来源著作权：中文释义源自 cdict 等资料和网络收集，作者从未说明这些上游的授权。
2. **ECDICT 缺论文语境下的义项。** 比如 transformer 只有「变压器」，embedding 没有「嵌入」，attention 没有「注意力机制」。论文划词必须**术语库优先**（#239），ECDICT 兜底。
3. **Wiktionary（kaikki.org 抽取）适合补音标、例句和词形。** 许可证是 CC BY-SA 4.0 + GFDL，站点可以对外提供，但要署名，衍生出的词库也要按 BY-SA 共享。中文维基词典里的英语词条只有约 8.9 万个词，大多是繁体释义，只能用作补充。CC-CEDICT 是汉英词典，反查英汉质量差，不建议用。StarDict 圈常见的朗道、cdict、XDICT 等词典来源授权不明，Fedora 审核时已把它们剔除，**不要用**。
4. **几家软件的共同格式**是「按选区类别分流」。单词显示词典卡片：词头、美/英音标加发音、按词性分行的释义、词形变化，可选例句或附加信息。句子只显示译文，可在「双语对照」和「仅译文」之间切换。词组走词典、查不到再走翻译。几家都没有专门的专有名词格式，它们只是走词典词条或机器翻译。最直接的参照是 Bob 插件 API 的 `toDict` 结构和 openai-translator 的单词模式提示词。
5. **建议的 Keine 划词格式**见文末：单词卡、词组卡、专有名词卡、句子卡四种，和现有的选区类别（#233）对齐。

## 一、词典数据集

### 对比总表

| 数据集 | 方向 | 规模（实测或官方） | 音标 | 词性 | 中文释义 | 英文释义 | 词形 | 例句 | 词频 | 许可证 | 自托管能否打包并对外提供 |
|---|---|---|---|---|---|---|---|---|---|---|---|
| **ECDICT**（`ecdict.csv`） | 英→汉 | 770,611 条（实测），其中词组 366,599 条 | 218,065 条有 | 释义行首的 `n.`/`vt.` 等 | 770,238 条有 | 160,884 条有（来自 WordNet） | 96,290 条有 `exchange` | 无 | 45,443 条有 BNC 名次，42,231 条有当代语料库名次 | MIT | 能，保留 MIT 声明即可；上游释义的著作权有残余风险 |
| ECDICT 完整版（`stardict.7z`、release 1.0.28 sqlite） | 英→汉 | README 称「收词 222 万」（2017-04） | 同上 | 同上 | 同上 | 同上 | 同上 | 无 | 同上 | MIT | 同上；release 停在 2017-09 |
| **Wiktionary 中文版**（kaikki `zh-extract`，lang_code=en） | 英→汉 | 97,019 个词条，88,730 个不同的词（实测） | 17,482 条有 IPA，分 RP/GA | 有 | 有，多为繁体 | 无 | 25,055 条有 `forms` | 9,855 条有 | 无 | CC BY-SA 4.0 + GFDL | 能，须署名，衍生数据须按 BY-SA 共享 |
| Wiktionary 英文版（kaikki 原始 JSONL） | 英→英，`translations` 里带中文 | 1,396,111 个词形（kaikki 英语页）；中文译文覆盖面未实测 | 有，较全 | 有 | 只有 `translations[].word`（按义项） | 有 | 有 | 有 | 无 | CC BY-SA 4.0 + GFDL | 同上；文件 2.9 GB（gz） |
| WordNet 3.0 | 英→英 | 约 15.5 万词（通行数字，本次未实测） | 无 | 有 | 无 | 有 | 有（例外表） | 少量 | 无 | WordNet 许可（类 BSD） | 能，保留版权声明 |
| Chinese Open Wordnet（OMW） | 与 WordNet 同义词集对齐的中文 | 42,312 个同义词集、61,533 个词、79,809 个义项 | 无 | 有 | 中文同义词，不是释义句 | 无 | 无 | 无 | 无 | OMW 标为 wordnet 许可 | 能；只给出对应的中文词，做不了释义 |
| CC-CEDICT | 汉→英 | 125,497 条（MDBG 页面） | 只有拼音 | 无 | 词头是中文 | 英文释义 | 无 | 无 | 无 | CC BY-SA 4.0 | 能；但反查英汉噪声大，不建议 |
| 朗道英汉、cdict-gb、XDICT 等 StarDict 词典 | 英→汉 | — | — | — | — | — | — | — | — | 发行版标 GPL，但无上游授权依据 | **不建议**：Fedora 审核时以「找不到授权」为由剔除 |

### ECDICT 细节

来源：[skywind3000/ECDICT](https://github.com/skywind3000/ECDICT)（GitHub API 标为 MIT，2026-11 仍有提交）。

- **字段**（README「数据格式」表）：`word, phonetic, definition, translation, pos, collins, oxford, tag, bnc, frq, exchange, detail, audio`。
  - `translation` 每行一个释义，以词性缩写开头，例如 `n. 码头, 驳岸\n[经] 贴岸码头`。方括号标领域，如 `[计]`、`[医]`、`[网络]`。实测 42,042 条含 `[网络]`。
  - `phonetic` 只有一种（「以英语英标为主」），不分美/英。符号不统一，混用 `ә` 和 `ə`、`'` 和 `ˈ`。
  - `pos` 原意是语料库词性占比，如 `n:46/v:54`，但 `ecdict.csv` 里实测全空，只在完整版里有。
  - `exchange` 的格式是 `类型:词/类型:词`。`p` 过去式、`d` 过去分词、`i` 现在分词、`3` 第三人称单数、`r`/`t` 比较级/最高级、`s` 复数、`0` 原形（lemma）、`1` 本词是原形的哪种变形。例：`perceive` → `d:perceived/p:perceived/3:perceives/i:perceiving`。
  - `tag`：`zk gk cet4 cet6 ky toefl ielts gre` 等考试标签。`collins` 是 1–5 星，`oxford` 表示是否属于牛津 3000。
  - `detail`（例句）和 `audio` 是「待添加」，实测基本为空。
- **配套数据**：`lemma.en.txt`（由 BNC 生成的词形→原形表，README 称覆盖 95% 的情况），可以把选中的 `gave` 还原成 `give` 再查；`wordroot.txt` 是词根；`resemble.txt` 是近义词辨析。
- **模糊匹配**：README 提到隐藏字段 `sw`（去掉非字母数字后转小写），能让 `long-time`、`longtime`、`long time` 互相命中。
- **实测样例**（摘自 `ecdict.csv`）：
  - `New York` → `纽约`，有音标，无词性。
  - `Microsoft` → `n. (美国)微软公司\n[电] 微软公司`。
  - `Taliban` → `塔利班`。
  - `take off` → `拿掉, 取消, 脱下, …, 起飞, 离开`。
  - `run`：中文释义 6 行（n./vi./vt./a./变形说明/[计]），`collins=5`，`exchange=p:ran/i:running/d:run/0:run/1:d/3:runs/s:runs`。

  可见专有名词和词组也在库里，但只有一个裸译名，没有类型或简介。
- **论文语境的缺口**（实测）：`transformer` → `变压器, 促使变化的人`；`embedding` → `[化] 埋置; 包埋…`；`convolution` 有 `[计] 卷积`；`gradient descent` → `[计] 梯度下降`；`overfitting` → `[数] 过度拟合`；`ablation` → `腐蚀, 切除, 烧蚀`。也就是说，通用词的义项排在计算机义项前面，部分 ML 义项完全缺失。
- **许可**：LICENSE 是 MIT（Copyright (c) 2025 Linwei）。[issue #134「可以商用吗」](https://github.com/skywind3000/ECDICT/issues/134)里有人问能否「用于商业 APP，并随安装包提供离线查词」，作者 skywind3000 答「可以用，没有」（即没有额外要求）。同一帖里也有人指出，中文释义「来源可能很复杂」。README 自述数据来自 EDictAZ.txt、cdict-1.0、网友贡献、爬取的音标等，作者没有说明这些上游的授权。**判断**：自托管站点打包并对外提供 ECDICT，按 MIT 署名即可；如果站点以后商业化，需要知道这层残余风险。
- **体积**：`ecdict.csv` 63 MB。导入 Postgres 后按 `lower(word)` 建索引即可。

### Wiktionary / kaikki.org

- **获取**：[kaikki.org 原始数据页](https://kaikki.org/dictionary/rawdata.html)提供英文版 wiktextract JSONL（2.9 GB gz，2026-10 的 dump，「usually at least once a week」更新）和中文版 `zh-extract.jsonl.gz`（224 MB）。英语页统计有 1,396,111 个不同词形。
- **字段**（[wiktextract README](https://github.com/tatuylonen/wiktextract)）：`word, pos, senses[].glosses, senses[].examples[].text, sounds[].ipa, sounds[].tags, forms[].form/tags, translations[]{lang, code, word, sense, roman}`。
- **中文版实测**（本次下载 `zh-extract`，筛选 `lang_code == "en"`）：97,019 个词条，88,730 个不同的词。词性分布：noun 36,895、unknown 35,716、verb 9,394、name 6,933、adj 5,372、phrase 281。17,482 条有 IPA，9,855 条有例句，25,055 条有词形。以 `perceive` 为例：释义「察覺，發覺；理解；領悟」，IPA 分 RP `/pəˈsiːv/` 和 GA `/pɚˈsiv/`，带 Wikimedia Commons 音频链接，有词形，有 1611 年 KJV 例句（没有中译）。**释义多为繁体，需要用 OpenCC 转成简体**，unknown 词性占三分之一以上。
- **英文版的中文译文**：在 `translations` 中按义项给出（带 `sense` 说明），适合「义项英文 + 中文对应词」，但不是成段的中文释义。中文译文的覆盖面这次没有实测（文件 2.9 GB）。
- **许可**：[Wiktionary:Copyrights](https://en.wiktionary.org/wiki/Wiktionary:Copyrights) 写明是 CC BY-SA 4.0 与 GFDL 双许可，须署名，衍生作品须以相同或兼容的许可发布。wiktextract 代码是 MIT，但这不改变数据本身的许可。**判断**：可以对外提供，但词卡上要有出处链接，导出的词库也要按 BY-SA 共享。这和 ECDICT 的 MIT 能共存，但两者混合后的数据要按 BY-SA 处理。

### WordNet 与中文 WordNet

- WordNet 3.0 许可（[SPDX: WordNet](https://spdx.org/licenses/WordNet.html)、[Debian wnlicens](https://manpages.debian.org/jessie/wordnet/wnlicens.7wn.en.html)）：「for any purpose and without fee or royalty」，条件是保留版权声明和免责声明，且不得用 Princeton 的名字做宣传。ECDICT 的 `definition` 英文释义就来自 WordNet。
- [Open Multilingual Wordnet](https://omwn.org/omw1.html)：Chinese Open Wordnet 有 42,312 个同义词集、61,533 个词、79,809 个义项，许可标为 wordnet；台湾的 Chinese Wordnet 只有 4,913 个同义词集。它们只给出同义词集对应的中文词，没有释义句，只能用于「义项 → 中文对应词」的补全。

### CC-CEDICT（反查）

[MDBG CC-CEDICT 页](https://www.mdbg.net/chinese/dictionary?page=cc-cedict)：125,497 条，CC BY-SA 4.0，行格式为 `繁 简 [pin1 yin1] /英文释义1/英文释义2/`。它是汉→英词典，反查时，英文释义里的单词（如 `to run`、`(of a machine) to operate`）不是规范词头，要靠分词和匹配，噪声大，覆盖面也远不及 ECDICT。**不建议**作为英汉来源，最多用来给中文词补拼音。

### StarDict 词典

StarDict 程序本身是 GPL，但常见的英汉词典包（朗道英汉 langdao-ec-gb、cdict-gb、xdict-ec-gb、oxford-gb 等）只有发行版元数据标为 GPL。Fedora 2008 年审核 [stardict-dic-zh_CN](https://listman.redhat.com/archives/fedora-extras-commits/2008-September/199459.html) 时注明 StarDict 网站「不是可信的许可来源」、LangDao「cannot find licensing」，并把这些词典注释掉。[AUR stardict-langdao-ec-gb](https://aur.archlinux.org/pkgbase/stardict-langdao-ec-gb) 也只是标了 GPL。**判断**：授权不明，不打包。ECDICT 已覆盖 cdict 的内容。

## 二、主流软件的划词展示格式

### Bob（macOS）：插件 API 的 `toDict`

[Bob 插件 TranslateResult 文档](https://bobtranslate.com/plugin/object/translateresult.html)把翻译结果分为两种：`content`（译文段落）和 `toDict`（词典结果），至少要有一种。`toDict` 的结构是 Bob 词典卡片的数据格式：

| 字段 | 含义 |
|---|---|
| `word` | 词或词组（「通常英文查词时有」） |
| `phonetics[]` | `{type: "us"/"uk", value: "ɡʊd", tts}`，美/英音标加发音 |
| `parts[]` | `{part: "n."/"vi.", means: [..]}`，按词性分行的释义 |
| `exchanges[]` | `{name: "比较级", words: [..]}`，词形变化 |
| `relatedWordParts[]` | 相关词（「通常中文查词时有」） |
| `additions[]` | `{name, value}`，例句、记忆技巧等附加信息 |

也就是说，Bob 的单词卡是「词头 → 美/英音标（可发音）→ 词性分行释义 → 词形变化 → 附加信息」，句子只显示译文段落。这和 ECDICT 的字段几乎一一对应：`phonetic` 对应 phonetics，`translation` 拆行对应 parts，`exchange` 对应 exchanges。

### openai-translator（开源，Bob 插件也基于它）

[`src/common/translate.ts`](https://github.com/openai-translator/openai-translator/blob/main/src/common/translate.ts) 用 `Intl.Segmenter` 判断选区是否「只有一个词」（`isAWord`）。根据判断结果，它用三种提示词格式：

- **单词模式**（目标语为中文）：要求给出原形、语种、音标、所有含义（含词性）、至少三条双语例句、词源。输出格式是：
  ```
  <单词>
  [<语种>]· / <音标>
  [<词性缩写>] <中文含义>
  例句：
  <序号><例句>(例句翻译)
  词源：
  <词源>
  ```
- **短中文词组**（少于 5 个字、目标为中文时）：列出 3 种最常用的译法，每种带适用语境、音标、词性和双语例句。
- **句中选词**（有 `selectedWord` 时）：先给音标，再解释这个词在句中的意思、整句的意思、是否属于习语，最后给 3–5 个同义例句。格式是 `<word> · /<音标>/` 加正文。
- **其他**（多词或句子）：直接翻译。

### 有道

[有道智云文本翻译 API 文档](https://ai.youdao.com/DOCSIRMA/html/trans/api/wbfy/index.html)的版本记录显示，v3.0.0（2024-04-22）「下线接口内相关的词典数据内容」。现在翻译接口只返回 `translation` 加 `dict`/`webdict` 两个 deeplink。另据 [Apifox 上的有道智云文档](https://apifox.com/apidoc/docs-site/1204592/doc-1006696)，开通词典资源后，结果附带 `dict` 字段：英文源返回英文释义、中文释义和音标，「单个 query 需是词或短语，整句的 dict 为空」。可见有道也把「词/词组走词典、整句只给译文」作为接口层面的分流。

### 欧路（Eudic）

[Mac App Store 页面](https://apps.apple.com/us/app/eudic-%E6%AC%A7%E8%B7%AF%E8%AF%8D%E5%85%B8/id434350458?mt=12)的官方描述：支持「屏幕取词、划词搜索」，取词结果来自所载词典（「完整收入权威 WordNet 英英词典，包含 10 万条英英解释」、英汉/汉英词典），有「50 万条常用例句库」、同义/反义词库，支持「单词模糊搜索、拼写校正」。「文章、短句翻译」是单独的功能。官方材料没有给出卡片字段的细节，本次没有找到一手截图文档。

### 沉浸式翻译

[官方更新日志](https://immersivetranslate.com/zh-Hans/docs/CHANGELOG/)：

- 1.33.1（2026-09-07）：「【划词翻译】短语和句子弹窗支持自适应尺寸及拖拽调整大小」。
- 同一版：「【划词翻译】支持切换『双语对照』与『仅显示译文』，并记住显示偏好」。
- 1.33.3 之后的版本：「划词翻译支持英语音标、中文拼音、日语假名等多语言发音，**并标注 AI 生成来源**」。

可见它也区分单词弹窗和短语/句子弹窗。单词弹窗的音标可以由 AI 生成，并显式标出来源。

### DeepL

[DeepL Alternatives 功能页](https://www.deepl.com/en/features/alternatives)：在译文里「Click on a word to see alternatives」，可选替代词或整句改写。该功能「supported in all languages except Chinese (Simplified and Traditional)」，API 用户不可用。DeepL 的[功能总览页](https://www.deepl.com/uk/features)提到内置词典可以查看词义、并把替代说法插入译文。DeepL 以整句翻译为主，点词得到的是**替代译法**，不是完整的词典卡，而且中文不支持替代词。（DeepL 帮助中心文章返回 403，没能读到原文。）

### 小结：各软件按选区类别的展示

| 选区 | Bob | openai-translator | 有道 API | 欧路 | 沉浸式翻译 | DeepL |
|---|---|---|---|---|---|---|
| 单词 | 词典卡：美/英音标加发音、词性分行释义、词形、附加 | 原形、音标、词性释义、3 条双语例句、词源 | `dict`：音标、中英释义 | 词典释义、例句、同反义词 | 单词弹窗，音标（可标 AI 生成） | 点词看替代译法（中文不支持） |
| 词组 | 有词条走 `toDict`，否则走译文 | 多词走翻译（中文短词组列 3 种译法） | `dict` 适用于「词或短语」 | 词典词条或短句翻译 | 短语/句子弹窗 | 同上 |
| 专有名词 | 无专门格式 | 无专门格式 | 无 | 词典里的译名 | 无 | 无 |
| 句子 | 只给译文段落 | 直接翻译 | 只给 `translation`，`dict` 为空 | 「短句翻译」 | 双语对照 / 仅译文 | 整句翻译和改写 |

## 三、建议的 Keine 划词格式（供 grilling 用）

数据层建议：**术语库（#239）→ ECDICT → Wiktionary 补充 → 模型兜底**。命中哪一层就在卡片上标出来源，参照沉浸式翻译「标注 AI 生成来源」的做法，并满足 BY-SA 的署名要求。卡片按选区分四种，和现有的选区类别（#233：独立实体 / 上下文概念 / 兼具）对齐：

| 卡片 | 何时用 | 显示内容 | 数据来源 |
|---|---|---|---|
| **单词卡** | 选中单个词（可用 `Intl.Segmenter` 判断，同 openai-translator） | 词头（变形时显示「← 原形 perceive」，用 `lemma.en.txt` 或 `exchange` 的 `0:` 还原）、音标（ECDICT 只有一种；有 Wiktionary 时分英/美）、发音按钮、**本句义项**（模型从下面的释义里选，或补一条，放在最上方）、词性分行释义（ECDICT `translation` 按行拆，领域标签 `[计]` 优先排序）、词形变化（`exchange`）、可选的词频或考试标签 | 术语库命中时术语译名置顶，其余用 ECDICT，例句和英美音标取 Wiktionary |
| **词组卡** | 多个词，且在 ECDICT 或术语库里能命中（ECDICT 有 36.6 万条词组；可用 `sw` 做模糊匹配） | 词组、释义行、本句含义 | ECDICT 或术语库；查不到时降级为句子卡 |
| **专有名词卡** | 选区类别是独立实体（模型已能判断） | 中文通行译名（或标「通常不译」）、类别（公司、模型、数据集、人物、会议…）、一句话简介。不显示音标和词形 | 术语库 → ECDICT 的裸译名（如 `Microsoft` → 微软公司）→ 模型（可联网核实） |
| **句子卡** | 词典查不到的多词选区 | 译文；可切换双语对照或仅译文（同沉浸式翻译）；可选「句中关键词」展开（同 openai-translator 的句中选词模式） | 模型翻译；全文已有译文时直接取对应句 |

需要拍板的问题：

1. 是否接受 Wiktionary 的 BY-SA 义务？如果不接受，只用 ECDICT（MIT），就没有例句，也不分英美音标。
2. 「本句义项」是每次都调用模型（要扣积分），还是只在用户点击后才生成？
3. 专有名词卡和现有探索里的「概念解释」是什么关系：只给译名和简介，详细内容留给探索？
4. ECDICT 的 `[网络]` 释义（42,042 条）质量参差，要不要过滤或降权？

## 来源

- ECDICT 仓库与 README：https://github.com/skywind3000/ECDICT ；`ecdict.csv` 实测（2026-12-01 下载）
- ECDICT issue #134「可以商用吗」：https://github.com/skywind3000/ECDICT/issues/134
- kaikki.org 原始数据：https://kaikki.org/dictionary/rawdata.html ；英语页：https://kaikki.org/dictionary/English/index.html ；`zh-extract.jsonl.gz` 实测
- wiktextract README：https://github.com/tatuylonen/wiktextract
- Wiktionary 版权：https://en.wiktionary.org/wiki/Wiktionary:Copyrights
- WordNet 许可：https://spdx.org/licenses/WordNet.html ，https://manpages.debian.org/jessie/wordnet/wnlicens.7wn.en.html
- Open Multilingual Wordnet：https://omwn.org/omw1.html
- CC-CEDICT：https://www.mdbg.net/chinese/dictionary?page=cc-cedict ，https://cc-cedict.org/wiki/
- Fedora stardict-dic-zh_CN 审核记录：https://listman.redhat.com/archives/fedora-extras-commits/2008-September/199459.html
- Bob 插件 TranslateResult：https://bobtranslate.com/plugin/object/translateresult.html
- openai-translator `translate.ts`：https://github.com/openai-translator/openai-translator/blob/main/src/common/translate.ts
- 有道智云文本翻译 API：https://ai.youdao.com/DOCSIRMA/html/trans/api/wbfy/index.html ；Apifox 文档：https://apifox.com/apidoc/docs-site/1204592/doc-1006696
- 欧路词典 Mac App Store：https://apps.apple.com/us/app/eudic-%E6%AC%A7%E8%B7%AF%E8%AF%8D%E5%85%B8/id434350458?mt=12
- 沉浸式翻译更新日志：https://immersivetranslate.com/zh-Hans/docs/CHANGELOG/
- DeepL Alternatives：https://www.deepl.com/en/features/alternatives ；功能页：https://www.deepl.com/uk/features
