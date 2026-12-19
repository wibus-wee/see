# See

**See the code. Follow the idea.**

[English](./README.md) | 简体中文 | [MIT 许可证](./LICENSE) | [安全政策](./SECURITY.md)

See 是一款使用 Go 和 [MyGo](https://github.com/egoist/mygo) 构建的原生源码阅读器（当前版本 `0.4.5`，真值源为 [`mygo.json`](./mygo.json)），不依赖任何 WebView，提供文件树、多标签页、工作区全文搜索、LSP 与静态代码导航、Diff 与 Blame、多格式预览以及嵌入式终端。

## 安装

前往 [GitHub Releases](https://github.com/wibus-wee/see/releases/latest) 下载对应平台产物，并对照随附的 `SHA256SUMS` 与构建出处证明校验完整性：

| 平台 | 分发包格式 |
| --- | --- |
| macOS | Apple silicon / Intel `.dmg`、便携 `.tar.gz` |
| Windows | x64 / arm64 `-setup-.exe` 安装包、便携 `.tar.gz` |
| Linux | amd64 / arm64 `.deb`、便携 `.tar.gz` |

> 说明：应用内“关于 → Copy Diagnostic Info”可直接复制标准化的版本、架构、显示后端和安装渠道摘要；通过包管理器（Homebrew / Scoop / winget / deb / rpm / pacman）或只读便携目录运行时，更新检查仍会提示最新版本并给出对应升级指令。

## 核心功能

- **多文档与大文件支持**：基于分片内存（< 4 MiB）与只读磁盘偏移/稀疏索引（>= 4 MiB）的双层引擎，支持多种历史编码识别及有界窗口高亮与虚拟化十六进制视图。
- **代码导航与语法解析**：优先使用语言服务器（gopls、tsrs、clangd、cmake-language-server、SourceKit-LSP），在离线/缺失 LSP 时自动降级至零外部执行的纯 Go 静态索引与有界词法大纲。
- **安全扩展与任务系统**：严格隔离仓库配置与主机执行权限（Policy A 沙箱、SHA-256 审批绑定、无 shell 字符串拼接）；支持外部格式化工具（gofmt / goimports / clang-format / swift-format / prettier）及常见生态零执行任务发现。
- **全局检索与替代**：四层自适应检索（Literal / RE2 / Prefiltered Backtracking）、未保存缓冲区叠加（Dirty Overlay）、时间片文件内查找与防 TOCTOU 并发冲突写回。
- **CLI、IPC 与 Vim 模态编辑**：存在优先参数解析（`:line:col`、`#L10C5`）、用户私有 IPC（`--wait`、有界流式 stdin）与零关闭成本的无头 Vim 状态机。
- **Diff、Blame 与富文档预览**：退化保护 Diff 与非对称平滑滚动、合并未提交改动按需队列、原像 CAS 部分暂存、无闪烁 Git Blame，以及 DoS 有界 Markdown / SVG / CSV / PDF / 颜色拾取预览。
- **模块化隔离、主题与架构门禁**：人类配置 (`config.json`) 与机器状态 (`state.json`) 物理分离，内置包依赖 DAG 检查、全量本地化矩阵测试、`uiguard` 哨兵及确定性性能预算 (`scripts/perfbench`)。

## 本地开发与验证

```sh
./scripts/verify.sh
```

完整验证包含 `gofmt` 检查、`go tool mygo vet .`、全工程编译（含 Linux / Windows 交叉编译）、包依赖 DAG 与源码规模门禁 (`./internal/arch`)、多语言全量格式化与零 BiDi 控制符检查 (`./locales`)、`-race` 并发测试以及 `scripts/verifyapp` 行为测试；本地增量回归可使用 `./scripts/changed-test.sh`。

## 发布流程

1. 所有平台共用 [`mygo.json`](./mygo.json) 作为版本号真值源，变更记录维护在 [`CHANGELOG.md`](./CHANGELOG.md)。
2. 推送匹配版本标签 `v<version>` 后，[Release 工作流](./.github/workflows/release.yml) 会在受保护 `release` 环境中钉住不可变源码提交、执行 ABI 基线与包体矩阵校验 (`scripts/release/verify-assets.sh`)、生成 `SHA256SUMS` 与 SLSA 出处证明，并在全部校验通过后自动公开正式 Release（无需人工点击草稿发布）；已公开版本重跑会在修改任何资产前报错退出。

## 许可证与安全

本项目遵循 [MIT License](./LICENSE)。安全漏洞披露流程与隐私承诺（默认零遥测）见 [`SECURITY.md`](./SECURITY.md) 与 [`SECURITY-THREAT-MODEL.md`](./SECURITY-THREAT-MODEL.md)。
