use gpui_kit::component::input::{Input, InputState};
use gpui_kit::prelude::FluentBuilder as _;
use gpui_kit::*;
use serde_json::{Map, Value, json};

use crate::app::{DesktopApp, Pending, Status, View, Workspace};
use crate::scale::{CONTROL_SM, ROW, TextScale as _};
use crate::ui::{
    ACCENT, ACCENT_FG, BORDER, DANGER, FAINT, HOVER, MUTED, OK, PANEL, Removal, SELECTED, SIDEBAR,
    TEXT, WARN, ghost, primary, status_dot, tint,
};

#[derive(Clone, Copy, Debug, PartialEq, Default)]
pub enum Tab {
    #[default]
    Providers,
    Chat,
    Workspaces,
    General,
}

impl Tab {
    pub fn from_name(name: &str) -> Tab {
        match name {
            "chat" => Tab::Chat,
            "workspaces" => Tab::Workspaces,
            "general" => Tab::General,
            _ => Tab::Providers,
        }
    }

    const ALL: [Tab; 4] = [Tab::Providers, Tab::Chat, Tab::Workspaces, Tab::General];

    fn label(self) -> &'static str {
        match self {
            Tab::Providers => "模型服务商",
            Tab::Chat => "对话",
            Tab::Workspaces => "工作区",
            Tab::General => "通用",
        }
    }

    fn stored(self) -> &'static str {
        match self {
            Tab::Providers | Tab::Chat => {
                "存在 gopi 的 settings.json，所有工作区共用；正在运行的会话从下一条消息起生效。"
            }
            Tab::Workspaces | Tab::General => "存在桌面端的 desktop.json。",
        }
    }
}

#[derive(Clone, Debug)]
pub enum SettingsReply {
    Load,
    Prompts,
    Defaults,
    Saved,
    Deleted,
    Discovered(EntityId),
}

#[derive(Default)]
pub struct SettingsState {
    pub tab: Tab,
    pub data: Option<Value>,
    pub prompts: Option<Result<Value, String>>,
    pub error: Option<String>,
    pub notice: Option<String>,
    pub editor: Option<Editor>,
    pub confirm_delete: Option<String>,
}

pub struct Editor {
    pub id: Option<String>,
    pub id_input: Entity<InputState>,
    pub name: Entity<InputState>,
    pub base_url: Entity<InputState>,
    pub api_key: Entity<InputState>,
    pub api: String,
    pub key_label: String,
    pub models: Vec<ModelRow>,
    pub discovered: Vec<Value>,
}

pub struct ModelRow {
    pub id: Entity<InputState>,
    pub window: Entity<InputState>,
    pub reasoning: bool,
    pub images: bool,
    pub extra: Value,
}

fn model_supports_images(m: &Value) -> bool {
    match m["input"].as_array() {
        Some(inputs) if !inputs.is_empty() => inputs.iter().any(|v| v.as_str() == Some("image")),
        _ => true,
    }
}

fn model_input_types(images: bool) -> Value {
    if images {
        json!(["text", "image"])
    } else {
        json!(["text"])
    }
}

const API_TYPES: [(&str, &str); 2] = [
    ("anthropic-messages", "Anthropic Messages"),
    ("openai-responses", "OpenAI Responses"),
];

fn text_input(
    window: &mut Window,
    cx: &mut App,
    value: &str,
    placeholder: &str,
) -> Entity<InputState> {
    let (value, placeholder) = (value.to_string(), placeholder.to_string());
    cx.new(|cx| {
        InputState::new(window, cx)
            .default_value(value)
            .placeholder(placeholder)
    })
}

impl ModelRow {
    fn new(window: &mut Window, cx: &mut App, m: &Value) -> Self {
        let window_text = match m["contextWindow"].as_u64() {
            Some(n) if n > 0 => n.to_string(),
            _ => String::new(),
        };
        ModelRow {
            id: text_input(window, cx, m["id"].as_str().unwrap_or(""), "模型 ID"),
            window: text_input(window, cx, &window_text, "128000"),
            reasoning: m["reasoning"].as_bool().unwrap_or(false),
            images: model_supports_images(m),
            extra: m.clone(),
        }
    }
}

fn switch(id: impl Into<ElementId>, on: bool) -> Stateful<Div> {
    div()
        .id(id)
        .flex_shrink_0()
        .w(rems(2.))
        .h(rems(1.125))
        .p(px(2.))
        .rounded_full()
        .cursor_pointer()
        .flex()
        .when(on, |d| d.justify_end())
        .bg(rgb(if on { ACCENT } else { HOVER }))
        .border_1()
        .border_color(rgb(if on { ACCENT } else { BORDER }))
        .child(
            div()
                .size(rems(0.75))
                .rounded_full()
                .bg(rgb(if on { ACCENT_FG } else { MUTED })),
        )
}

fn segment(id: impl Into<ElementId>, label: impl Into<SharedString>, on: bool) -> Stateful<Div> {
    div()
        .id(id)
        .flex()
        .items_center()
        .min_h(CONTROL_SM)
        .px_3()
        .rounded_md()
        .text_label()
        .cursor_pointer()
        .when(on, |d| d.bg(rgb(SELECTED)).text_color(rgb(TEXT)))
        .when(!on, |d| {
            d.text_color(rgb(MUTED)).hover(|s| s.text_color(rgb(TEXT)))
        })
        .child(label.into())
}

fn segments() -> Div {
    div()
        .flex()
        .gap_0p5()
        .p_0p5()
        .rounded_lg()
        .border_1()
        .border_color(rgb(BORDER))
}

fn field(label: &'static str, control: impl IntoElement) -> Div {
    div()
        .flex()
        .flex_col()
        .gap_1()
        .child(div().text_label().text_color(rgb(MUTED)).child(label))
        .child(control)
}

fn section(title: &'static str) -> Div {
    div()
        .flex()
        .flex_col()
        .gap_2()
        .child(div().font_weight(FontWeight::SEMIBOLD).child(title))
}

fn switch_row(title: &'static str, desc: &'static str, toggle: impl IntoElement) -> Div {
    div()
        .flex()
        .items_center()
        .gap_4()
        .px_3()
        .py_2()
        .rounded_md()
        .bg(rgb(PANEL))
        .child(
            div()
                .flex_1()
                .min_w_0()
                .flex()
                .flex_col()
                .gap_0p5()
                .child(title)
                .child(div().text_label().text_color(rgb(MUTED)).child(desc)),
        )
        .child(toggle)
}

fn status_text(w: &Workspace) -> (u32, &'static str) {
    match &w.status {
        Status::Ready if w.view.running => (OK, "运行中"),
        Status::Ready => (OK, "已启动"),
        Status::Starting => (WARN, "启动中"),
        Status::Stopped => (FAINT, "未启动"),
        Status::Missing => (DANGER, "找不到文件夹"),
        Status::Failed(_) => (DANGER, "已退出"),
    }
}

impl DesktopApp {
    fn settings_ws(&self) -> Option<u64> {
        let ready = |w: &&Workspace| w.status == Status::Ready && w.has_process();
        self.current_ws()
            .filter(ready)
            .or_else(|| self.workspaces.iter().find(ready))
            .map(|w| w.id)
    }

    fn send_settings(&mut self, ty: &str, fields: Value, reply: SettingsReply) -> bool {
        let Some(id) = self.settings_ws() else {
            let starting = self.workspaces.iter().any(|w| w.status == Status::Starting);
            self.settings.error = if starting {
                None
            } else {
                Some("请先添加或打开一个可用的工作区，再读取模型和对话设置。".into())
            };
            return false;
        };
        self.settings.error = None;
        self.send(id, ty, fields, Pending::Settings(reply));
        true
    }

    pub fn open_settings(&mut self, cx: &mut Context<Self>) {
        self.view = View::Settings;
        self.menu = None;
        self.settings.notice = None;
        if self.settings_ws().is_none()
            && let Some(id) = self.current
        {
            self.start(id, cx);
        }
        self.load_settings();
    }

    pub fn load_settings(&mut self) {
        if self.send_settings("get_settings", Value::Null, SettingsReply::Load) {
            self.send_settings("list_system_prompts", Value::Null, SettingsReply::Prompts);
        }
    }

    pub(crate) fn on_settings_reply(
        &mut self,
        reply: SettingsReply,
        success: bool,
        data: Value,
        error: Option<String>,
    ) {
        let error = error.map(|e| {
            if e.starts_with("Unknown command:") {
                format!("{e}。当前 gopi 后端版本过旧，请更新配套程序或检查 GOPI_BIN。")
            } else {
                e
            }
        });
        if matches!(reply, SettingsReply::Prompts) {
            self.settings.prompts = Some(if success {
                Ok(data)
            } else {
                Err(error.unwrap_or_else(|| "读取系统提示词预设失败。".into()))
            });
            return;
        }
        if let SettingsReply::Discovered(id) = &reply
            && self
                .settings
                .editor
                .as_ref()
                .map(|ed| ed.id_input.entity_id())
                != Some(*id)
        {
            return;
        }
        if !success {
            self.settings.notice = None;
            self.settings.error = Some(error.unwrap_or_else(|| "操作失败".into()));
            return;
        }
        match reply {
            SettingsReply::Load => self.settings.data = Some(data),
            SettingsReply::Prompts => unreachable!(),
            SettingsReply::Defaults => {
                self.settings.data = Some(data);
                self.refresh_preferences(false);
            }
            SettingsReply::Saved | SettingsReply::Deleted => {
                self.settings.notice = Some(if matches!(reply, SettingsReply::Saved) {
                    "已保存。".into()
                } else {
                    "已删除。".into()
                });
                self.settings.data = Some(data);
                self.settings.editor = None;
                self.settings.confirm_delete = None;
                self.refresh_preferences(true);
            }
            SettingsReply::Discovered(_) => {
                if let Some(ed) = self.settings.editor.as_mut() {
                    ed.discovered = data["models"].as_array().cloned().unwrap_or_default();
                    if ed.discovered.is_empty() {
                        self.settings.notice = Some("接口没有返回模型。".into());
                    }
                }
            }
        }
    }

    fn set_defaults(&mut self, defaults: Value) {
        self.settings.notice = None;
        self.send_settings(
            "set_defaults",
            json!({ "defaults": defaults }),
            SettingsReply::Defaults,
        );
    }

    fn edit_provider(&mut self, p: Option<Value>, window: &mut Window, cx: &mut Context<Self>) {
        let p = p.unwrap_or(Value::Null);
        let key_label = if let Some(env) = p["apiKeyEnv"].as_str() {
            format!("现在读环境变量 ${env}；留空保持不变")
        } else if let Some(hint) = p["apiKeyHint"].as_str() {
            format!("已保存：{hint}；留空保持不变")
        } else if p.is_null() {
            "可以写 $变量名，用的时候从环境变量读".into()
        } else {
            "还没有 key".into()
        };
        let models = p["models"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|m| ModelRow::new(window, cx, m))
            .collect();
        self.settings.notice = None;
        self.settings.confirm_delete = None;
        self.settings.editor = Some(Editor {
            id: p["id"].as_str().map(str::to_string),
            id_input: text_input(window, cx, "", "例如 deepseek（小写字母、数字、- 和 _）"),
            name: text_input(window, cx, p["name"].as_str().unwrap_or(""), "显示名称"),
            base_url: text_input(
                window,
                cx,
                p["baseUrl"].as_str().unwrap_or(""),
                "https://api.example.com",
            ),
            api_key: cx.new(|cx| {
                InputState::new(window, cx)
                    .masked(true)
                    .placeholder("sk-… 或 $ENV_NAME")
            }),
            api: p["api"]
                .as_str()
                .unwrap_or("anthropic-messages")
                .to_string(),
            key_label,
            models,
            discovered: Vec::new(),
        });
    }

    fn save_provider(&mut self, cx: &mut Context<Self>) {
        let Some(ed) = self.settings.editor.as_ref() else {
            return;
        };
        let id = match &ed.id {
            Some(id) => id.clone(),
            None => ed.id_input.read(cx).value().trim().to_string(),
        };
        if id.is_empty()
            || !id
                .chars()
                .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '-' || c == '_')
        {
            self.settings.error =
                Some("服务商 ID 只能用小写字母、数字、- 和 _，而且不能为空。".into());
            return;
        }
        let mut models = Vec::new();
        for row in &ed.models {
            let mid = row.id.read(cx).value().trim().to_string();
            if mid.is_empty() {
                continue;
            }
            let mut m = row.extra.as_object().cloned().unwrap_or_else(Map::new);
            m.insert("id".into(), json!(mid));
            match row.window.read(cx).value().trim().parse::<u64>() {
                Ok(n) if n > 0 => {
                    m.insert("contextWindow".into(), json!(n));
                }
                _ if row.window.read(cx).value().trim().is_empty() => {
                    m.remove("contextWindow");
                }
                _ => {
                    self.settings.error = Some(format!(
                        "模型 {mid} 的上下文窗口必须是正整数，或留空使用默认值。"
                    ));
                    return;
                }
            }
            m.insert("reasoning".into(), json!(row.reasoning));
            m.insert("input".into(), model_input_types(row.images));
            models.push(Value::Object(m));
        }
        let update = json!({
            "name": ed.name.read(cx).value().trim(),
            "api": ed.api,
            "baseUrl": ed.base_url.read(cx).value().trim(),
            "apiKey": ed.api_key.read(cx).value().trim(),
            "models": models,
        });
        self.settings.notice = None;
        self.send_settings(
            "put_provider",
            json!({ "providerId": id, "providerUpdate": update }),
            SettingsReply::Saved,
        );
    }

    fn discovering(&self, ed: &Editor) -> bool {
        self.workspaces
            .iter()
            .any(|w| w.discovering(ed.id_input.entity_id()))
    }

    fn discover(&mut self, cx: &mut Context<Self>) {
        let Some(ed) = self.settings.editor.as_ref() else {
            return;
        };
        if self.discovering(ed) {
            return;
        }
        let editor = ed.id_input.entity_id();
        let fields = json!({
            "providerId": ed.id.clone().unwrap_or_default(),
            "api": ed.api,
            "baseUrl": ed.base_url.read(cx).value().trim(),
            "apiKey": ed.api_key.read(cx).value().trim(),
        });
        self.settings.notice = None;
        self.send_settings("discover_models", fields, SettingsReply::Discovered(editor));
    }

    fn delete_provider(&mut self, id: String) {
        if self.settings.confirm_delete.as_deref() == Some(id.as_str()) {
            self.send_settings(
                "delete_provider",
                json!({ "providerId": id }),
                SettingsReply::Deleted,
            );
        } else {
            self.settings.confirm_delete = Some(id);
        }
    }

    pub fn render_settings(&mut self, window: &mut Window, cx: &mut Context<Self>) -> AnyElement {
        if let Some(ed) = self.settings.editor.as_mut()
            && !ed.discovered.is_empty()
        {
            let found = std::mem::take(&mut ed.discovered);
            let have: Vec<String> = ed
                .models
                .iter()
                .map(|r| r.id.read(cx).value().to_string())
                .collect();
            let mut added = 0;
            for m in found {
                let mid = m["id"].as_str().unwrap_or("");
                if mid.is_empty() || have.iter().any(|h| h == mid) {
                    continue;
                }
                ed.models.push(ModelRow::new(window, cx, &m));
                added += 1;
            }
            self.settings.notice = Some(format!("从接口找到 {added} 个新模型，保存后生效。"));
        }

        let tab = self.settings.tab;
        let mut nav = div()
            .w(px(self.metrics.sidebar))
            .h_full()
            .flex_shrink_0()
            .flex()
            .flex_col()
            .gap_0p5()
            .px_3()
            .py_3()
            .bg(rgb(SIDEBAR))
            .border_r_1()
            .border_color(rgb(BORDER))
            .child(
                crate::ui::ghost_icon(
                    "settings-back",
                    gpui_kit::assets::IconName::ArrowLeft,
                    "返回对话",
                )
                .px_3()
                .mb_2()
                .on_click(cx.listener(|this, _, _, cx| {
                    this.view = View::Chat;
                    cx.notify();
                })),
            );
        for t in Tab::ALL {
            nav = nav.child(
                div()
                    .id(SharedString::from(format!("tab-{}", t.label())))
                    .flex()
                    .items_center()
                    .min_h(ROW)
                    .px_3()
                    .rounded_md()
                    .cursor_pointer()
                    .when(t == tab, |d| {
                        d.bg(rgb(SELECTED)).font_weight(FontWeight::MEDIUM)
                    })
                    .when(t != tab, |d| {
                        d.text_color(rgb(MUTED))
                            .hover(|s| s.bg(rgb(HOVER)).text_color(rgb(TEXT)))
                    })
                    .child(t.label())
                    .on_click(cx.listener(move |this, _, _, cx| {
                        this.settings.tab = t;
                        this.settings.notice = None;
                        cx.notify();
                    })),
            );
        }

        let mut page = div()
            .max_w(px(self.metrics.column - 100.))
            .w_full()
            .mx_auto()
            .px_6()
            .py_6()
            .flex()
            .flex_col()
            .gap_5()
            .child(
                div()
                    .flex()
                    .flex_col()
                    .gap_1()
                    .child(
                        div()
                            .text_title()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(tab.label()),
                    )
                    .child(
                        div()
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child(tab.stored()),
                    ),
            );
        if let Some(e) = &self.settings.error {
            page = page.child(
                div()
                    .px_3()
                    .py_2()
                    .rounded_md()
                    .bg(tint(DANGER, 0x1a))
                    .text_label()
                    .child(e.clone()),
            );
        } else if let Some(n) = &self.settings.notice {
            page = page.child(div().text_label().text_color(rgb(OK)).child(n.clone()));
        }
        let body = match tab {
            Tab::Providers => self.render_providers(cx),
            Tab::Chat => self.render_chat_settings(cx),
            Tab::Workspaces => self.render_workspace_settings(cx),
            Tab::General => self.render_general(cx),
        };
        page = page.child(body);

        div()
            .flex_1()
            .h_full()
            .min_w_0()
            .flex()
            .child(nav)
            .child(
                div()
                    .id("settings-body")
                    .flex_1()
                    .min_w_0()
                    .h_full()
                    .overflow_y_scroll()
                    .child(page),
            )
            .into_any_element()
    }

    fn settings_loading(&self) -> AnyElement {
        div()
            .text_label()
            .text_color(rgb(MUTED))
            .when(self.settings.error.is_none(), |d| d.child("正在读取设置…"))
            .into_any_element()
    }

    fn render_providers(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let Some(data) = self.settings.data.clone() else {
            return self.settings_loading();
        };
        let default_provider = data["defaultProvider"].as_str().unwrap_or("").to_string();
        let default_model = data["defaultModel"].as_str().unwrap_or("");
        let editing_new = self
            .settings
            .editor
            .as_ref()
            .is_some_and(|e| e.id.is_none());
        let editing = self.settings.editor.as_ref().and_then(|e| e.id.clone());

        let mut col = div().flex().flex_col().gap_3().child(
            div()
                .flex()
                .items_center()
                .gap_2()
                .text_label()
                .text_color(rgb(MUTED))
                .child(
                    div()
                        .flex_1()
                        .min_w_0()
                        .flex()
                        .flex_wrap()
                        .gap_x_2()
                        .child(if default_provider.is_empty() {
                            "默认模型：（未设置）".to_string()
                        } else {
                            format!("默认模型：{default_provider} / {default_model}")
                        })
                        .child(
                            div()
                                .min_w_0()
                                .text_color(rgb(FAINT))
                                .child("在输入栏的模型菜单里换模型，会同时成为新会话的默认值"),
                        ),
                )
                .when(!editing_new, |d| {
                    d.child(
                        ghost("add-provider", "+ 添加服务商")
                            .flex_none()
                            .whitespace_nowrap()
                            .on_click(cx.listener(|this, _, window, cx| {
                                this.edit_provider(None, window, cx);
                                cx.notify();
                            })),
                    )
                }),
        );
        if editing_new {
            col = col.child(self.render_editor(cx));
        }
        let providers = data["providers"].as_array().cloned().unwrap_or_default();
        if providers.is_empty() && !editing_new {
            col = col.child(
                div()
                    .py_4()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child("还没有服务商。点「+ 添加服务商」填上 Base URL、API key 和模型。"),
            );
        }
        for p in providers {
            let pid = p["id"].as_str().unwrap_or("").to_string();
            if editing.as_deref() == Some(pid.as_str()) {
                col = col.child(self.render_editor(cx));
                continue;
            }
            col = col.child(self.provider_card(&p, pid == default_provider, cx));
        }
        col.into_any_element()
    }

    fn provider_card(&self, p: &Value, is_default: bool, cx: &mut Context<Self>) -> AnyElement {
        let pid = p["id"].as_str().unwrap_or("").to_string();
        let transient = p["transient"].as_bool().unwrap_or(false);
        let has_key = p["hasApiKey"].as_bool().unwrap_or(false);
        let api = p["api"].as_str().unwrap_or("");
        let api_label = API_TYPES
            .iter()
            .find(|(k, _)| *k == api)
            .map(|(_, l)| *l)
            .unwrap_or(api);
        let key = if let Some(err) = p["keyError"].as_str() {
            (DANGER, err.to_string())
        } else if let Some(env) = p["apiKeyEnv"].as_str() {
            if has_key {
                (MUTED, format!("API key：${env}"))
            } else {
                (WARN, format!("环境变量 ${env} 没有设置"))
            }
        } else if let Some(hint) = p["apiKeyHint"].as_str() {
            (MUTED, format!("API key：{hint}"))
        } else {
            (WARN, "缺少 API key".to_string())
        };
        let models = p["models"].as_array().map(Vec::len).unwrap_or(0);
        let confirming = self.settings.confirm_delete.as_deref() == Some(pid.as_str());
        let edit_p = p.clone();
        let del_id = pid.clone();
        div()
            .flex()
            .flex_col()
            .gap_1()
            .px_4()
            .py_3()
            .rounded_lg()
            .border_1()
            .border_color(rgb(if has_key { BORDER } else { WARN }))
            .bg(rgb(SIDEBAR))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(
                        div()
                            .font_weight(FontWeight::SEMIBOLD)
                            .child(p["name"].as_str().unwrap_or(&pid).to_string()),
                    )
                    .child(
                        div()
                            .px_1p5()
                            .rounded_sm()
                            .bg(rgb(HOVER))
                            .text_meta()
                            .text_color(rgb(MUTED))
                            .child(api_label.to_string()),
                    )
                    .when(is_default, |d| {
                        d.child(div().text_meta().text_color(rgb(FAINT)).child("默认"))
                    })
                    .when(transient, |d| {
                        d.child(
                            div()
                                .text_meta()
                                .text_color(rgb(FAINT))
                                .child("命令行临时服务商，不能修改"),
                        )
                    })
                    .child(div().flex_1())
                    .when(!transient, |d| {
                        d.child(
                            ghost(SharedString::from(format!("edit-{pid}")), "编辑").on_click(
                                cx.listener(move |this, _, window, cx| {
                                    this.edit_provider(Some(edit_p.clone()), window, cx);
                                    cx.notify();
                                }),
                            ),
                        )
                    })
                    .when(!transient && !is_default, |d| {
                        d.child(
                            ghost(
                                SharedString::from(format!("del-{pid}")),
                                if confirming {
                                    "确认删除？"
                                } else {
                                    "删除"
                                },
                            )
                            .when(confirming, |d| d.text_color(rgb(DANGER)))
                            .on_click(cx.listener(
                                move |this, _, _, cx| {
                                    this.delete_provider(del_id.clone());
                                    cx.notify();
                                },
                            )),
                        )
                    }),
            )
            .child(
                div()
                    .text_label()
                    .text_color(rgb(FAINT))
                    .child(p["baseUrl"].as_str().unwrap_or("").to_string()),
            )
            .child(
                div()
                    .flex()
                    .gap_2()
                    .text_label()
                    .child(div().text_color(rgb(key.0)).child(key.1))
                    .child(
                        div()
                            .text_color(rgb(FAINT))
                            .child(format!("· {models} 个模型")),
                    ),
            )
            .into_any_element()
    }

    fn render_editor(&self, cx: &mut Context<Self>) -> AnyElement {
        let ed = self.settings.editor.as_ref().expect("editor");
        let is_new = ed.id.is_none();
        let mut proto = segments();
        for (key, label) in API_TYPES {
            proto = proto.child(
                segment(
                    SharedString::from(format!("api-{key}")),
                    label,
                    ed.api == key,
                )
                .on_click(cx.listener(move |this, _, _, cx| {
                    if let Some(ed) = this.settings.editor.as_mut() {
                        ed.api = key.to_string();
                    }
                    cx.notify();
                })),
            );
        }

        let mut rows = div().flex().flex_col().gap_1().child(
            div()
                .flex()
                .gap_2()
                .text_label()
                .text_color(rgb(FAINT))
                .child(div().flex_1().min_w_0().child("模型 ID"))
                .child(div().w(rems(7.5)).child("上下文窗口"))
                .child(div().w(rems(3.5)).child("思考"))
                .child(div().w(rems(7.)).child("图片")),
        );
        for (i, row) in ed.models.iter().enumerate() {
            let on = row.reasoning;
            let images_on = row.images;
            rows = rows.child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .child(div().flex_1().min_w_0().child(Input::new(&row.id)))
                    .child(div().w(rems(7.5)).child(Input::new(&row.window)))
                    .child(
                        div()
                            .w(rems(3.5))
                            .flex()
                            .items_center()
                            .child(switch(SharedString::from(format!("rs-{i}")), on).on_click(
                                cx.listener(move |this, _, _, cx| {
                                    if let Some(r) = this
                                        .settings
                                        .editor
                                        .as_mut()
                                        .and_then(|e| e.models.get_mut(i))
                                    {
                                        r.reasoning = !r.reasoning;
                                    }
                                    cx.notify();
                                }),
                            )),
                    )
                    .child(
                        div()
                            .w(rems(7.))
                            .flex()
                            .items_center()
                            .gap_2()
                            .child(
                                switch(SharedString::from(format!("img-{i}")), images_on).on_click(
                                    cx.listener(move |this, _, _, cx| {
                                        if let Some(r) = this
                                            .settings
                                            .editor
                                            .as_mut()
                                            .and_then(|e| e.models.get_mut(i))
                                        {
                                            r.images = !r.images;
                                        }
                                        cx.notify();
                                    }),
                                ),
                            )
                            .child(div().flex_1())
                            .child(
                                ghost(SharedString::from(format!("rmm-{i}")), "删除").on_click(
                                    cx.listener(move |this, _, _, cx| {
                                        if let Some(e) = this.settings.editor.as_mut()
                                            && i < e.models.len()
                                        {
                                            e.models.remove(i);
                                        }
                                        cx.notify();
                                    }),
                                ),
                            ),
                    ),
            );
        }
        if ed.models.is_empty() {
            rows = rows.child(
                div()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child("还没有模型：手动添加，或者填好 Base URL 和 key 后从接口发现。"),
            );
        }
        rows = rows.child(
            div()
                .flex()
                .gap_1()
                .pt_1()
                .child(ghost("add-model", "+ 添加模型").on_click(cx.listener(
                    |this, _, window, cx| {
                        if let Some(e) = this.settings.editor.as_mut() {
                            e.models.push(ModelRow::new(window, cx, &Value::Null));
                        }
                        cx.notify();
                    },
                )))
                .child(
                    ghost(
                        "discover",
                        if self.discovering(ed) {
                            "正在查询…"
                        } else {
                            "从接口发现模型"
                        },
                    )
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.discover(cx);
                        cx.notify();
                    })),
                ),
        );

        div()
            .flex()
            .flex_col()
            .gap_3()
            .px_4()
            .py_4()
            .rounded_lg()
            .border_1()
            .border_color(rgb(ACCENT))
            .bg(rgb(SIDEBAR))
            .child(div().font_weight(FontWeight::SEMIBOLD).child(match &ed.id {
                Some(id) => format!("编辑服务商 {id}"),
                None => "添加服务商".to_string(),
            }))
            .when(is_new, |d| {
                d.child(field("服务商 ID（创建后不能改）", Input::new(&ed.id_input)))
            })
            .child(field("名称", Input::new(&ed.name)))
            .child(field("协议", proto))
            .child(field("Base URL", Input::new(&ed.base_url)))
            .child(
                field("API key", Input::new(&ed.api_key).mask_toggle()).child(
                    div()
                        .text_label()
                        .text_color(rgb(FAINT))
                        .child(ed.key_label.clone()),
                ),
            )
            .child(field("模型", rows))
            .child(
                div()
                    .flex()
                    .items_center()
                    .gap_2()
                    .pt_1()
                    .child(primary("save-provider", "保存").on_click(cx.listener(
                        |this, _, _, cx| {
                            this.save_provider(cx);
                            cx.notify();
                        },
                    )))
                    .child(ghost("cancel-provider", "取消").on_click(cx.listener(
                        |this, _, _, cx| {
                            this.settings.editor = None;
                            this.settings.error = None;
                            cx.notify();
                        },
                    ))),
            )
            .into_any_element()
    }

    fn render_chat_settings(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let Some(data) = self.settings.data.clone() else {
            return self.settings_loading();
        };
        let mut prompts = section("系统提示词");
        match &self.settings.prompts {
            None => {
                prompts = prompts.child(
                    div()
                        .text_label()
                        .text_color(rgb(MUTED))
                        .child("正在读取预设…"),
                )
            }
            Some(Err(e)) => {
                prompts =
                    prompts.child(div().text_label().text_color(rgb(DANGER)).child(e.clone()));
            }
            Some(Ok(p)) => {
                let active = p["active"].as_str().unwrap_or("").to_string();
                if p["overridden"].as_bool().unwrap_or(false) {
                    prompts = prompts.child(
                        div()
                            .text_label()
                            .text_color(rgb(WARN))
                            .child("gopi 是用 -system-prompt 启动的，它覆盖了这里选的预设。"),
                    );
                }
                let presets = p["presets"].as_array().cloned().unwrap_or_default();
                if presets.is_empty() {
                    prompts = prompts.child(
                        div()
                            .text_label()
                            .text_color(rgb(MUTED))
                            .child("没有找到预设（system-prompts/*.md），使用内置的系统提示词。"),
                    );
                }
                for pr in presets {
                    let id = pr["id"].as_str().unwrap_or("").to_string();
                    let on = id == active;
                    let pick = id.clone();
                    prompts = prompts.child(
                        div()
                            .id(SharedString::from(format!("sp-{id}")))
                            .flex()
                            .items_start()
                            .gap_3()
                            .px_3()
                            .py_2()
                            .rounded_md()
                            .cursor_pointer()
                            .bg(rgb(if on { HOVER } else { PANEL }))
                            .hover(|s| s.bg(rgb(HOVER)))
                            .child(
                                div()
                                    .mt(rems(0.25))
                                    .flex_shrink_0()
                                    .size(rems(0.875))
                                    .rounded_full()
                                    .border_1()
                                    .border_color(rgb(if on { ACCENT } else { FAINT }))
                                    .flex()
                                    .items_center()
                                    .justify_center()
                                    .when(on, |d| {
                                        d.child(
                                            div().size(rems(0.375)).rounded_full().bg(rgb(ACCENT)),
                                        )
                                    }),
                            )
                            .child(
                                div()
                                    .flex_1()
                                    .min_w_0()
                                    .flex()
                                    .flex_col()
                                    .gap_0p5()
                                    .child(
                                        div()
                                            .flex()
                                            .gap_2()
                                            .child(
                                                pr["name"]
                                                    .as_str()
                                                    .filter(|n| !n.is_empty())
                                                    .unwrap_or(&id)
                                                    .to_string(),
                                            )
                                            .child(div().text_meta().text_color(rgb(FAINT)).child(
                                                format!(
                                                    "{} · {}",
                                                    pr["mode"].as_str().unwrap_or("preamble"),
                                                    pr["source"].as_str().unwrap_or("")
                                                ),
                                            )),
                                    )
                                    .child(div().text_label().text_color(rgb(MUTED)).child(
                                        pr["description"].as_str().unwrap_or("").to_string(),
                                    )),
                            )
                            .on_click(cx.listener(move |this, _, _, cx| {
                                this.set_defaults(json!({ "systemPrompt": pick }));
                                this.send_settings(
                                    "list_system_prompts",
                                    Value::Null,
                                    SettingsReply::Prompts,
                                );
                                cx.notify();
                            })),
                    );
                }
            }
        }

        let turbo = data["approvalMode"].as_str() == Some("turbo");
        let compaction = data["autoCompaction"].as_bool().unwrap_or(true);
        let retry = data["autoRetry"].as_bool().unwrap_or(true);
        let run = section("运行")
            .child(switch_row(
                "全局免审批",
                "所有工具调用自动允许，不再询问（包括 bash、write、edit）。应用于所有跟随全局设置的工作区。",
                switch("sw-turbo", turbo).on_click(cx.listener(move |this, _, _, cx| {
                    this.set_defaults(json!({ "approvalMode": if turbo { "default" } else { "turbo" } }));
                    cx.notify();
                })),
            ))
            .child(switch_row(
                "自动压缩",
                "上下文接近窗口上限时自动总结较早的对话。",
                switch("sw-compaction", compaction).on_click(cx.listener(move |this, _, _, cx| {
                    this.set_defaults(json!({ "autoCompaction": !compaction }));
                    cx.notify();
                })),
            ))
            .child(switch_row(
                "自动重试",
                "服务商临时出错（过载、限流、网络）时等一会儿自动重试，最多 3 次。",
                switch("sw-retry", retry).on_click(cx.listener(move |this, _, _, cx| {
                    this.set_defaults(json!({ "autoRetry": !retry }));
                    cx.notify();
                })),
            ));

        div()
            .flex()
            .flex_col()
            .gap_6()
            .child(prompts)
            .child(run)
            .into_any_element()
    }

    fn render_workspace_settings(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let mut list = section("文件夹");
        if self.workspaces.is_empty() {
            list = list.child(
                div()
                    .text_label()
                    .text_color(rgb(MUTED))
                    .child("还没有工作区。"),
            );
        }
        for w in &self.workspaces {
            let id = w.id;
            let (color, label) = status_text(w);
            list = list.child(
                div()
                    .flex()
                    .items_center()
                    .gap_3()
                    .px_3()
                    .py_2()
                    .rounded_md()
                    .bg(rgb(PANEL))
                    .child(status_dot(color))
                    .child(
                        div()
                            .flex_1()
                            .min_w_0()
                            .flex()
                            .flex_col()
                            .child(w.entry.name.clone())
                            .child(
                                div()
                                    .text_label()
                                    .text_color(rgb(FAINT))
                                    .truncate()
                                    .child(w.entry.path.display().to_string()),
                            ),
                    )
                    .child(div().text_label().text_color(rgb(MUTED)).child(label))
                    .child(ghost(format!("wsrm-{id}"), "移除").on_click(cx.listener(
                        move |this, _, window, cx| {
                            this.confirm_removal(Removal::Workspace(id), window, cx);
                        },
                    ))),
            );
        }
        list = list.child(div().flex().child(ghost("ws-add", "+ 添加文件夹").on_click(
            cx.listener(|this, _, _, cx| {
                this.add_folder(cx);
            }),
        )));

        let current = self.config.idle_minutes.unwrap_or(10);
        let mut seg = segments();
        for (m, label) in [(5, "5 分钟"), (10, "10 分钟"), (30, "30 分钟"), (0, "从不")] {
            seg = seg.child(
                segment(SharedString::from(format!("idle-{m}")), label, current == m).on_click(
                    cx.listener(move |this, _, _, cx| {
                        this.config.idle_minutes = Some(m);
                        this.save_config();
                        cx.notify();
                    }),
                ),
            );
        }
        let idle =
            section("空闲关闭")
                .child(div().text_label().text_color(rgb(MUTED)).child(
                    "不是当前工作区、也没在运行的 gopi 进程空闲多久后关掉；再用时自动重启。",
                ))
                .child(div().flex().child(seg));

        div()
            .flex()
            .flex_col()
            .gap_6()
            .child(list)
            .child(idle)
            .into_any_element()
    }

    fn render_general(&mut self, cx: &mut Context<Self>) -> AnyElement {
        let restore = self.config.restore_last != Some(false);
        let startup = section("启动").child(switch_row(
            "回到上次的会话",
            "启动时打开上次用的工作区和会话；关掉则打开一个新会话。",
            switch("sw-restore", restore).on_click(cx.listener(move |this, _, _, cx| {
                this.config.restore_last = Some(!restore);
                this.save_config();
                cx.notify();
            })),
        ));
        let settings_path = self
            .settings
            .data
            .as_ref()
            .and_then(|d| d["path"].as_str())
            .unwrap_or("（打开一个工作区后显示）")
            .to_string();
        let row = |k: &'static str, v: String| {
            div()
                .flex()
                .gap_4()
                .text_label()
                .child(div().w(rems(7.)).text_color(rgb(MUTED)).child(k))
                .child(div().flex_1().min_w_0().child(v))
        };
        let about = section("关于")
            .child(row(
                "版本",
                format!("goPi 桌面端 {}", env!("CARGO_PKG_VERSION")),
            ))
            .child(row("gopi", crate::rpc::gopi_bin().display().to_string()))
            .child(row("settings.json", settings_path))
            .child(row(
                "desktop.json",
                self.config_path().display().to_string(),
            ));
        div()
            .flex()
            .flex_col()
            .gap_6()
            .child(startup)
            .child(about)
            .into_any_element()
    }
}

#[cfg(test)]
mod tests {
    use super::{model_input_types, model_supports_images};
    use serde_json::json;

    #[test]
    fn model_image_input_defaults_to_enabled() {
        assert!(model_supports_images(&json!(null)));
        assert!(model_supports_images(&json!({"id": "m"})));
        assert!(model_supports_images(&json!({"id": "m", "input": []})));
        assert!(model_supports_images(
            &json!({"id": "m", "input": ["text", "image"]})
        ));
        assert!(!model_supports_images(&json!({"id": "m", "input": ["text"]})));
        assert_eq!(model_input_types(true), json!(["text", "image"]));
        assert_eq!(model_input_types(false), json!(["text"]));
    }
}
