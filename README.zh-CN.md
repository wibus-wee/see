<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/hero-zh-dark.webp">
  <img alt="See — See the code. Follow the idea." src="./docs/assets/hero-zh-light.webp" width="960">
</picture>

<p>
  <a href="https://see.wibus.ren/"><strong>官方网站</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="https://github.com/wibus-wee/see/releases/latest"><strong>下载最新版</strong></a>
  &nbsp;&middot;&nbsp;
  <a href="https://github.com/wibus-wee/see/releases">全部版本</a>
  &nbsp;&middot;&nbsp;
  <a href="./CHANGELOG.md">更新日志</a>
  &nbsp;&middot;&nbsp;
  <a href="./docs/specs/README.md">设计规格</a>
  &nbsp;&middot;&nbsp;
  <a href="./README.md">English</a>
</p>

<p>
  <a href="https://github.com/wibus-wee/see/releases/latest"><img alt="最新版本" src="https://img.shields.io/github/v/release/wibus-wee/see?style=flat-square&labelColor=161b22&color=2f7cf6"></a>
  <a href="https://github.com/wibus-wee/see/releases"><img alt="下载量" src="https://img.shields.io/github/downloads/wibus-wee/see/total?style=flat-square&labelColor=161b22&color=6e7681"></a>
  <a href="https://github.com/wibus-wee/see/actions/workflows/test.yml"><img alt="测试状态" src="https://img.shields.io/github/actions/workflow/status/wibus-wee/see/test.yml?branch=main&style=flat-square&label=tests&labelColor=161b22"></a>
  <a href="./go.mod"><img alt="Go 版本" src="https://img.shields.io/github/go-mod/go-version/wibus-wee/see?style=flat-square&labelColor=161b22&color=6e7681"></a>
  <a href="./LICENSE"><img alt="MIT 许可证" src="https://img.shields.io/badge/license-MIT-6e7681?style=flat-square&labelColor=161b22"></a>
</p>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/showcase-dark.webp">
  <img alt="See 展示 Go 项目的文件导航、代码编辑、十六进制视图与嵌入式终端" src="./docs/assets/showcase-light.webp" width="960">
</picture>

</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## 为阅读而生

*这不是又一个 IDE，而是一款专注源码阅读的原生工具。*

使用 Go 和 [MyGo](https://github.com/egoist/mygo) 构建，不依赖任何 WebView。打开文件夹即可在一个安静的原生窗口内获得文件树、多标签页、自适应检索、LSP 与静态代码导航、Diff 与 Blame、多格式预览以及嵌入式终端（当前版本真值源：[`mygo.json`](./mygo.json)）。

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/bento-zh-dark.webp">
    <img alt="See 核心能力：精准行链接、四层自适应检索、多格式原生预览、双层文件引擎、信任与安全边界" src="./docs/assets/bento-zh-light.webp" width="960">
  </picture>
</div>

<br>

<table>
  <tr>
    <td width="50%" align="center" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/gallery-diff-dark.webp">
        <img alt="See 中的并排 Diff 与暂存审查视图" src="./docs/assets/gallery-diff-light.webp" width="100%">
      </picture>
      <br>
      <sub><strong>Diff、暂存与冲突解决</strong> — 并排对比、代码块暂存、分支比较、冲突处理与 GitHub PR 审查。</sub>
    </td>
    <td width="50%" align="center" valign="top">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/gallery-gitlog-dark.webp">
        <img alt="See 中的可视化 Git 提交图谱与历史表格" src="./docs/assets/gallery-gitlog-light.webp" width="100%">
      </picture>
      <br>
      <sub><strong>历史图谱与 Worktree</strong> — 分支图、对齐提交表格与多检出目录无痛切换。</sub>
    </td>
  </tr>
</table>

<br>

| 核心能力 | 说明 |
| --- | --- |
| **多文档与大文件引擎** | 4 MiB 以下内存分片，4 MiB 以上只读磁盘偏移/稀疏索引；支持历史编码识别与有界窗口高亮。 |
| **代码导航与静态降级** | 优先接入 LSP（`gopls`、`tsrs`、`clangd`、`sourcekit-lsp`、`cmake-language-server`）；离线或缺失时自动降级至进程内零外部执行的静态索引与词法大纲。 |
| **全局检索与安全替换** | 四层自适应引擎（Literal / RE2 / 预过滤回溯）、未保存缓冲区叠加（Dirty Overlay）、时间片文件内查找与防 TOCTOU 并发冲突写回。 |
| **CLI、IPC 与模态编辑** | 存在优先参数解析（`:line:col`、`#L10C5`）、用户私有 IPC（`--wait`、有界流式 stdin）与零关闭成本的无头 Vim 状态机。 |
| **Diff、Blame 与富预览** | 退化保护 Diff、防竞态部分暂存、无闪烁 Git Blame，以及 DoS 有界 Markdown / SVG / CSV / PDF / 视频 / 虚拟化十六进制视图。 |
| **安全沙箱与任务系统** | Policy A 沙箱、SHA-256 审批绑定、无 shell 字符串拼接；支持外部格式化器（gofmt / goimports / clang-format / swift-format / prettier）与零执行任务发现。 |
| **模块化与架构门禁** | 人类配置（`config.json`）与机器状态（`state.json`，`0600`）物理分离，内置 DAG 依赖检查、全量 i18n 矩阵（[`locales/`](./locales)）、`uiguard` 哨兵与性能预算门禁。 |

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## 从头到尾，纯粹原生

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/stack-zh-dark.webp">
    <img alt="See 分层架构：See 窗口 / MyGo 原生绘制 / Go 运行时" src="./docs/assets/stack-zh-light.webp" width="960">
  </picture>
</div>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## 安装

前往 **[GitHub Releases](https://github.com/wibus-wee/see/releases/latest)** 下载对应平台产物，并对照随附的 `SHA256SUMS` 与 SLSA 构建出处证明校验完整性：

| 平台 | 分发包格式 | 架构 |
| --- | --- | --- |
| **macOS** | `.dmg`、便携 `.tar.gz` | Apple silicon、Intel |
| **Windows** | `-setup-.exe` 安装包、便携 `.tar.gz` | x64、arm64 |
| **Linux** | `.deb`、便携 `.tar.gz` | amd64、arm64 |
| **iPhone 与 iPad** | 从源码构建（`iOS 17+`） | 模拟器、真机 |

> [!NOTE]
> 应用内 **关于 → Copy Diagnostic Info** 可复制标准化的版本、架构、显示后端和安装渠道摘要。通过包管理器（Homebrew / Scoop / winget / deb / rpm / pacman）或只读便携目录运行时，更新检查仍会提示最新版本并给出升级指引。macOS 正式包目前为 ad hoc 签名且未经公证；Windows 安装包未签名，首次运行可能触发系统安全提示。

### `see` 命令行入口

在命令面板（<kbd>⌘</kbd> <kbd>⇧</kbd> <kbd>P</kbd>）执行 **Shell Command: Install 'see' Command in PATH** 即可安装至 `~/.local/bin`（Windows 为 `%USERPROFILE%\.local\bin`）：

```sh
see .                        # 打开当前目录
see internal/git/history.go  # 在所属项目中打开文件
see main.go:42:8             # 直接跳转至指定行列
see ~/code/mygo              # 唤醒已开窗口或启动新窗口
```

当 See 已在运行时，`see` 会通过用户私有 IPC 交接路径，复用已有窗口而不会重复启动进程。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

## 本地开发、验证与发布

<details>
<summary><strong>本地验证与增量回归</strong></summary>
<br>

```sh
./scripts/verify.sh          # 完整验证门禁
./scripts/changed-test.sh    # 本地增量回归
```

完整验证包含 `gofmt` 检查、`go tool mygo vet .`、全工程多平台编译（含 Linux / Windows 交叉编译及 `dev` / `e2e` 构建标签）、包依赖 DAG 与源码规模门禁（[`internal/arch`](./internal/arch)）、多语言格式化与零 BiDi 控制符检查（[`locales`](./locales)）、性能预算测试（[`scripts/perfbench`](./scripts/perfbench)）以及 `verifyapp -race` 并发行为测试。详见 [测试指南](./docs/testing.md)。

</details>

<details>
<summary><strong>从源码构建与发布流程</strong></summary>
<br>

```sh
go tool mygo dev                    # 桌面实时重载开发模式
go tool mygo build                  # 打包当前平台至 build/
make dev                            # 启用 Settings → Dev 面板的开发构建
make ios                            # 在 iOS 模拟器运行（需 Xcode）
```

1. 所有平台共用 [`mygo.json`](./mygo.json) 作为版本号真值源，变更记录维护在 [`CHANGELOG.md`](./CHANGELOG.md)。
2. 推送匹配版本标签 `v<version>` 后，[Release 工作流](./.github/workflows/release.yml) 会在受保护 `release` 环境中钉住不可变源码提交、执行 ABI 基线与包体矩阵校验（`scripts/release/verify-assets.sh`）、生成 `SHA256SUMS` 与 SLSA 出处证明，并在全部校验通过后自动公开正式 Release（无需人工点击草稿发布）。
3. 每次推送至 `main` 会触发 [Canary 工作流](./.github/workflows/canary.yml)，持续更新独立的 [`canary` 预发布版本](https://github.com/wibus-wee/see/releases/tag/canary)。

更多常用命令见 [`Makefile`](./Makefile)（直接运行 `make` 查看全部目标）。

</details>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./docs/assets/divider-dark.svg">
    <img alt="" src="./docs/assets/divider-light.svg" width="960">
  </picture>
</p>

<div align="center">
  <p>
    <sub>
      <a href="./LICENSE">MIT 许可证</a>
      &nbsp;&middot;&nbsp;
      <a href="./SECURITY.md">安全政策</a>
      &nbsp;&middot;&nbsp;
      <a href="./SECURITY-THREAT-MODEL.md">威胁模型</a>
      &nbsp;&middot;&nbsp;
      <a href="./docs/testing.md">测试指南</a>
      &nbsp;&middot;&nbsp;
      <a href="./docs/specs/README.md">设计规格索引</a>
    </sub>
  </p>
  <p><sub>See — 基于 <a href="https://github.com/egoist/mygo">MyGo</a> 原生构建 · 默认零遥测。</sub></p>
</div>
