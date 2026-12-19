# Windows x64 发布

安装版默认装入 `%LOCALAPPDATA%\Programs\goPi`，数据保存在 `%APPDATA%\gopi`，卸载保留个人数据。

## 便携版

将 ZIP 完整解压到可写目录后双击 `gopi-desktop.exe`。保留配套的 `gopi.exe`。两个程序都已编入便携模式，不依赖启动脚本、盘符或当前工作目录。便携版不读取安装版的设置和历史，不使用 `GOPI_DESKTOP_CONFIG` 或 `GOPI_BIN` 重定向，也不会自动导入旧版数据。两版可以同时运行。

首次使用后，文件按需生成在两个程序旁边的 `data` 中。

| 位置 | 内容 |
| --- | --- |
| `desktop.json`、`desktop.drafts/` | 窗口偏好、工作区、置顶、上次会话、草稿及附件 |
| `settings.json` | 模型服务商、密钥、审批偏好 |
| `sessions/` | 会话记录、分支、索引和锁文件 |
| `skills/`、`prompts/`、`system-prompts/`、`SYSTEM.md`、`APPEND_SYSTEM.md` | 便携版个人技能、模板和系统提示词 |
| `logs/` | 超出界面显示限制的命令输出 |

升级时关闭便携版，用新 ZIP 中的两个程序一起替换旧程序，保留 data。迁移时复制两个程序及整个 data，里面可能有 API 密钥和私人对话，勿将用过的目录直接分发。外部工作区、引用的文件及项目级规则仍属于原项目，项目路径变化后需重新选择工作区。普通命令和第三方程序仍使用系统环境。便携版的 `-settings` 和 `-session-dir` 相对路径以 data 为基准，目录外路径会被拒绝。

## 本地打包

使用 Windows x64、PowerShell 7.2+、go.mod 对应的 Go、稳定版 Rust MSVC、Visual Studio C++ 构建工具和 [Inno Setup 6.7.4](https://github.com/jrsoftware/issrc/releases/tag/is-6_7_4)。从仓库根目录运行

```powershell
./packaging/windows/build.ps1
./packaging/windows/test.ps1
```

仅生成便携版时，两个脚本均传 `-PortableOnly`，无需 Inno Setup，并保留已有安装程序。便携版使用 Rust feature `portable` 与 Go build tag `gopi_portable`，普通安装版不启用这两个选项。

如需自定义编译器位置，两个脚本都接受 `-Compiler` 指向 ISCC.exe。正式构建默认运行 Go 和 Rust 测试，开发时可传 `-SkipTests`。版本唯一来源是 desktop/Cargo.toml 的 package.version。升级版本后同步 desktop/Cargo.lock 中的包版本。dist 内生成安装程序、免安装 ZIP 和 SHA256SUMS.txt。脚本仅打包白名单程序，测试在 desktop/target 下的随机目录保留日志，并使用独立的 AppId、模拟 PATH 和右键菜单注册表项。

安装前请保存工作并关闭旧版。安装版保留 Go bin 下的开发版及其桌面快捷方式，另建“goPi (安装版)”。同一用户运行的实例会复用窗口。PATH 和文件夹右键菜单均默认关闭，启用后请新开终端，用 `Get-Command gopi -All` 检查优先级。Windows 11 的传统菜单可能在“显示更多选项”中。请勿将安装版装进开发版目录。

## GitHub 发布

工作流手动触发时只上传构建产物。推送形如 v0.1.0 且与 Cargo 版本一致的标签时，测试完成后使用 gh 创建正式 Release。先保护发布标签和工作流写入权限。公开下载前确认发布许可。CI 使用当前 GitHub 仓库作为更新源，本地打包可指定 `-Repository owner/repo`，不填则禁用在线检查。仅支持无需鉴权即可访问的 GitHub Releases。

本地签名需 Windows SDK 的 SignTool 及当前用户证书库内可用的代码签名证书，传入 `-SignThumbprint` 指定证书指纹。CI 可设置 secrets.WINDOWS_PFX_BASE64、secrets.WINDOWS_PFX_PASSWORD 和变量 REQUIRE_SIGNING=true。签名覆盖两个程序、安装程序和卸载器。证书不写入仓库。没有证书时产物未签名，Windows 可能提示未知发布者。

## 更新

在“设置 → 通用 → 关于”点击“检查更新”，或执行 `gopi -check-update`。只比较稳定版 v主.次.修订。未绑定仓库时不联网。未签名版本只提供手动下载提示。签名安装版支持在确认后自动下载并启动安装程序，命令行可显式运行 `gopi -update`。校验 Release 资产大小、SHA-256、Windows 签名状态和签名证书指纹，校验失败不执行。更换签名证书时请手动升级。便携版请关闭程序后从新版 ZIP 替换两个文件。
