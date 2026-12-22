//! TokenDot desktop shell: a tray icon, two windows, and the lifecycle of the
//! Go core that serves the interface. Everything else belongs in the core,
//! which is why this file stays small.

// Without this, Windows opens a console window next to the app.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod core;
mod update;

use std::sync::atomic::{AtomicBool, Ordering::SeqCst};
use std::sync::{Arc, LazyLock, Mutex};
use std::time::{Duration, Instant};

use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::webview::{cookie::SameSite, Cookie, DownloadEvent, PageLoadEvent, PageLoadPayload};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, LogicalSize, Manager, PhysicalPosition, RunEvent, Url, Webview, WebviewUrl, WebviewWindow, WebviewWindowBuilder, WindowEvent};

use crate::core::{Core, Event};

/// Where the core serves the tray panel.
const PANEL_PATH: &str = "/#/popover";

/// The cookie the core accepts in place of the bearer token.
const TOKEN_COOKIE: &str = "tokendot_token";

const MAIN: &str = "main";
const PANEL: &str = "panel";
const TRAY: &str = "tray";

/// Logical size bounds of the tray panel. Its width stays fixed; its height
/// follows the rendered content up to PANEL_MAX_HEIGHT so short views leave no
/// empty band below the footer and tall ones scroll inside the panel.
const PANEL_WIDTH: f64 = 340.0;
const PANEL_MIN_HEIGHT: f64 = 80.0;
const PANEL_MAX_HEIGHT: f64 = 440.0;

/// The interface languages, named as the web interface names them.
const LANGS: [&str; 5] = ["en", "zh", "zh-Hant", "ja", "ko"];

/// The interface language for a BCP 47 tag such as "zh-Hant-TW", "ja-JP" or "fr-FR", or None for one TokenDot does not have.
fn lang_of(tag: &str) -> Option<&'static str> {
    let tag = tag.to_ascii_lowercase().replace('_', "-");
    let mut parts = tag.split('-');
    match parts.next()? {
        "zh" => {
            let rest: Vec<&str> = parts.collect();
            // Traditional by script, or by the regions that write it when no script is given.
            let hant = rest.contains(&"hant") || (!rest.contains(&"hans") && rest.iter().any(|r| matches!(*r, "tw" | "hk" | "mo")));
            Some(if hant { "zh-Hant" } else { "zh" })
        }
        "en" => Some("en"),
        "ja" => Some("ja"),
        "ko" => Some("ko"),
        _ => None,
    }
}

/// The first of the system's preferred languages that TokenDot has, else English, as the web interface picks it.
static SYS_LANG: LazyLock<&'static str> = LazyLock::new(|| sys_locale::get_locales().find_map(|l| lang_of(&l)).unwrap_or("en"));

/// Where Tauri serves the bundled pages (ui/). Windows' WebView2 cannot use
/// a custom scheme, so Tauri maps it to a reserved http host there.
#[cfg(windows)]
const LOCAL_ORIGIN: &str = "http://tauri.localhost";
#[cfg(not(windows))]
const LOCAL_ORIGIN: &str = "tauri://localhost";

/// Defines `window.__TOKENDOT_SHELL__` in both windows. The origin test only
/// keeps the object off other pages; the real check happens in Rust, and the
/// main window's capability grants it `open_external`, `sync_prefs` and the
/// update commands only.
const SHELL_BRIDGE: &str = r#"
if (location.protocol === "http:" && location.hostname === "127.0.0.1") {
  const call = (cmd, args) => window.__TAURI_INTERNALS__.invoke(cmd, args);
  Object.defineProperty(window, "__TOKENDOT_SHELL__", {
    value: Object.freeze({
      open: (hash) => call("open", hash ? { hash } : {}),
      openExternal: (url) => call("open_external", { url }),
      resizePanel: (height) => call("resize_panel", { height }),
      syncPrefs: (lang, broadcast = false) => call("sync_prefs", { lang, broadcast: !!broadcast }),
      updateState: (offer) => call("update_state", { offer: offer || null }),
      startUpdate: (action, expectedVersion) => call("start_update", { action, expectedVersion }),
      reviewUpdate: () => call("review_update"),
      takeUpdateReview: () => call("take_update_review"),
      quit: () => call("quit"),
    }),
  });
}
"#;

fn main() {
    tauri::Builder::default()
        // Registered first: a second launch hands over to the first and exits
        // before anything else (including the core) starts.
        .plugin(tauri_plugin_single_instance::init(|app, _, _| show_main(app)))
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(Arc::new(Core::new()))
        .invoke_handler(tauri::generate_handler![
            open,
            open_external,
            quit,
            retry,
            resize_panel,
            sync_prefs,
            update::update_state,
            review_update,
            take_update_review,
            update::start_update
        ])
        .setup(|app| {
            let app = app.handle();
            create_main(app)?;
            #[cfg(not(target_os = "linux"))]
            create_panel(app)?;
            create_tray(app)?;
            start_core(app);
            #[cfg(target_os = "macos")]
            {
                let app = app.clone();
                std::thread::spawn(move || loop {
                    std::thread::sleep(Duration::from_secs(60));
                    refresh_title(&app);
                });
            }
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("failed to build TokenDot")
        .run(|app, event| match event {
            // Every way out (tray Quit, Cmd+Q, log out) ends here. An update
            // that was downloaded but not installed is installed now.
            RunEvent::Exit => {
                app.state::<Arc<Core>>().stop();
                update::install_on_exit();
            }
            // Dock icon clicked, or the app opened again through LaunchServices.
            #[cfg(target_os = "macos")]
            RunEvent::Reopen { .. } => show_main(app),
            _ => {}
        });
}

fn local_page() -> WebviewUrl {
    WebviewUrl::App(format!("index.html?lang={}", *SYS_LANG).into())
}

fn create_main(app: &AppHandle) -> tauri::Result<()> {
    set_loading(MAIN, true);
    let win = WebviewWindowBuilder::new(app, MAIN, local_page())
        .on_page_load(page_loaded)
        .on_download(on_download)
        .title("TokenDot")
        .inner_size(1180.0, 780.0)
        .min_inner_size(880.0, 560.0)
        // Shrunk to fit the screen minus the taskbar, dock or panel, and
        // centered in it: Windows would otherwise cascade each launch further
        // down, under the taskbar, and 780 does not fit a 768-pixel screen.
        .prevent_overflow()
        .center()
        .visible(false)
        // For opening the release page: Linux has no panel to do it.
        .initialization_script(SHELL_BRIDGE)
        .build()?;
    hide_on_close(&win);
    Ok(())
}

#[cfg(not(target_os = "linux"))]
fn create_panel(app: &AppHandle) -> tauri::Result<()> {
    set_loading(PANEL, true);
    let win = WebviewWindowBuilder::new(app, PANEL, local_page())
        .on_page_load(page_loaded)
        .title("TokenDot") // never drawn, but read by accessibility tools
        .inner_size(PANEL_WIDTH, PANEL_MAX_HEIGHT)
        .decorations(false)
        // The page defines the panel's rounded shape.
        .transparent(true)
        // The native shadow draws a dark stroke around the panel on macOS.
        .shadow(false)
        .no_redirection_bitmap(cfg!(windows))
        .resizable(false)
        .skip_taskbar(true)
        .always_on_top(true)
        // Otherwise macOS switches to the Space the panel was created on.
        .visible_on_all_workspaces(true)
        .visible(false)
        .initialization_script(SHELL_BRIDGE)
        .build()?;
    hide_on_close(&win);
    let panel = win.clone();
    win.on_window_event(move |event| {
        if let WindowEvent::Focused(false) = event {
            let _ = panel.hide();
            *PANEL_BLURRED_AT.lock().unwrap() = Some(Instant::now());
        }
    });
    Ok(())
}

/// The file name of each download let through, until it ends.
static DOWNLOADS: Mutex<Vec<(String, String)>> = Mutex::new(Vec::new());

/// Saving a share image. The main window's page draws a PNG and clicks a
/// download link to a blob: URL of its own; nothing else may download. The
/// webview saves it in the Downloads folder under the page's file name,
/// numbered when the name is taken, and the page hears how it went as a
/// `tokendot:download` event whose detail is { url, ok, name }.
fn on_download(webview: Webview, event: DownloadEvent<'_>) -> bool {
    let port = webview.state::<Arc<Core>>().port();
    match event {
        DownloadEvent::Requested { url, destination } => {
            let png = destination.extension().is_some_and(|e| e.eq_ignore_ascii_case("png"));
            if !png || from_core(&webview).is_err() || !is_core_blob(&url, port) {
                return false;
            }
            let name = destination.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default();
            DOWNLOADS.lock().unwrap().push((url.to_string(), name));
            true
        }
        DownloadEvent::Finished { url, success, .. } => {
            let name = {
                let mut list = DOWNLOADS.lock().unwrap();
                list.iter().position(|(u, _)| u == url.as_str()).map(|i| list.remove(i).1)
            };
            let detail = serde_json::json!({ "url": url.as_str(), "ok": success, "name": name });
            if webview.url().is_ok_and(|u| is_core_url(&u, port)) {
                let _ = webview.eval(format!("window.dispatchEvent(new CustomEvent('tokendot:download', {{ detail: {detail} }}))"));
            }
            true
        }
        _ => false,
    }
}

/// A blob: URL made by the running core's page: blob:http://127.0.0.1:<port>/<uuid>.
fn is_core_blob(url: &Url, port: Option<u16>) -> bool {
    url.scheme() == "blob" && Url::parse(url.path()).is_ok_and(|inner| is_core_url(&inner, port))
}

/// Closing a window only hides it; the app lives in the tray until Quit.
fn hide_on_close(win: &WebviewWindow) {
    let w = win.clone();
    win.on_window_event(move |event| {
        if let WindowEvent::CloseRequested { api, .. } = event {
            api.prevent_close();
            if w.label() == MAIN {
                REVIEW_PENDING.store(false, SeqCst);
                let _ = w.eval("window.dispatchEvent(new Event('tokendot:close-review'))");
            }
            let _ = w.hide();
        }
    });
}

static TRAY_LANG: Mutex<Option<&'static str>> = Mutex::new(None);

/// The tray menu's two items, "Open TokenDot" and "Quit", in a language.
fn tray_text(lang: &str) -> (&'static str, &'static str) {
    match lang {
        "zh" => ("打开 TokenDot", "退出"),
        "zh-Hant" => ("開啟 TokenDot", "結束"),
        "ja" => ("TokenDot を開く", "終了"),
        "ko" => ("TokenDot 열기", "종료"),
        _ => ("Open TokenDot", "Quit"),
    }
}

/// Open, the update item while there is a newer version, and Quit.
fn build_tray_menu(app: &AppHandle, lang: &str) -> tauri::Result<Menu<tauri::Wry>> {
    let (open_text, quit_text) = tray_text(lang);
    let open = MenuItem::with_id(app, "open", open_text, true, None::<&str>)?;
    let quit = MenuItem::with_id(app, "quit", quit_text, true, None::<&str>)?;
    let separator = PredefinedMenuItem::separator(app)?;
    match update::tray_item(lang) {
        Some((text, enabled)) => {
            let update = MenuItem::with_id(app, "update", text, enabled, None::<&str>)?;
            Menu::with_items(app, &[&open, &update, &separator, &quit])
        }
        None => Menu::with_items(app, &[&open, &separator, &quit]),
    }
}

fn update_tray_menu(app: &AppHandle, lang: &'static str) {
    let mut cur = TRAY_LANG.lock().unwrap();
    if *cur == Some(lang) {
        return;
    }
    if let Some(tray) = app.tray_by_id(TRAY) {
        if let Ok(menu) = build_tray_menu(app, lang) {
            if tray.set_menu(Some(menu)).is_ok() {
                *cur = Some(lang);
            }
        }
    }
}

/// Rebuilds the tray menu in its current language, for the update item.
fn refresh_tray_menu(app: &AppHandle) {
    let cur = TRAY_LANG.lock().unwrap();
    let lang = cur.unwrap_or(*SYS_LANG);
    if let Some(tray) = app.tray_by_id(TRAY) {
        if let Ok(menu) = build_tray_menu(app, lang) {
            let _ = tray.set_menu(Some(menu));
        }
    }
}

fn create_tray(app: &AppHandle) -> tauri::Result<()> {
    let lang = *SYS_LANG;
    let menu = build_tray_menu(app, lang)?;
    *TRAY_LANG.lock().unwrap() = Some(lang);

    // Linux tray hosts only show the menu, whatever is set here.
    let tray = TrayIconBuilder::with_id(TRAY)
        .tooltip("TokenDot")
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(|app, event| match event.id().as_ref() {
            "open" => show_main(app),
            "update" => request_update_review(app),
            "quit" => app.exit(0),
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, rect, .. } = event {
                toggle_panel(tray.app_handle(), rect);
            }
        });

    // A template image is drawn by macOS in the menu bar's own color.
    #[cfg(target_os = "macos")]
    let tray = tray.icon(Image::from_bytes(include_bytes!("../icons/tray-template.png"))?).icon_as_template(true);
    #[cfg(not(target_os = "macos"))]
    let tray = tray.icon(Image::from_bytes(include_bytes!("../icons/tray.png"))?);

    tray.build(app)?;
    Ok(())
}

static PANEL_BLURRED_AT: Mutex<Option<Instant>> = Mutex::new(None);
static PANEL_HEIGHT: Mutex<f64> = Mutex::new(PANEL_MAX_HEIGHT);
static LAST_TRAY_RECT: Mutex<Option<tauri::Rect>> = Mutex::new(None);

fn toggle_panel(app: &AppHandle, icon: tauri::Rect) {
    let Some(panel) = app.get_webview_window(PANEL) else { return };
    if panel.is_visible().unwrap_or(false) {
        let _ = panel.hide();
        return;
    }
    // Clicking the icon while the panel is open first blurs the panel, which
    // hides it; without this the same click would show it again.
    if PANEL_BLURRED_AT.lock().unwrap().is_some_and(|at| at.elapsed() < Duration::from_millis(300)) {
        return;
    }
    *LAST_TRAY_RECT.lock().unwrap() = Some(icon.clone());
    place_panel(&panel, icon);
    if panel.show().is_err() {
        return;
    }
    // Focus also activates the app, without which the panel never gets the blur that hides it.
    let _ = panel.set_focus();
    let core = app.state::<Arc<Core>>();
    core.refresh_agy_limits();
    core.refresh_kimi_limits();
}

/// Centers the panel on the tray icon, below it on macOS (menu bar at the
/// top) and above it on Windows (task bar usually at the bottom), then keeps
/// it inside the monitor's work area. All in physical pixels: the tray
/// reports physical coordinates, so the logical panel size is scaled first.
fn place_panel(panel: &WebviewWindow, icon: tauri::Rect) {
    let pos = icon.position.to_physical::<f64>(1.0);
    let size = icon.size.to_physical::<f64>(1.0);
    // Not monitor_from_point: it takes points on macOS but pixels on Windows.
    let (cx, cy) = (pos.x + size.width / 2.0, pos.y + size.height / 2.0);
    let monitors = panel.available_monitors().unwrap_or_default();
    let Some(monitor) = monitors.into_iter().find(|m| {
        let (p, s) = (m.position(), m.size());
        (p.x as f64..p.x as f64 + s.width as f64).contains(&cx) && (p.y as f64..p.y as f64 + s.height as f64).contains(&cy)
    }) else {
        return;
    };
    let scale = monitor.scale_factor();
    let panel_h = *PANEL_HEIGHT.lock().unwrap();
    let (w, h) = (PANEL_WIDTH * scale, panel_h * scale);
    let x = cx - w / 2.0;
    let y = if cfg!(target_os = "macos") { pos.y + size.height } else { pos.y - h };
    let area = monitor.work_area();
    let (left, top) = (area.position.x as f64, area.position.y as f64);
    let x = x.min(left + area.size.width as f64 - w).max(left);
    let y = y.min(top + area.size.height as f64 - h).max(top);
    let _ = panel.set_position(PhysicalPosition::new(x, y));
}

// A menu click can arrive before the main page has attached its listener.
// The event wakes a mounted page. An initializing page consumes the same flag
// on mount, without navigating away from the user's current page.
static REVIEW_PENDING: AtomicBool = AtomicBool::new(false);

fn request_update_review(app: &AppHandle) {
    REVIEW_PENDING.store(true, SeqCst);
    show_main(app);
    if let Some(win) = app.get_webview_window(MAIN) {
        let _ = win.eval("window.dispatchEvent(new Event('tokendot:review-update'))");
    }
}

#[tauri::command]
fn review_update(webview: Webview) -> Result<(), String> {
    from_core(&webview)?;
    request_update_review(webview.app_handle());
    Ok(())
}

#[tauri::command]
fn take_update_review(webview: Webview) -> Result<bool, String> {
    from_core(&webview)?;
    Ok(REVIEW_PENDING.swap(false, SeqCst))
}

fn show_main(app: &AppHandle) {
    if let Some(panel) = app.get_webview_window(PANEL) {
        let _ = panel.hide();
    }
    if let Some(win) = app.get_webview_window(MAIN) {
        let _ = win.unminimize();
        let _ = win.show();
        let _ = win.set_focus();
    }
}

fn start_core(app: &AppHandle) {
    let handle = app.clone();
    let core = app.state::<Arc<Core>>().inner().clone();
    core.supervise(move |event| match event {
        Event::Ready(port) => on_ready(&handle, port),
        Event::Restarting => show_status(&handle, None),
        Event::Failed(why) => {
            show_status(&handle, Some(&why));
            show_main(&handle);
        }
    });
}

static SHOWN_ONCE: AtomicBool = AtomicBool::new(false);

fn on_ready(app: &AppHandle, port: u16) {
    let token = &app.state::<Arc<Core>>().token;
    // The windows get the core's access cookie straight from the shell rather
    // than by opening /?token=…, whose redirect carries the cookie as
    // SameSite=Strict: WebKit leaves a Strict cookie off the redirected request
    // when the navigation starts on the bundled page (tauri://localhost is
    // another site), so a window coming from the status page got a 401. Lax
    // still keeps it off cross-site subrequests, and the token stays out of URLs.
    for label in [MAIN, PANEL] {
        if let Some(win) = app.get_webview_window(label) {
            let cookie = Cookie::build((TOKEN_COOKIE, token.clone()))
                .domain("127.0.0.1")
                .path("/")
                .http_only(true)
                .same_site(SameSite::Lax);
            if let Err(e) = win.set_cookie(cookie.build()) {
                eprintln!("[shell] cannot set the access cookie: {e}");
            }
        }
    }
    let core_url = |path: &str| Url::parse(&format!("http://127.0.0.1:{port}{path}")).expect("valid core URL");
    load(app, MAIN, core_url("/"), false);
    load(app, PANEL, core_url(PANEL_PATH), false);
    #[cfg(target_os = "macos")]
    refresh_title(app);
    if !SHOWN_ONCE.swap(true, SeqCst) {
        show_main(app);
    }
}

/// Windows whose bundled page is still loading. Navigating a window away while
/// its `tauri://` request is still in flight cancels the task and makes WebKit
/// throw an Objective-C exception when Tauri answers it. Release builds keep
/// `panic = "unwind"` so wry's `objc2::exception::catch` can catch it, and
/// `load` still waits briefly to avoid the race in the common case.
static LOADING: Mutex<Vec<String>> = Mutex::new(Vec::new());

fn set_loading(label: &str, loading: bool) {
    let mut list = LOADING.lock().unwrap();
    list.retain(|l| l != label);
    if loading {
        list.push(label.to_string());
    }
}

fn page_loaded(win: WebviewWindow, payload: PageLoadPayload) {
    // Only a bundled page counts: a late event from the core's page must not
    // clear the flag for a status page that is still loading.
    if payload.event() == PageLoadEvent::Finished && payload.url().as_str().starts_with(LOCAL_ORIGIN) {
        set_loading(win.label(), false);
    }
}

/// Points a window at `url` once its bundled page (if any) has loaded. It
/// blocks, so it runs on the supervisor thread, never on the main thread
/// that delivers the load events.
fn load(app: &AppHandle, label: &str, url: Url, local: bool) {
    let deadline = Instant::now() + Duration::from_secs(3);
    while LOADING.lock().unwrap().iter().any(|l| l == label) && Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(20));
    }
    if let Some(win) = app.get_webview_window(label) {
        set_loading(label, local);
        let _ = win.navigate(url);
    }
}

/// Puts the bundled status page in the main window: "starting", or the error and a retry button.
fn show_status(app: &AppHandle, error: Option<&str>) {
    let mut url = Url::parse(&format!("{LOCAL_ORIGIN}/index.html")).expect("valid local URL");
    url.query_pairs_mut().append_pair("lang", *SYS_LANG);
    if let Some(error) = error {
        url.query_pairs_mut().append_pair("error", error);
    }
    load(app, MAIN, url, true);
}

#[cfg(target_os = "macos")]
fn refresh_title(app: &AppHandle) {
    let core = app.state::<Arc<Core>>();
    let title = core.port().and_then(|port| core::today_tokens(port, &core.token)).map(format_tokens);
    if let Some(tray) = app.tray_by_id(TRAY) {
        let _ = tray.set_title(title);
    }
}

/// Mirrors fmtTok in web/src/lib/format.ts, so the menu bar and the tray
/// panel print the same number: "950", "12.3K", "48.2M", "1.23B". Rounding
/// is half up, like JavaScript's toFixed.
#[cfg_attr(not(target_os = "macos"), allow(dead_code))]
fn format_tokens(n: f64) -> String {
    let n = n.max(0.0); // NaN becomes 0 as well
    let fixed = |unit: f64, places: usize| {
        let p = 10f64.powi(places as i32);
        format!("{:.*}", places, (n / unit * p).round() / p)
    };
    if n >= 1e9 {
        fixed(1e9, 2) + "B"
    } else if n >= 1e6 {
        fixed(1e6, 1) + "M"
    } else if n >= 1e3 {
        fixed(1e3, 1) + "K"
    } else {
        fixed(1.0, 0)
    }
}

// How the shell's commands are restricted to the core's pages:
//  1. build.rs lists the app's commands, which puts them under the capability
//     system: a page may call a command only if a capability grants it.
//  2. capabilities/core-panel.json grants open/open_external/quit/resize_panel/sync_prefs
//     and the update commands to the panel window, and capabilities/core-main.json grants
//     open_external, sync_prefs and the update commands to the main window, each only
//     while the window shows a page from
//     http://127.0.0.1 (any port: capability files are static and the port is
//     chosen at run time). No other capability names a remote URL, and no
//     Tauri core or plugin permission is granted to any page, so nothing else
//     is exposed.
//  3. from_core() then requires the calling page to be on the running core's
//     exact port, so another local server cannot use them even if a window
//     were sent there.
fn from_core(webview: &Webview) -> Result<(), String> {
    let port = webview.state::<Arc<Core>>().port();
    match webview.url() {
        Ok(url) if is_core_url(&url, port) => Ok(()),
        _ => Err("only the TokenDot core's pages may call this".into()),
    }
}

fn is_core_url(url: &Url, port: Option<u16>) -> bool {
    port.is_some() && url.scheme() == "http" && url.host_str() == Some("127.0.0.1") && url.port() == port
}

/// Shows the main window. With `hash` ("#/?section=quality&…") the
/// interface there first moves to that page, so a panel row can open what it
/// counts. The hash only changes the interface's route: it is set on the
/// core's own page and never navigates the window elsewhere.
#[tauri::command]
fn open(webview: Webview, hash: Option<String>) -> Result<(), String> {
    from_core(&webview)?;
    let app = webview.app_handle();
    if let Some(hash) = hash {
        if !is_route(&hash) {
            return Err("not an interface route".into());
        }
        let port = app.state::<Arc<Core>>().port();
        // The bundled status page ("starting", or an error) has no routes.
        if let Some(win) = app.get_webview_window(MAIN).filter(|w| w.url().is_ok_and(|u| is_core_url(&u, port))) {
            let js = format!("location.hash = {}", serde_json::to_string(&hash).map_err(|e| e.to_string())?);
            win.eval(&js).map_err(|e| e.to_string())?;
        }
    }
    show_main(app);
    Ok(())
}

/// A hash route of the interface: "#/" and the rest of it, of a sane length.
fn is_route(hash: &str) -> bool {
    hash.starts_with("#/") && hash.len() <= 2048 && !hash.chars().any(char::is_control)
}

/// Validates external URLs the interface is allowed to open in the default browser.
fn parse_external_url(raw: &str) -> Result<Url, String> {
    if raw.len() > 2048 || raw.chars().any(char::is_control) {
        return Err("invalid external URL".into());
    }
    let parsed = Url::parse(raw).map_err(|_| "invalid external URL".to_string())?;
    if parsed.scheme() != "https" || !parsed.username().is_empty() || parsed.password().is_some() || parsed.port().is_some() {
        return Err("only standard https URLs are allowed".into());
    }
    match parsed.host_str() {
        Some("codex-reset.com" | "www.codex-reset.com" | "nextreset.org" | "x.com" | "www.x.com" | "twitter.com") => Ok(parsed),
        Some("github.com") if is_release_page(parsed.path()) => Ok(parsed),
        _ => Err("external host is not allowed".into()),
    }
}

/// TokenDot's own release pages on GitHub, for the update notice. The path
/// is already normalized: the parser resolves "." and ".." segments.
fn is_release_page(path: &str) -> bool {
    const RELEASES: &str = "/710leo/tokendot/releases";
    path.strip_prefix(RELEASES).is_some_and(|rest| rest.is_empty() || rest.starts_with('/'))
}

#[tauri::command]
fn open_external(webview: Webview, url: String) -> Result<(), String> {
    from_core(&webview)?;
    let parsed = parse_external_url(&url)?;
    launch_browser(parsed.as_str()).map_err(|e| format!("cannot open browser: {e}"))?;
    if let Some(panel) = webview.app_handle().get_webview_window(PANEL) {
        let _ = panel.hide();
    }
    Ok(())
}

fn launch_browser(url: &str) -> std::io::Result<()> {
    #[cfg(target_os = "macos")]
    {
        std::process::Command::new("open").arg(url).spawn()?;
        return Ok(());
    }
    #[cfg(target_os = "windows")]
    {
        use std::os::windows::process::CommandExt;
        const CREATE_NO_WINDOW: u32 = 0x0800_0000;
        std::process::Command::new("rundll32")
            .args(["url.dll,FileProtocolHandler", url])
            .creation_flags(CREATE_NO_WINDOW)
            .spawn()?;
        return Ok(());
    }
    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        std::process::Command::new("xdg-open").arg(url).spawn()?;
        return Ok(());
    }
}

fn clamp_panel_height(height: f64) -> Result<f64, String> {
    if !height.is_finite() || height <= 0.0 {
        return Err("invalid panel height".into());
    }
    Ok(height.ceil().clamp(PANEL_MIN_HEIGHT, PANEL_MAX_HEIGHT))
}

#[tauri::command]
fn resize_panel(webview: Webview, height: f64) -> Result<(), String> {
    from_core(&webview)?;
    if webview.label() != PANEL {
        return Err("only the tray panel may resize itself".into());
    }
    let h = clamp_panel_height(height)?;
    {
        let mut cur = PANEL_HEIGHT.lock().unwrap();
        if (*cur - h).abs() < 0.5 {
            return Ok(());
        }
        *cur = h;
    }
    let Some(panel) = webview.app_handle().get_webview_window(PANEL) else {
        return Ok(());
    };
    let _ = panel.set_size(LogicalSize::new(PANEL_WIDTH, h));
    if panel.is_visible().unwrap_or(false) {
        if let Some(icon) = LAST_TRAY_RECT.lock().unwrap().clone() {
            place_panel(&panel, icon);
        }
    }
    Ok(())
}

fn parse_lang(lang: &str) -> Result<&'static str, String> {
    LANGS.into_iter().find(|l| *l == lang).ok_or_else(|| "unsupported language".into())
}

#[tauri::command]
fn sync_prefs(webview: Webview, lang: String, broadcast: Option<bool>) -> Result<(), String> {
    from_core(&webview)?;
    let lang = parse_lang(&lang)?;
    let app = webview.app_handle();
    update_tray_menu(app, lang);
    if broadcast.unwrap_or(false) {
        let port = app.state::<Arc<Core>>().port();
        for label in [MAIN, PANEL] {
            if label == webview.label() {
                continue;
            }
            if let Some(win) = app.get_webview_window(label).filter(|w| w.url().is_ok_and(|u| is_core_url(&u, port))) {
                let _ = win.eval("window.dispatchEvent(new Event('tokendot:prefs'))");
            }
        }
    }
    Ok(())
}

/// Tells the core's pages in both windows what the shell's update is doing
/// (see update.rs), as a `tokendot:update` event whose detail is `state`.
fn broadcast_update(app: &AppHandle, state: &serde_json::Value) {
    let js = format!("window.dispatchEvent(new CustomEvent('tokendot:update', {{ detail: {state} }}))");
    let port = app.state::<Arc<Core>>().port();
    for label in [MAIN, PANEL] {
        if let Some(win) = app.get_webview_window(label).filter(|w| w.url().is_ok_and(|u| is_core_url(&u, port))) {
            let _ = win.eval(&js);
        }
    }
}

#[tauri::command]
fn quit(webview: Webview) -> Result<(), String> {
    from_core(&webview)?;
    webview.app_handle().exit(0);
    Ok(())
}

/// Called by the status page's retry button (capabilities/status-page.json).
/// The page shows "starting" itself: navigating it away while this call is
/// still being answered would hit the same abort as described at LOADING.
#[tauri::command]
fn retry(app: AppHandle) {
    start_core(&app);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn tokens_format() {
        assert_eq!(format_tokens(0.0), "0");
        assert_eq!(format_tokens(949.6), "950");
        assert_eq!(format_tokens(1_250.0), "1.3K");
        assert_eq!(format_tokens(12_340.0), "12.3K");
        assert_eq!(format_tokens(999_960.0), "1000.0K");
        assert_eq!(format_tokens(48_200_000.0), "48.2M");
        assert_eq!(format_tokens(1_234_567_890.0), "1.23B");
        assert_eq!(format_tokens(-3.0), "0");
        assert_eq!(format_tokens(f64::NAN), "0");
    }

    #[test]
    fn route() {
        assert!(is_route("#/?section=quality&range=custom&from=2026-11-22&to=2026-11-22&block=errors"));
        assert!(is_route("#/"));
        assert!(!is_route("/?section=quality"));
        assert!(!is_route("#section"));
        assert!(!is_route("#/\nx"));
        assert!(!is_route(&format!("#/{}", "a".repeat(2047))));
    }

    #[test]
    fn core_origin() {
        let ok = Url::parse("http://127.0.0.1:5000/#/popover").unwrap();
        assert!(is_core_url(&ok, Some(5000)));
        assert!(!is_core_url(&ok, Some(5001)));
        assert!(!is_core_url(&ok, None));
        assert!(!is_core_url(&Url::parse("http://localhost:5000/").unwrap(), Some(5000)));
        assert!(!is_core_url(&Url::parse("https://127.0.0.1:5000/").unwrap(), Some(5000)));
        assert!(!is_core_url(&Url::parse("tauri://localhost/index.html").unwrap(), Some(5000)));
    }

    #[test]
    fn core_blob() {
        let ok = Url::parse("blob:http://127.0.0.1:5000/0f3c2a9e-7d1b-4b8e-9a51-2c6f0e4d8b17").unwrap();
        assert!(is_core_blob(&ok, Some(5000)));
        assert!(!is_core_blob(&ok, Some(5001)));
        assert!(!is_core_blob(&ok, None));
        assert!(!is_core_blob(&Url::parse("blob:http://localhost:5000/x").unwrap(), Some(5000)));
        assert!(!is_core_blob(&Url::parse("blob:https://example.com/x").unwrap(), Some(5000)));
        assert!(!is_core_blob(&Url::parse("http://127.0.0.1:5000/api/v1/export").unwrap(), Some(5000)));
        assert!(!is_core_blob(&Url::parse("data:image/png;base64,AAAA").unwrap(), Some(5000)));
    }

    #[test]
    fn external_url_allowlist() {
        assert!(parse_external_url("https://codex-reset.com/").is_ok());
        assert!(parse_external_url("https://nextreset.org/gemini-reset/").is_ok());
        assert!(parse_external_url("https://x.com/thsottiaux/status/2127987172976529572").is_ok());
        assert!(parse_external_url("http://codex-reset.com/").is_err());
        assert!(parse_external_url("file:///etc/passwd").is_err());
        assert!(parse_external_url("javascript:alert(1)").is_err());
        assert!(parse_external_url("https://evil.example/").is_err());
        assert!(parse_external_url("https://codex-reset.com.evil.example/").is_err());
        assert!(parse_external_url("https://nextreset.org.evil.example/").is_err());
        assert!(parse_external_url("https://user@codex-reset.com/").is_err());
        assert!(parse_external_url("https://codex-reset.com:8443/").is_err());
        assert!(parse_external_url("https://codex-reset.com/\nfoo").is_err());
    }

    #[test]
    fn release_page_allowlist() {
        assert!(parse_external_url("https://github.com/710leo/tokendot/releases/tag/v0.1.1").is_ok());
        assert!(parse_external_url("https://github.com/710leo/tokendot/releases/tag/v0.2.0-beta.1").is_ok());
        assert!(parse_external_url("https://github.com/710leo/tokendot/releases/latest").is_ok());
        assert!(parse_external_url("https://github.com/710leo/tokendot/releases").is_ok());
        assert!(parse_external_url("https://GitHub.com/710leo/tokendot/releases/tag/v0.1.1").is_ok());
        // Near misses: other paths on GitHub, other hosts, other schemes.
        assert!(parse_external_url("https://github.com/").is_err());
        assert!(parse_external_url("https://github.com/710leo/tokendot").is_err());
        assert!(parse_external_url("https://github.com/710leo/tokendot/issues").is_err());
        assert!(parse_external_url("https://github.com/710leo/tokendot/releasesx").is_err());
        assert!(parse_external_url("https://github.com/710leo/tokendot-evil/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://github.com/evil/tokendot/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://github.com/710Leo/TokenDot/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://github.com//710leo/tokendot/releases").is_err());
        assert!(parse_external_url("https://github.com/710leo/tokendot/releases/../../evil/releases").is_err());
        assert!(parse_external_url("https://github.com/710leo/tokendot/releases/%2e%2e/%2e%2e/evil").is_err());
        assert!(parse_external_url("https://github.com/evil?/710leo/tokendot/releases").is_err());
        assert!(parse_external_url("https://github.com/evil#/710leo/tokendot/releases").is_err());
        assert!(parse_external_url("https://github.com.evil.example/710leo/tokendot/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://evil.example/710leo/tokendot/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://gist.github.com/710leo/tokendot/releases").is_err());
        assert!(parse_external_url("https://api.github.com/repos/710leo/tokendot/releases/latest").is_err());
        assert!(parse_external_url("http://github.com/710leo/tokendot/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://user@github.com/710leo/tokendot/releases/tag/v0.1.1").is_err());
        assert!(parse_external_url("https://github.com:8443/710leo/tokendot/releases/tag/v0.1.1").is_err());
    }

    #[test]
    fn panel_height_bounds() {
        assert_eq!(clamp_panel_height(280.0).unwrap(), 280.0);
        assert_eq!(clamp_panel_height(280.2).unwrap(), 281.0);
        assert_eq!(clamp_panel_height(20.0).unwrap(), PANEL_MIN_HEIGHT);
        assert_eq!(clamp_panel_height(600.0).unwrap(), PANEL_MAX_HEIGHT);
        assert!(clamp_panel_height(0.0).is_err());
        assert!(clamp_panel_height(-10.0).is_err());
        assert!(clamp_panel_height(f64::NAN).is_err());
        assert!(clamp_panel_height(f64::INFINITY).is_err());
    }

    #[test]
    fn lang_validation() {
        for lang in LANGS {
            assert_eq!(parse_lang(lang), Ok(lang));
        }
        assert!(parse_lang("").is_err());
        assert!(parse_lang("auto").is_err());
        assert!(parse_lang("fr").is_err());
        assert!(parse_lang("zh-TW").is_err());
    }

    #[test]
    fn system_language() {
        for (tag, want) in [
            ("zh-Hans-CN", Some("zh")),
            ("zh-CN", Some("zh")),
            ("zh", Some("zh")),
            ("zh-Hant-TW", Some("zh-Hant")),
            ("zh-TW", Some("zh-Hant")),
            ("zh_HK", Some("zh-Hant")),
            ("zh-Hans-HK", Some("zh")),
            ("ja-JP", Some("ja")),
            ("ko-KR", Some("ko")),
            ("en-GB", Some("en")),
            ("fr-FR", None),
            ("", None),
        ] {
            assert_eq!(lang_of(tag), want, "{tag}");
        }
        for lang in LANGS {
            assert_eq!(lang_of(lang), Some(lang));
        }
    }
}
