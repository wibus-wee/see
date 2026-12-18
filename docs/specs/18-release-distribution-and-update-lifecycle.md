# SPEC-018：供应链加固发布、多渠道分发与更新后生命周期

## 1. 目标能力

系统建立从源码版本真值源、隔离签名环境、可验证发布产物、双阶段代码签名、干净环境 ABI 与安装卸载烟雾验证、渠道感知应用内更新，到升级后释放说明呈现与用户诊断闭环的端到端发布工程契约，使所有平台（含包管理器渠道与绿色便携版）均具备可审计、抗篡改且无静默盲区的分发体验。

## 2. 设计意图

- 发布流水线一旦直接把签名私钥放在普通仓库密钥里，并且打包后直接自动公开 Release，任何分支或工作流误触都可能演变成供应链事故；密钥必须锁在仅允许发布标签且需人工审批的受保护环境中。
- 若仅在打包后检查“目录里有没有 `.exe`/`.dmg`/`.deb`”，往往掩盖掉便携包内部裸二进制漏签、Linux 高版本 `glibc` 符号泄漏导致老发行版跑不起来、安装包升级覆盖被占用文件失败等真实交付事故。
- 更新生命周期不应在点击“安装更新”或包管理器安装后就中断：安装完成后需要让用户看到“这次升级带来了什么”，而面对系统包管理器（deb/rpm/Arch/Scoop）安装的副本，也不该默默关掉更新提醒，而应给出精确的升级命令。

## 3. 核心定义

- **不可变源码钉住（Immutable source pinning）**：流水线准备阶段解析并锁定单一提交 SHA，每个独立构建任务与最终聚合发布阶段再次核验 `tag` 未移动且锁文件严格匹配，杜绝构筑途中标签被替换。
- **两阶段签名（Two-stage signing）**：先对未打包的裸主程序及辅助进程二进制签名，再打包生成安装程序与便携归档，最后对安装包本身签名，确保便携归档与安装包内外均带有效签名。
- **运行库 ABI 基线验证（Baseline ABI verification）**：在低基线环境容器编译并在发布前用符号检查器验证二进制不依赖超出目标最低系统版本的动态符号或冲突打包库。
- **渠道感知更新器（Delivery-aware updater）**：在运行时识别自身安装形态（原生自更新安装、系统包管理器、便携包、只读磁盘镜像/应用安全位移路径）并据此决定执行就地签名自更新还是输出渠道专用更新指引。
- **更新后阅读切片（Post-update release notes slice）**：将跨启动记录的 `(previous_version..current_version]` 区间多语言发布说明净化处理后在升级后首次启动引导用户查看。

## 4. Normative Requirements

### REQ-REL-010：单一版本真值源与不可变源码钉住

产品版本号 MUST 由仓库内单一真值源统一读取（避免同时修改十几个包清单引发全量重编与版本漂移）。发布流水线 MUST 在初始准备任务中解析当前发布标签对应的不可变提交 SHA，每个平台构建作业及最终发布汇合阶段 MUST 重新校验标签指向的提交仍未移动、标签严格匹配 `v<version>`、已包含非空更新日志章节、且依赖锁文件与声明完全一致，任何偏差立即中止发布。

### REQ-REL-020：密钥隔离、人工审批与草稿发布门禁

所有用于应用更新签名与平台代码签名的私钥 MUST 存放于仅限匹配正式发布标签部署且配置了维护者人工审批门槛的受保护环境中，严禁普通分支构建或外部 PR 接触。自动化发布流水线 SHOULD 仅组装为**草稿发布（Draft Release）**，在上传前核验全部预期目标产物精确齐全（拒绝缺失、重复或未知多余资产），并在维护者人工检查草稿说明与摘要后再行公开；禁止失败重跑覆盖已公开正式版本的既有资产。

### REQ-REL-030：两阶段代码签名、统一下载校验与出处证明

凡支持多格式（安装程序 + 绿色便携压缩包）分发的桌面平台，构建流程 MUST 采用**两阶段签名**：首先对裸可执行文件与随附辅助程序（如终端/服务端/后台助手）完成密码学签名；随后再生成绿色便携包与各类安装器（确保便携版内部同样完整受签）；最后对最终安装器本身签名。所有随发布的资产 MUST 生成统一规范格式的 `SHA256SUMS` 校验文件，并附带标准构建出处证明（provenance attestation）。

### REQ-REL-040：真环境 ABI 基线、签名有效性及安装卸载烟雾验证

上传任何产物至发布草稿前，平台任务 MUST 执行实质性验证而非简单的文件名通配存在性检查：

- **macOS**：校验通用/目标架构、`minos <= 声明最低系统版本`、主程序与内嵌更新框架等所有原生二进制的严格深度签名、公证装订与系统安全评估通过（不放行被本地策略禁用后的假通过）；
- **Linux**：扫描动态符号表确保未引入高于目标最低 `glibc` 基线的符号、便携格式未混入冲突的宿主显示系统底层库，并在干净的目标发行版容器中实际试装与卸载包体；
- **Windows**：校验证书签名全部有效，并在真实宿主环境中测试含空格安装路径下的安装、旧版到新版就地覆盖升级、文件读写锁占用处理、实跑更新启动器并检查干净卸载零残留。

### REQ-REL-050：渠道感知的更新策略（禁止静默盲区）

应用内更新模块 MUST 准确识别当前副本的分发与安装途径（可就地自更新的标准安装版 vs 系统包管理器如 `deb`/`rpm`/滚动包管理器/第三方 CLI 包管理器 vs 只读磁盘镜像/应用位移路径 vs 绿色便携版）：

- 自更新渠道：支持后台静默/提示下载、校验并安装，若存在测试渠道（如 Canary）须使用独立应用标识、独立图标与独立更新源互不串扰；
- 非自更新渠道（包管理器或只读便携版）：**MUST NOT 静默彻底关闭版本更新提示**，而是继续检查版本并在发现新版时弹出友好提醒，直接展示准确的包管理器升级命令（如系统更新命令或工具更新命令）或直达下载页入口。

### REQ-REL-060：防 TOCTOU 与状态校验的应用内更新安装

自更新客户端下载更新档案或增量补丁后，在真正触发替换安装前 MUST 在受限访问模式下（如持独占读锁或隔离临时路径）重新校验其加密签名与密码学摘要，防止下载与安装窗口期被本地或中间路径篡改（TOCTOU）。增量补丁（如二进制 delta）校验或应用失败时 MUST 自动平滑回退至完整包。启动静默安装替换后，外围更新协调器 SHOULD 校验目标主可执行文件哈希已确实发生改变后再通知重启，避免因权限不足或静默失败循环提示已更新；脚本驱动更新流程应避免使用易触发终端安全软件误报的高危绕过开关。

### REQ-REL-070：只读卷与安全位移启动路径迁移引导

在操作系统将直接从下载磁盘镜像或只读挂载卷启动的应用置入只读路径或安全位移沙箱（如 macOS App Translocation）时，应用 SHOULD 主动检测当前运行位置是否为只读或被系统隔离位移，并在取得用户同意后一键将完整应用包安全拷贝至标准可写应用目录、清除隔离属性、弹出只读镜像并从新位置重新启动，解决用户不知情下长期无法就地自更新的问题。

### REQ-REL-080：更新后“本次变更”可见性与外部内容净化

机器运行状态文件 MUST 记录上次成功启动时的产品版本号。当版本提升后的首次启动检测发生时，系统 SHOULD 在非打断状态下提示用户“已更新至新版本”，提供按钮一键在应用内阅读以当前界面语言展示的 `(previous_version..current_version]` 区间变更说明（平时亦可通过菜单与“关于”面板随时打开）。凡从外部网络源或远程说明拉取的富文本更新日志，在渲染前 MUST 净化剥离危险脚本节点与远程追踪图片/像素，保护用户隐私。

### REQ-REL-090：诊断友好的“关于”面板与问题反馈闭环

应用内“关于”页面 MUST 不止展示品牌徽标与版本号，而应提供：

1. 一键复制标准化环境诊断摘要（应用版本、CPU 架构、操作系统版本、显示服务器协议、安装渠道识别码），且格式与项目结构化 Issue 模板无缝对应；
2. 显式的“检查更新”、“查看版本更新说明”、“报告问题 / 打开仓库”入口；
3. 若启用了本地崩溃/panic 日志落盘以便故障排查，日志文件 MUST 设轮转与大小上限，严格剥离业务代码片段与敏感环境变量（遵守 [SPEC-009](09-round2-advanced-mechanisms.md) §F 威胁模型约束）。

### REQ-REL-100：开源合规、安全策略披露与多语言门面一致性

面向公开发布的项目 MUST 在代码库根目录随附正式开源许可证文件与清晰的安全/签名政策文档（说明漏洞报告通道、受签制品覆盖范围与零静默遥测承诺）。面向用户的项目主页、双语/多语言自述文档与包管理器清单中所展示的当前版本号、平台安装指令、支持特性清单及性能数据 MUST 保持与实际可复现构建一致，不得长期展示大幅滞后的陈旧版本号或未验证宣称指标。

## 5. 核心机制与交互流程

### 5.1 供应链加固与两阶段签名发布流

```text
Merge / Tag Push (vX.Y.Z)
  -> Prepare Job:
       verify VERSION/manifest == tag, non-empty changelog, lockfile match
       pin immutable source_sha
  -> [Maintainer Environment Approval Gate (holds signing secrets)]
  -> Platform Build Jobs (Mac / Linux / Windows across arches):
       verify checkout == source_sha & tag unmoved
       Stage 1: sign raw executables + helper binaries
       Package: build installers + portable archives (include signed binaries)
       Stage 2: sign installers; build provenance attestation
       Verify in real clean OS / baseline ABI / install-upgrade-uninstall smoke test
  -> Publish Job:
       re-verify tag == source_sha
       verify exact expected asset matrix (no missing / duplicate / unknown files)
       generate unified SHA256SUMS -> create/update DRAFT Release (manual human publish)
```

### 5.2 运行时渠道识别与更新生命周期

```text
Startup:
  -> detect channel (DMG/Translocated | SystemPkgMgr | ThirdPartyPkg | Portable | SelfUpdatable)
  -> if ReadOnly/Translocated: offer Move-to-Applications & relaunch
  -> compare current_version vs state.last_version:
       if upgraded: show toast -> open sanitized ReleaseNotes(since: last_version, locale)
       update state.last_version = current_version

UpdateCheck:
  -> fetch signed manifest / appcast for channel (stable vs canary)
  -> if update available:
       if SelfUpdatable: verify signature/checksum -> delta or full -> locked re-verify -> install -> verify hash changed
       else: notify user with exact channel upgrade instruction (e.g. brew/scoop/pacman/download URL)
```

## 6. 状态机

```text
ReleasePipeline:
  Tagged -> Validated(source_sha) -> AwaitingApproval -> BuildingAndVerifying
    -> AssemblingDraft(exact_assets + SHA256SUMS + provenance) -> DraftReady -> Published(immutable)

AppUpdater:
  Idle -> Checking -> UpToDate
                   -> Available(channel)
                        -> PackageMgrNotice(show_upgrade_cmd)
                        -> Downloading -> VerifyingSignatureAndDigest(locked)
                             -> Installing -> HashChangedVerified -> RestartPrompt
                             -> DeltaFailed -> FallbackFullDownload
                             -> VerificationFailed(abort cleanly, preserve existing binary)
```

## 7. 关键不变量

1. 普通未审批的分支代码变动永远无法读取签名私钥或自动修改已公开发布版本资产。
2. 便携压缩包内的主程序及附属二进制与安装器内部的二进制享有完全一致的代码签名与出处校验状态。
3. 从未在干净目标基线环境验证过安装/升级/ABI 的产物绝不会进入待发布草稿清单。
4. 通过系统或第三方包管理器安装的应用副本，在有新版本发布时依然准确感知并指导用户完成升级。
5. 应用升级重启后，用户无需翻找网页即可直接在应用内安全读取针对本地语言筛选过的增量更新内容。
6. 任何发布页面、官方主页和文档对外宣告的性能数字与兼容基线均可由公开流水线与基准脚本复现核对。

## 8. 边界条件

- **维护者刚批准构建时有人恶意/误操作在远端移动了 `v*` 标签**：各平台作业与最终汇合上传阶段核对 `source_sha` 失配后立即中止发布。
- **包含空格、Unicode 字符的安装路径且用户正运行着旧版辅助进程**：Windows 更新器测试覆盖含空格路径下的锁冲突处理与重启后新可执行文件哈希校验。
- **用户在网络异常时对已下载的本地更新缓存动手脚**：安装前在独占读锁下再次验证 Ed25519/RSA 签名及 SHA-256，校验不过直接拒装并清除脏缓存。
- **跨越大版本跃迁（如从 `0.3.10` 直接升级到 `0.4.3`）**：升级后应用内说明自动合并展示 `(0.3.10..0.4.3]` 之间所有版本的更新段落，不漏掉中间版本特性与破坏性变更提醒。
- **用户在无网络的离线机器上运行或由企业策略托管**：包管理器/离线副本安全降级，检查更新失败不崩溃、不弹窗骚扰。
- **旧版 Linux 发行版用户安装产物**：由于编译器在低版本 `glibc` 基线容器构建且发版前经符号检查器验证通过，不会出现运行时 `GLIBC_2.xx not found`。

## 9. 本质机制 vs 实现选择

### 本质必须保留

- 单一版本真值源、不可变提交 SHA 钉住及发布前全流程防标签移动校验；
- 签名私钥受保护环境隔离、Draft Release 人工把关及禁止覆盖已公开版本的不可变原则；
- 先签裸二进制再打包、再签安装包的两阶段签名，以及统一 `SHA256SUMS` 与构建出处证明；
- 真机/真容器环境下的最小 ABI 基线检查、签名深度校验与含升级/占用/卸载的真实安装烟雾测试；
- 渠道感知更新（永不静默丢弃更新通知）、防 TOCTOU 的加锁复验与升级后本地化净化版“本次更新”提示；
- 标准化“关于”环境诊断复制按钮、只读路径迁移引导、以及仓库根目录合规许可证与一致对外文档。

### 实现选择

- 更新描述文件具体格式（如签名 XML Appcast、JSON 更新清单）以及具体非对称签名算法（如 Ed25519、后量子混合签名）；
- Windows 代码签名选用开源托管签名服务（如公益代码签名基金会）还是本地自持 EV/OV 证书；
- 包管理器渠道覆盖范围（如 Homebrew、winget、Scoop、AUR、apt/dnf/AppImage/Flatpak）；
- 是否提供二进制差分增量包（如 bsdiff delta）以及多语言 Release Notes 的静态托管路径。

## 10. 行为验收场景

1. **防篡改与草稿门禁演练**：触发带测试标签的发布流程，验证未获受保护环境审批前平台打包签名任务处于挂起状态，密钥不可访问；人工故意在发布中模拟缺失一个平台产物或放入未知额外文件，验证聚合任务拒建草稿并报错退出。
2. **两阶段签名与便携包验签**：解压最终生成的便携 ZIP 与卸载重装测试中的 NSIS/MSI/DMG，逐一检查主程序、终端助手和外置安装程序签名与哈希全部命中 `SHA256SUMS`。
3. **跨渠道更新提示对比测试**：分别从“标准安装版”、“只读磁盘镜像启动”、“包管理器安装记录存在”及“便携目录版”四种状态触发检查更新，验证标准版执行锁校验自更新，只读镜像引导迁移，包管理器与便携版明确弹出更新版本与确切升级命令/链接。
4. **更新 TOCTOU 攻击测试**：在下载更新包完成到正式点击安装之间人为替换临时目录内包体中的 1 个字节，验证更新器在安装前加锁重校验失败中止，原有应用可安全继续使用。
5. **跨版本升级说明与环境复制测试**：把状态文件中的上次版本号改为两个小版本以前然后启动当前新版本，验证弹出非阻塞升级提示并可一键打开多语言区间汇总更新说明（确认内嵌追踪图片标签被剥离）；点击“关于 → 复制环境信息”，验证输出完整且与 Issue 模板格式匹配。
6. **低基线 Linux 兼容测试**：在声明支持的最低 `glibc` 目标发行版干净容器中安装并启动发布产物，验证无任何缺失符号或冲突系统库错误。

## 11. 需求追踪示例

| Req ID | 行为证据 | 合格标准 |
| --- | --- | --- |
| REQ-REL-010 | 发布流程中人为使标签与声明版本不一致或锁文件滞后 | 准备及打包任务在编译前快速报错失败 |
| REQ-REL-030 | 检验便携归档内二进制与安装包的数字签名及 `SHA256SUMS` | 全部内外部二进制均含有效签名，全部产物在校验文件一一对应 |
| REQ-REL-040 | 在测试环境运行含空格路径覆盖安装与 `glibc` 符号基线扫描 | 安装升级卸载零残留，动态依赖符号不超过目标最低基线 |
| REQ-REL-050 | 在包管理器安装模拟环境下检测新版本 | 弹出更新通知并给出准确包管理器升级命令，不静默失效 |
| REQ-REL-060 | 更新安装触发前篡改本地已下载更新文件字节 | 加锁复验签名与摘要失败并安全中止，原可执行文件完好无损 |
| REQ-REL-080 | 升级版本号重启应用并查看弹出 Release Notes | 提示打开 `(old..new]` 区间本地化更新日志且已净化远程追踪元素 |
