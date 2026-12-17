# SPEC-013：工作区搜索、自适应正则引擎与安全替换

## 1. 目标能力

系统能跨工作区与单文件内部进行高响应、低内存的文本与正则表达式搜索和替换：共享统一的忽略与排除规则；按查询复杂度在 SIMD 字面量、线性正则、松弛化预过滤和有界高级正则间自动调度；实时反映未保存的编辑态；通过时间片和窗口上限防止大文件匹配卡顿；并以路径约束与并发指纹校验保障批量替换写盘安全。

## 2. 设计意图

- 用户不应因为工具在文件树、快速打开和全局搜索里套用三套不同的过滤规则，而困惑“为什么树里看不见却能搜到”或相反。
- 正则查找在包含环视（lookaround）和反向引用时不能为了性能而直接拒绝，但也不能因为回溯引擎慢而让整个数万文件的全仓搜索掉速——必须先做无回溯的语法树松弛预过滤。
- 大文件中的几百万个匹配项不能一次性塞进内存或一口气跑完：搜索必须时间片分片、匹配列表必须有界窗口重填。
- 工作区批量替换直接修改磁盘文件，绝不能发生路径逃逸，也不能覆盖搜索之后被外部或未保存缓冲区修改过的内容。

## 3. 核心定义

- **统一排除规则（Unified exclusion rule）**：合并版本控制忽略（`.gitignore`）、用户全局排除模式与工作区局部排除配置，在遍历、搜索、快速打开、监听与静态导航间保持语义一致的过滤集合。
- **语法树松弛预过滤（AST-relaxed prefilter）**：把含环视、反向引用等高级语法的正则表达式通过抽象语法树改写（剥离断言、将反向引用替换为同类行内通配），生成等价超集线性正则用于块级快速初筛，仅对初筛命中的块调用回溯引擎。
- **时间片与重填检查点（Time-sliced search & refill checkpoint）**：单文件查找按时间片推进（首片极短以保交互流畅，后续按帧预算续跑），并仅将有限窗口内的匹配项保留在内存，通过稀疏检查点按需重填远端匹配。
- **脏缓冲叠加（Dirty buffer overlay）**：全局搜索扫描到某个已在编辑器打开且未保存的文档时，跳过过时磁盘副本，直接搜索其当前内存编辑态。
- **替换前置指纹校验（Preimage-guarded replacement）**：工作区写盘替换前验证目标文件边界与待改行内容指纹，确保只修改与预览完全一致的原始行。

## 4. Normative Requirements

### REQ-SRCH-010：全工作区统一忽略与排除语义

文件浏览树、快速文件打开、全局文本搜索、文件变更监听与静态代码导航 MUST 共享统一的目录遍历和排除契约：

- 支持 `.gitignore`、局部忽略规则以及用户与项目级 `files.exclude` / `search.exclude`（含按兄弟文件存在与否条件排除的模式，如“仅当同目录存在对应源码时隐藏编译产物”）；
- 正确识别嵌套子版本库内部的独立忽略规则，并明确文档化隐藏文件/配置目录（如 `.github`、`.editorconfig`）的默认可见/可搜策略；
- 不得出现在一处视图生效而在另一处视图意外漏筛或误杀的规则分叉。

### REQ-SRCH-020：自适应分层匹配与线性时间块级预过滤

搜索匹配引擎 MUST 根据查询特征自动选择最低成本且精确的执行路径：

1. 大小写敏感（及可行的大小写折叠）纯字面量查询：使用 SIMD 加速子串搜索；
2. 标准正则查询：使用保证线性时间复杂度的自动机引擎；
3. 含环视、原子组或反向引用的高级正则查询：自动切换至受步数/回溯上限保护的高级引擎，并在进入该引擎前先对整个输入块运行**语法树松弛化线性预过滤**与必需字面量初筛，只有包含潜在匹配的行/块才送入回溯验证；
4. 若某文件或行触发回溯步数/深度上限，引擎 MUST 记录并向用户显式提示匹配受限（部分放弃），禁止静默漏报后假装完整完成。

### REQ-SRCH-030：有界块流式扫描与诚实失败传播

全局工作区搜索 MUST 以有界分块流式扫描文件（并在批处理完成后收缩超出复用上限的线程缓冲区），复用文档层的二进制嗅探、编码识别与大文件限制契约（见 [SPEC-010](10-large-document-and-encoding.md)）。当外部搜索进程或目录遍历遇到权限、I/O 或协议错误时，结果流 MUST 显式报告或终止失败，禁止吞掉错误后将截断结果当成“完整搜索结果”或“无匹配”（配合 [SPEC-009](09-round2-advanced-mechanisms.md) §G）。

### REQ-SRCH-040：未保存缓冲区实时叠加

在执行全局文本搜索时，对于当前工作区窗口内已打开且处于未保存脏状态的文档，搜索引擎 MUST 使用其当前内存缓冲区快照替代磁盘文件参与匹配（并标注来自未保存态或与编辑器同步跳转），避免用户刚修改的代码在全局搜索结果中“找不到”或定位到错位行号。

### REQ-SRCH-050：时间片文件内查找与有界匹配窗口

单文件内查找（尤其是应对数十 MB 至数 GB 文件）MUST 采用时间片增量驱动：首个时间片极短（如数毫秒内）以便在用户连续键入查询字符时保持输入无卡顿，后续时间片在后台或空闲期继续推进（按行数或字节间隔检查时钟，避免高频系统调用开销）。同时驻留内存的匹配条目数 MUST 设上限，并按固定步长记录稀疏重填检查点；当用户滚动或跳转到窗口外匹配时仅围绕目标检查点重扫局部区间。

### REQ-SRCH-060：正则捕获组替换与清晰转义契约

替换引擎 MUST 明确区分纯字面量替换与正则表达式替换模式：

- 正则模式下 MUST 支持常见捕获组（如 `$1`、`\1`、`$0`/`$&`）与转义控制字符（`\n`、`\t`、`\\`），并提供逐行替换前后的预览对照；
- 字面量模式下所有输入字符按字面解释，不意外触发组替换；
- 系统 MUST NOT 在正则查找模式激活时悄悄回退成忽略捕获组的字面量替换。

### REQ-SRCH-070：工作区写盘替换的 TOCTOU 并发冲突保护

跨文件批量写盘替换（Replace All）MUST 满足严格的防竞态与路径安全契约：

- 所有目标路径 MUST 经过根目录约束解析与非符号链接逃逸校验（见 [SPEC-006](06-resource-identity-paths.md)）；
- 默认跳过存在未保存编辑冲突的文件或要求明确的保存前置约定；
- 写入前 MUST 在根目录安全句柄下校验待替换行内容与搜索快照摘要（或整文件版本指纹）仍然匹配，过期文件一律标记冲突跳过并在完成报告中单独列出，通过同目录临时文件原子提交写回（见 [SPEC-003](03-transactional-write-lifecycle.md)）。

### REQ-SRCH-080：多形态结果呈现与用户折叠态保持

工作区搜索结果界面 SHOULD 支持平铺“文件 → 匹配行”列表与“压缩目录树 → 文件 → 匹配行”视图的一键切换（支持单子目录链压缩合并与每目录聚合命中计数）。当后台搜索结果流式到达、列表持续增量刷新时，界面 MUST 保持用户手动操作过的目录/文件折叠状态与当前滚动锚点位置稳定不跳动。

### REQ-SRCH-090：多行查询与可复用保存查询

系统 SHOULD 支持跨行正则/字面量搜索并在行结果行高受控的前提下展示首行定位与跨行标记。工作区允许保存常用搜索查询时，MUST 完整保存查询串、替换串、大小写/全词/正则模式开关与包含/排除路径过滤条件。

### REQ-SRCH-100：外部搜索加速工具缺失时的进程内降级

若系统主路径依赖外部高性能 CLI 搜索工具加速，当该工具未安装、不可执行或路径政策拒绝启动时，系统 SHOULD 自动降级至进程内受并发限流约束的遍历搜索引擎，或提供显式的降级状态与安装引导，不得在桌面核心路径上直接令搜索功能完全不可用。

## 5. 核心机制与交互流程

### 5.1 自适应匹配与松弛预过滤

```text
compile_query(pattern, regex_mode, case_sensitive)
  -> if !regex_mode && case_sensitive:
       Engine::SimdLiteral
  -> else if standard_linear_regex.parse(pattern) succeeds:
       Engine::LinearDfa (with optional required_literal prefilter)
  -> else (lookaround / backreference / atomic group detected):
       relaxed_pat = ast_relax(pattern)  // drop lookarounds, replace \1 with [^\n]*
       Engine::BacktrackingWithPrefilter {
         block_prefilter: LinearDfa(relaxed_pat),
         verifier: CappedBacktrackingRegex(pattern, backtrack_budget)
       }
```

### 5.2 工作区搜索与替换交互序列

```text
Search(query, filters)
  -> build unified matcher & exclude rules
  -> overlay dirty open documents in memory; stream clean disk files via bounded workers
  -> emit incremental batches -> UI merges into FlatList or CompactDirTree (preserving fold state)
ReplacePreview(replacement)
  -> per-match render original vs expanded replacement ($1, \n, ...)
ReplaceAllConfirmed
  -> skip open dirty files (or route via open buffer edits when selected)
  -> per clean file under root-confined handle:
       re-read & verify line/file digest matches searched snapshot
       if mismatch -> mark StaleSkipped (never silently overwrite!)
       else -> atomic stage + publish new bytes
```

## 6. 状态机

```text
Idle
  -> Searching(query_id, filters, streaming_results, gave_up_flag)
       -> Completed(total_matches, truncated?, backtracking_capped_files?)
       -> Failed(io_or_tool_error)
       -> Cancelled(stop workers, free oversized thread buffers)

InFileFind(Idle -> TimeSlicedScanning(next_line, slice_deadline, matches_window, refill_marks)
             -> WindowFull(keep sparse checkpoints for lazy scroll refill)
             -> Complete)

Replace(Previewing -> ValidatingTargets -> ApplyingConfinedAtomicWrites -> Summary(replaced, skipped_dirty, skipped_stale, errors))
```

## 7. 关键不变量

1. 文件树隐藏的规则（如配置排除规则）在全局搜索与静态导航中同样被排除，除非用户显式开关例外选项。
2. 全局搜索结果中不会漏掉用户当前在编辑器中已经改写但尚未点击保存的新代码。
3. 任何外部或遍历错误绝不以“0 个结果”的面貌伪装成功返回。
4. 哪怕面对千万行文本中的百万次匹配，单文件查找的常驻匹配列表内存始终受限于窗口上限，输入首帧响应不受长尾扫描阻塞。
5. 批量替换绝不会通过符号链接写出工作区根目录，也绝不会静默覆盖搜索后被其他进程改写过的文件。

## 8. 边界条件

- **超复杂环视或反向引用正则**：如 `(?<=foo)\s+(\w+)\s+\1`，在十万个文件中执行搜索不卡死；遇到极端病态输入触发回溯上限时明确标记提示。
- **脏缓冲与磁盘不一致**：用户在内存中删改了一行，立即跨全仓搜旧字面量不再命中该行，搜新字面量能精准定位到内存行号。
- **替身换行与捕获组**：正则查找 `(\w+): (\d+)` 并替换为 `$2=$1\n`，预览精确展开且字面量模式下不误解析 `$2`。
- **替换期间文件外部被改写或变为符号链接逃逸**：立刻被校验拦截跳过并提示过期/越界，其余未冲突文件独立报告成功计数。
- **流式搜索结果到达时正在收拢目录节点**：用户手动收起某个噪点目录后，后续匹配继续到达同一目录时仍保持收起状态不弹开。
- **外部搜索程序缺失或被策略拦截**：缺失外部 CLI 时不报白屏死错，平滑退回进程内并行扫描或清晰引导。

## 9. 本质机制 vs 实现选择

### 本质必须保留

- 文件树、快速打开、搜索、监听、静态导航共享同一忽略/排除语义；
- 四级自适应匹配与基于 AST 松弛化的线性预过滤，加上可观测的回溯上限报告；
- 有界块流式扫描、未保存缓冲区叠加与诚实的扫描错误传播；
- 时间片单文件查找 + 有界匹配窗口 + 稀疏重填检查点；
- 区分字面量与捕获组的替换契约，配合根目录约束与内容摘要防 TOCTOU 写盘；
- 列表/紧凑目录树视图切换与折叠态维持。

### 实现选择

- 全局搜索采用自研纯进程内多线程遍历还是调用外部高速搜索程序 + 进程内降级；
- SIMD 子串匹配、线性 DFA 与回溯引擎所选用的具体正则库；
- 时间片参数（如首片 3 ms / 续片 8 ms）和单文件内存窗口上限（如 10,000 条）的具体取值；
- 结果界面的渲染宿主（左侧边栏、底部复用面板还是带代码预览的独立弹窗）。

## 10. 行为验收场景

1. **规则一致性测试**：在用户/项目 `files.exclude` 中配置排除模式（如 `**/*.gen.go` 与兄弟文件条件排除），验证文件树、快速打开和全局搜索均准确跳过该匹配集。
2. **高级正则性能与上限报告**：在万级文件仓库中搜索带后行断言与反向引用的正则，验证线性预过滤过滤掉绝大多数无关文件；构造超复杂输入触发回溯上限时界面清晰给出受限提醒。
3. **未保存缓冲区叠加与替换保护**：修改文件 A 但不保存，验证全局搜索命中文件 A 的未保存行；同时模拟在执行批量 Replace Preview 后由外部修改文件 B 某行，点击 Replace All 后验证文件 A 被保护跳过、文件 B 因指纹失配被安全跳过并准确报告，其余无冲突文件原子写盘成功。
4. **正则替换展开与预览**：在正则模式下输入捕获组替换串 `$1` 并验证预览逐行正确展示，切回纯字面量模式输入 `$1` 验证原样写回字符串 `"$1"`。
5. **百万匹配单文件时间片查找**：在包含 200 万次高频词的 150 MB 文本中连续输入关键字，验证输入框零卡顿，内存匹配数组不超过窗口上限，且能顺畅跳转到后半段匹配。
6. **树形搜索结果折叠稳定性**：切换到目录树视图并折叠某活跃目录，在后台结果仍持续涌入期间该目录保持折叠不自动展开，仅累加其命中计数。

## 11. 需求追踪示例

| Req ID | 行为证据 | 合格标准 |
| --- | --- | --- |
| REQ-SRCH-010 | 配置项目级 `files.exclude` 与嵌套 `.gitignore` 后检查树、Quick Open 与全局搜索 | 三处视图包含与排除的文件集合完全一致 |
| REQ-SRCH-020 | 在包含数百个文件仓库执行带反向引用的正则搜索并注入病态回溯文件 | 正常文件迅速完成；触达回溯上限的文件明确告警而非静默漏匹配 |
| REQ-SRCH-040 | 修改未保存文件后立即全局搜索新写入文本 | 结果实时列出内存修改行并可跳转至正确行列 |
| REQ-SRCH-050 | 在含百万级匹配的 100 MB 文件中输入单字符搜索 | 键入即刻响应，常驻结果切片内存受窗口硬上限限制 |
| REQ-SRCH-070 | Replace Preview 后用外部脚本改写目标文件并执行 Replace All | 目标文件被指纹校验拒绝覆盖并报告冲突跳过 |
