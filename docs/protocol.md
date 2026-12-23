# 插件协议 v1

插件是独立 EXE，与启动器通过 stdin/stdout 传输 JSON-RPC 2.0。每帧为 4 字节大端无符号长度，然后是 UTF-8 JSON；单帧上限 4 MiB。日志只能写 stderr。

## Manifest

`plugin.json` 与 EXE 同目录，包含：`id`、`name`、`version`、`protocolVersion: 1`、`executable`、`keywords`、`permissions`、`description`。ID 只用字母、数字、点、下划线、连字符。executable 是包内文件名，不能带路径。

## 方法

| 方法 | 请求 | 响应 |
| --- | --- | --- |
| `initialize` | 空参数 | `{"protocolVersion":1,"pluginId":"vendor.example"}` |
| `ping` | 空参数 | `"pong"` |
| `query` | `text`、`keyword`、`maxResults`、`queryVersion` | `{"results":[...]}` |
| `execute` | `resultId`、`actionId` | `{}` |
| `$/cancelRequest` | `{"id":<原请求ID>}`，无响应 | 取消对应请求 |

一个结果含 `id`、`title`、`subtitle`、`actions`，可选 `previewText`。每个 action 含 `id`、`title`、`kind`、`value`。

| kind | value / 行为 |
| --- | --- |
| `copyText` | 启动器复制 value，无需插件 execute |
| `openUrl` | 启动器打开 HTTP/HTTPS URL |
| `openPath` | 启动器打开绝对路径 |
| `openView` | 启动器打开声明式视图（`value` 为 `viewId` 或 JSON 编码的 `OpenViewAction`） |
| `invoke` | 启动器发 execute，插件按 resultId / actionId 处理 |

查询可能并发，必须响应 context 取消。不要依赖每个查询都会执行动作；全局查询与关键词查询都可能调用同一实例。插件闲置、禁用、卸载或宿主退出时会被结束，持久数据请显式存储，剪贴板示例只用内存。

## Go 示例

最小可运行例子见 `plugins/echo`，模板见 `templates/go-plugin`。第三方可以使用任何语言，只要遵守帧格式、握手与 manifest 约定；无需链接启动器或 MyGo。


## 宿主快捷键命令

`plugin.json` 可选 `commands`，用于声明不依赖查询结果的稳定命令。宿主在「设置 → 快捷键」展示；推荐键首次默认禁用，用户显式启用后由宿主注册。插件不自行占用宿主快捷键，也不能覆盖用户改键。

```json
{
  "commands": [
    {
      "id": "show-history",
      "title": "打开历史",
      "description": "打开插件查询",
      "scope": "global",
      "defaultShortcuts": ["Ctrl+Alt+V"],
      "activation": "showQuery",
      "query": "example "
    },
    {
      "id": "capture-region",
      "title": "区域截图",
      "scope": "global",
      "defaultShortcuts": [],
      "activation": "invoke"
    }
  ]
}
```

`scope` 为 `global`（后台可用）或 `search`（搜索面板激活时）。`showQuery` 只由宿主打开并填入查询，不要求插件实现新接口。示例 clipboard、devtools 和模板使用此方式。

`invoke` 要求 SDK 的可选接口 `CommandHandler`：

```go
func (handler) ExecuteCommand(ctx context.Context, req pluginsdk.ExecuteCommandRequest) error {
    switch req.CommandID {
    case "capture-region":
        return startCapture(ctx)
    default:
        return fmt.Errorf("unknown command %q", req.CommandID)
    }
}
```

SDK 仅在实现该接口时，在 initialize 的 `capabilities` 数组声明 `executeCommand`。宿主发送 `executeCommand` RPC，参数 `{"commandId":"capture-region"}`，成功返回 `{}`；未实现时明确报错。原 Handler 接口和协议版本 1 保持不变，旧插件无需修改。

命令 ID 在插件升级中保持稳定。宿主按需启动进程，遵守禁用、暂停、进程上限与更新替换状态；同一命令执行期间忽略重复触发。交互/延时工作须立即返回，完成操作放在插件后台，避免 RPC 超时。现有结果动作仍使用 execute(resultId, actionId)。

此扩展需要发布包含 CommandHandler 的 SDK 标签后，第三方项目再升级依赖。模板当前只用 showQuery，继续兼容已发布的 SDK。

## 交互任务的活动状态

SDK 可选实现 `ActivityHandler.HasActivity(context.Context) (bool, error)`，初始化时自动声明 `activity` 能力。宿主在准备空闲回收前发送 `activity` RPC，响应为 `{"active":true}` 或 `{"active":false}`。

选区、倒计时、贴图窗口（包括隐藏的贴图）等仍存在时返回 true，宿主延后一个空闲周期再检查；无活动返回 false 后回收。不声明此能力的旧插件沿用原行为。检查失败或超时不会无限保活；禁用、卸载、升级、主动停止和宿主退出仍终止进程，且活动插件仍占用现有进程预算。无需主动发送通知，也不改变协议版本 1。

对于采用异步任务的插件，`execute` / `executeCommand` 仅表示任务已接受，不能等待整个交互；异步失败需要由插件自己的界面给出反馈。截图插件的当前版本需要同步更新宿主才能保证长期贴图存活。

## 宿主主题同步

SDK 可选实现 `ThemeHandler.SetTheme(context.Context, Theme) error`，initialize 自动声明 `theme`。宿主在握手后、首次动作前发送 `setTheme`，配色变化（包括系统模式变化）时更新现有进程；插件仅将其排入 GUI 消息队列，不等待绘制。无此能力的旧插件不接收新方法。

可选表面字段 `opacity`（0～1，仅背景）和 `backdrop`（`none` / `acrylic` / `mica`）随同 `setTheme` 发送；缺省不透明、无材质，保持旧宿主兼容。文字和图标不随背景不透明度改变。高对比度传入不透明无材质；Mica 的不透明度固定为 1，由系统管理背景。字段为向后兼容扩展，协议版本仍为 1；插件必须在系统材质不可用时回退主题底色。

`gradientEnd` 为可选的不透明 sRGB 结束色，编码同 `background`。存在时从 `background` 向结束色自上而下渐变（180°，与宿主一致），两端共用 `opacity`，颜色自身 alpha 不生效；`0` 是有效黑色，省略才表示纯色。宿主仅在渐变模式发送该字段，切换其他模式或高对比度时省略。旧插件忽略它，旧宿主不发送它，新插件回退为主色。

`Theme` 传递解析后的 `dark`、`background`、`surface`、`surfaceHover`、`border`、`text`、`textMuted`、`accent`、`accentText`、`danger`、`inverse`、`inverseText`、`radius` 与 `spacing`。颜色为不透明 sRGB 整数 `0xRRGGBB`，JSON 使用十进制数；宿主将透明表面合成到背景色。工具字号由插件保留，搜索面板字号不传入。

主题变更不会启动休眠插件，也不刷新空闲时间。宿主正常停止时先关闭 stdin，给插件最多 400ms 处理 EOF 清理，然后仍通过 Job Object 回收；协议超时与异常停止继续立即结束进程。

## 宿主服务 v1

新 SDK 通过可选 `HostAware.SetHost(Host)` 接入双向服务，不改变原 Handler。Manifest 使用 `hostServices` 声明需要的服务；`requiredHostServices` 指定不可缺少的服务与最低兼容等级。SDK 的 `ServeFromManifest` 会在旧宿主未协商必要服务时明确拒绝业务调用。

当前可用：统一通知、显示 / 隐藏搜索面板、读写文本剪贴板、文件选择 / 保存、当前插件配置、运行环境信息、打开与定位路径。调用方式为 `host.Call(ctx, "settings.get", nil, &result)`，不带 `host.` 前缀；SDK 提供 Notify / ReadClipboardText / WriteClipboardText / ShowQuery 包装。

宿主只向声明 `hostServices.v1` 的插件发送 configureHost。Host 中包含 Supports、Configuration 和 Call；首次未收到 SetHost 时保留旧宿主降级路径。查询不能使用会弹窗、抢焦点或打开文件的服务，这些服务只能在显式动作 / 命令期间调用。查询仍按现有短超时执行，新宿主服务的显式动作使用独立的两分钟上限。

可选 `SettingsHandler.SettingsChanged(context.Context) error` 声明 settings 能力。宿主配置改变后只通知已运行进程，不启动休眠插件。处理器通过 settings.get 重读，UI 操作入队，不等待绘制。

Manifest 可选 icon（包内 PNG）、author、homepage、usage、settings、`settingsView`、`settingsCommand`、`backgroundStartup`（bool）。声明 `"backgroundStartup": true` 的已启用插件会在新版宿主启动完成后异步拉起并握手，配合 `ActivityHandler` 实现桌面常驻。

### 插件设置页三层模式（L1 / L2 / L3）

- **L1 静态声明（`settings`）**：支持 `text` / `bool` / `choice` / `number` 与可选 `group` 分组（上限 60 项），宿主自动生成分组双列卡片并保存到 `plugin-data/<id>/config.json`，适合简单插件。
- **L2 插件自主动态布局（`settingsView`）**：声明 `"settingsView": "settings"` 并实现 `pluginsdk.ViewHandler`。插件可按宿主 `Locale` 自由组合 `Tabs`、`grid`（1~3 列）、`collapsible` 折叠区和原生 `control`（`switch` / `slider` / `chips` / `select` / `color` / `number` / `text` / `secret`），通过 `ViewEventChange` 实现实时联动、条件显隐与所见即所得，宿主将其原生内嵌到插件详情页并支持一键弹出独立窗口。完整规范与迁移指南见启动器仓库 `docs/plugin-settings-views.md` 与示范实现 `plugins/monitor/settings_view.go`。
- **L3 自定义独立窗口（`settingsCommand`）**：声明 `"settingsCommand": "<commandId>"`（须为已声明的 `invoke` 命令），宿主提供打开按钮交由插件自绘窗口。

## 声明式视图（`views.v1`）

插件实现可选接口 `pluginsdk.ViewHandler` 时，初始化自动声明 `views.v1` 能力。宿主支持在搜索面板内嵌渲染、设置详情页内嵌渲染（`settingsView`）或弹出为可置顶独立窗口。

### 宿主 → 插件方法

| 方法 | 参数 | 响应 |
| --- | --- | --- |
| `openView` | `{"sessionId":"...","viewId":"...","params":{...}}` | `ViewModel` |
| `viewEvent` | `{"sessionId":"...","viewId":"...","type":"tab\|search\|select\|input\|dropdown\|action\|change","targetId":"...","value":"..."}` | `{"view": ViewModel?, "close": bool?}` |
| `closeView` | `{"sessionId":"..."}` | `{}` |

### 插件 → 宿主视图服务

插件声明 `view.open` / `view.update` / `view.close` 后，可通过 `pluginsdk.OpenHostView`、`UpdateHostView`、`CloseHostView` 主动打开、流式更新或关闭视图会话。

常驻插件的原生菜单和双击事件使用 `pluginsdk.OpenDesktopView(ctx, host, viewID, hwnd)`。传入实际可见的悬浮窗或任务栏子窗口句柄，宿主根据调用进程、窗口归属与近期输入校验这一次打开独立视图的请求。插件须声明 `backgroundStartup: true` 与 `view.open`，并在请求失败时提示用户。普通命令仍使用 `OpenHostView`。

### 布局、控件与内置图标

- **布局（`ViewModel.Layout`）**：`list-detail`、`split-io`、`card`
- **内容块（`ViewBlock.Kind`）**：`heading`、`badges`、`buttons`、`section`、`callout`、`divider`、`loading`、`grid`、`collapsible`、`control`
- **表单控件（`ViewControl.Kind`）**：`switch`、`slider`、`select`、`number`、`text`、`secret`（密码脱敏）、`chips`、`color`
- **按钮内置图标（`ViewButton.Icon`）**：`back`、`window`、`pin`、`volume`、`star`、`star-filled`、`copy`、`refresh`、`external`、`download`、`swap`、`check`、`trash`、`book`（SDK 提供 `pluginsdk.Icon*` 常量）

## 前台选区、加密密钥与动态语言切换

- **前台选区（`context.selection`）**：在显式命令或动作期间调用 `pluginsdk.ReadSelectionText(ctx, host)` 获取前台应用的选中文本（仅 UIA 优先，受限回退剪贴板并恢复原内容）。
- **用户级加密密钥（`secrets.get` / `secrets.set` / `secrets.delete`）**：在 `hostServices` 声明后，通过 `pluginsdk.GetSecret` / `SetSecret` / `DeleteSecret` 将 API Key 等敏感凭据使用 Windows DPAPI 加密存于 `plugin-data/<id>/secrets.bin`，不再明文写入 `config.json`。配合 `pluginsdk.SecretControl` 实现界面脱敏输入。
- **批量原子配置写与静默模式**：`pluginsdk.SetSettings(ctx, host, values, true)` 在宿主侧一次校验并原子替换 `config.json`；传 `silent: true` 时宿主不向当前插件回推 `settingsChanged`，避免自触发重入。
- **动态语言变更（`LocaleHandler`）**：实现 `pluginsdk.LocaleHandler` 自动声明 `locale` 能力；用户切换启动器界面语言时，宿主向已运行插件发送 `localeChanged`（`{"locale":"zh-Hans"}`），无需重启进程。

## 开发者 CLI（`tools/fl-plugin`）

仓库提供零依赖的插件开发工具 `tools/fl-plugin`，可用于任意第三方插件：

```powershell
# 1. 生成脚手架
go run ./tools/fl-plugin init -id vendor.demo -name "My Demo" -keyword demo ./my-demo

# 2. 校验 manifest 与结构
go run ./tools/fl-plugin check ./my-demo

# 3. 本地模拟宿主交互调试（支持 query / cmd / open / locale / ping）
go run ./tools/fl-plugin dev ./my-demo/my-demo.exe

# 4. 打包为可导入的 ZIP 安装包
go run ./tools/fl-plugin pack -out ./dist/vendor.demo.zip ./my-demo
```


升级和卸载均不删除插件独立数据目录。

官方 echo 演示查询内读取插件配置、结果动作调用宿主通知，并在旧宿主保留普通回显。新 API 需发布新的 SDK 标签后才能由第三方引用，已发布的 sdk/v0.1.0 不含这些类型。SDK 与宿主维护独立的标准库 RPC peer，修改帧路由和取消逻辑时应同步两端并运行嵌套调用回归。

完整参数表、错误码、目录与生命周期边界见启动器仓库 [宿主服务 v1](https://github.com/FluentLauncher/FluentLauncher/blob/main/docs/plugin-host-api.md)。此文档随本次主程序改动发布，未经推送时应查看本地配套源码。
