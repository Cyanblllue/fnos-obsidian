# fnos-obsidian 项目文档

## 1. 项目概述

- **项目名称**：`fnos-obsidian`（飞牛应用显示名：**Obsidian**）
- **项目位置**：本地仓库根目录 `fnos-obsidian`
- **目标平台**：飞牛私有云 fnOS 1.2+（目标设备架构：`linux/amd64` / `x86_64`，Debian 12）
- **核心定位**：专为飞牛 fnOS 原生构建的**零 Docker、单二进制 `.fpk` 安装包**。安装后直接在飞牛 Web 桌面与手机「飞牛私有云 App」应用列表中展示 **Obsidian** 图标，点击即可通过飞牛内部同源网关（支持外网 FN Connect）或局域网独立端口打开，完成独立密码认证后，可视化选择并读写飞牛本地已同步的 Obsidian Vault 笔记库，且**对用户 Vault 目录保持 100% 零额外文件污染**。

---

## 2. 项目目标与设计决策记录（`/grill-me` 对齐结论）

| 决策维度 | 最终确认方案 | 设计考量 |
| :--- | :--- | :--- |
| **1. 核心技术路线** | **Go 语言自编译原生单二进制 + `.fpk` 封装** | 零 Docker 依赖、极低内存占用（几十 MB）、无任何外部 CDN 依赖；支持应用内动态选择/切换 Vault，避免现成工具（如 SilverBullet）写死路径及向同步目录写入数据库/配置文件的问题。 |
| **2. 笔记读写能力** | **阅读 + 编辑双模式** | 默认以清爽「阅读模式」打开笔记防止手机滑屏误触；点击「编辑 / 分屏」即可修改 `.md` 原文、新建笔记/文件夹、粘贴上传截图，保存后与“飞牛同步 App”无缝双向同步。 |
| **3. 网络接入与打开方式** | **飞牛同源网关（CGI 内嵌）+ 局域网独立端口双模** | 默认通过飞牛内置 `/cgi/ThirdParty/obsidian/index.cgi/` 同源网关在飞牛窗口及手机飞牛 App 内打开（免记端口、天然兼容 HTTPS 与飞牛 FN Connect 远程访问）；同时保留可配置局域网独立端口（默认 `3080`）供浏览器直连。 |
| **4. 身份认证机制** | **独立访问密码 + 30 天设备免登 + 一键锁定** | 安装向导设置初始访问密码（应用内可随时修改）；打开应用首先进入解锁页，支持勾选「在此设备记住 30 天」及顶部栏随时「一键锁定」。 |
| **5. 系统权限与 Vault 隔离** | **飞牛官方沙盒授权模式（`run-as: package`）** | 遵循 fnOS 1.2 安全规范（`disable_authorization_path = false`），仅可访问用户在飞牛「应用设置 -> 文件夹权限」显式授权的目录，自动探测授权路径下的 Obsidian Vault，支持多 Vault 随时切换；应用自身配置独立存于 `${TRIM_PKGVAR}`，零污染 Vault。 |
| **6. 核心功能与进阶特性** | **完整 Obsidian 双链/图片体验 + 多标签页（Tabs）** | 包含顶部**多标签页**同时打开多篇笔记切换、左侧目录树、Obsidian `[[双链]]`（含别名与标题锚点）与反向链接、`![[图片]]` 全库同名附件智能寻址与灯箱放大、截图 `Ctrl+V` 粘贴上传、YAML Frontmatter、Callouts、代码高亮、右侧标题大纲（TOC）、全库搜索、深浅色主题及手机端抽屉式自适应布局。 |
| **7. 交付与验证方式** | **本地编译输出 `.fpk` 至项目目录，用户网页端手动安装** | 不直接通过 SSH 修改飞牛生产应用环境；构建产物输出至 `dist/obsidian.fpk`，由用户在飞牛「应用中心 -> 手动安装」上传并体验完整安装向导与目录授权。 |

---

## 3. 系统架构设计

```text
fnos-obsidian/
├── PROJECT.md                # 项目设计、决策记录与进度跟踪文档
├── README.md                 # 构建指南与飞牛手动安装/授权说明
├── scripts/
│   └── build.ps1             # 一键拉取便携编译工具链、交叉编译 Linux 二进制并调用 fnpack 打包 .fpk
├── src/                      # Go 核心源码 (CGO_ENABLED=0 纯静态编译)
│   ├── go.mod
│   ├── cmd/
│   │   ├── server/           # 主守护进程 obsidian-server
│   │   └── cgi/              # 飞牛同源网关转发器 index.cgi
│   └── internal/
│       ├── config/           # 应用状态持久化 (${TRIM_PKGVAR}/app_config.json)
│       ├── auth/             # 密码哈希校验、HMAC Session Cookie、锁定控制
│       ├── vault/            # 授权目录探测、Vault 索引、[[双链]]/![[附件]]解析、搜索、文件读写
│       ├── server/           # HTTP API 与相对路径静态资源服务
│       └── web/              # embed.FS 内嵌完整离线前端 (HTML/CSS/JS)
├── fpk/                      # 飞牛 fnpack 标准包结构
│   ├── manifest              # 应用元数据清单
│   ├── ICON.PNG / ICON_256.PNG
│   ├── i18n/zh-CN            # 中文界面文案
│   ├── config/               # privilege (package 沙盒) & resource
│   ├── wizard/               # install / config / upgrade / uninstall 交互向导
│   ├── cmd/                  # 生命周期控制脚本 (main, install_callback, config_callback 等)
│   └── app/                  # 二进制载体与飞牛桌面/移动端 UI 入口配置 (ui/config, ui/index.cgi)
└── dist/
    └── obsidian.fpk          # 最终飞牛安装包产物
```

---

## 4. 开发进度与里程碑

- [x] **M1：环境调研与需求对齐**（2026-12-18）
  - 完成飞牛目标环境（`x86_64` Debian 12 / fnOS 1.2+）与现有 Vault 文件结构（273 篇 `.md` + 497 张图片）摸排。
  - 完成 `/grill-me` 全部 7 项核心设计决策确认。
  - 初始化 `fnos-obsidian` 项目目录与核心文档。
- [x] **M2：飞牛网关规范核验与工具链准备**（2026-12-18）
  - 核验飞牛桌面端与手机飞牛 App 的 `ui/config` 及 `ThirdParty` CGI 路由契约（`/cgi/ThirdParty/obsidian/index.cgi/`）。
  - 准备便携式 Go 1.24.4 交叉编译环境与飞牛官方 `fnpack 1.3.4` 打包工具（置于本地 `%LOCALAPPDATA%\fnos-build-tools`，避免污染飞牛同步目录）。
- [x] **M3：Go 后端服务与 CGI 同源网关开发**（2026-12-18）
  - 实现配置管理、独立密码认证（10 万轮 SHA-256 派生哈希、HMAC Session Cookie、30 天记住设备、一键锁定、在线/应用设置改密）。
  - 实现飞牛授权目录自动扫描、多 Vault 绑定切换、文件树 CRUD、全文搜索、反向链接索引、`![[附件]]` 全库寻址与粘贴图片保存（遵循 `.obsidian/app.json` 附件路径配置）。
  - 实现 `index.cgi` 高性能同源代理二进制（同时兼容飞牛 CGI 网关与局域网独立端口直连）。
- [x] **M4：Obsidian 多标签阅读与编辑前端开发**（2026-12-18）
  - 实现 100% 离线内嵌前端：解锁页、Vault 选择/管理与飞牛路径浏览器、顶部多标签页栏（Tabs 状态持久化）、左侧目录树/搜索/标签、阅读/编辑/分屏视图、右侧标题大纲与反向链接、图片灯箱、深浅主题与手机端飞牛 App 抽屉式自适应布局。
- [x] **M5：飞牛 `.fpk` 向导、图标与生命周期脚本封装**（2026-12-18）
  - 编写 `manifest`、`config/privilege`（`package` 沙盒模式）、`wizard/*`（安装/设置/升级/卸载向导）、`cmd/*` 启停与 `setpriv` 降权脚本，通过 Go 超采样渲染生成 64x64 / 256x256 Obsidian 紫晶应用图标。
- [x] **M6：交叉编译、自动化测试与 `.fpk` 打包交付**（2026-12-18）
  - 通过 Go 单元测试，完成 Windows 下构建 `.fpk` 的 Linux POSIX 权限位（`0755`/`0644`）规范化工具 `cmd/fixfpk` 与 `manifest` MD5 `checksum` 同步校验。
  - 成功输出最终安装包：`dist/obsidian.fpk`（大小约 **4.93 MB**，架构 `x86_64`，版本 `1.0.0`）。
