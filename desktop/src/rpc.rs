use std::collections::VecDeque;
use std::io::{self, BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, OnceLock};

use futures::{
    SinkExt,
    channel::mpsc::{Receiver, Sender, channel},
};
use serde_json::{Map, Value, json};
use std::sync::mpsc::{SyncSender, sync_channel};

#[derive(Debug, Clone)]
pub enum Incoming {
    Response {
        id: Option<String>,
        command: String,
        success: bool,
        data: Value,
        error: Option<String>,
    },
    Event(Value),
    Closed(Option<String>),
}

impl Incoming {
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

pub fn gopi_bin() -> PathBuf {
    if cfg!(all(feature = "portable", not(test))) {
        return std::env::current_exe()
            .expect("无法定位便携程序")
            .with_file_name("gopi.exe");
    }
    if let Some(bin) = std::env::var_os("GOPI_BIN") {
        return PathBuf::from(bin);
    }
    static DEFAULT_BIN: OnceLock<PathBuf> = OnceLock::new();
    DEFAULT_BIN
        .get_or_init(|| {
            let bundled = PathBuf::from(env!("GOPI_BUILD_BIN"));
            if let Ok(exe) = std::env::current_exe() {
                let sibling = exe.with_file_name(bundled.file_name().unwrap());
                if sibling.is_file() {
                    return sibling;
                }
            }
            bundled
        })
        .clone()
}

impl RpcClient {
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
        if cfg!(all(feature = "portable", not(test))) {
            cmd.arg("-require-portable");
        }
        cmd.stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            cmd.creation_flags(CREATE_NO_WINDOW);
        }
        let mut child = cmd.spawn()?;
        let stdout = child.stdout.take().expect("piped stdout");
        let stderr = child.stderr.take().expect("piped stderr");
        let mut stdin = child.stdin.take().expect("piped stdin");
        let (send, lines) = sync_channel::<Vec<u8>>(128);
        let (tx, rx) = channel(128);
        let stderr_tail = Arc::new(Mutex::new(VecDeque::<String>::with_capacity(20)));
        let client = RpcClient {
            stdin: Mutex::new(Some(send)),
            #[cfg(windows)]
            job: attach_job(&child),
            child: Some(child),
            next_id: AtomicU64::new(1),
        };
        std::thread::Builder::new()
            .name("gopi-rpc-stdin".into())
            .spawn(move || {
                for line in lines {
                    if stdin.write_all(&line).is_err() {
                        break;
                    }
                }
            })?;

        let tail_reader = stderr_tail.clone();
        std::thread::Builder::new()
            .name("gopi-rpc-stdout".into())
            .spawn(move || read_stdout(stdout, tail_reader, tx))?;
        std::thread::Builder::new()
            .name("gopi-rpc-stderr".into())
            .spawn(move || {
                for line in BufReader::new(stderr).lines().map_while(Result::ok) {
                    eprintln!("[gopi] {line}");
                    let trimmed = line.trim();
                    if !trimmed.is_empty() {
                        let mut ring = stderr_tail.lock().unwrap();
                        if ring.len() >= 20 {
                            ring.pop_front();
                        }
                        ring.push_back(trimmed.to_string());
                    }
                }
            })?;
        Ok((client, rx))
    }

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

    pub fn close(&self) {
        self.stdin.lock().unwrap().take();
    }
}

#[cfg(windows)]
fn set_kill_on_close(job: &std::os::windows::io::OwnedHandle, enabled: bool) -> bool {
    use std::os::windows::io::AsRawHandle;
    use windows_sys::Win32::System::JobObjects::*;
    unsafe {
        let mut limits: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = std::mem::zeroed();
        if enabled {
            limits.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        }
        SetInformationJobObject(
            job.as_raw_handle(),
            JobObjectExtendedLimitInformation,
            (&limits as *const JOBOBJECT_EXTENDED_LIMIT_INFORMATION).cast(),
            std::mem::size_of_val(&limits) as u32,
        ) != 0
    }
}
#[cfg(windows)]
fn attach_job(child: &Child) -> Option<std::os::windows::io::OwnedHandle> {
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use windows_sys::Win32::System::JobObjects::{AssignProcessToJobObject, CreateJobObjectW};
    unsafe {
        let job = CreateJobObjectW(std::ptr::null(), std::ptr::null());
        if job.is_null() {
            return None;
        }
        let handle = OwnedHandle::from_raw_handle(job);
        (set_kill_on_close(&handle, true)
            && AssignProcessToJobObject(job, child.as_raw_handle()) != 0)
            .then_some(handle)
    }
}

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
                if let Ok(Some(status)) = child.try_wait() {
                    #[cfg(windows)]
                    if status.success()
                        && let Some(job) = &job
                    {
                        set_kill_on_close(job, false);
                    }
                    return;
                }
                std::thread::sleep(std::time::Duration::from_millis(50));
            }
            #[cfg(windows)]
            if let Some(job) = job {
                use std::os::windows::io::AsRawHandle;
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

fn read_stdout(
    stdout: impl io::Read,
    stderr_tail: Arc<Mutex<VecDeque<String>>>,
    mut tx: Sender<Incoming>,
) {
    let mut reader = BufReader::with_capacity(64 * 1024, stdout);
    let mut buf = Vec::new();
    loop {
        buf.clear();
        match reader.read_until(b'\n', &mut buf) {
            Ok(0) | Err(_) => break,
            Ok(_) => {
                let line = String::from_utf8_lossy(&buf);
                if let Some(rec) = Incoming::parse(line.trim_end_matches('\n'))
                    && futures::executor::block_on(tx.send(rec)).is_err()
                {
                    return;
                }
                if buf.capacity() > 1024 * 1024 {
                    buf = Vec::new();
                }
            }
        }
    }
    let detail = {
        let ring = stderr_tail.lock().unwrap();
        let last: Vec<&str> = ring.iter().rev().take(3).map(String::as_str).collect();
        if last.is_empty() {
            None
        } else {
            let joined = last.into_iter().rev().collect::<Vec<_>>().join(" | ");
            let mut chars = joined.chars();
            let clipped: String = chars.by_ref().take(240).collect();
            Some(if chars.next().is_some() {
                format!("{clipped}…")
            } else {
                clipped
            })
        }
    };
    let _ = futures::executor::block_on(tx.send(Incoming::Closed(detail)));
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

    #[test]
    fn drives_gopi_demo() {
        let bin = gopi_bin();
        let dir = std::env::temp_dir().join(format!("gopi-rpc-test-{}", std::process::id()));
        std::fs::create_dir(&dir).unwrap();
        let (client, mut rx) = RpcClient::spawn(
            &bin,
            &dir,
            &[
                "-demo",
                "-settings",
                "test-settings.json",
                "-no-context-files",
            ],
        )
        .unwrap();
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
            client.send("get_state", Value::Null).unwrap();
            let Incoming::Response {
                command,
                data,
                success,
                ..
            } = rx.next().await.unwrap()
            else {
                panic!("expected a state response");
            };
            assert!(success && command == "get_state");
            let stats = crate::app::Stats::from_state(&data).expect("missing session stats");
            assert!(stats.context_window > 0);
            let session = &data["sessionId"];
            for (mode, expected) in [("default", json!("default")), ("inherit", Value::Null)] {
                client
                    .send(
                        "set_session_approval",
                        json!({"sessionId":session,"mode":mode}),
                    )
                    .unwrap();
                assert!(matches!(
                    rx.next().await.unwrap(),
                    Incoming::Response { success: true, .. }
                ));
                client.send("get_state", Value::Null).unwrap();
                let Incoming::Response {
                    data: state,
                    success: true,
                    ..
                } = rx.next().await.unwrap()
                else {
                    panic!("missing approval state")
                };
                assert_eq!(state["sessionApproval"], expected);
                assert_eq!(state["approvalMode"], data["approvalMode"]);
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
                    Incoming::Closed(_) => panic!("gopi exited early"),
                }
            }
        });
        assert!(got_response);
        assert!(!view.running);
        assert!(view.items.len() >= 2, "{:?}", view.items);
        assert!(view.history_id > 0);
        for cancel in [false, true] {
            let sent = client
                .send("prepare_close", json!({"cancelRunning":cancel}))
                .unwrap();
            assert!(matches!(futures::executor::block_on(rx.next()),
                Some(Incoming::Response {id:Some(id),command,success:true,..}) if id==sent && command=="prepare_close"));
        }
        client.close();
        assert!(client.send("get_state", Value::Null).is_err());
        assert!(matches!(
            futures::executor::block_on(rx.next()),
            Some(Incoming::Closed(_))
        ));
        drop(client);
        finish_shutdown();
        std::fs::remove_dir(dir).unwrap();
    }
}
