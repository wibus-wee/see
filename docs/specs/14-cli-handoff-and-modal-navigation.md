# SPEC-014：命令行交接协议、本地 IPC 与全局模态键盘导航

## 1. 目标能力

系统能从命令行无缝充当 Shell 与 Git 工作流的原生一等工具——支持丰富的行/列位置语法、多目标与新建文件、追加工作区、差异对比、三方合并、阻塞等待模式、并发安全流式管道和环境隔离实例——并可提供零关闭成本、覆盖全应用树/列表/预览/编辑器视图的模态键盘导航（如 Vim 风格）体系。

## 2. 设计意图

- 开发者常从终端直接调用编辑器打开栈跟踪里的 `path:line:col`、用 `git commit`/`git difftool` 阻塞编辑提交信息，或把长构建输出直接通过管道喂给编辑器查看；命令行交接不能只是简单的“单路径打开参数”。
- 单实例模式若靠简单再拉起一次 GUI 可执行文件传递参数，往往丢失双向通信通道，导致 `--wait` 阻塞等待、管道反向取消与脱离终端前错误汇报无法可靠实现。
- 模态键盘导航如果只做在源码输入框里，用户在文件树、搜索结果、Git 历史、Markdown 预览中仍需频繁把手移回鼠标或方向键；通过薄适配层将已有组件键盘行为统一接管，能以极低维护成本实现全局一致的键盘流体验。

## 3. 核心定义

- **存在优先位置解析（Stat-first location parsing）**：对参数解析末尾 `:line[:col]`、`#LxCy`、`(line,col)` 等位置标记前，先检查字面路径是否真实存在于磁盘，避免把合法包含冒号或括号的文件名误切分。
- **阻塞等待句柄（Blocking wait session）**：CLI 请求端通过持久双向本地 IPC 连接等待宿主界面中对应标签页/对比/合并视图全部关闭的同步协议。
- **尾随管道视图（Streaming tail stdin view）**：将来自标准输入的数据分块增量写入只读实时跟随视图，在 EOF 后转为常规可编辑未命名缓冲，或在视图提前关闭时中断管道读取。
- **无头模态状态机（Headless modal engine）**：完全独立于 UI 工具包、依赖抽象宿主接口运作的模态按键状态机、寄存器、宏与标记引擎。
- **列表/面板薄键位适配器（Thin panel modal adapter）**：将通用模态导航键（如 `j`/`k`/`gg`/`G`/`h`/`l`/`Ctrl-W`）翻译为各树/列表/预览组件既有内部键盘事件或导航动作的无状态分发层。

## 4. Normative Requirements

### REQ-CLI-010：存在优先的富位置解析

CLI 参数解析器 MUST 支持多种业界主流源码定位写法：

- 冒号后缀：`file:line`、`file:line:col` 与范围形式 `file:line:col-end_line:end_col`；
- 编译器与 URL 常见格式：`file(line,col)`、`file#L10C5`；
- 分离式数字参数：`cmd file line [col]`（兼容部分调试/框架工具拉起约定）；
- 负行号或超限位置按契约锚定/夹紧到文件末尾。

所有后缀解析 MUST 严格遵守**磁盘精确存在优先原则**：若完整原始参数本身对应一个存在的磁盘路径，MUST 优先按完整路径打开，仅当字面路径不存在时才剥离并解析末尾行列定位。

### REQ-CLI-020：多目标、新建文件、追加工作区、Diff/Merge 与实例隔离

CLI 入口 MUST 完整支持以下组合模式：

- 同时传递多个文件路径或目录，并支持打开磁盘上**尚不存在**的常规文件路径（创建绑定该保存路径的未命名新文档，不要求文件预先存在）；
- `-a` / `--add`：将目录追加到当前活跃的多根目录工作区窗口，而非强制另开新窗口；
- `--diff <old> <new>`（含双文件及双目录对比）与 `--merge <ours> <theirs> <base> <result>`（三方合并）；
- `--new-instance`：绕过单实例 IPC 交接与套接字占有，作为保留当前 Shell 环境变量与独立生命周期的全新进程启动。

### REQ-CLI-030：经权限验证的本地 IPC 与错误前移

单实例交接 MUST 通过明确版本化的本地 IPC 通道（如限定 `0700`/`0600` 权限目录与套接字文件的 Unix Domain Socket，或校验证书 SID 且显式开启拒绝远程客户端标记的 Windows 命名管道）完成，使用显式锁防止并发启动竞争。在脱离控制台或转交 GUI 主实例之前，CLI 端 MUST 预先校验参数合法性与不可读/非法的本地目标，发现错误立即直接打印至 stderr 并返回非零退出码。

### REQ-CLI-040：阻塞等待模式（`--wait`）

当用户传入 `-w` / `--wait` 时，CLI 进程 MUST 在本地 IPC 上保持等待句柄直到本次命令所打开的所有文件标签页、Diff 标签页或三方合并会话全部被用户关闭后才返回退出码 0（从而可安全配置为 `$EDITOR`、`git commit`、`git rebase -i`、`git difftool` 与 `git mergetool`）。从应用内置终端内部递归调用自身 `--wait` 时 MUST 精准连接当前实例而不产生死锁或错发给其他实例。若宿主 GUI 异常崩溃或强制退出，等待中的 CLI 进程 MUST 在断连后有界时间内解除阻塞并返回明确退出状态，不得永久挂死外部调用方（如 Git）。

### REQ-CLI-050：并发安全、有界且流式跟随的 Stdin 管道

通过 `-` 读取标准输入时，系统 MUST 为每次管道调用分配独立流通道或唯一隔离句柄——**严格禁止**多个并发管道写入同一固定缓存文件路径导致互相覆盖。读取过程 MUST 遵循有界内存/总量上限（如数百 MiB）并按 UTF-8 字符边界安全分块流式追加至实时跟随尾部的只读标签页；到达 EOF 后自动转为常规可编辑未命名缓冲；若用户在 EOF 前手动关闭该标签页，系统 MUST 取消并关闭对应读取通道，避免上游管道无限阻塞。

### REQ-CLI-060：无头解耦且零关闭成本的模态键盘导航引擎

若系统提供模态键盘导航（如 Vim 模式），其所有核心能力——包括模式状态（Normal/Insert/Visual Char/Line/Block/Replace/Command）、键序列缓冲、点重复（dot-repeat）、寄存器、宏录制回放、全局/局部标记与跳转历史——MUST 封装为无头纯逻辑引擎，通过抽象缓冲区/视口宿主接口驱动，不耦合任何 UI 小部件实现。当用户关闭模态导航时，主路径 MUST 保持零额外内存驻留与零按键拦截损耗。

### REQ-CLI-070：全工作台统一接管的薄面板适配层

开启模态导航后，键盘流 SHOULD 覆盖源码编辑器以外的核心界面：文件导航树、全局搜索结果、大纲、Git 变更与提交日志、快速跳转弹窗、辅助侧栏以及只读/可编辑富预览（如 Markdown、PDF、十六进制、表格）。非编辑器的列表/树面板 SHOULD 通过统一薄适配器将标准导航按键（`j`/`k`/`gg`/`G`/`Ctrl-D`/`Ctrl-U`/`h`/`l`/`o` 及跨窗格 `Ctrl-W` 焦点移动）映射为既有组件动作；在对比视图等只读映射缓冲上若允许延迟进入编辑模式，SHOULD 在首次触发实质修改命令时按需打开对应真实文件并重放录制按键。

### REQ-CLI-080：宏执行步数预算与状态归属隔离

宏录制与跨窗口共享状态（无名/命名寄存器、跨会话大写全局标记 `A-Z`、命令行/查找历史）的持久化 MUST 存放在机器运行态文件而非用户可分享配置文件中（见 [SPEC-016](16-modular-subsystems-themes-and-extensions.md)）。每次宏回放及高重复次数命令（如超大数字前缀 + 复杂动作）MUST 设严格的执行步数/递归深度硬预算，防止递归宏或恶意按键序列引发死循环冻结界面。

### REQ-CLI-090：操作系统感知的快捷键冲突治理

模态导航系统 MUST 提供按宿主平台区分合理默认值的按键接管表（例如在以 Meta/Cmd 为主系统修饰键的平台上将 `Ctrl-*` 默认交由模态导航控制，而在以 `Ctrl` 为主快捷键的平台上提供清晰的每键冲突映射开关），并在设置界面显式列出可能与编辑/系统功能冲突的按键归属。

### REQ-CLI-100：非拉丁输入法下的物理键位回退

在模态导航处于非文本插入状态（如 Normal / Visual 模式）时，若用户系统当前激活非拉丁键盘布局/输入法，键位解析器 SHOULD 支持按物理键位扫描码/未转换 ASCII 键位回退触发命令，避免用户每次按方向导航或退出指令前必须手动切换英文输入法。

## 5. 核心机制与交互流程

### 5.1 版本化本地 IPC 与 `--wait` 生命周期

```text
CLI invocation(args)
  -> parse flags (-a, -w, -n, --diff, --merge, --stdin, stat-first file:line:col)
  -> validate local paths readability upfront (fail fast to stderr before IPC/detach)
  -> if --new-instance:
       exec self directly without connecting/claiming primary IPC lock
  -> else:
       connect to user-private versioned IPC endpoint (verify directory 0700 / pipe SID)
       if not running -> spawn primary GUI, wait for IPC ready
       send Request { kind, targets, wait_mode, env_activation_token, stdin_stream? }
       if wait_mode:
         block reading WaitStream until host sends AllTargetsClosed | disconnect -> exit(code)
       else:
         wait Ack(accepted | validation_error) -> exit immediately
```

### 5.2 Thin Adapter 实现跨面板模态键盘复用

```text
KeyDown(key, mods, ime_raw)
  -> if !modal_enabled: route straight to normal UI handlers (zero overhead)
  -> if focus in Editor | EditableMarkdownPreview | DiffSide:
       ModalEngine.handle_key(host_adapter, key_or_physical_fallback)
         -> within macro_step_budget -> apply edits / move caret / update status indicator
  -> if focus in Tree | SearchList | Outline | GitLog | NonTextPreview:
       if Normal-like key in PanelMap (j, k, gg, G, h, l, Ctrl-D/U, Ctrl-W ...):
         translate to synthetic panel action / directional focus move
       else:
         delegate to panel default handler
```

## 6. 状态机

```text
CLI-Handoff:
  Parsing -> Validating -> ConnectingIPC -> WaitingAck -> Detached(0) | Failed(nonzero)
                                                       -> BlockingWait(open_tab_ids) -> AllClosed(0) | HostLost(nonzero)

Stdin-Tab:
  Streaming(bytes <= limit, follow_tail: true, readonly: true)
    -> EOF_EditableUntitled
    -> CancelledByTabClose(close stream, kill upstream writer SIGPIPE/EOF)
    -> LimitReached(truncated notice, readonly/untitled)

Modal-Engine:
  Disabled
  Enabled(Normal <-> Insert | Replace | Visual(Char|Line|Block) | OperatorPending | CommandLine)
    -> MacroPlaying(remaining_budget) -> Normal | BudgetExceededWarning
```

## 7. 关键不变量

1. 包含冒号或括号的真实磁盘文件名永远不会被错当成行/列定位剥离。
2. 并发启动的多个标准输入管道之间严格数据隔离，绝不因共用临时路径而互相覆盖串扰。
3. `--wait` 调用只要所有对应标签页未关闭绝不提前返回；宿主崩溃断连后也不会永久僵尸挂起。
4. 关闭模态导航时不注册全局按键拦截器、不分配寄存器/撤销历史数据结构。
5. 无论多复杂的嵌套递归宏，执行步数触达预算后必定中止回放并保持界面可交互。
6. 本地 IPC 端点仅当前用户（与同主机本地进程）可访问，拒绝跨用户提权与远程接入。

## 8. 边界条件

- **磁盘上真实存在名为 `report:2026:01.log` 的文件**：先 `stat` 原始串命中后直接打开该文件，而不是切分成不存在的 `report`。
- **作为 `git commit` 的 `--wait` 编辑器（且在应用内置终端里触发）**：`git` 启动 `editor --wait .git/COMMIT_EDITMSG`，用户关闭该标签页后精确唤醒原终端里的 `git` 继续提交，且不阻塞已打开的主窗口其他标签页。
- **多个终端同时执行管道命令 `cmd1 | editor -` 与 `cmd2 | editor -`**：两份内容各自进入独立未命名尾随标签页，互不污染。
- **向 `--wait` 或管道视图中传入非 UTF-8 或超过 256 MiB 的流输出**：按边界截断并明确标记截断提示，不发生 OOM 崩溃。
- **外部程序（如 `launch-editor` 风格）以独立三个参数 `file.ts 42 8` 调用**：当第 2、3 参数为正整数且非现存文件时自动识别为行和列。
- **在非拉丁输入法激活状态下于 Normal 模式按下映射对应字母的物理键**：正确触发下移/翻页/查找命令，而不吞键或插入生僻字符。
- **录制自调用的无限递归宏 `qa@aq` 后执行 `@a`**：在步数预算内中止并提示已达上限，主线程瞬间恢复。

## 9. 本质机制 vs 实现选择

### 本质必须保留

- 存在优先的富位置解析（冒号、括号、井号锚点及分离行列参数）；
- 多路径、新路径创建、追加工作区、Diff/Merge、独立实例隔离；
- 权限受控的双向本地 IPC 通道、阻塞 `--wait` 会话跟踪与脱离前错误上报；
- 并发隔离、有界容量、EOF 转可编辑缓冲且支持闭标签反取消的流式 Stdin；
- 无头解耦 + 零关闭损耗的模态引擎、通过薄事件映射覆写各树/列表面板、受控宏步数预算、OS 感知键位冲突治理与物理键回退。

### 实现选择

- 本地 IPC 使用 Unix Domain Socket、Windows Named Pipe 还是其他本地安全双工机制；
- 位置格式支持哪些方言扩展与是否注册自定义 URI Scheme（如 `scheme://file/...`）；
- Stdin 流式暂存采用内存环形分块、匿名管道直读还是每会话独立 UUID 临时文件；
- 模态导航的键位方言（Vim / Emacs / Helix 等）以及预设配置键名；
- 列表面板薄适配层允许自定义的额外键绑定（如树形面板快速新建/重命名/删文件快捷键）。

## 10. 行为验收场景

1. **Git 集成编辑器全流程（含嵌套终端调用）**：在应用集成终端内配置 `GIT_EDITOR="<cli> --wait"` 并执行 `git commit`，编辑提交信息后关闭标签页，验证 `git commit` 顺利完成退出；若不输入内容直接关标签页，验证阻塞即时解除并按退出契约处理。
2. **存在优先路径碰撞测试**：在同目录创建真实文件 `a:10:2` 与文件 `b.txt`，分别执行 `<cli> a:10:2` 与 `<cli> b.txt:5:3`，验证前者准确打开 `a:10:2`，后者跳转至 `b.txt` 第 5 行第 3 列。
3. **并发流式 Stdin 与关闭取消测试**：同时并发执行两条高吞吐流向 `<cli> -`，验证生成两个互不干扰的尾随标签页并实时滚动；在数据尚未结束前关闭其中之一，验证对应上游进程收到管道关闭退出而另一标签页继续正常接收。
4. **独立实例隔离测试**：在已有实例运行且某自定义环境变量不同的情况下执行 `<cli> --new-instance .`，验证产生独立 OS 进程并完整保留调用 Shell 的环境变量。
5. **跨面板模态导航一致性测试**：开启模态模式后仅用键盘在源码编辑器、文件导航树、搜索结果列表、Git 日志表及可编辑预览之间使用 `j`/`k`/`gg`/`G`/`Ctrl-W` 切换焦点与移动条目，验证全部无需方向键或鼠标即可顺畅操作；关闭模态模式后确认无任何按键延迟或快捷键劫持。
6. **递归宏与物理键测试**：录制并触发自我递归宏，验证步数预算触发安全终止；切换至中文/西里尔等非拉丁输入法后在 Normal 态执行导航命令，验证物理键回退正常响应。

## 11. 需求追踪示例

| Req ID | 行为证据 | 合格标准 |
| --- | --- | --- |
| REQ-CLI-010 | 打开磁盘实际存在的 `foo:12` 与不存在的 `bar.txt:12:4` | 前者按原路径打开，后者跳转第 12 行第 4 列 |
| REQ-CLI-040 | 使用 `<cli> --wait file` 后关闭标签页与强杀 GUI 宿主 | 关闭标签页后立即返回 0；宿主崩溃后 CLI 在有界时间内退出不永久挂起 |
| REQ-CLI-050 | 并发两条持续写入的管道 `<cli> -` 并在中途关掉一个标签页 | 内容零混杂；被关闭标签页对应的管道写入端及时中止 |
| REQ-CLI-070 | 在文件树与 Git 日志中按键 `j`/`k`/`G`/`Ctrl-W` | 焦点与选中行一致响应，复用组件原有交互无回归 |
| REQ-CLI-080 | 执行自我递归宏 `qa@aq@a` | 达步数预算后可控停机，UI 帧率未发生明显冻结 |
