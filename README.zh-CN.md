<div align="center">
  <img src="https://raw.githubusercontent.com/FluentLauncher/FluentLauncher/main/assets/brand/source.png" width="84" height="84" alt="FluentLauncher Logo" />
  <h1>FluentLauncher 官方插件仓库</h1>
  <p><strong>FluentLauncher 官方插件市场、签名插件包与 Go SDK。</strong></p>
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
    <a href="README.md">English</a> · <strong>简体中文</strong>
  </p>
  <p>
    <a href="https://github.com/FluentLauncher/FluentLauncher/blob/main/README.zh-CN.md"><strong>获取 FluentLauncher</strong></a>
    &nbsp;·&nbsp;
    <a href="https://github.com/FluentLauncher/FluentLauncher-plugins/releases/latest">最新插件包与签名目录</a>
    &nbsp;·&nbsp;
    <a href="docs/protocol.md">插件协议文档</a>
  </p>
</div>

---

官方插件与启动器主程序独立分发，不随主程序捆绑。在 FluentLauncher 中打开 **设置 → 插件市场** 即可按需一键安装或更新；所有官方插件包与目录均经过独立签名校验。

## 官方插件一览

| 插件 | 触发词 | 核心功能 |
| --- | --- | --- |
| **英语查词与生词本** (`official.english`) | `en`、`fy` | 内置 8 万词离线词库、桌面屏幕划词悬浮翻译卡片、9 语种互译与对比、阿里云百炼 (Qwen-TTS) / ElevenLabs / MiniMax / OpenAI / Azure / FishAudio 多引擎语音与一键预设、DPAPI 加密密钥、CSV/TXT 生词导入及 SM-2 闪卡/拼写复习。 |
| **截图与贴图** (`official.screenshot`) | `截图`、`录屏` | 区域截图标注（含荧光笔与高斯模糊）、离线 OCR 结果编辑与一键翻译、自定义保存目录/模板与 PNG/JPEG 格式、手动滚动长截图拼接、MP4（含声音）/ GIF 录屏、三语实时切换与原地贴图；不上传、不留历史。 |
| **桌面监控** (`official.monitor`) | `mon`、`监控` | 轻量原生 Windows 11 桌面悬浮与任务栏系统监控（CPU/内存/多 GPU/网速与今日流量/磁盘/电池）、可选一键安装官方签名 PawnIO 温度功耗驱动、原生仪表板面板、三语实时切换与卡片/胶囊/折线图风格。 |
| **摸鱼助手** (`official.moyu`) | `moyu`、`my`、`摸鱼` | 下班/发薪/节假日倒计时与实时薪资看板、本地 TXT/MD/EPUB 隐蔽阅读浮窗（纯文/代码日志伪装与 Win11 任务栏内嵌）、轻热榜与自定义 RSS、2048/摸鱼修仙/猜词小游戏、全局一键老板键及防共享屏幕捕获保护。 |
| **剪贴板历史** (`official.clipboard`) | `clip` | 纯内存记录最近复制的文本（最多 50 条，退出即清空），输入关键词筛选后回车立即复制。 |
| **开发工具** (`official.devtools`) | `json`、`hash`、`color`、`b64`、`url` | 离线开发小工具集合：JSON 校验与格式化、Base64 / URL 编解码、正则匹配、摘要计算与颜色格式转换。 |
| **回显示例** (`official.echo`) | `echo` | 最小可用的参考插件，演示查询、动作、独立配置与宿主通知能力。 |

## 安装与更新

1. 打开 **FluentLauncher → 设置 → 插件市场**。
2. 选择需要的官方插件点击 **安装**，启动器会自动下载、校验签名并启用。
3. 插件有新版本时可在市场内独立更新，主程序升级不会覆盖你的插件。
4. 如需安装第三方插件，可在 **设置 → 插件市场 → 本地安装** 中从 ZIP 包导入。

## 开发自己的插件

你可以快速为 FluentLauncher 编写属于自己的原生插件：

- **轻量 Go SDK**：[`sdk/`](sdk/)（仅依赖 Go 标准库，零外部依赖）
- **开发者 CLI**：[`tools/fl-plugin/`](tools/fl-plugin/) — 提供 `init` / `check` / `pack` / `dev` 工具链
- **项目模板**：[`templates/go-plugin/`](templates/go-plugin/)
- **协议与宿主能力**：[`docs/protocol.md`](docs/protocol.md) — 涵盖声明式视图、全局快捷键、独立配置、剪贴板、通知与文件对话框等能力。
- **安全说明**：插件以受信任的本地独立进程运行，进程隔离旨在保障宿主稳定性，而非安全沙箱。

## 相关链接

- [FluentLauncher 主仓库](https://github.com/FluentLauncher/FluentLauncher/blob/main/README.zh-CN.md) — Windows 11 原生启动器
- [截图与贴图使用说明](docs/screenshot.md) — 截图标注、滚动拼接与录屏详解
- [问题反馈与建议](https://github.com/FluentLauncher/FluentLauncher-plugins/issues) — 提交 Bug 或插件需求
