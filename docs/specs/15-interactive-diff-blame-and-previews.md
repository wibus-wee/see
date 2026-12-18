# SPEC-015：交互式 Diff、无闪烁 Blame 与原生富文档预览

## 1. 目标能力

系统提供超越静态文本展示的交互式审查与预览体验：包括退化保护的精确差异对比、带滚动锚点对齐与原地可编辑能力的分栏及合并未提交改动 Diff、索引原像防竞态的细粒度暂存、编辑不闪烁的双形态 Blame、统一锚点缩放与视口按需光栅化的多格式视觉预览（位图/矢量图/PDF/表格/实时分屏与可编辑富文档）、严格解析 DoS 预算，以及单撤销组实时回写的视口级交互拾色器。

## 2. 设计意图

- 代码对比不是死快照：用户在审查工作区改动时经常需要顺手改两行错别字，若 Diff 界面不可编辑或每次编辑都重新全量重建并丢掉滚动位置，审查流就会被打断。
- 传统在编辑时立即清空整文件 Blame 注释会导致界面明显闪烁；结合本地行偏移平移与防抖异步重算，可以兼顾即时反馈与绝对准确性。
- 多种视觉预览（图片、SVG、PDF、图表）若各自实现一套缩放/拖拽手感会让体验割裂；统一的“以指针为中心锚点缩放 + 高倍按视口区域光栅化 + 错误宽容实时分屏”既是交互一致性的保证，也是控制内存峰值的关键。
- 任何内置富文档解析器（SVG/PDF/表格/Markdown）面对畸形或恶意文件时必须具备硬上限，否则预览窗口会成为崩溃或 OOM 入口。

## 3. 核心定义

- **锚点对齐与连接带（Scroll knots & ribbon alignment）**：分栏 Diff 不通过在较少一侧插入虚构空白行来撑齐行号，而是记录左右两侧块的对齐坐标锚点，随滚动平滑插值并绘制连接带。
- **合并未提交改动标签页（Combined uncommitted diff tab）**：将工作区全部未提交改动文件（或单次提交中的全部文件）以可折叠分段连续排列在单个可滚动标签页内的聚合视图。
- **原像摘要防竞态暂存（Preimage-verified partial staging）**：在执行部分 Hunk/行暂存或勾选提交写入索引前，校验索引中目标对象的原像摘要/版本仍与读取一致，防止并发 Git 操作被静默覆盖。
- **本地平移无闪烁 Blame（Zero-flicker line-shifted blame）**：编辑缓冲区时立即在内存对已缓存的每行 Blame 归属按编辑行偏移平移，同时异步防抖重新查询包含未保存内容的精确 Blame。
- **视口锚点缩放与分域光栅化（Anchor-preserving zoom & viewport rasterization）**：缩放操作保持鼠标指针下内容点不动；在高缩放倍率下，仅渲染/光栅化当前可见视口裁切区域以控制位图内存。
- **错误宽容实时分屏（Error-tolerant split preview）**：文本编辑导致中间态语法短暂不合法（如未闭合 SVG 标签）时，预览侧保留上一帧有效渲染结果并叠加非阻塞提示，待语法恢复闭合后再更新。
- **单撤销组拾色回写（Single-undo-group color writeback）**：交互式拖动色板实时修改源码颜色字面量时，将整次调色会话归并为一个原子撤销单元，按 `Esc` 或一次 `Undo` 即可整步还原。

## 4. Normative Requirements

### REQ-VIEW-010：差异算法退化保护、精细高亮与空白模式

差异计算引擎 MUST 在标准最短编辑脚本算法（如 Myers）触及步数或最大编辑操作预算时自动退化为基于唯一行锚点的分段对比，确保超大变更不会阻塞计算。引擎 SHOULD 支持可选缩进启发式与“忽略空白变更”模式切换，并在对单个变动块执行词级行内高亮时施加行数与字节预算（超预算时优雅降级为整行块级高亮）。

### REQ-VIEW-020：非填充对称齐、可编辑 Diff 与异步版本隔离

分栏 Diff 视图 SHOULD 支持通过滚动对齐锚点而非插入空白行来对齐两侧视图（并支持内联/分栏及折叠未变更上下文切换），允许在工作区右侧（及双文件对比两侧）直接绑定真实文档缓冲执行多光标、撤销、格式化、代码诊断与保存。小文件改动 MAY 同步重算 Diff；超出阈值（如数千行）时 MUST 转入后台异步重算，并凭版本号/请求序号保序丢弃过期结果。

### REQ-VIEW-030：合并未提交改动视图与按需优先调度

系统 SHOULD 提供“单标签页合并展示全部未提交改动（或单次提交全部文件）”视图，将每个文件组织为可折叠分段。后台计算各分段 Diff 时 MUST 维护容量受限的工作队列并优先调度当前可见视口附近的展开分段，在任何分段展开、折叠或重新计算时保持当前阅读滚动锚点不跳变。

### REQ-VIEW-040：细粒度部分暂存与原像并发防竞态

无论系统采用“暂存区工作流”还是“行内 Hunk/行勾选工作流”，在提交前修改、Hunk 级或行级部分暂存/还原操作中，MUST 对目标 Git 索引条目的原像计算摘要校验（或等价原子 CAS 约束），若在展示与执行之间外部更改了索引或工作区，MUST 拒绝盲目覆盖并明确告警。撤销最近提交等重写引用操作 MUST 使用目标期望旧引用的原子 compare-and-swap 更新。

### REQ-VIEW-050：无闪烁双形态 Blame 与历史变更悬浮

版本追溯（Blame）SHOULD 同时支持整列式 Blame Gutter（含时间热力色条与年龄标注）和当前行尾 Inline Blame 两种展现形式，并可延伸至对比视图两侧。当用户编辑文件导致行增删时，UI MUST 立即按局部行增量平移缓存中的 Blame 行映射而非清空整列造成视觉闪烁，随后异步防抖发起含未保存缓冲内容的精确重算并在版本号一致时替换缓存。悬浮详情卡片 SHOULD 支持按需拉取完整提交说明与有界行数的历史差异预览。

### REQ-VIEW-060：多格式视觉预览的统一锚点缩放与视口光栅化

所有视觉与图形预览（位图、矢量图形、PDF 页面、流程图/图表全屏视图）MUST 遵守一致的缩放平移交互契约：支持快捷键、Ctrl/Cmd+滚轮与触控板捏合手势，所有缩放步骤 MUST 围绕指针所在像素或页面相对坐标锚点保持画面不动（双击或归零键自适应适配窗口）。面对高缩放倍率矢量或大图，引擎 MUST 仅针对当前可见视口窗口执行局部裁切光栅化或重采样，避免分配整张数十倍放大的巨型位图。

### REQ-VIEW-070：文本驱动视图的实时分屏与错误宽容降级

对源码文本驱动的预览（如 Markdown、矢量图 XML、分隔符表格 CSV/TSV），系统 SHOULD 提供实时分屏编辑预览，编辑后在后台异步重解析并刷新预览。当编辑过程产生不完整或语法非法文本（如标签未闭合）时，预览侧 MUST 保持最后一次有效渲染结果并展示温和非阻塞警告条，禁止在每次按键中间态清空成空白或报错页闪烁。

### REQ-VIEW-080：多页与结构化文档的优先级调度与深色适配

多页文档（如 PDF）预览 MUST 维护“当前可见页优先于周边缩略图”的异步渲染队列，持久化每份文件的最后阅读页码与滚动位置。当应用处于深色主题且为浅底文档开启深色适配时，SHOULD 采用保留原始色相的亮度映射（如 HSL 亮度重映射至当前编辑主题前景/背景区间），避免简单 RGB 反相破坏彩色插图和图表语义。结构化表格视图（CSV/TSV/电子表格）MUST 采用紧凑扁平内存存储，支持排序、列筛选、单元格范围选取与只读行列上限保护。

### REQ-VIEW-090：原生内置解析器的严格 DoS 预算

所有在进程内执行的原生文档与富媒体解析器（包括 Markdown、数学公式、内置图表渲染、矢量图形、电子表格、富文档压缩包容器等）MUST 对关键消耗维度施加硬上限：最大形状/节点数、最大嵌套深度、单页最大像素面积、最大解压后总文本字节数与最大行列维度。恶意或损坏的输入文件触达上限时 MUST 安全中止解析并返回有界错误/提示，绝不触发 panic、堆栈溢出或无界内存分配（配合 [SPEC-009](09-round2-advanced-mechanisms.md) §E/§F）。

### REQ-VIEW-100：可编辑富文档源码映射与帧预算退化

若系统提供所见即所得/实时可编辑富文本预览，MUST 建立精确的块级与叶子级源码字节偏移映射和增量偏移漂移表；常规按键重排受极短同步帧预算（如数毫秒）约束，超出预算则平滑退化为局部块更新或后台异步重排，并保持结构化表格编辑、复选框交互与代码围栏执行等能力对底层真实源码缓冲的精确写回。

### REQ-VIEW-110：视口词法感知颜色扫描与单步可撤销拾色器

行内颜色色块预览的扫描范围 MUST 限定在当前可见视口及邻近缓冲屏内，并结合词法 token 种类过滤（仅允许常规代码值、字符串或数字 token 内的颜色字面量，排除注释与标识符拼接误报），不得每次微编辑扫描并复制整份大文件文本。点击色块弹出的交互拾色器 SHOULD 同时支持二维色相-明度/透明度调节、多背景对比条、格式循环切换（HEX / RGB / HSL，并兼容现代空间分隔与角度语法），以及将单次打开-拖动调色过程归并为同一撤销组，关闭前按取消或随后按一次撤销即可完全还原原字面量。

## 5. 核心机制与交互流程

### 5.1 锚点缩放与无空行 Diff 滚动对齐

```text
Zoom(target_scale, pointer_screen_pos):
  -> content_anchor = (scroll_offset + pointer_screen_pos - viewport_origin) / current_scale
  -> current_scale = clamp(target_scale, MIN_ZOOM, MAX_ZOOM)
  -> new_scroll_offset = content_anchor * current_scale - (pointer_screen_pos - viewport_origin)
  -> if high_zoom_vector_or_image:
       rasterize ONLY clipped region intersecting viewport (plus small margin)

SideBySideDiffSync(scroll_y_left):
  -> lookup monotonic scroll_knots [(left_y, right_y)...] derived from diff hunks
  -> piecewise linear interpolate right_y so matching context top/bottom align smoothly
  -> render curved connecting ribbons across center gutter without inserting fake blank lines
```

### 5.2 无闪烁 Blame 与原像校验流程

```text
BufferEdited(range_lines, delta_lines):
  -> immediately shift cached Blame lines >= range_lines.end by delta_lines (zero flicker!)
  -> mark edited lines as provisionally modified & schedule debounced background blame (--contents -)
  -> on blame result (seq, buffer_version):
       if buffer_version == current_version: atomically swap exact blame table

PartialStageOrCheckboxCommit(hunk_selection):
  -> compute current Git index blob/tree preimage digest
  -> build synthetic patched blob or full-context patch
  -> atomically verify preimage matches index & apply / update index; reject on concurrent change
```

## 6. 状态机

```text
DiffSession:
  Loading -> Aligned(knots, inline_highlights_budgeted)
    -> EditingRightSide(sync_or_async_rediff, version) -> Aligned
    -> StagingOrReverting(preimage_check -> Committed | ConcurrentConflict)

PreviewSession:
  Unloaded -> Parsing(budgeted) -> Ready(page_queue, viewport_cache)
                                -> LiveEditStale(last_valid_frame + nonblocking_error_banner)
                                -> BudgetExceeded(safe_fallback_or_error)

ColorPicker:
  Closed -> Open(original_span, format, undo_group_closed: true)
              -> LiveDragging(first_change starts single undo group -> writeback)
              -> Committed(end_undo_group) | Cancelled(revert via single undo)
```

## 7. 关键不变量

1. Diff 算法在任意大规模修改下都有可预期的最坏时间上界（退化锚点分块 + 词级对比块预算）。
2. 编辑工作区右侧或触发局部暂存时，绝不会在并发外部 Git 操作发生后悄然覆盖他人刚写入索引的新版本。
3. 任意视觉或文本预览在高频编辑错误中间态或高倍缩放操作下不发生白屏闪烁或内存暴涨。
4. 任意恶意构造的多层嵌套/超大解压比文档文件均被解析器上限拦截，绝不崩溃或耗尽内存。
5. 编辑带 Blame 的源码时，已有未改区域的 Blame 归属不闪烁消失且始终与对应真实源码行保持同步。
6. 交互拾色器拖动 100 次颜色滑块后，撤销栈中仅产生 1 条合并的撤销记录。

## 8. 边界条件

- **数万行文件同时全量重排版**：Myers 超出编辑阈值，优雅退化至唯一锚点对齐且禁用词级行内差分高亮，画面依然顺滑滚动。
- **在 Diff 查看时外部终端执行了 `git add` / `git reset`**：本地 Hunk 暂存触发原像摘要失配立即拦截并提示状态已过期刷新。
- **含上百个未提交文件的仓库打开合并视图**：优先计算视口内可见的 2–3 个文件分段，其余分段随滚动懒加载，展开折叠保持原位滚动锚点。
- **32 倍放大预览大尺寸 SVG 或高像素位图**：仅光栅化视口裁切范围像素，内存与普通 100% 查看几乎持平。
- **实时编辑 SVG 时删掉闭合 `</svg>`**：预览画面继续保留上一帧完整图形并在角落/顶部温和提示 XML 错误，补回标签后立即无缝更新。
- **压缩包类文档（如办公/电子书格式）包含炸弹条目**：解压单文件字节超限即拒收中断。
- **色相滑块跨越多种 CSS 颜色格式**：在 `rgb(255 0 0 / 50%)`、`#ff000080` 与 `hsl(120deg 80% 50%)` 间实时往返转换并维持撤销历史干净。

## 9. 本质机制 vs 实现选择

### 本质必须保留

- 带步数上限退化保护的 Diff 计算与词级高亮预算；
- 滚动锚点对齐、原地可编辑 Diff 右侧及单标签页合并未提交改动按需调度；
- 索引原像摘要验证防并发竞态的部分暂存与 CAS 引用撤销；
- 本地即时行偏移平移 + 防抖未保存重算的无闪烁 Blame；
- 统一以指针锚点缩放与仅视口裁切光栅化，以及错误宽容实时分屏；
- 所有内置原生文档解析器的硬 DoS 预算、非反色色相保留深色重着、视口感知词法过滤颜色识别与单撤销组拾色回写。

### 实现选择

- Diff 界面选用曲线连接带不插空行还是对齐空行填充；
- 底层提交暂存使用完整上下文补丁 `git apply --cached` 还是合成对象写索引；
- 富预览覆盖哪些具体格式子集（如是否内置 PDF/LaTeX/Word/电子表格，或复用系统原生 PDF 引擎）；
- 交互式颜色面板采用 HSVA 方形平面还是 HSL/OKLCH 滑块控件。

## 10. 行为验收场景

1. **可编辑 Diff 与原像防竞态**：打开已修改文件的分栏 Diff，直接在右侧输入修复代码并保存，随后在外部终端改写并暂存该文件的另一版本后再点击界面中的 Hunk 暂存，验证编辑保存正常而过期的 Hunk 暂存被安全拒绝并提示刷新。
2. **合并未提交改动与滚动稳定性**：制造 30 个有未提交修改的文件并打开合并改动标签页，快速滚动到中间并折叠上方分段，验证视图保持在当前阅读位置不跳回顶部且仅优先渲染可见分段。
3. **无闪烁 Blame**：打开一个启用 Blame 的源文件，在中间连续回车插入 5 行并删除 2 行，观察下方未改动行的 Blame 信息保持稳定跟随下移/上移，停止输入防抖期后精确更新并支持悬浮查看历史补丁片段。
4. **SVG/图片高倍锚点缩放与错态容忍**：打开复杂矢量图分屏，以 16x 放大并拖动鼠标，随后故意破坏左侧源码的一处标签闭合再修复，验证缩放围绕指针中心稳定、内存无尖峰且错误中间态预览画面不闪白。
5. **解析器 DoS 鲁棒性**：向内置 Markdown/SVG/表格解析器输入深度嵌套（如千层列表/标签）及超大型矩阵文件，验证安全触发预算限制并报错，无任何崩溃或 UI 冻屏。
6. **单步撤销拾色**：在带语法注释的代码中触发视口颜色扫描（验证注释中十六进制串不产生多余误识别色块，若在可编辑代码区点击色块拖动滑块调色并切换格式），按 `Esc` 或单次 `Undo` 验证恢复到调色前完全一致的原始文本。

## 11. 需求追踪示例

| Req ID | 行为证据 | 合格标准 |
| --- | --- | --- |
| REQ-VIEW-010 | 对比两个 2 万行全量乱序大文件 | 自动退化锚点对比并关闭词级差分，计算在有限毫秒内结束不卡死 |
| REQ-VIEW-040 | 打开旧 Diff 后外部修改索引并触发 Hunk 暂存 | 原像摘要校验失败拒绝写入，外部索引版本完好保留 |
| REQ-VIEW-050 | 在已渲染 Blame 的文件第 10 行插入空行并继续输入 | 第 11 行及之后 Blame 标签即刻同步下移无闪烁消失，随后异步校正 |
| REQ-VIEW-060 | 将一张高清图片放大至 1600% 并在角落指针处滚轮缩放 | 指针下图像特征位置稳定不动，内存增量有界 |
| REQ-VIEW-070 | 实时分屏编辑矢量图时写出未闭合 `<path` 标签 | 预览窗口维持上一次有效图案并显示温和错误提示条 |
| REQ-VIEW-110 | 连续拖动拾色器 5 秒改动源码并按下 `Esc` / 单次 Undo | 编辑器内所有拖动中间态被归并，一步完整撤回原文本 |
