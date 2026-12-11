//! goPi 桌面端（docs/desktop-prototype.md）：GPUI 写的界面，每个工作区驱动一个 `gopi -rpc -cwd <文件夹>` 子进程。
//!
//! 用法：`gopi-desktop [给 gopi 的参数…]`，例如 `gopi-desktop -demo` 让每个工作区都用演示模型。
//! gopi 可执行文件由 `GOPI_BIN` 指定，否则用 PATH 上的 `gopi`；工作区列表存在 `<用户配置目录>/gopi/desktop.json`
//! （`GOPI_DESKTOP_CONFIG` 可以换一个）。

// 发布版不弹控制台窗口；调试版保留，方便看子进程的 stderr。
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod app;
mod rpc;
mod state;
mod ui;
mod workspaces;

use gpui_kit::component::theme::{Theme, ThemeMode};
use gpui_kit::*;

fn main() {
    let gopi_args: Vec<String> = std::env::args().skip(1).collect();
    let started = std::time::Instant::now();
    gpui_kit::application()
        .with_assets(gpui_kit::assets::Assets)
        .run(move |cx| {
            gpui_kit::init(cx);
            Theme::change(ThemeMode::Dark, None, cx);
            // 关掉最后一个窗口就退出；子进程的 stdin 随 RpcClient 一起关掉，gopi 收尾后自己退出。
            cx.on_window_closed(|cx, _| {
                if cx.windows().is_empty() {
                    cx.quit();
                }
            })
            .detach();
            let bounds = Bounds::centered(None, size(px(1280.), px(820.)), cx);
            let options = WindowOptions {
                window_bounds: Some(WindowBounds::Windowed(bounds)),
                titlebar: Some(TitlebarOptions {
                    title: Some("goPi".into()),
                    ..Default::default()
                }),
                ..Default::default()
            };
            gpui_kit::open_window(options, cx, move |window, cx| {
                let view = cx.new(|cx| app::DesktopApp::new(gopi_args, window, cx));
                eprintln!("窗口就绪：{} ms", started.elapsed().as_millis());
                view
            })
            .detach();
            cx.activate(true);
        });
}
