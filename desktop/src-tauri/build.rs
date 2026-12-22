fn main() {
    // Declaring the commands makes them subject to the capability files:
    // without this list Tauri would allow every app command to every window.
    tauri_build::try_build(tauri_build::Attributes::new().app_manifest(
        tauri_build::AppManifest::new().commands(&["open", "open_external", "quit", "retry", "resize_panel", "sync_prefs", "update_state", "review_update", "take_update_review", "start_update"]),
    ))
    .expect("tauri build script failed");
}
