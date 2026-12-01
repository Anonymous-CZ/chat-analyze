// 常见服务商的预设：地址与模型名按各家官方文档填写，落到表单后仍可自由修改。
// 数据参考 wechatDataBackup 项目（同源功能），改这里就等于改设置页的「预设」下拉。

export interface ProviderPreset {
  label: string;
  baseUrl: string;
  model: string;
  models: string[];
  doc: string;
  note: string;
  /** 上下文窗口（token），按官方文档填写；0 表示未知 */
  contextWindow: number;
}

export const providerPresets: ProviderPreset[] = [
  {
    label: "DeepSeek",
    baseUrl: "https://api.deepseek.com",
    model: "deepseek-flash",
    models: ["deepseek-flash", "deepseek-v4-pro"],
    doc: "https://api-docs.deepseek.com/zh-cn/",
    note: "官方 base_url 不带 /v1（带也能用）；模型名以文档为准，旧名是否仍可路由请用「拉取列表」确认。",
    contextWindow: 128000,
  },
  {
    label: "商汤 SenseNova",
    baseUrl: "https://token.sensenova.cn/v1",
    model: "sensenova-6.8-flash-lite",
    models: [
      "sensenova-6.8-flash-lite",
      "sensenova-6.8-flash",
      "sensenova-u1.5-lite",
      "deepseek-flash",
      "glm-5.3",
      "kimi-k3",
    ],
    doc: "https://platform.sensenova.cn/docs",
    note: "platform.sensenova.cn 签发的 Key 走 token.sensenova.cn/v1（该端点同时代理 deepseek/glm/kimi）。免费额度通常只覆盖自研 sensenova-* 模型。",
    contextWindow: 128000,
  },
  {
    label: "Moonshot (Kimi)",
    baseUrl: "https://api.moonshot.cn/v1",
    model: "kimi-k3.1-pro",
    models: ["kimi-k3.1-pro", "kimi-k3.1-pro-highspeed", "kimi-k3", "kimi-k2.6"],
    doc: "https://platform.moonshot.cn/docs/api/chat",
    note: "kimi-k3.1-pro 是文档默认模型；moonshot-v1-* 旧系列已从新文档移除。",
    contextWindow: 128000,
  },
  {
    label: "智谱 GLM",
    baseUrl: "https://open.bigmodel.cn/api/paas/v4",
    model: "glm-5.3",
    models: ["glm-5.3", "glm-5.2", "glm-5.3-flash"],
    doc: "https://docs.bigmodel.cn/cn/guide/develop/openai/introduction",
    note: "temperature 不能设为 0；推理模型可能要求额外的 thinking 参数。",
    contextWindow: 128000,
  },
  {
    label: "通义千问（百炼）",
    baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    model: "qwen-plus",
    models: ["qwen-plus", "qwen-max", "qwen-long"],
    doc: "https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope",
    note: "官方建议改用业务空间专属域名；Key 按地域绑定，跨地域会 401。",
    contextWindow: 131072,
  },
  {
    label: "OpenAI",
    baseUrl: "https://api.openai.com/v1",
    model: "gpt-4.1-mini",
    models: ["gpt-4.1-mini", "gpt-4.1", "gpt-4o-mini"],
    doc: "https://platform.openai.com/docs/models",
    note: "模型迭代快，建议点「拉取列表」取当前可用清单后再选；gpt-4.1 系列上下文 1M。",
    contextWindow: 1000000,
  },
  {
    label: "OpenRouter",
    baseUrl: "https://openrouter.ai/api/v1",
    model: "openai/gpt-4o-mini",
    models: ["openai/gpt-4o-mini", "anthropic/claude-3.5-sonnet", "google/gemini-2.0-flash-001"],
    doc: "https://openrouter.ai/docs",
    note: "聚合平台，模型名是「厂商/模型」形式，最稳妥是点「拉取列表」；上下文窗口随所选模型变化，可自行填。",
    contextWindow: 128000,
  },
  {
    label: "Dyson Sphere Plan（shiruihua 中转）",
    baseUrl: "https://openai.shiruihua.cn/v1",
    model: "deepseek-v4.1-flash",
    models: ["deepseek-v4.1-flash", "qwen3.5-9b", "gemini-3.8-flash"],
    doc: "https://openai.shiruihua.cn/pricing",
    note: "New API 聚合网关（站点名 Dyson Sphere Plan）。/pricing 需登录才显示完整模型与倍率；填好 Key 后点「拉取列表」拿当前真实清单，上面三个来自其公开榜单，仅供起步。",
    contextWindow: 128000,
  },
  {
    label: "Ollama（本地）",
    baseUrl: "http://127.0.0.1:11434/v1",
    model: "qwen2.5:7b",
    models: ["qwen2.5:7b", "qwen2.5:14b", "llama3.1:8b"],
    doc: "https://github.com/ollama/ollama/blob/main/docs/openai.md",
    note: "本地服务不需要 API Key（留空即可）；先用 ollama pull 拉好模型，地址端口按实际填写。",
    contextWindow: 32000,
  },
];

/** 思考强度：空串表示不传 reasoning_effort，避免不支持该参数的服务商直接报错。 */
export const reasoningOptions = [
  { key: "", label: "默认（不传）" },
  { key: "low", label: "低" },
  { key: "medium", label: "中" },
  { key: "high", label: "高" },
] as const;
