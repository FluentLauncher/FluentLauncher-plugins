<div align="center">
  <img src="https://raw.githubusercontent.com/FluentLauncher/FluentLauncher/main/assets/brand/source.png" width="84" height="84" alt="FluentLauncher Logo" />
  <h1>FluentLauncher Official Plugins</h1>
  <p><strong>Official plugin marketplace, signed packages, and Go SDK for FluentLauncher.</strong></p>
  <p>
    <a href="https://github.com/FluentLauncher/FluentLauncher-plugins/releases/latest">
      <img src="https://img.shields.io/github/v/release/FluentLauncher/FluentLauncher-plugins?style=flat-square&label=Catalog" alt="Latest Plugin Catalog" />
    </a>
    <img src="https://img.shields.io/badge/Platform-Windows%2011%20x64-0078D4?style=flat-square" alt="Platform: Windows 11 x64" />
    <a href="https://github.com/FluentLauncher/FluentLauncher">
      <img src="https://img.shields.io/badge/Host-FluentLauncher-6B4FBB?style=flat-square" alt="FluentLauncher" />
    </a>
  </p>
  <p>
    <strong>English</strong> · <a href="README.zh-CN.md">简体中文</a>
  </p>
  <p>
    <a href="https://github.com/FluentLauncher/FluentLauncher"><strong>Get FluentLauncher</strong></a>
    &nbsp;·&nbsp;
    <a href="https://github.com/FluentLauncher/FluentLauncher-plugins/releases/latest">Latest Plugin Packages</a>
    &nbsp;·&nbsp;
    <a href="docs/protocol.md">Plugin Protocol</a>
  </p>
</div>

---

Official plugins are distributed independently from FluentLauncher. Nothing is bundled into the launcher core — open **Settings → Plugin Marketplace** inside FluentLauncher to install or update only the plugins you need. Every official package and catalog is cryptographically signed.

## Official Plugins

| Plugin | Keywords | Highlights |
| --- | --- | --- |
| **English Dictionary & Vocab** (`official.english`) | `en`, `fy` | Bundled 80,000-word offline dictionary, 9-language translation & side-by-side comparison, reverse zh-to-en lookup, pluggable AI TTS & writing polish, global selection lookup, detached study window, and SM-2 flashcard / spelling review. |
| **Screenshot & Pin** (`official.screenshot`) | `screenshot`, `record` | Region capture with compact annotation toolbar, manual-scroll stitching, MP4 (with audio) / GIF recording, OCR text extraction, pixel magnifier, themed menus, and on-screen pinning. No uploads or history. |
| **Clipboard History** (`official.clipboard`) | `clip` | In-memory clipboard text history (up to 50 items, cleared on exit). Filter by keyword and press `Enter` to copy back immediately. |
| **Dev Tools** (`official.devtools`) | `json`, `hash`, `color`, `b64`, `url` | Offline developer utilities: JSON formatting & validation, Base64/URL codecs, regex matching, hash digests, and color notation conversion. |
| **Echo Example** (`official.echo`) | `echo` | Minimal reference plugin showing queries, actions, settings, and host notifications. |

## Installing Plugins

1. Open **FluentLauncher → Settings → Plugin Marketplace**.
2. Pick any official plugin and click **Install** — the launcher downloads, verifies the signature, and activates it automatically.
3. Updates appear directly in the marketplace and never overwrite your launcher or unrelated plugins.
4. You can also install third-party plugins locally via **Settings → Plugin Marketplace → Install from ZIP**.

## Build Your Own Plugin

Want to extend FluentLauncher for your own workflow?

- **Lightweight Go SDK**: [`sdk/`](sdk/) (zero external dependencies, standard library only)
- **Starter Template**: [`templates/go-plugin/`](templates/go-plugin/)
- **Protocol & Host Capabilities**: [`docs/protocol.md`](docs/protocol.md) — declarative views, global shortcuts, settings, clipboard, notifications, and file dialogs.
- **Security Note**: Plugins run as trusted local executables in isolated processes; process isolation is for stability, not a security sandbox.

## Related Links

- [FluentLauncher](https://github.com/FluentLauncher/FluentLauncher) — The main Windows 11 launcher
- [Screenshot & Pin Guide](docs/screenshot.md) — Detailed usage for capture, stitching, and recording
- [Issue Tracker](https://github.com/FluentLauncher/FluentLauncher-plugins/issues) — Bug reports and plugin ideas
