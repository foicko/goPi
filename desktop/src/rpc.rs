//! gopi -rpc 子进程的客户端（docs/rpc.md）。
//!
//! 一个 `RpcClient` 对应一个工作区的一个 `gopi -rpc -cwd <folder>` 子进程：
//! - 往它的 stdin 写命令（一行一个 JSON，`id` 自增）；
//! - 一个读线程按 `\n` 切 stdout，每行解析成 `Incoming`（回应或事件），送进通道；
//! - stderr 只是日志，另一个线程读掉并打印到我们自己的 stderr，防止管道写满卡住子进程。
//!
//! 借鉴 dsh 的桌面宿主（apps/desktop）：子进程归宿主所有，宿主等它的第一条记录（`session_loaded`）才算就绪；
//! 宿主关闭时关掉 stdin，gopi 会中断正在跑的操作、写完会话文件后自己退出（docs/rpc.md "生命周期" 第 5 条）。
//!
//! 这个文件不依赖 GPUI：界面那边从通道里取 `Incoming`，自己决定怎么更新状态。

use std::io::{self, BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::sync::atomic::{AtomicU64, Ordering};

use futures::{
    SinkExt,
    channel::mpsc::{Receiver, Sender, channel},
};
use serde_json::{Map, Value, json};
use std::sync::mpsc::{SyncSender, sync_channel};

/// 从子进程读到的一条记录。
#[derive(Debug, Clone)]
pub enum Incoming {
    /// 命令的回应：`{"id","type":"response","command","success","data"?,"error"?}`。
    Response {
        id: Option<String>,
        command: String,
        success: bool,
        data: Value,
        error: Option<String>,
    },
    /// RPC 事件对象。
    Event(Value),
    /// 子进程的 stdout 关了（进程退出或崩溃）。之后不会再有记录。
    Closed,
}

impl Incoming {
    /// 把 stdout 的一行解析成记录；不是 JSON 对象的行返回 None（忽略）。
    pub fn parse(line: &str) -> Option<Incoming> {
        let mut v: Value = serde_json::from_str(line.trim_end_matches('\r')).ok()?;
        if !v.is_object() {
            return None;
        }
        if v["type"] == "response" {
            return Some(Incoming::Response {
                id: v["id"].as_str().map(str::to_string),
                command: v["command"].as_str().unwrap_or_default().to_string(),
                success: v["success"].as_bool().unwrap_or(false),
                data: v["data"].take(),
                error: v["error"].as_str().map(str::to_string),
            });
        }
        Some(Incoming::Event(v))
    }
}

pub struct RpcClient {
    stdin: Mutex<Option<SyncSender<Vec<u8>>>>,
    child: Option<Child>,
    #[cfg(windows)]
    job: Option<std::os::windows::io::OwnedHandle>,
    next_id: AtomicU64,
}

/// 显式指定的后端优先，其次是发布目录里的后端和 Cargo 构建的配套后端。
pub fn gopi_bin() -> PathBuf {
    if let Some(bin) = std::env::var_os("GOPI_BIN") {
        return PathBuf::from(bin);
    }
    let bundled = PathBuf::from(env!("GOPI_BUILD_BIN"));
    if let Ok(exe) = std::env::current_exe() {
        let sibling = exe.with_file_name(bundled.file_name().unwrap());
        if sibling.is_file() {
            return sibling;
        }
    }
    bundled
}

impl RpcClient {
    /// 启动 `gopi -rpc -cwd <cwd> <extra...>`，返回客户端和读取记录的通道。
    pub fn spawn(
        bin: &Path,
        cwd: &Path,
        extra: &[&str],
    ) -> io::Result<(RpcClient, Receiver<Incoming>)> {
        let mut cmd = Command::new(bin);
        cmd.arg("-rpc")
            .arg("-paged-history")
            .arg("-cwd")
            .arg(cwd)
            .args(extra)
            .current_dir(cwd);
        cmd.stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000; // 不要为子进程弹出控制台窗口
            cmd.creation_flags(CREATE_NO_WINDOW);
        }
        let mut child = cmd.spawn()?;
        let stdout = child.stdout.take().expect("piped stdout");
        let stderr = child.stderr.take().expect("piped stderr");
        let mut stdin = child.stdin.take().expect("piped stdin");
        let (send, lines) = sync_channel::<Vec<u8>>(32);
        let (tx, rx) = channel(128);
        let client = RpcClient {
            stdin: Mutex::new(Some(send)),
            #[cfg(windows)]
            job: attach_job(&child),
            child: Some(child),
            next_id: AtomicU64::new(1),
        };
        // 管道两端都有限流，慢读者不会阻塞界面线程。
        std::thread::Builder::new()
            .name("gopi-rpc-stdin".into())
            .spawn(move || {
                for line in lines {
                    if stdin.write_all(&line).is_err() {
                        break;
                    }
                }
            })?;

        std::thread::Builder::new()
            .name("gopi-rpc-stdout".into())
            .spawn(move || read_stdout(stdout, tx))?;
        std::thread::Builder::new()
            .name("gopi-rpc-stderr".into())
            .spawn(move || {
                for line in BufReader::new(stderr).lines().map_while(Result::ok) {
                    eprintln!("[gopi] {line}");
                }
            })?;
        Ok((client, rx))
    }

    /// 发一条命令。`fields` 是命令的其余字段（一个 JSON 对象，或 `Value::Null`）。返回这条命令的 id。
    pub fn send(&self, ty: &str, fields: Value) -> io::Result<String> {
        let id = self.next_id.fetch_add(1, Ordering::Relaxed).to_string();
        let mut obj = match fields {
            Value::Object(m) => m,
            _ => Map::new(),
        };
        obj.insert("id".into(), json!(id));
        obj.insert("type".into(), json!(ty));
        let mut line = serde_json::to_vec(&Value::Object(obj))?;
        line.push(b'\n');
        let mut guard = self.stdin.lock().unwrap();
        let stdin = guard
            .as_mut()
            .ok_or_else(|| io::Error::new(io::ErrorKind::BrokenPipe, "gopi 已关闭"))?;
        stdin.try_send(line).map_err(|err| match err {
            std::sync::mpsc::TrySendError::Full(_) => {
                io::Error::new(io::ErrorKind::WouldBlock, "命令队列已满，请稍后重试")
            }
            std::sync::mpsc::TrySendError::Disconnected(_) => {
                io::Error::new(io::ErrorKind::BrokenPipe, "gopi 已关闭")
            }
        })?;
        Ok(id)
    }

    /// 关掉 stdin：gopi 会中断正在进行的操作、写完会话文件后自己退出。不等它退出。
    pub fn close(&self) {
        self.stdin.lock().unwrap().take();
    }
}

// 正常退出保留用户启动的后台服务，仅在后端超时时终止整棵进程树。
#[cfg(windows)]
fn attach_job(child: &Child) -> Option<std::os::windows::io::OwnedHandle> {
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use windows_sys::Win32::System::JobObjects::{AssignProcessToJobObject, CreateJobObjectW};
    // SAFETY: Job 句柄由 OwnedHandle 唯一持有，child 在调用期间有效。
    unsafe {
        let job = CreateJobObjectW(std::ptr::null(), std::ptr::null());
        if job.is_null() {
            return None;
        }
        let handle = OwnedHandle::from_raw_handle(job);
        (AssignProcessToJobObject(job, child.as_raw_handle()) != 0).then_some(handle)
    }
}

// 退出最后一个窗口时等所有工作区并行收尾（包括刚从侧栏移除的工作区）。
static REAPERS: Mutex<Vec<std::thread::JoinHandle<()>>> = Mutex::new(Vec::new());

pub fn finish_shutdown() {
    let handles = std::mem::take(&mut *REAPERS.lock().unwrap());
    for handle in handles {
        let _ = handle.join();
    }
}

impl Drop for RpcClient {
    fn drop(&mut self) {
        self.close();
        let Some(mut child) = self.child.take() else {
            return;
        };
        #[cfg(windows)]
        let job = self.job.take();
        let worker = std::thread::spawn(move || {
            let deadline = std::time::Instant::now() + std::time::Duration::from_secs(10);
            while std::time::Instant::now() < deadline {
                if matches!(child.try_wait(), Ok(Some(_))) {
                    return;
                }
                std::thread::sleep(std::time::Duration::from_millis(50));
            }
            #[cfg(windows)]
            if let Some(job) = job {
                use std::os::windows::io::AsRawHandle;
                // SAFETY: job 在调用期间持有该后端的 Job 句柄。
                unsafe {
                    windows_sys::Win32::System::JobObjects::TerminateJobObject(
                        job.as_raw_handle(),
                        1,
                    );
                }
            }
            let _ = child.kill();
            let _ = child.wait();
        });
        let mut handles = REAPERS.lock().unwrap();
        handles.retain(|h| !h.is_finished());
        handles.push(worker);
    }
}

/// 按 `\n` 切 stdout（不设行长上限：一行可能带 base64 图片），解析后送进通道。
fn read_stdout(stdout: impl io::Read, mut tx: Sender<Incoming>) {
    let mut reader = BufReader::new(stdout);
    let mut buf = Vec::new();
    loop {
        buf.clear();
        match reader.read_until(b'\n', &mut buf) {
            Ok(0) | Err(_) => break,
            Ok(_) => {
                let line = String::from_utf8_lossy(&buf);
                if let Some(rec) = Incoming::parse(line.trim_end_matches('\n')) {
                    if futures::executor::block_on(tx.send(rec)).is_err() {
                        return; // 界面那边不要了
                    }
                }
                if buf.capacity() > 1024 * 1024 {
                    buf = Vec::new();
                }
            }
        }
    }
    let _ = futures::executor::block_on(tx.send(Incoming::Closed));
}

#[cfg(test)]
mod tests {
    use super::*;
    use futures::StreamExt;

    #[test]
    fn parses_responses_and_events() {
        match Incoming::parse(
            r#"{"id":"3","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}"#,
        ) {
            Some(Incoming::Response {
                id,
                command,
                success,
                data,
                ..
            }) => {
                assert_eq!(
                    (id.as_deref(), command.as_str(), success),
                    (Some("3"), "prompt", true)
                );
                assert_eq!(data["disposition"], "started");
            }
            other => panic!("{other:?}"),
        }
        assert!(matches!(
            Incoming::parse("{\"type\":\"agent_start\"}\r"),
            Some(Incoming::Event(_))
        ));
        assert!(Incoming::parse("not json").is_none());
        assert!(Incoming::parse("[1,2]").is_none());
    }

    /// 端到端：启动真的 `gopi -rpc -demo`，等 session_loaded，发一条消息，审批工具，直到 agent_settled。
    /// 需要能找到 gopi（GOPI_BIN 或 PATH）；找不到时跳过。
    #[test]
    fn drives_gopi_demo() {
        let bin = gopi_bin();
        if Command::new(&bin).arg("-h").output().is_err() {
            eprintln!("skip: gopi not found");
            return;
        }
        let dir = std::env::temp_dir();
        let (client, mut rx) = RpcClient::spawn(&bin, &dir, &["-demo"]).unwrap();
        let mut view = crate::state::SessionView::default();
        let mut got_response = false;
        futures::executor::block_on(async {
            let first = rx.next().await.unwrap();
            assert!(
                matches!(&first, Incoming::Event(e) if e["type"] == "session_loaded"),
                "{first:?}"
            );
            if let Incoming::Event(ev) = first {
                view.apply(&ev, 0);
            }
            client
                .send("prompt", json!({"message": "看看当前目录有什么"}))
                .unwrap();
            while let Some(rec) = rx.next().await {
                match rec {
                    Incoming::Response {
                        command,
                        success,
                        error,
                        ..
                    } => {
                        assert!(success, "{command}: {error:?}");
                        got_response |= command == "prompt";
                    }
                    Incoming::Event(ev) => {
                        view.apply(&ev, 0);
                        if ev["type"] == "tool_approval_request" {
                            client
                                .send(
                                    "approve",
                                    json!({"toolCallId": ev["toolCallId"], "decision": "once"}),
                                )
                                .unwrap();
                        }
                        if ev["type"] == "agent_settled" {
                            break;
                        }
                    }
                    Incoming::Closed => panic!("gopi exited early"),
                }
            }
        });
        assert!(got_response);
        assert!(!view.running);
        assert!(view.items.len() >= 2, "{:?}", view.items);
        assert!(view.history_id > 0);
        client.close();
        assert!(client.send("get_state", Value::Null).is_err());
        assert!(matches!(
            futures::executor::block_on(rx.next()),
            Some(Incoming::Closed)
        ));
        drop(client);
        finish_shutdown();
    }
}
