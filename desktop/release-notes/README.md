# In-app release notes

Before tagging a release, add `<version>.json` here without the leading
`v`. Use the same tagged checkout for CI and the macOS upload. Describe
one to five user-visible changes in order of importance, one plain-text
line per item, up to 160 Unicode characters each. Keep the translations in
the same order. For example, a release introducing update previews could use

```json
{
  "en": ["Review what changed before updating TokenDot."],
  "zh": ["更新 TokenDot 前，可以先查看这版的改动。"],
  "zh-Hant": ["更新 TokenDot 前，可以先查看這一版的變更。"],
  "ja": ["TokenDot を更新する前に変更点を確認できます。"],
  "ko": ["TokenDot을 업데이트하기 전에 변경 사항을 확인할 수 있습니다."]
}
```

The publisher includes the lists in `latest.json` and uses English and
Simplified Chinese to start the release draft. Edit the full notes on
GitHub as usual. Rerunning the publisher preserves those edits. Missing
or invalid translations produce a warning and are omitted. To preview
the draft bullets, run `node desktop/scripts/update-manifest.mjs notes 1.2.3 en`.
