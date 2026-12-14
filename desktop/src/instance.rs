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

pub type Request = (Option<PathBuf>, std::sync::mpsc::Sender<bool>);

pub fn listen_or_forward(
    config: &Path,
    folder: &Option<PathBuf>,
) -> io::Result<Option<UnboundedReceiver<Request>>> {
    let mut key = DefaultHasher::new();
    config.to_string_lossy().to_lowercase().hash(&mut key);
    let name = format!(r"\\.\pipe\gopi-desktop-{:016x}", key.finish());
    let wide: Vec<_> = name.encode_utf16().chain([0]).collect();
    let deadline = Instant::now() + Duration::from_secs(15);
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
                let mut ack = [0];
                if client
                    .write_all(&request)
                    .and_then(|_| client.read_exact(&mut ack))
                    .is_ok()
                    && ack == [1]
                {
                    return Ok(None);
                }
                if Instant::now() >= deadline {
                    return Err(io::Error::new(
                        io::ErrorKind::TimedOut,
                        "旧窗口未能接收请求",
                    ));
                }
                thread::sleep(Duration::from_millis(50));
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

fn serve(pipe: File, tx: UnboundedSender<Request>) {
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
            let (reply, ack) = std::sync::mpsc::channel();
            if tx.unbounded_send((folder, reply)).is_err() {
                break;
            }
            let accepted = ack.recv_timeout(Duration::from_secs(5)).unwrap_or(false);
            if stream.write_all(&[u8::from(accepted)]).is_ok() {
                let _ = pipe.sync_all();
            }
        }
        unsafe { DisconnectNamedPipe(handle) };
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use futures::StreamExt;

    #[test]
    fn forwarding_retries_until_window_accepts() {
        let config = std::env::temp_dir().join(format!("goPi-{}-test.json", std::process::id()));
        let mut rx = listen_or_forward(&config, &None).unwrap().unwrap();
        let alias = PathBuf::from(config.to_string_lossy().to_uppercase());
        let client = thread::spawn(move || {
            listen_or_forward(&alias, &Some("folder".into()))
                .unwrap()
                .is_none()
        });
        for accepted in [false, true] {
            let (path, reply) = futures::executor::block_on(rx.next()).unwrap();
            assert_eq!(path, Some("folder".into()));
            reply.send(accepted).unwrap();
        }
        assert!(client.join().unwrap());
    }
}
