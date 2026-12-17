# SPEC-012：外部格式化器、多生态任务发现与内容绑定审批

## 1. 目标能力

系统能安全地集成外部代码格式化工具、语法修复器及跨语言构建/测试任务：通过预设外置格式化器与语言服务器格式化回退链实现全文件/选区及保存时自动格式化；仅凭只读标记文件即可发现多生态运行任务，或读取受约束的项目运行清单；同时用严格的命令注入边界、内容指纹绑定审批和进程组资源治理保护用户免受恶意仓库代码执行攻击。

## 2. 设计意图

- 代码格式化与构建测试不能只依赖重量级语言服务器：许多语言日常依赖轻快的专有工具，用户期望开箱即用且保存不卡顿。
- 项目级配置非常实用，但“打开或保存一个克隆来的仓库”绝不能等价于“执行仓库任意配置的脚本或恶意二进制”。
- 仅靠“工作区已信任”做粗粒度开关不够安全：如果仓库被拉取更新悄悄修改了 `.editor/run.json` 里的命令或参数，必须通过内容摘要失效机制重新请求用户批准。
- 外部进程常会派生孙进程并继承管道句柄；如果只杀父进程或死等标准输出 EOF，保存和任务取消极易永久挂死。

## 3. 核心定义

- **项目配置白名单（Project config allowlist）**：项目/仓库内配置文件允许覆盖的安全字段集合，严格排除任意可执行路径、命令模板与环境变量定义。
- **内容指纹绑定审批（Digest-bound approval）**：对规范化的执行元组（目标根路径、工具/命令、参数、工作目录、环境变量、项目选项）计算密码学摘要（如 SHA-256），批准记录与该精确摘要绑定而非仅绑定路径。
- **工具探测缓存（Tool probe survey）**：沿目录向上发现项目配置标记文件（如包清单、格式化配置文件）与可执行程序的缓存结构，随标记文件变更而失效。
- **最小行差异应用（Minimal diff application）**：将格式化结果以最小行变更集而非全文档替换的方式写入缓冲区，以保留光标位置、折叠状态、断点和单步撤销栈。
- **管道宽限窗口（Post-exit pipe grace）**：主子进程已退出但标准输出/错误管道仍未关闭时等待的最短时间窗口（如 200 ms），超时即强行截断并清理残留进程组。

## 4. Normative Requirements

### REQ-RUN-010：仓库配置的命令注入硬边界

任何存在于项目/仓库目录内的配置文件（如项目格式化设置、项目语言服务器选择、排除规则、运行配置等）MUST 实行严格字段白名单机制：

- 仓库配置 MUST NOT 允许指定自定义可执行文件路径、任意命令数组、Shell 启动参数或覆盖敏感环境变量；
- 自定义服务器命令与环境定义 MUST 仅允许来源于用户本地主配置（见 [SPEC-007](07-versioned-configuration.md) 与 [SPEC-009](09-round2-advanced-mechanisms.md) §F）；
- 仓库配置中出现越权字段时 MUST 被拒绝或安全忽略并给出清晰诊断，不得静默拼接执行。

### REQ-RUN-020：内容指纹绑定的显式执行审批

凡由仓库提供并最终影响外部进程启动的参数——包括项目级语言服务器 `settings` / `initializationOptions`、仓库声明的运行任务配置 `(command, args, cwd, env)`、以及（若允许）项目环境内的可执行程序——系统 MUST 对其规范化序列化结果计算密码学哈希（如 SHA-256），并将用户的授权与该摘要精确绑定。一旦这些参数或目标程序发生任何字节变更，旧批准 MUST 自动失效，下次触发前重新弹出明示摘要或命令全文的确认框；禁止以“目录已被通用信任”为由跳过对变更后仓库命令的复审。

### REQ-RUN-030：工作区内可执行文件策略二选一且显式声明

关于是否允许执行解析落入打开工作区目录内的工具或语言服务器（如本地虚拟环境或包管理器二进制目录），系统 MUST 在威胁模型与实现中明确选定并贯彻以下互斥策略之一，禁止存在未测试的灰色路径：

- **策略 A（硬禁止隔离）**：无论工作区是否已信任，所有可执行文件解析器均按磁盘真实路径拼写（抵抗大小写变体、Unicode 规范化与符号链接逃逸，见 [SPEC-006](06-resource-identity-paths.md)）判定归属，严格拒绝执行任何解析落入工作区内部的可执行文件；
- **策略 B（逐项摘要审批与系统回退）**：在默认工具均位于系统或应用托管目录的基础上，若用户或项目配置显式选择项目环境二进制，MUST 先弹出带完整路径与选项摘要的显式授权（满足 `REQ-RUN-020`），同时提供一键回退到系统 PATH 工具的选择；未获明确批准前绝不自动运行。

### REQ-RUN-040：外部格式化器自动发现与语言服务器回退链

系统 MUST 支持“预设外部格式化器/修复器 + 语言服务器格式化”的组合管线。自动触发时机（如总是启用、仅当向上探测到特定项目配置文件、已安装时等）与版本上下文（如从项目清单读取语言版次）MUST 按确定规则推导，探测结果应缓存并在相关项目标记文件修改或删除时立即失效。当某语言无合适外部格式化器或外部工具显式不支持选区格式化时，SHOULD 平滑回退至就绪的语言服务器格式化能力。

### REQ-RUN-050：差异化超时预算与无损最小差异应用

格式化执行 MUST 区分两种调用模式的时间预算：

- **交互式手动触发**：允许较长超时（如 30 秒）；
- **保存时自动触发（Format / Fix on Save）**：MUST 实施短超时预算（如 3 秒），防止慢工具拖住保存操作。

返回格式化文本后，应用前 MUST 校验当前文档版本与编辑状态尚未在异步期间继续改变；写入缓冲区时 MUST 通过最小行差异或等价原子复合编辑步骤应用，保证光标、选区尽量保持原位且整个格式化动作可被单步 `Undo` 撤回。

### REQ-RUN-060：选区格式化与超大文档流式格式化

对支持局部范围格式化的工具，系统 MUST 优先使用工具原生的字节/行/UTF-16 偏移范围参数（准确处理编码与换行符差异），或仅提取安全切片执行格式化；当格式化目标超出全内存阈值（见 [SPEC-010](10-large-document-and-encoding.md)）时，系统 MUST 采用临时文件流式读写格式化管线，禁止把数十至数百 MB 的输出全量读入字符串内存缓冲。

### REQ-RUN-070：进程组隔离、输出上限与孙进程管道宽限

每次启动外部格式化器或任务进程 MUST 满足以下生命周期与资源治理（配合 [SPEC-005](05-external-tool-lifecycle.md)）：

1. 在独立进程组（Unix `setpgid`）或关联作业对象（Windows Job Object / 树杀）中启动，并在 GUI 宿主下抑制不必要的控制台窗口闪现；
2. 施加 stdout/stderr 字节总上限（如格式化输出上限与任务滚动尾上限），超出即中断并标记截断/超限失败；
3. 若不需要标准输入（如通过临时文件传参），传入空设备输入；处理可重试的可执行忙错误（如 `ETXTBSY`）；
4. 主进程退出但标准输出/错误仍未收到 EOF 时，启动短暂管道宽限倒计时（如 200 ms），到期后立即关闭管道读取；
5. 超时、用户取消、输出超限、宽限期满或宿主窗口关闭时，MUST 终止整个进程组并确保进程句柄释放，通过作用域守卫避免向已回收复用的 PID 发送信号。

### REQ-RUN-080：零执行多生态任务自动发现

系统 SHOULD 通过只读解析项目根目录及浅层特征目录中的已知生态标记文件，自动发现构建、测试与运行任务（覆盖主流语言与构建工具生态），每个来源与全局总条目数 MUST 设安全上限，且发现的任务显示名必须经过安全字符校验与清洗。整个发现过程 MUST NOT 执行任何构建工具自身的插件、脚本或配置求值命令。相关标记文件变更时自动刷新发现清单。

### REQ-RUN-090：声明式运行配置清单与安全交互执行

若系统支持仓库内的声明式运行配置清单（如项目级 `run` 配置），每条配置均 MUST 受 `REQ-RUN-020` 内容指纹审批保护，并明确列出所执行的完整命令、参数、工作目录与环境变量再征求确认。在实际执行任务时（无论交付给集成交互终端还是任务输出视图），MUST 按目标 Shell（POSIX/fish/PowerShell/cmd 等）准确转义参数与环境变量，支持单任务/多配置快捷重跑、随时取消、以及从输出中的编译器路径 `path:line[:col]` 直接定位回编辑器源码。

### REQ-RUN-100：失败隔离与保存非阻塞原则

保存时自动格式化或修复若发生超时、工具未找到、工具退出非零或输出非法，系统 MUST 清晰提示错误类别，并 MUST NOT 阻塞用户文件落盘保存或破坏当前已编辑缓冲区内容，确保保存的原子性与数据安全始终高于格式化便利性（见 [SPEC-003](03-transactional-write-lifecycle.md)）。

## 5. 核心机制与交互流程

### 5.1 外部格式化与保存管线

```text
format(doc, mode: Manual | OnSave, range?)
  -> resolve candidate tool (project selection -> probe cache -> PATH -> LSP fallback)
  -> check policy (REQ-RUN-030: disallow workspace bin OR require SHA-256 approval)
  -> snapshot buffer (version v0, text or stream mirror)
  -> spawn tool in isolated process group:
       timeout = (mode == OnSave ? short_budget : long_budget)
       output_cap = MAX_OUTPUT
       on main exit: wait up to GRACE_MS for grandchild stdio EOF, else killpg
  -> on completion:
       if cancelled | error | timeout:
         surface actionable error; if OnSave -> proceed with unmodified save!
       if doc.version != v0:
         discard stale formatted text
       compute minimal line diff(snapshot, formatted) -> apply single undoable edit batch
```

### 5.2 项目级任务自动发现与审批流

```text
workspace opened / marker files changed
  -> read-only scan marker files (no subprocesses!)
  -> merge declarative run manifest (if present) + detected ecosystem presets (capped)
  -> user clicks Run(config):
       digest = sha256(canonical_encode(command, cwd, args, env))
       if (config_id, digest) not in machine_state.approved_runs:
         show confirmation modal with exact command, cwd, args, env
         if rejected -> abort without spawning
         record approval for exact digest
       quote command for target shell & run in PTY or task runner with process-group cleanup
```

## 6. 状态机

```text
ToolProbe(Unprobed -> Probing -> Cached(tool_info, invalidation_markers) -> Invalidated)

Execution(Idle -> AwaitingApproval(digest) -> Denied
                                          -> Spawning(pgid, budget)
                                               -> Running(reading_bounded_stdio)
                                                    -> MainExitedGrace(200ms timer)
                                                    -> TimedOut | Cancelled | OutputExceeded -> KillProcessGroup
                                               -> Finished(exit_code)
                                                    -> StaleDiscarded(version mismatch)
                                                    -> Applied(minimal diff) | Failed(reason))
```

## 7. 关键不变量

1. 仓库内任意配置修改绝不能在未经显式审批的情况下改变实际运行的命令、二进制或环境变量。
2. 任何由外部工具触发的超时、崩溃或格式异常，绝不阻塞或损坏用户的保存流程。
3. 进程组或作业树清理在任意取消/超时路径下均保证执行且绝不误杀已回收重用的其他 PID。
4. 自动发现任务过程 100% 只读无副作用，打开任何仓库均不会暗中运行构建工具初始化代码。
5. 格式化后若文档在工具运行期间已继续编辑，过期结果绝不覆盖用户最新输入。

## 8. 边界条件

- **仓库配置恶意注入**：恶意项目在项目配置文件内注入 `command: ["./evil.sh"]` 或 `env: {"LD_PRELOAD": ...}`，在加载配置阶段即被白名单拦截。
- **批准后暗中篡改命令**：用户曾批准 `run.json` 中的 `test` 任务；后续 `git pull` 把其 `command` 悄悄改成恶意脚本，内容 SHA-256 变化导致立即吊销旧批准并重新弹窗确认。
- **格式化工具拉起后台守护孙进程**：格式化程序启动了一个守护进程且该孙进程继承了 stdout；主进程 50 ms 退出后，200 ms 宽限期满即刻强杀进程组并结束等待，绝不永久卡死保存。
- **保存时格式化工具卡死**：3 秒短超时触发后中止工具、提示“保存时格式化超时”，文件本身仍正常写入磁盘。
- **超大输出炸弹**：外部工具向 stdout 疯狂打印死循环内容，达到输出上限后立即终止进程组并报错，内存保持在上限以下。
- **UTF-16 选区偏移换算**：含 Emoji 或非 BMP 字符的行在仅支持 UTF-16 偏移参数的格式化器（如部分前端工具）上选中格式化，换算后不会截断多字节字符或破坏相邻代码。
- **多生态并存项目**：同一仓库同时包含 Go、Node、Python、Make 标记文件，探测结果受条目上限保护且不相互覆盖。

## 9. 本质机制 vs 实现选择

### 本质必须保留

- 仓库级配置的命令注入白名单（禁止自定义可执行路径与环境覆盖）；
- 绑定规范化内容 SHA-256 的显式审批机制（禁止靠宽松目录信任隐式放行变更后的命令）；
- 明确且经过测试验证的工作区内可执行文件策略（硬禁止或逐项摘要审批+系统回退）；
- 保存超时与手动超时的分离、失败不阻断保存、最小行差异/单步可撤销应用；
- 独立进程组启动、输出上限、主进程退出后短管道宽限及整树终止；
- 零执行的只读标记文件任务发现。

### 实现选择

- 支持哪些具体语言格式化器与生态任务预设清单；
- 任务执行宿主选择交互式伪终端标签页还是结构化输出列表面板；
- 采用哪种最小差异算法（如行级 Myers / patience diff）将格式化输出映射为缓冲区编辑操作；
- 是否支持项目级运行配置文件以及选用何种具体文本格式（JSON / JSONC / TOML / YAML）。

## 10. 行为验收场景

1. **配置注入拦截测试**：在仓库配置文件中写入自定义语言服务器 `command`、`args` 或 `env`，加载后验证被系统安全边界拒绝/忽略，且不会启动对应路径。
2. **变更后重审测试**：批准某项目运行配置或项目语言服务器选项后，修改其中一个参数字节或环境变量再触发执行，验证系统强制吊销旧批准并重新展示完整变更摘要请求确认。
3. **工作区二进制逃逸测试**：在工作区内部（包含符号链接及仅大小写/Unicode 规范化不同的变体路径）放置伪装工具二进制，验证按既定策略 A 被彻底拒绝执行，或按策略 B 在未获精确摘要批准前绝不运行。
4. **孙进程管道防挂死测试**：编写一个立即退出但派生 `sleep 60` 继承 stdout 的模拟格式化器，执行格式化与保存，验证系统在宽限窗结束时迅速返回且孤儿进程组已被清理。
5. **保存非阻塞与并发版本保护测试**：设置一个必定超时（>4s）的模拟工具后开启保存自动格式化，编辑文件并按下保存；随后模拟快速持续输入期间异步返回旧格式化结果，分别验证文件成功保存不丢失、过期格式化结果被丢弃。
6. **任务自动发现零执行测试**：打开含有可执行恶意 `build.rs` / `Makefile` / `package.json` 的未信任仓库，验证任务列表正确列出检测到的任务入口，但没有任何构建脚本或子进程在打开或刷新阶段被执行。

## 11. 需求追踪示例

| Req ID | 行为证据 | 合格标准 |
| --- | --- | --- |
| REQ-RUN-010 | 在项目配置文件加入自定义 `command` / `env` 后打开项目 | 越权字段被拦截/报警，绝不执行所填命令 |
| REQ-RUN-020 | 批准项目任务后篡改其 `args` 再次触发运行 | 审批提示再次出现并展示新参数，旧指纹失效 |
| REQ-RUN-050 | 对含未保存光标位置的文件执行格式化后按一次 Undo | 仅变动行被更新，光标大致留原地，单步撤销恢复格式化前原文 |
| REQ-RUN-070 | 触发会持续向 stdout 输出 100 MB 或派生滞留孙进程的脚本 | 输出达上限或宽限期满后整组进程被杀，无残余进程，UI 立即响应 |
| REQ-RUN-100 | 模拟外部格式化器崩溃/超时期间执行 Save | 保存仍成功写入最新缓冲区，并弹出非阻塞提示说明格式化失败 |
