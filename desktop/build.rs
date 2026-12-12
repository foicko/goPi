use std::{env, path::PathBuf, process::Command};

fn main() {
    let windows = env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows");
    if windows {
        println!("cargo:rerun-if-changed=assets/gopi.rc");
        println!("cargo:rerun-if-changed=assets/gopi.ico");
        embed_resource::compile("assets/gopi.rc", embed_resource::NONE)
            .manifest_required()
            .expect("无法嵌入 goPi 图标");
    }
    for source in [
        "go.mod", "go.sum", "agent", "ai", "cmd/gopi", "coding", "config", "internal", "protocol",
        "rpc", "session", "tools",
    ] {
        println!("cargo:rerun-if-changed=../{source}");
    }
    let name = if windows { "gopi.exe" } else { "gopi" };
    let backend = PathBuf::from(env::var_os("OUT_DIR").expect("Cargo OUT_DIR")).join(name);
    let status = Command::new("go")
        .current_dir("..")
        .args(["build", "-o"])
        .arg(&backend)
        .arg("./cmd/gopi")
        .status()
        .expect("无法运行 go，请先安装 Go");
    assert!(status.success(), "构建 gopi RPC 后端失败");
    println!("cargo:rustc-env=GOPI_BUILD_BIN={}", backend.display());
}
