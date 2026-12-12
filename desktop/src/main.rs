//! goPi 桌面端（docs/desktop-prototype.md）：GPUI 写的界面，每个工作区驱动一个 `gopi -rpc -cwd <文件夹>` 子进程。
//!
//! 用法：`gopi-desktop [给 gopi 的参数…]`，例如 `gopi-desktop -demo` 让每个工作区都用演示模型。
//! gopi 由 Cargo 构建，发布时可放在桌面程序旁边，也可用 `GOPI_BIN` 指定；工作区列表存在 `<用户配置目录>/gopi/desktop.json`
//! （`GOPI_DESKTOP_CONFIG` 可以换一个）。

#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]

mod app;
mod assets;
mod compose_ui;
mod composer;
mod display;
#[cfg(windows)]
mod instance;
mod rpc;
mod scale;
mod settings;
mod state;
mod timeline;
mod ui;
mod workspaces;

use futures::StreamExt;
use gpui_kit::component::TitleBar;
use gpui_kit::component::theme::{Theme, ThemeMode};
use gpui_kit::*;

fn main() {
    let mut gopi_args: Vec<String> = std::env::args().skip(1).collect();
    let folder = if matches!(gopi_args.as_slice(), [arg] if arg == ".") {
        gopi_args.clear();
        Some(std::env::current_dir().expect("读取当前目录失败"))
    } else {
        None
    };
    let config = std::path::absolute(workspaces::default_path()).expect("解析桌面配置路径失败");
    #[cfg(windows)]
    let mut requests = match instance::listen_or_forward(&config, &folder) {
        Ok(Some(requests)) => requests,
        Ok(None) => return,
        Err(error) => {
            eprintln!("无法连接 goPi 窗口：{error}");
            return;
        }
    };
    #[cfg(not(windows))]
    let mut requests = futures::stream::empty::<Option<std::path::PathBuf>>();
    let started = std::time::Instant::now();
    gpui_kit::application()
        .with_quit_mode(QuitMode::Explicit)
        .with_assets(assets::DesktopAssets)
        .run(move |cx| {
            gpui_kit::init(cx);
            cx.set_app_identity("goPi.Desktop", "goPi");
            Theme::change(ThemeMode::Dark, None, cx);
            let bounds = Bounds::centered(None, size(px(1280.), px(820.)), cx);
            // 标题栏由界面自己画（ui.rs 的 render_title_bar），和侧栏、对话区连成一体（原型的样子）。
            let options = WindowOptions {
                window_bounds: Some(WindowBounds::Windowed(bounds)),
                window_min_size: Some(size(px(760.), px(480.))),
                ..TitleBar::window_options()
            };
            let opening = gpui_kit::open_window(options, cx, move |window, cx| {
                let view = cx.new(|cx| app::DesktopApp::new(config, folder, gopi_args, window, cx));
                let closing = view.clone();
                cx.on_window_closed(move |cx, _| {
                    if cx.windows().is_empty() {
                        closing.update(cx, |app, _| app.shutdown());
                        let finished = cx
                            .background_executor()
                            .spawn(async { rpc::finish_shutdown() });
                        cx.spawn(async move |cx| {
                            finished.await;
                            let _ = cx.update(|cx| cx.quit());
                        })
                        .detach();
                    }
                })
                .detach();
                eprintln!("窗口就绪：{} ms", started.elapsed().as_millis());
                view
            });
            cx.spawn(async move |cx| {
                let Ok((window, view)) = opening.await else {
                    let _ = cx.update(|cx| cx.quit());
                    return;
                };
                while let Some(folder) = requests.next().await {
                    if window
                        .update(cx, |_, window, cx| {
                            if let Some(path) = folder {
                                view.update(cx, |app, cx| app.open_folder(path, cx));
                            }
                            window.activate_window();
                        })
                        .is_err()
                    {
                        break;
                    }
                }
            })
            .detach();
            cx.activate(true);
        });
}
