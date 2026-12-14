//! In-app updates through Tauri's updater plugin.
//!
//! The core finds out whether a newer release exists, and the interface passes
//! that on with `update_state`, which answers with what the shell is doing.
//! Nothing is downloaded until the interface asks with `start_update`: when the
//! user clicks Update, or when the "download updates automatically" setting is
//! on. After a click the update is installed as soon as its download is
//! verified, and the app restarts. An automatic download waits for "Restart to
//! update", or is installed when the app quits.
//!
//! Only the installs the release publishes an update for can update
//! themselves: the macOS app, the Windows setup and the Linux AppImage. A .deb
//! or .rpm install would need the administrator password, so it only points to
//! the release page.

use std::sync::{Arc, LazyLock, Mutex, MutexGuard};
use std::time::{Duration, Instant};

use serde_json::{json, Value};
use tauri::utils::config::BundleType;
use tauri::{AppHandle, Manager, Url, Webview};
use tauri_plugin_updater::{Update, Updater, UpdaterExt};

use crate::core::Core;

/// Where the tray menu sends an install that cannot update itself.
pub const RELEASE_PAGE: &str = "https://github.com/710leo/tokendot/releases/latest";

#[derive(Clone, Debug, PartialEq)]
enum Phase {
    Idle,
    Downloading { version: String, got: u64, total: Option<u64> },
    Ready { version: String },
    Installing { version: String },
    Failed { error: String },
}

struct State {
    /// The newer version the core found, as the interface last reported it.
    offer: Option<String>,
    phase: Phase,
    /// Install as soon as the download is verified: the user clicked Update.
    install: bool,
    /// The downloaded and verified update, waiting to be installed.
    ready: Option<(Update, Vec<u8>)>,
}

static STATE: LazyLock<Mutex<State>> = LazyLock::new(|| Mutex::new(State { offer: None, phase: Phase::Idle, install: false, ready: None }));

fn state() -> MutexGuard<'static, State> {
    STATE.lock().unwrap_or_else(|e| e.into_inner())
}

/// Whether this install can update itself (see the module comment). The
/// bundler writes the bundle type into the executable; a build that was never
/// bundled has none, except on macOS, where it counts as the app.
pub fn supported() -> bool {
    matches!(tauri::utils::platform::bundle_type(), Some(BundleType::App | BundleType::Nsis | BundleType::AppImage))
}

/// A version as the core reports it: "0.1.1", "0.2.0-beta.1".
fn valid_version(v: &str) -> bool {
    v.len() <= 32 && v.starts_with(|c: char| c.is_ascii_digit()) && v.chars().all(|c| c.is_ascii_alphanumeric() || matches!(c, '.' | '-' | '+'))
}

/// What the interface shows: whether this install can update itself, and
/// where the download stands. `progress` runs from 0 to 1 while downloading,
/// when the size is known.
fn snapshot() -> Value {
    let s = state();
    let (name, version, progress, error) = match &s.phase {
        Phase::Idle => ("idle", None, None, None),
        Phase::Downloading { version, got, total } => {
            let progress = total.filter(|t| *t > 0).map(|t| (*got as f64 / t as f64).min(1.0));
            ("downloading", Some(version.clone()), progress, None)
        }
        Phase::Ready { version } => ("ready", Some(version.clone()), None, None),
        Phase::Installing { version } => ("installing", Some(version.clone()), None, None),
        Phase::Failed { error } => ("failed", None, None, Some(error.clone())),
    };
    json!({ "supported": supported(), "state": name, "version": version, "progress": progress, "error": error })
}

/// Tells both windows what changed, and redraws the tray menu when the step
/// changed (not for each bit of download progress).
fn changed(app: &AppHandle, menu: bool) {
    crate::broadcast_update(app, &snapshot());
    if menu {
        crate::refresh_tray_menu(app);
    }
}

/// Records the newer version the core found (none when there is none, or the
/// check is off) and answers with the shell's side.
#[tauri::command]
pub fn update_state(webview: Webview, offer: Option<String>) -> Result<Value, String> {
    crate::from_core(&webview)?;
    if offer.as_deref().is_some_and(|v| !valid_version(v)) {
        return Err("invalid version".into());
    }
    let changed = {
        let mut s = state();
        let changed = s.offer != offer;
        s.offer = offer;
        changed
    };
    if changed {
        crate::refresh_tray_menu(webview.app_handle());
    }
    Ok(snapshot())
}

/// Downloads the newer version, and with `install` installs it and restarts
/// once the download is verified. Called again while downloading, `install`
/// still takes effect; after an automatic download, it installs right away.
#[tauri::command]
pub fn start_update(webview: Webview, install: bool) -> Result<(), String> {
    crate::from_core(&webview)?;
    start(webview.app_handle(), install)
}

pub fn start(app: &AppHandle, install: bool) -> Result<(), String> {
    if !supported() {
        return Err("this install cannot update itself".into());
    }
    let mut s = state();
    let Some(version) = s.offer.clone() else {
        return Err("no newer version".into());
    };
    match s.phase {
        Phase::Installing { .. } => return Ok(()),
        Phase::Downloading { .. } => {
            s.install |= install;
            return Ok(());
        }
        Phase::Ready { .. } => {
            drop(s);
            if install {
                install_now(app.clone());
            }
            return Ok(());
        }
        Phase::Idle | Phase::Failed { .. } => {}
    }
    s.phase = Phase::Downloading { version, got: 0, total: None };
    s.install = install;
    drop(s);
    changed(app, true);
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let result = fetch(&app).await;
        let install = {
            let mut s = state();
            match result {
                Ok((update, bytes)) => {
                    s.phase = Phase::Ready { version: update.version.clone() };
                    s.ready = Some((update, bytes));
                    s.install
                }
                Err(error) => {
                    eprintln!("[shell] cannot download the update: {error}");
                    s.phase = Phase::Failed { error };
                    false
                }
            }
        };
        changed(&app, true);
        if install {
            install_now(app);
        }
    });
    Ok(())
}

fn updater(app: &AppHandle) -> Result<Updater, String> {
    let mut builder = app.updater_builder();
    // Points the updater at a test manifest; it must still be https.
    if let Some(url) = std::env::var("TOKENDOT_UPDATER_ENDPOINT").ok().filter(|u| !u.is_empty()) {
        let url = Url::parse(&url).map_err(|e| format!("TOKENDOT_UPDATER_ENDPOINT: {e}"))?;
        builder = builder.endpoints(vec![url]).map_err(|e| e.to_string())?;
    }
    // Windows runs the installer and exits the app without an Exit event.
    let core = app.state::<Arc<Core>>().inner().clone();
    builder.on_before_exit(move || core.stop()).build().map_err(|e| e.to_string())
}

/// Reads the update manifest and downloads this platform's update, whose
/// signature the plugin checks against the public key in tauri.conf.json.
async fn fetch(app: &AppHandle) -> Result<(Update, Vec<u8>), String> {
    let update = updater(app)?.check().await.map_err(|e| e.to_string())?.ok_or("the update manifest has no newer version")?;
    if let Phase::Downloading { version, .. } = &mut state().phase {
        version.clone_from(&update.version);
    }
    let mut shown = Instant::now();
    let bytes = update
        .download(
            |n, total| {
                if let Phase::Downloading { got, total: t, .. } = &mut state().phase {
                    *got += n as u64;
                    *t = total;
                }
                if shown.elapsed() >= Duration::from_millis(250) {
                    shown = Instant::now();
                    changed(app, false);
                }
            },
            || {},
        )
        .await
        .map_err(|e| e.to_string())?;
    Ok((update, bytes))
}

/// Stops the core, installs the downloaded update and restarts. On Windows the
/// installer closes the app and opens the new version itself.
fn install_now(app: AppHandle) {
    let ready = {
        let mut s = state();
        let ready = s.ready.take();
        if let Some((update, _)) = &ready {
            s.phase = Phase::Installing { version: update.version.clone() };
        }
        ready
    };
    let Some((update, bytes)) = ready else { return };
    changed(&app, true);
    // Installing blocks (it unpacks the app), so not on the main thread.
    std::thread::spawn(move || {
        let core = app.state::<Arc<Core>>().inner().clone();
        core.stop();
        match update.install(&bytes) {
            Ok(()) => app.restart(),
            Err(e) => {
                eprintln!("[shell] cannot install the update: {e}");
                state().phase = Phase::Failed { error: e.to_string() };
                core.resume();
                crate::start_core(&app);
                changed(&app, true);
            }
        }
    });
}

/// Installs an update that was downloaded but not installed, as the app
/// quits; the core has stopped already.
pub fn install_on_exit() {
    let ready = state().ready.take();
    if let Some((update, bytes)) = ready {
        // The user asked to quit: Windows' installer must not open the app again.
        if let Err(e) = update.restart_after_install(false).install(&bytes) {
            eprintln!("[shell] cannot install the update: {e}");
        }
    }
}

/// The tray menu's update item, between Open and Quit: its text, and whether
/// it can be clicked. None while there is no newer version.
pub fn tray_item(lang: &str) -> Option<(String, bool)> {
    let s = state();
    let offer = s.offer.as_deref()?;
    Some(match (&s.phase, supported()) {
        (_, false) | (Phase::Failed { .. }, true) => (tray_text(lang, Text::Available, offer), true),
        (Phase::Idle, true) => (tray_text(lang, Text::UpdateTo, offer), true),
        (Phase::Downloading { version, .. }, true) => (tray_text(lang, Text::Downloading, version), false),
        (Phase::Ready { version }, true) => (tray_text(lang, Text::RestartTo, version), true),
        (Phase::Installing { version }, true) => (tray_text(lang, Text::Installing, version), false),
    })
}

/// A click on the tray menu's update item: update, or open the release page
/// when this install cannot update itself or its download failed.
pub fn tray_clicked(app: &AppHandle) {
    let open_page = !supported() || matches!(state().phase, Phase::Failed { .. });
    if open_page {
        if let Err(e) = crate::launch_browser(RELEASE_PAGE) {
            eprintln!("[shell] cannot open the release page: {e}");
        }
    } else if let Err(e) = start(app, true) {
        eprintln!("[shell] cannot update: {e}");
    }
}

#[derive(Clone, Copy)]
enum Text {
    Available,
    UpdateTo,
    Downloading,
    RestartTo,
    Installing,
}

fn tray_text(lang: &str, text: Text, v: &str) -> String {
    use Text::*;
    match (lang, text) {
        ("zh", Available) => format!("新版本 {v} 已发布…"),
        ("zh", UpdateTo) => format!("更新到 {v}"),
        ("zh", Downloading) => format!("正在下载 {v}…"),
        ("zh", RestartTo) => format!("重启以更新到 {v}"),
        ("zh", Installing) => format!("正在安装 {v}…"),
        ("zh-Hant", Available) => format!("新版本 {v} 已推出…"),
        ("zh-Hant", UpdateTo) => format!("更新至 {v}"),
        ("zh-Hant", Downloading) => format!("正在下載 {v}…"),
        ("zh-Hant", RestartTo) => format!("重新啟動以更新至 {v}"),
        ("zh-Hant", Installing) => format!("正在安裝 {v}…"),
        ("ja", Available) => format!("バージョン {v} が利用可能です…"),
        ("ja", UpdateTo) => format!("{v} にアップデート"),
        ("ja", Downloading) => format!("{v} をダウンロード中…"),
        ("ja", RestartTo) => format!("再起動して {v} にアップデート"),
        ("ja", Installing) => format!("{v} をインストール中…"),
        ("ko", Available) => format!("새 버전 {v} 사용 가능…"),
        ("ko", UpdateTo) => format!("{v}(으)로 업데이트"),
        ("ko", Downloading) => format!("{v} 다운로드 중…"),
        ("ko", RestartTo) => format!("다시 시작하여 {v}(으)로 업데이트"),
        ("ko", Installing) => format!("{v} 설치 중…"),
        (_, Available) => format!("Version {v} is available…"),
        (_, UpdateTo) => format!("Update to {v}"),
        (_, Downloading) => format!("Downloading {v}…"),
        (_, RestartTo) => format!("Restart to update to {v}"),
        (_, Installing) => format!("Installing {v}…"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn versions() {
        for v in ["0.1.1", "0.2.0-beta.1", "1.0.0+build.5", "10.20.30"] {
            assert!(valid_version(v), "{v}");
        }
        for v in ["", "v0.1.1", "dev", "0.1.1 ", "0.1.1\n", "0.1.1<script>", &"1".repeat(33)] {
            assert!(!valid_version(v), "{v:?}");
        }
    }

    #[test]
    fn tray_texts_are_in_every_language() {
        for lang in crate::LANGS {
            for text in [Text::Available, Text::UpdateTo, Text::Downloading, Text::RestartTo, Text::Installing] {
                let s = tray_text(lang, text, "9.8.7");
                assert!(s.contains("9.8.7"), "{lang}: {s}");
                if lang != "en" {
                    assert_ne!(s, tray_text("en", text, "9.8.7"), "{lang} falls back to English");
                }
            }
        }
    }
}
