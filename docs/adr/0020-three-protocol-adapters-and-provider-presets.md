# 三个原生协议适配器加多服务商预设，模型能力声明驱动个人开关

[ADR 0008](0008-assistant-loop-in-process.md) 与选型二原本只原生实现 OpenAI Chat Completions 和 Anthropic Messages 两个适配器，且预设仅含 DeepSeek，思考开关由管理员按轮次静态配置。随着分析、问询和探索对话的联网与思考开关下放给个人控制，且需要原生支持主流服务商（DeepSeek、OpenAI、Anthropic、Gemini、GLM、Kimi、MiniMax、Qwen）的官方推荐协议与思考切换，我们新增 **OpenAI Responses API** 作为第三个原生协议适配器（支持原生思考切换与可共存的 `web_search` 路线），并把 8 家主流服务商与自定义入口做成图形化预设和规则表，按各家官方文档推荐协议、默认地址、思考参数及主流模型默认元数据（上下文、最大输出、联网路线、支持思考、参考费率）吸收差异，管理员和个人自带模型共用同一套协议与预设体系。管理员页允许单次从上游拉取模型列表并批量创建多条 `site_models` 记录（默认按 `供应商/模型名` 命名），每条模型记录自身是否支持思考与可用联网路线；分析和探索对话的思考开关从管理员轮次页移出，由用户个人配置与对话输入框旁实时开关控制，当前生效模型不支持对应能力时界面禁用。

## Considered Options

- **继续只保留两个适配器（Chat Completions + Anthropic），OpenAI 也只走 Chat Completions**：无法使用 OpenAI Responses API 的原生 `web_search` 与官方推荐的推理回传协议。
- **为 8 家服务商分别引入官方 SDK 或独立适配器**：依赖和适配器数量线性膨胀，绝大多数国产与兼容服务商本质上只是同一协议下的参数规则差异。
- **把 `site_models` 改造成「渠道 → 多模型」两级数据表**：需要重构轮次绑定、费率和用量统计模型；批量添加仍落成逐模型记录，既减少重复填表，又保留逐模型独立费率与能力配置。

## Consequences

- 选型二中「仅两个原生适配器」的结论演进为三个（OpenAI Chat Completions、OpenAI Responses API、Anthropic Messages）；`site_models` 与 `own_models` 同步支持三套协议和 `supports_thinking` 能力标记。
- 轮次页仅保留探索报告、概念索引、论文翻译的管理员思考开关；站点后台论文初评固定关闭思考。
- 个人自带模型复用同一套服务商预设、模型拉取与能力校验，保持单模型配置且隐藏费率字段。
