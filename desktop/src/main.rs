#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]

mod app;
mod assets;
mod compose_ui;
mod composer;
mod display;
mod file_index;
#[cfg(windows)]
mod instance;
mod line_field;
mod motion;
mod rpc;
mod scale;
mod settings;
mod state;
mod theme;
mod timeline;
mod ui;
mod workspaces;

use futures::StreamExt;
use gpui_kit::component::TitleBar;

use gpui_kit::*;

fn main() {
    let mut gopi_args: Vec<String> = std::env::args().skip(1).collect();
    let folder = match gopi_args.as_slice() {
        [arg] if arg == "." => {
            gopi_args.clear();
            Some(std::env::current_dir().expect("读取当前目录失败"))
        }
        [arg] if !arg.starts_with('-') => {
            let p = std::path::PathBuf::from(arg);
            if p.is_dir() {
                gopi_args.clear();
                Some(std::path::absolute(&p).unwrap_or(p))
            } else {
                None
            }
        }
        _ => None,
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
    let mut requests =
        futures::stream::empty::<(Option<std::path::PathBuf>, std::sync::mpsc::Sender<bool>)>();
    #[cfg(all(feature = "portable", windows))]
    if let Err(e) = prepare_portable(config.parent().expect("缺少便携版目录")) {
        use windows_sys::Win32::UI::WindowsAndMessaging::{MB_ICONERROR, MessageBoxW};
        let msg: Vec<u16> = format!(
            "请完整解压到可写目录，保留配套的 gopi.exe。\n{}\n{e}\0",
            config.display()
        )
        .encode_utf16()
        .collect();
        unsafe {
            MessageBoxW(
                std::ptr::null_mut(),
                msg.as_ptr(),
                windows_sys::core::w!("goPi 便携版"),
                MB_ICONERROR,
            );
        }
        return;
    }
    let started = std::time::Instant::now();
    gpui_kit::application()
        .with_quit_mode(QuitMode::Explicit)
        .with_assets(assets::DesktopAssets)
        .run(move |cx| {
            gpui_kit::init(cx);
            cx.set_app_identity("goPi.Desktop", "goPi");
            // Pick the stored look before the window opens so a dark choice
            // does not flash light; "system" is resolved once a window exists.
            let stored = workspaces::DesktopConfig::load(&config)
                .ok()
                .and_then(|c| c.theme);
            let initial_dark = stored.as_deref() == Some("dark");
            theme::set(initial_dark, None, cx);
            cx.set_reduce_motion(motion::system_prefers_reduced());
            let bounds = Bounds::centered(None, size(px(1280.), px(820.)), cx);
            let options = WindowOptions {
                window_bounds: Some(WindowBounds::Windowed(bounds)),
                window_min_size: Some(size(px(760.), px(480.))),
                window_background: theme::window_background(initial_dark),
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
                            cx.update(|cx| cx.quit());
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
                    cx.update(|cx| cx.quit());
                    return;
                };
                while let Some((folder, reply)) = requests.next().await {
                    let accepted = window.update(cx, |_, window, cx| {
                        if view.read(cx).exiting() {
                            return false;
                        }
                        if let Some(path) = folder {
                            view.update(cx, |app, cx| app.open_folder(path, cx));
                        }
                        window.activate_window();
                        true
                    });
                    let _ = reply.send(matches!(accepted, Ok(true)));
                    if accepted.is_err() {
                        break;
                    }
                }
            })
            .detach();
            cx.activate(true);
        });
}

#[cfg(all(feature = "portable", windows))]
fn prepare_portable(root: &std::path::Path) -> std::io::Result<()> {
    std::fs::File::open(rpc::gopi_bin())?;
    std::fs::create_dir_all(root)?;
    use std::os::windows::fs::MetadataExt;
    if std::fs::symlink_metadata(root)?.file_attributes() & 0x400 != 0 {
        return Err(std::io::Error::other("data 不能是链接目录"));
    }
    let probe = root.join(format!(".write-{}", std::process::id()));
    drop(std::fs::File::create_new(&probe)?);
    std::fs::remove_file(probe)
}
