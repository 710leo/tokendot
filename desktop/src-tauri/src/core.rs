//! Lifecycle of the Go core: start it, wait until it answers, restart it when
//! it dies, stop it on quit. Nothing here knows about Tauri, so the shell's
//! windows only see three events: ready, restarting and failed.

use std::collections::VecDeque;
use std::io::{BufRead, BufReader, Read, Write};
use std::net::{SocketAddr, TcpStream};
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU16, Ordering::SeqCst};
use std::sync::mpsc::{self, RecvTimeoutError};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

const READY_TIMEOUT: Duration = Duration::from_secs(15);
const QUOTA_RESPONSE_TIMEOUT: Duration = Duration::from_secs(35);
const MAX_RESTARTS: u32 = 3;
/// A core that stayed up this long earns a fresh set of restarts, so only a
/// crash loop ends on the error page, not three crashes spread over a week.
const STABLE_UPTIME: Duration = Duration::from_secs(60);
const STDERR_LINES: usize = 20;

pub enum Event {
    Ready(u16),
    Restarting,
    /// The core will not come back without a retry; the text includes its last stderr lines.
    Failed(String),
}

/// How one run of the core ended.
enum End {
    Quit,
    Exited { uptime: Duration, why: String },
    /// Restarting would not help: the binary is missing, or the core hangs.
    Fatal(String),
}

pub struct Core {
    pub token: String,
    /// 0 while no core is ready.
    port: AtomicU16,
    child: Mutex<Option<Child>>,
    quitting: AtomicBool,
    supervising: AtomicBool,
    stderr_tail: Arc<Mutex<VecDeque<String>>>,
}

impl Core {
    pub fn new() -> Self {
        let mut bytes = [0u8; 16];
        getrandom::fill(&mut bytes).expect("no system randomness");
        Core {
            token: bytes.iter().map(|b| format!("{b:02x}")).collect(),
            port: AtomicU16::new(0),
            child: Mutex::new(None),
            quitting: AtomicBool::new(false),
            supervising: AtomicBool::new(false),
            stderr_tail: Arc::default(),
        }
    }

    pub fn port(&self) -> Option<u16> {
        Some(self.port.load(SeqCst)).filter(|&p| p != 0)
    }

    /// While the panel shows its saved quota, refresh it off the UI thread.
    /// An open during startup can wait for the core to become ready.
    pub fn refresh_agy_limits(self: &Arc<Self>) {
        self.refresh_limits("/api/v1/limits/agy/refresh");
    }

    pub fn refresh_kimi_limits(self: &Arc<Self>) {
        self.refresh_limits("/api/v1/limits/kimi-code/refresh");
    }

    fn refresh_limits(self: &Arc<Self>, path: &'static str) {
        let core = self.clone();
        thread::spawn(move || {
            let deadline = Instant::now() + READY_TIMEOUT;
            while !core.quitting.load(SeqCst) {
                if let Some(port) = core.port() {
                    let _ = request("POST", port, path, &core.token, QUOTA_RESPONSE_TIMEOUT);
                    return;
                }
                if Instant::now() >= deadline {
                    return;
                }
                thread::sleep(Duration::from_millis(100));
            }
        });
    }

    /// Runs the core on a background thread until the app quits or the core
    /// fails for good. Does nothing if a supervisor is already running, so a
    /// retry click can never start a second core.
    pub fn supervise(self: Arc<Self>, on: impl Fn(Event) + Send + 'static) {
        if self.supervising.swap(true, SeqCst) {
            return;
        }
        thread::spawn(move || {
            let failure = self.supervise_loop(&on);
            self.supervising.store(false, SeqCst);
            if let Some(why) = failure {
                on(Event::Failed(why));
            }
        });
    }

    fn supervise_loop(&self, on: &dyn Fn(Event)) -> Option<String> {
        let mut restarts = 0;
        loop {
            match self.run_once(on) {
                End::Quit => return None,
                End::Fatal(why) => return Some(self.with_stderr(why)),
                End::Exited { uptime, why } => {
                    if uptime >= STABLE_UPTIME {
                        restarts = 0;
                    }
                    if restarts == MAX_RESTARTS {
                        return Some(self.with_stderr(why));
                    }
                    restarts += 1;
                    on(Event::Restarting);
                    thread::sleep(Duration::from_millis(250 << restarts)); // 0.5 s, 1 s, 2 s
                }
            }
        }
    }

    fn run_once(&self, on: &dyn Fn(Event)) -> End {
        let first_line = match self.spawn() {
            Ok(rx) => rx,
            Err(end) => return end,
        };
        let port = match self.wait_ready(&first_line) {
            Ok(port) => port,
            Err(end) => return end,
        };
        self.port.store(port, SeqCst);
        on(Event::Ready(port));
        let ready_at = Instant::now();
        let why = self.wait_exit();
        self.port.store(0, SeqCst);
        self.ended(ready_at.elapsed(), why)
    }

    fn ended(&self, uptime: Duration, why: String) -> End {
        if self.quitting.load(SeqCst) {
            End::Quit
        } else {
            End::Exited { uptime, why }
        }
    }

    fn spawn(&self) -> Result<mpsc::Receiver<String>, End> {
        let exe = core_path().map_err(|e| End::Fatal(format!("cannot locate the core: {e}")))?;
        let mut cmd = Command::new(&exe);
        // The environment is inherited as is: later the core needs the user's
        // PATH to find `claude` and `codex`, and it resolves that itself.
        // The token goes through stdin: any program of the user, a coding agent
        // included, can read the arguments of a process.
        cmd.args(["serve", "--port", "0", "--token-stdin", "--parent-pid"])
            .arg(std::process::id().to_string())
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        // A development build or a preview must not take over the user's CLI.
        if let Some(file) = std::env::var_os("TOKENDOT_STATIC") {
            cmd.arg("--static").arg(file);
        } else if !cfg!(debug_assertions) {
            cmd.arg("--desktop");
        }
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000; // the core is a console program
            cmd.creation_flags(CREATE_NO_WINDOW);
        }

        // Spawning under the lock, after checking `quitting`, means stop() can
        // never miss a core that was being started at the same moment.
        let mut slot = self.child.lock().unwrap();
        if self.quitting.load(SeqCst) {
            return Err(End::Quit);
        }
        let mut child = cmd
            .spawn()
            .map_err(|e| End::Fatal(format!("cannot start {}: {e}", exe.display())))?;
        // A failure means that the core is gone already, which wait_ready sees.
        // Dropping the pipe afterwards closes it.
        let mut stdin = child.stdin.take().expect("piped stdin");
        let _ = writeln!(stdin, "{}", self.token);
        drop(stdin);

        let (tx, rx) = mpsc::channel();
        let stdout = child.stdout.take().expect("piped stdout");
        thread::spawn(move || {
            let mut lines = BufReader::new(stdout).lines();
            if let Some(Ok(first)) = lines.next() {
                let _ = tx.send(first);
            }
            drop(tx);
            // Keep draining so the core never blocks on a full pipe.
            for _ in lines {}
        });

        let tail = self.stderr_tail.clone();
        tail.lock().unwrap().clear();
        let stderr = child.stderr.take().expect("piped stderr");
        thread::spawn(move || {
            for line in BufReader::new(stderr).lines().map_while(Result::ok) {
                eprintln!("[core] {line}");
                let mut tail = tail.lock().unwrap();
                if tail.len() == STDERR_LINES {
                    tail.pop_front();
                }
                tail.push_back(line);
            }
        });

        *slot = Some(child);
        Ok(rx)
    }

    /// Waits for the core's `listening` line, then for /api/v1/status to answer 200.
    fn wait_ready(&self, first_line: &mpsc::Receiver<String>) -> Result<u16, End> {
        let deadline = Instant::now() + READY_TIMEOUT;
        let line = match first_line.recv_timeout(READY_TIMEOUT) {
            Ok(line) => line,
            // stdout closed without a line: the core exited (or is about to).
            Err(RecvTimeoutError::Disconnected) => {
                let why = self.wait_exit();
                return Err(self.ended(Duration::ZERO, why));
            }
            Err(RecvTimeoutError::Timeout) => return Err(self.give_up("the core did not report its port")),
        };
        let Some(port) = parse_listening(&line) else {
            return Err(self.give_up(&format!("unexpected first line from the core: {line}")));
        };
        while Instant::now() < deadline {
            if let Some(why) = self.poll_exit() {
                return Err(self.ended(Duration::ZERO, why));
            }
            if get(port, "/api/v1/status", &self.token).is_some_and(|(status, _)| status == 200) {
                return Ok(port);
            }
            thread::sleep(Duration::from_millis(100));
        }
        Err(self.give_up("the core did not become ready within 15 seconds"))
    }

    fn give_up(&self, why: &str) -> End {
        if let Some(mut child) = self.child.lock().unwrap().take() {
            terminate(&mut child, Duration::from_secs(1));
        }
        if self.quitting.load(SeqCst) {
            End::Quit
        } else {
            End::Fatal(why.to_string())
        }
    }

    /// Returns how the core ended once it has, including when stop() took it.
    fn poll_exit(&self) -> Option<String> {
        let mut slot = self.child.lock().unwrap();
        let Some(child) = slot.as_mut() else {
            return Some("the core was stopped".into());
        };
        match child.try_wait() {
            Ok(None) => None,
            Ok(Some(status)) => {
                *slot = None;
                Some(format!("the core exited ({status})"))
            }
            Err(e) => {
                *slot = None;
                Some(format!("lost track of the core: {e}"))
            }
        }
    }

    // Polling keeps the child in the mutex, where stop() can reach it; a
    // blocking wait() would need to own it.
    fn wait_exit(&self) -> String {
        loop {
            if let Some(why) = self.poll_exit() {
                return why;
            }
            thread::sleep(Duration::from_millis(200));
        }
    }

    fn with_stderr(&self, why: String) -> String {
        let tail = self.stderr_tail.lock().unwrap();
        if tail.is_empty() {
            return why;
        }
        let lines: Vec<&str> = tail.iter().map(String::as_str).collect();
        format!("{why}\n\n{}", lines.join("\n"))
    }

    /// Lets `supervise` start the core again after `stop`, as when installing
    /// an update failed.
    pub fn resume(&self) {
        self.quitting.store(false, SeqCst);
    }

    /// Stops the core for good (no restart follows) and waits up to two
    /// seconds for a clean exit before killing it.
    pub fn stop(&self) {
        self.quitting.store(true, SeqCst);
        let child = self.child.lock().unwrap().take();
        if let Some(mut child) = child {
            terminate(&mut child, Duration::from_secs(2));
        }
    }
}

fn terminate(child: &mut Child, grace: Duration) {
    // SIGTERM lets the core close its database cleanly. Windows has no
    // equivalent for a windowless console process, so there it is killed
    // directly; SQLite's journal makes that safe.
    #[cfg(unix)]
    {
        unsafe { libc::kill(child.id() as libc::pid_t, libc::SIGTERM) };
        let deadline = Instant::now() + grace;
        while Instant::now() < deadline {
            if let Ok(Some(_)) = child.try_wait() {
                return;
            }
            thread::sleep(Duration::from_millis(50));
        }
    }
    #[cfg(not(unix))]
    let _ = grace;
    let _ = child.kill();
    let _ = child.wait();
}

/// Tauri's bundler copies `externalBin` next to the shell executable without
/// the target-triple suffix, in dev builds as well as in the app bundle.
fn core_path() -> std::io::Result<PathBuf> {
    let name = if cfg!(windows) { "tokendot.exe" } else { "tokendot" };
    Ok(std::env::current_exe()?.with_file_name(name))
}

fn parse_listening(line: &str) -> Option<u16> {
    let v: serde_json::Value = serde_json::from_str(line).ok()?;
    if v["event"] != "listening" {
        return None;
    }
    v["port"].as_u64()?.try_into().ok().filter(|&p| p != 0)
}

pub fn get(port: u16, path: &str, token: &str) -> Option<(u16, String)> {
    request("GET", port, path, token, Duration::from_secs(5))
}

/// The shell's fixed loopback requests use HTTP/1.0 so the server closes the
/// connection after an unchunked body.
fn request(method: &str, port: u16, path: &str, token: &str, timeout: Duration) -> Option<(u16, String)> {
    let addr = SocketAddr::from(([127, 0, 0, 1], port));
    let mut conn = TcpStream::connect_timeout(&addr, Duration::from_secs(2)).ok()?;
    conn.set_read_timeout(Some(timeout)).ok()?;
    write!(conn, "{method} {path} HTTP/1.0\r\nHost: 127.0.0.1:{port}\r\nAuthorization: Bearer {token}\r\nContent-Length: 0\r\n\r\n").ok()?;
    let mut resp = String::new();
    conn.read_to_string(&mut resp).ok()?;
    let status = resp.split(' ').nth(1)?.parse().ok()?;
    let body = resp.split_once("\r\n\r\n").map_or("", |(_, body)| body);
    Some((status, body.to_string()))
}

/// Today's tokens from /api/v1/today, the four classes summed as the tray
/// panel sums them; None on any failure. "Today" is the local day, as in the
/// panel: without a zone the core counts from midnight UTC, and the two
/// numbers would differ.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
pub fn today_tokens(port: u16, token: &str) -> Option<f64> {
    let path = match iana_time_zone::get_timezone() {
        Ok(tz) => format!("/api/v1/today?tz={}", query_escape(&tz)),
        Err(_) => "/api/v1/today".to_string(),
    };
    let (status, body) = get(port, &path, token)?;
    if status != 200 {
        return None;
    }
    let v: serde_json::Value = serde_json::from_str(&body).ok()?;
    let tokens = &v["totals"]["tokens"];
    ["input", "output", "cache_read", "cache_write"].iter().map(|k| tokens[k].as_f64()).sum()
}

/// Percent-encodes a query value. Zone names are ASCII, but "Etc/GMT+8" has
/// a '+', which a query would read as a space.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
fn query_escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    for b in s.bytes() {
        if b.is_ascii_alphanumeric() || b"/_-.~".contains(&b) {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn zone_in_query() {
        assert_eq!(query_escape("Asia/Singapore"), "Asia/Singapore");
        assert_eq!(query_escape("America/Argentina/Buenos_Aires"), "America/Argentina/Buenos_Aires");
        assert_eq!(query_escape("Etc/GMT+8"), "Etc/GMT%2B8");
    }

    #[test]
    fn listening_line() {
        let line = r#"{"event":"listening","port":51234,"url":"http://127.0.0.1:51234/?token=x"}"#;
        assert_eq!(parse_listening(line), Some(51234));
        assert_eq!(parse_listening(r#"{"event":"other","port":1}"#), None);
        assert_eq!(parse_listening(r#"{"event":"listening","port":70000}"#), None);
        assert_eq!(parse_listening("panic: boom"), None);
    }

    #[test]
    fn token_is_random_hex() {
        let (a, b) = (Core::new().token, Core::new().token);
        assert_eq!(a.len(), 32);
        assert!(a.chars().all(|c| c.is_ascii_hexdigit()));
        assert_ne!(a, b);
    }

    #[test]
    fn quota_refresh_posts_when_core_becomes_ready() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        listener.set_nonblocking(true).unwrap();
        let core = Arc::new(Core::new());
        core.refresh_agy_limits();
        core.port.store(listener.local_addr().unwrap().port(), SeqCst);

        let deadline = Instant::now() + Duration::from_secs(3);
        let (mut socket, _) = loop {
            match listener.accept() {
                Ok(conn) => break conn,
                Err(e) if e.kind() == std::io::ErrorKind::WouldBlock && Instant::now() < deadline => {
                    thread::sleep(Duration::from_millis(10));
                }
                Err(e) => panic!("waiting for quota refresh: {e}"),
            }
        };
        socket.set_nonblocking(false).unwrap();
        socket.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
        let mut reader = BufReader::new(&mut socket);
        let mut headers = String::new();
        while reader.read_line(&mut headers).unwrap() > 0 && !headers.ends_with("\r\n\r\n") {}
        assert!(headers.starts_with("POST /api/v1/limits/agy/refresh HTTP/1.0\r\n"));
        assert!(headers.contains(&format!("Authorization: Bearer {}\r\n", core.token)));
        assert!(headers.contains("Content-Length: 0\r\n"));
        socket.write_all(b"HTTP/1.0 200 OK\r\nContent-Length: 0\r\n\r\n").unwrap();
    }

    #[test]
    fn kimi_quota_refresh_posts_when_core_becomes_ready() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        listener.set_nonblocking(true).unwrap();
        let core = Arc::new(Core::new());
        core.refresh_kimi_limits();
        core.port.store(listener.local_addr().unwrap().port(), SeqCst);

        let deadline = Instant::now() + Duration::from_secs(3);
        let (mut socket, _) = loop {
            match listener.accept() {
                Ok(conn) => break conn,
                Err(e) if e.kind() == std::io::ErrorKind::WouldBlock && Instant::now() < deadline => {
                    thread::sleep(Duration::from_millis(10));
                }
                Err(e) => panic!("waiting for kimi quota refresh: {e}"),
            }
        };
        socket.set_nonblocking(false).unwrap();
        socket.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
        let mut reader = BufReader::new(&mut socket);
        let mut headers = String::new();
        while reader.read_line(&mut headers).unwrap() > 0 && !headers.ends_with("\r\n\r\n") {}
        assert!(headers.starts_with("POST /api/v1/limits/kimi-code/refresh HTTP/1.0\r\n"));
        assert!(headers.contains(&format!("Authorization: Bearer {}\r\n", core.token)));
        assert!(headers.contains("Content-Length: 0\r\n"));
        socket.write_all(b"HTTP/1.0 200 OK\r\nContent-Length: 0\r\n\r\n").unwrap();
    }
}
