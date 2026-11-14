// 设置页面：模型、接口协议、接口地址、API key、思考强度、最大输出、上下文窗口。
//
// 和对话不一样，设置不走事件流：GET /api/settings 读，PUT /api/settings 存，存完用响应刷新表单。
// API key 只发不收：服务器只告诉我们"有没有 key、首尾几位"，输入框留空表示不改。

import { useEffect, useState } from "react";
import { api, type Settings, type SettingsUpdate, type ThinkingLevel } from "../api";
import { Icon } from "./Icon";

const THINKING: { value: ThinkingLevel; label: string }[] = [
  { value: "off", label: "关闭" },
  { value: "low", label: "低（low）" },
  { value: "medium", label: "中（medium）" },
  { value: "high", label: "高（high）" },
  { value: "xhigh", label: "很高（xhigh）" },
];

// 两种线上协议。goPi 没有厂商目录：任何兼容端点都可以，只要它说这两种协议之一。
// path 是请求发到的路径（拼在接口地址后面），bases 是接口地址的候选值（只是建议）。
const APIS: Record<string, { label: string; path: string; bases: string[] }> = {
  "anthropic-messages": { label: "Anthropic Messages", path: "/v1/messages", bases: ["https://api.anthropic.com", "https://api.deepseek.com/anthropic"] },
  "openai-responses": { label: "OpenAI Responses", path: "/responses", bases: ["https://api.openai.com/v1", "https://api.deepseek.com"] },
};

// 输入框的候选值：只是建议，可以填任何兼容的模型。
const MODEL_SUGGESTIONS = ["claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "deepseek-flash", "gpt-6"];

const KEY_SOURCE: Record<string, string> = { file: "设置文件", env: "环境变量 ANTHROPIC_API_KEY", flag: "命令行" };

type Form = { model: string; api: string; baseUrl: string; apiKey: string; thinkingLevel: ThinkingLevel; maxTokens: string; contextWindow: string };

function toForm(s: Settings): Form {
  return { model: s.model, api: s.api, baseUrl: s.baseUrl, apiKey: "", thinkingLevel: s.thinkingLevel, maxTokens: String(s.maxTokens), contextWindow: String(s.contextWindow) };
}

export function SettingsPage({ demo, onSaved, onClose }: { demo?: boolean; onSaved: () => void; onClose: () => void }) {
  const [saved, setSaved] = useState<Settings>();
  const [form, setForm] = useState<Form>();
  const [status, setStatus] = useState<{ kind: "ok" | "error"; text: string }>();
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    api
      .settings()
      .then((s) => {
        setSaved(s);
        setForm(toForm(s));
      })
      .catch((e) => setStatus({ kind: "error", text: e instanceof Error ? e.message : String(e) }));
  }, []);

  if (!form || !saved) {
    return (
      <div className="settings">
        <div className="settings-inner">{status ? <p className="settings-status error">{status.text}</p> : <p className="settings-hint">加载中…</p>}</div>
      </div>
    );
  }

  const set = <K extends keyof Form>(k: K, v: Form[K]) => {
    setForm({ ...form, [k]: v });
    setStatus(undefined);
  };

  // 只提交和已保存的值不同的字段：没动过的字段继续跟随环境变量或命令行。
  const changes = (): SettingsUpdate => {
    const u: SettingsUpdate = {};
    if (form.model.trim() !== saved.model) u.model = form.model;
    if (form.api !== saved.api) u.api = form.api;
    if (form.baseUrl.trim() !== saved.baseUrl) u.baseUrl = form.baseUrl;
    if (form.thinkingLevel !== saved.thinkingLevel) u.thinkingLevel = form.thinkingLevel;
    if (Number(form.maxTokens) !== saved.maxTokens) u.maxTokens = Number(form.maxTokens);
    if (Number(form.contextWindow) !== saved.contextWindow) u.contextWindow = Number(form.contextWindow);
    if (form.apiKey.trim()) u.apiKey = form.apiKey;
    return u;
  };
  const dirty = Object.keys(changes()).length > 0;

  const save = async (u: SettingsUpdate, okText: string) => {
    setBusy(true);
    try {
      const s = await api.saveSettings(u);
      setSaved(s);
      setForm(toForm(s)); // 清掉输入框里的 key：存好之后，页面上不再留着它
      setStatus({ kind: "ok", text: okText });
      onSaved();
    } catch (e) {
      setStatus({ kind: "error", text: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const keyPlaceholder = saved.hasApiKey ? `已有 ${saved.apiKeyHint ?? ""}，留空表示不修改` : "还没有 key，粘贴到这里";

  return (
    <div className="settings">
      {/* noValidate：不用浏览器自带的校验气泡，统一由服务器校验（config.Settings.Validate），错误显示在保存按钮旁边。 */}
      <form
        className="settings-inner"
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          if (dirty && !busy) save(changes(), "已保存，从下一条消息起生效。");
        }}
      >
        <h2>模型设置</h2>
        <p className="settings-hint">
          所有会话共用这一份设置。修改从下一条消息起生效，正在运行的回复不受影响。
          {demo && <strong> 现在是演示模式（-demo），对话用的是内置的假模型，这里的设置要在正常模式下才会用到。</strong>}
        </p>

        <div className="field">
          <label htmlFor="set-model">模型 ID</label>
          <input id="set-model" list="model-suggestions" value={form.model} onChange={(e) => set("model", e.target.value)} spellCheck={false} autoComplete="off" />
          <datalist id="model-suggestions">{MODEL_SUGGESTIONS.map((m) => <option key={m} value={m} />)}</datalist>
          <span className="field-help">发给接口的 model 字段，例如 claude-opus-5-5 或 deepseek-flash。</span>
        </div>

        <div className="field">
          <label htmlFor="set-api">接口协议</label>
          <select
            id="set-api"
            value={form.api}
            onChange={(e) => {
              // 换协议时，如果接口地址还是旧协议的某个候选值，顺手换成新协议对应的那个（同一家厂商的放在同一个位置）。
              const prev = APIS[form.api]?.bases.indexOf(form.baseUrl.replace(/\/+$/, "")) ?? -1;
              const next = APIS[e.target.value];
              setForm({ ...form, api: e.target.value, baseUrl: prev >= 0 && next ? next.bases[prev] : form.baseUrl });
              setStatus(undefined);
            }}
          >
            {Object.entries(APIS).map(([id, a]) => <option key={id} value={id}>{a.label}</option>)}
          </select>
          <span className="field-help">会话中途可以换：旧回复里别的协议、别的模型才认得的部分（思考的签名、推理 item）会在发送前去掉。</span>
        </div>

        <div className="field">
          <label htmlFor="set-base">接口地址</label>
          <input id="set-base" list="base-suggestions" value={form.baseUrl} onChange={(e) => set("baseUrl", e.target.value)} spellCheck={false} autoComplete="off" />
          <datalist id="base-suggestions">{(APIS[form.api]?.bases ?? []).map((u) => <option key={u} value={u} />)}</datalist>
          <span className="field-help">请求发到 <code>{(form.baseUrl || "…").replace(/\/+$/, "")}{APIS[form.api]?.path ?? ""}</code>。</span>
        </div>

        <div className="field">
          <label htmlFor="set-key">API key</label>
          <div className="field-row">
            <input id="set-key" type="password" value={form.apiKey} placeholder={keyPlaceholder} onChange={(e) => set("apiKey", e.target.value)} autoComplete="new-password" spellCheck={false} />
            {saved.apiKeySource === "file" && (
              <button className="btn" type="button" disabled={busy} onClick={() => save({ clearApiKey: true }, "已删除设置文件里的 key。")}>
                删除已保存的 key
              </button>
            )}
          </div>
          <span className="field-help">
            {saved.hasApiKey ? <>当前的 key 来自{KEY_SOURCE[saved.apiKeySource ?? ""] ?? "未知来源"}。</> : <>没有 key 时发消息会直接失败。</>}
            {" "}填写后保存在本机的设置文件里，不会显示在页面上，也不会写进仓库。
          </span>
        </div>

        <div className="field-pair">
          <div className="field">
            <label htmlFor="set-thinking">思考强度</label>
            <select id="set-thinking" value={form.thinkingLevel} onChange={(e) => set("thinkingLevel", e.target.value as ThinkingLevel)}>
              {THINKING.map((t) => <option key={t.value} value={t.value}>{t.label}</option>)}
            </select>
          </div>
          <div className="field">
            <label htmlFor="set-max">最大输出 token</label>
            <input id="set-max" type="number" min={256} max={1000000} value={form.maxTokens} onChange={(e) => set("maxTokens", e.target.value)} />
          </div>
        </div>

        <div className="field">
          <label htmlFor="set-window">上下文窗口（token）</label>
          <input id="set-window" type="number" min={4096} value={form.contextWindow} onChange={(e) => set("contextWindow", e.target.value)} />
          <span className="field-help">
            空闲的上下文少于 16384 token 时自动压缩：较早的对话由模型总结成一段摘要。Claude 是 200000，DeepSeek 等模型的窗口更大，按服务商的文档填写。
          </span>
        </div>

        <div className="settings-actions">
          <button className="btn primary" type="submit" disabled={!dirty || busy}>
            <Icon name="check" /> 保存
          </button>
          <button className="btn" type="button" onClick={() => { setForm(toForm(saved)); setStatus(undefined); }} disabled={!dirty || busy}>
            还原
          </button>
          <button className="btn" type="button" onClick={onClose}>
            返回对话
          </button>
          {status && <span className={`settings-status ${status.kind}`} role="status">{status.text}</span>}
        </div>

        <p className="settings-path">
          设置文件：<code>{saved.path}</code>
          <br />
          优先级：启动 gopi 时命令行上写的参数 &gt; 设置文件 &gt; 环境变量 &gt; 默认值。
        </p>
      </form>
    </div>
  );
}
