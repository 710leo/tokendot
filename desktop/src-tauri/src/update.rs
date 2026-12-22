//! In-app updates through Tauri's updater plugin.
//!
//! The core finds out whether a newer release exists, and the interface passes
//! that on with `update_state`, which answers with what the shell is doing.
//! The panel and tray can open a review in the main window. Only the main
//! window can confirm a specific version. Background downloads wait for
//! confirmation to restart, or install on quit.
//!
//! Only the installs the release publishes an update for can update
//! themselves: the macOS app, the Windows setup and the Linux AppImage. A .deb
//! or .rpm install can preview the notes and open the release page.

use std::sync::{Arc, LazyLock, Mutex, MutexGuard};
use std::time::{Duration, Instant};

use serde_json::{json, Value};
use tauri::utils::config::BundleType;
use tauri::{AppHandle, Manager, Url, Webview};
use tauri_plugin_updater::{Update, Updater, UpdaterExt};

use crate::core::Core;

#[derive(Clone, Debug, PartialEq)]
enum Phase {
    Idle,
    Downloading { version: String, got: u64, total: Option<u64> },
    Ready { version: String },
    Installing { version: String },
    Failed { version: String, stage: &'static str, error: String },
}

struct State {
    /// The newer version the core found, as the interface last reported it.
    offer: Option<String>,
    phase: Phase,
    /// Only the text of the active manifest is passed to the webviews.
    highlights: Value,
    manual: bool,
    /// The downloaded and verified update, waiting to be installed.
    ready: Option<(Update, Vec<u8>)>,
}

static STATE: LazyLock<Mutex<State>> = LazyLock::new(|| Mutex::new(State { offer: None, phase: Phase::Idle, highlights: Value::Null, manual: false, ready: None }));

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
    let (name, version, progress, failure) = match &s.phase {
        Phase::Idle => ("idle", None, None, None),
        Phase::Downloading { version, got, total } => {
            let progress = total.filter(|t| *t > 0).map(|t| (*got as f64 / t as f64).min(1.0));
            ("downloading", Some(version), progress, None)
        }
        Phase::Ready { version } => ("ready", Some(version), None, None),
        Phase::Installing { version } => ("installing", Some(version), None, None),
        Phase::Failed { version, stage, error } => ("failed", Some(version), None, Some((stage, error))),
    };
    json!({
        "supported": supported(), "state": name, "version": version, "progress": progress,
        "error": failure.map(|f| f.1), "stage": failure.map(|f| f.0),
        "manual": s.manual, "highlights": s.highlights,
    })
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
        if changed && matches!(s.phase, Phase::Failed { .. }) {
            s.phase = Phase::Idle;
            s.highlights = Value::Null;
            s.manual = false;
        }
        s.offer = offer;
        changed
    };
    if changed {
        crate::refresh_tray_menu(webview.app_handle());
    }
    Ok(snapshot())
}

// An old confirmation must never turn a background download into an install.
fn allowed(phase: &Phase, offer: Option<&str>, action: &str, expected: &str, main: bool) -> bool {
    match (phase, action) {
        (Phase::Idle, "download") => offer == Some(expected),
        (Phase::Idle, "install") => main && offer == Some(expected),
        (Phase::Ready { version }, "restart") => main && offer.is_some() && version == expected,
        _ => false,
    }
}

#[tauri::command]
pub fn start_update(webview: Webview, action: String, expected_version: String) -> Result<(), String> {
    crate::from_core(&webview)?;
    if !supported() {
        return Err("this install cannot update itself".into());
    }
    let app = webview.app_handle().clone();
    let mut s = state();
    if !allowed(&s.phase, s.offer.as_deref(), &action, &expected_version, webview.label() == crate::MAIN) {
        return Err("update state changed".into());
    }
    if action == "restart" {
        let (update, bytes) = s.ready.take().ok_or("no downloaded update")?;
        s.phase = Phase::Installing { version: expected_version };
        drop(s);
        install_now(app, update, bytes);
        return Ok(());
    }

    let manual = action == "install";
    s.phase = Phase::Downloading { version: expected_version.clone(), got: 0, total: None };
    s.manual = manual;
    s.highlights = Value::Null;
    drop(s);
    changed(&app, true);
    tauri::async_runtime::spawn(async move {
        let expected = manual.then_some(expected_version.as_str());
        match fetch(&app, expected).await {
            Ok((update, bytes)) if manual => {
                state().phase = Phase::Installing { version: update.version.clone() };
                install_now(app, update, bytes);
                return;
            }
            Ok((update, bytes)) => {
                let mut s = state();
                s.phase = Phase::Ready { version: update.version.clone() };
                s.ready = Some((update, bytes));
            }
            Err((stage, error)) => {
                eprintln!("[shell] update {stage}: {error}");
                let mut s = state();
                if let Phase::Downloading { version, .. } = &s.phase {
                    s.phase = Phase::Failed { version: version.clone(), stage, error };
                }
            }
        }
        changed(&app, true);
    });
    Ok(())
}

fn updater(app: &AppHandle, expected: Option<&str>) -> Result<Updater, String> {
    let mut builder = app.updater_builder();
    // Pin a manual installation to the tag the user reviewed. The test
    // endpoint can override it, but its manifest must still match.
    let endpoint = std::env::var("TOKENDOT_UPDATER_ENDPOINT").ok().filter(|u| !u.is_empty()).or_else(|| {
        expected.map(|v| format!("https://github.com/710leo/tokendot/releases/download/v{v}/latest.json"))
    });
    if let Some(url) = endpoint {
        let url = Url::parse(&url).map_err(|e| e.to_string())?;
        builder = builder.endpoints(vec![url]).map_err(|e| e.to_string())?;
    }
    // Windows runs the installer and exits the app without an Exit event.
    let core = app.state::<Arc<Core>>().inner().clone();
    builder.on_before_exit(move || core.stop()).build().map_err(|e| e.to_string())
}

fn highlights(raw: &Value) -> Value {
    let mut result = json!({});
    for lang in crate::LANGS {
        if let Some(lines) = raw[lang].as_array() {
            if (1..=5).contains(&lines.len()) && lines.iter().all(|v| v.as_str().is_some_and(|s| {
                !s.trim().is_empty() && s.chars().count() <= 160 && !s.contains(['\n', '\r'])
            })) {
                result[lang] = raw[lang].clone();
            }
        }
    }
    if result.to_string().len() > 16 * 1024 {
        return json!({});
    }
    result
}

fn matches_review(expected: Option<&str>, actual: &str) -> bool {
    valid_version(actual) && expected.is_none_or(|v| v == actual)
}

/// Check the version before downloading any installer bytes. The plugin
/// verifies the download against the public key in tauri.conf.json.
async fn fetch(app: &AppHandle, expected: Option<&str>) -> Result<(Update, Vec<u8>), (&'static str, String)> {
    let update = updater(app, expected).map_err(|e| ("download", e))?.check().await
        .map_err(|e| ("download", e.to_string()))?.ok_or(("changed", "no newer version".into()))?;
    if !matches_review(expected, &update.version) {
        return Err(("changed", "the manifest version changed".into()));
    }
    {
        let mut s = state();
        if let Phase::Downloading { version, .. } = &mut s.phase {
            version.clone_from(&update.version);
        }
        s.highlights = highlights(&update.raw_json["highlights"]);
    }
    changed(app, true);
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
        .map_err(|e| ("download", e.to_string()))?;
    Ok((update, bytes))
}

/// Stops the core, installs the downloaded update and restarts. On Windows the
/// installer closes the app and opens the new version itself.
fn install_now(app: AppHandle, update: Update, bytes: Vec<u8>) {
    changed(&app, true);
    // Installing blocks (it unpacks the app), so not on the main thread.
    std::thread::spawn(move || {
        let core = app.state::<Arc<Core>>().inner().clone();
        core.stop();
        match update.install(&bytes) {
            Ok(()) => app.restart(),
            Err(e) => {
                eprintln!("[shell] cannot install the update: {e}");
                state().phase = Phase::Failed { version: update.version.clone(), stage: "install", error: e.to_string() };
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

/// The menu opens the same review as the sidebar, including for downloads
/// that are already ready to install. Never install directly from this menu.
pub fn tray_item(lang: &str) -> Option<(String, bool)> {
    let s = state();
    let offer = s.offer.as_deref()?;
    Some(match &s.phase {
        Phase::Installing { version } => (tray_text(lang, Text::Installing, version), false),
        Phase::Downloading { version, .. } if s.manual => (tray_text(lang, Text::Downloading, version), false),
        Phase::Downloading { version, .. } | Phase::Ready { version } | Phase::Failed { version, .. } =>
            (tray_text(lang, Text::Review, version), true),
        Phase::Idle => (tray_text(lang, Text::Review, offer), true),
    })
}

#[derive(Clone, Copy)]
enum Text {
    Review,
    Downloading,
    Installing,
}

fn tray_text(lang: &str, text: Text, v: &str) -> String {
    use Text::*;
    match (lang, text) {
        ("zh", Review) => format!("查看 {v} 更新…"),
        ("zh", Downloading) => format!("正在下载 {v}…"),
        ("zh", Installing) => format!("正在安装 {v}…"),
        ("zh-Hant", Review) => format!("查看 {v} 更新…"),
        ("zh-Hant", Downloading) => format!("正在下載 {v}…"),
        ("zh-Hant", Installing) => format!("正在安裝 {v}…"),
        ("ja", Review) => format!("{v} の更新内容を確認…"),
        ("ja", Downloading) => format!("{v} をダウンロード中…"),
        ("ja", Installing) => format!("{v} をインストール中…"),
        ("ko", Review) => format!("{v} 업데이트 보기…"),
        ("ko", Downloading) => format!("{v} 다운로드 중…"),
        ("ko", Installing) => format!("{v} 설치 중…"),
        (_, Review) => format!("Review update {v}…"),
        (_, Downloading) => format!("Downloading {v}…"),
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
    fn only_the_main_window_can_confirm_the_exact_offer() {
        let offer = Some("1.1.0");
        assert!(allowed(&Phase::Idle, offer, "download", "1.1.0", false));
        assert!(allowed(&Phase::Idle, offer, "install", "1.1.0", true));
        assert!(!allowed(&Phase::Idle, offer, "install", "1.1.0", false));
        assert!(!allowed(&Phase::Idle, offer, "install", "1.2.0", true));
        assert!(!allowed(&Phase::Idle, None, "install", "1.1.0", true));
        assert!(!matches_review(offer, "1.2.0"));
        assert!(matches_review(offer, "1.1.0"));
        assert!(matches_review(None, "1.2.0"));
    }

    #[test]
    fn a_stale_click_cannot_upgrade_an_automatic_download_to_an_install() {
        let offer = Some("1.1.0");
        let downloading = Phase::Downloading { version: "1.1.0".into(), got: 1, total: None };
        let ready = Phase::Ready { version: "1.2.0".into() };
        for action in ["install", "download", "restart"] {
            assert!(!allowed(&downloading, offer, action, "1.1.0", true));
            assert!(!allowed(&ready, offer, action, "1.1.0", true));
        }
        assert!(!allowed(&ready, offer, "restart", "1.2.0", false));
        assert!(!allowed(&ready, None, "restart", "1.2.0", true));
        assert!(allowed(&ready, offer, "restart", "1.2.0", true));
        assert!(!allowed(&Phase::Installing { version: "1.2.0".into() }, offer, "restart", "1.2.0", true));
    }

    #[test]
    fn only_bounded_text_is_forwarded() {
        let raw = json!({"en":["one"], "zh": [" "], "ja":[123], "ko":["a".repeat(161)], "other":["other"]});
        assert_eq!(highlights(&raw), json!({"en":["one"]}));
        assert_eq!(highlights(&Value::Null), json!({}));
    }

    #[test]
    fn tray_texts_are_in_every_language() {
        for lang in crate::LANGS {
            for text in [Text::Review, Text::Downloading, Text::Installing] {
                let s = tray_text(lang, text, "9.8.7");
                assert!(s.contains("9.8.7"), "{lang}: {s}");
                if lang != "en" {
                    assert_ne!(s, tray_text("en", text, "9.8.7"), "{lang} falls back to English");
                }
            }
        }
    }
}
