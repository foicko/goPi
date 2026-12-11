//! 同一份桌面配置由一个窗口管理。其他启动请求通过本地命名管道交给该窗口。

use std::fs::File;
use std::hash::{DefaultHasher, Hash, Hasher};
use std::io::{self, BufRead, BufReader, Read, Write};
use std::os::windows::io::{AsRawHandle, FromRawHandle};
use std::path::{Path, PathBuf};
use std::ptr::null;
use std::thread;
use std::time::{Duration, Instant};

use futures::channel::mpsc::{UnboundedReceiver, UnboundedSender, unbounded};
use windows_sys::Win32::{
    Foundation::{
        ERROR_ACCESS_DENIED, ERROR_FILE_NOT_FOUND, ERROR_PIPE_BUSY, ERROR_PIPE_CONNECTED,
        INVALID_HANDLE_VALUE,
    },
    Storage::FileSystem::{FILE_FLAG_FIRST_PIPE_INSTANCE, PIPE_ACCESS_DUPLEX},
    System::Pipes::{
        ConnectNamedPipe, CreateNamedPipeW, DisconnectNamedPipe, PIPE_REJECT_REMOTE_CLIENTS,
    },
};

pub fn listen_or_forward(
    config: &Path,
    folder: &Option<PathBuf>,
) -> io::Result<Option<UnboundedReceiver<Option<PathBuf>>>> {
    let mut key = DefaultHasher::new();
    config.hash(&mut key);
    let name = format!(r"\\.\pipe\gopi-desktop-{:016x}", key.finish());
    let wide: Vec<_> = name.encode_utf16().chain([0]).collect();
    let deadline = Instant::now() + Duration::from_secs(3);
    loop {
        let handle = unsafe {
            CreateNamedPipeW(
                wide.as_ptr(),
                PIPE_ACCESS_DUPLEX | FILE_FLAG_FIRST_PIPE_INSTANCE,
                PIPE_REJECT_REMOTE_CLIENTS,
                1,
                64,
                4096,
                0,
                null(),
            )
        };
        if handle != INVALID_HANDLE_VALUE {
            let pipe = unsafe { File::from_raw_handle(handle) };
            let (tx, rx) = unbounded();
            thread::Builder::new()
                .name("gopi-open-workspace".into())
                .spawn(move || serve(pipe, tx))?;
            return Ok(Some(rx));
        }
        let error = io::Error::last_os_error();
        if ![ERROR_ACCESS_DENIED, ERROR_PIPE_BUSY]
            .iter()
            .any(|code| error.raw_os_error() == Some(*code as i32))
        {
            return Err(error);
        }

        match File::options().read(true).write(true).open(&name) {
            Ok(mut client) => {
                let mut request = serde_json::to_vec(folder)?;
                request.push(b'\n');
                client.write_all(&request)?;
                client.read_exact(&mut [0])?;
                return Ok(None);
            }
            Err(error)
                if Instant::now() < deadline
                    && [ERROR_PIPE_BUSY, ERROR_FILE_NOT_FOUND]
                        .iter()
                        .any(|code| error.raw_os_error() == Some(*code as i32)) =>
            {
                thread::sleep(Duration::from_millis(20));
            }
            Err(error) => return Err(error),
        }
    }
}

fn serve(pipe: File, tx: UnboundedSender<Option<PathBuf>>) {
    let handle = pipe.as_raw_handle();
    loop {
        if unsafe { ConnectNamedPipe(handle, std::ptr::null_mut()) } == 0
            && io::Error::last_os_error().raw_os_error() != Some(ERROR_PIPE_CONNECTED as i32)
        {
            break;
        }
        let mut request = Vec::new();
        let result = BufReader::new((&pipe).take(256 * 1024)).read_until(b'\n', &mut request);
        let mut stream = &pipe;
        if result.is_ok()
            && request.last() == Some(&b'\n')
            && let Ok(folder) = serde_json::from_slice(&request)
        {
            if tx.unbounded_send(folder).is_err() {
                break;
            }
            // 等客户端读到收件确认，再断开以接收下一次启动。
            if stream.write_all(b"\n").is_ok() {
                let _ = pipe.sync_all();
            }
        }
        unsafe { DisconnectNamedPipe(handle) };
    }
}
