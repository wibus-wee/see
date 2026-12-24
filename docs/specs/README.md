# Implementation-Agnostic Specifications 索引

## 规格列表

### 一、验证框架与基础机制（SPEC-000 ~ SPEC-009）

| 编号 | 规格 | 独立复现的能力 |
| --- | --- | --- |
| SPEC-000 | [需求 conformance 与行为等价验证框架](00-verification-framework.md) | 用需求覆盖率和真实行为证明实现正确，而不是用类型检查或单元测试冒充完成 |
| SPEC-001 | [能力协商与功能降级](01-capability-negotiation.md) | 显式表达能力、按功能门控、能力缺失时安全降级 |
| SPEC-002 | [不可变组合与操作策略管线](02-composable-operation-policies.md) | 在不改业务适配器的情况下组合超时、日志、限流、重试、故障注入等策略 |
| SPEC-003 | [事务式写入生命周期](03-transactional-write-lifecycle.md) | 写入、提交、中止、崩溃恢复和并发冲突的可观察语义 |
| SPEC-004 | [结构化错误、重试与取消语义](04-structured-error-retry.md) | 区分失败类别、可重试性、取消和永久失败，并携带安全上下文 |
| SPEC-005 | [外部工具与服务生命周期](05-external-tool-lifecycle.md) | 外部进程/服务的发现、启动、版本同步、崩溃恢复、关闭和资源治理 |
| SPEC-006 | [资源身份与路径边界规范化](06-resource-identity-paths.md) | 统一路径/URI/显示名边界，防止身份漂移和根目录逃逸 |
| SPEC-007 | [版本化配置契约](07-versioned-configuration.md) | 配置加载、验证、迁移、损坏恢复和可观察错误 |
| SPEC-008 | [流式与范围数据访问](08-streaming-range-io.md) | 大对象分页、范围读取、背压、取消和内存上限 |
| SPEC-009 | [第二轮高级机制补充规格](09-round2-advanced-mechanisms.md) | 三段式选项一致性、不可变观测元数据、条件原子发布、Checksum 校验、结构化 Fuzz、明确威胁模型与流式列表 |

### 二、桌面编辑器核心能力与工程契约（SPEC-010 ~ SPEC-018）

| 编号 | 规格 | 独立复现的能力 |
| --- | --- | --- |
| SPEC-010 | [超大文档存储、编码识别与有界语法管线](10-large-document-and-encoding.md) | 双层存储与自适应稀疏索引、防截断崩溃保护、防误判编码识别、早期收敛与滑动窗口高亮、大内存回收 |
| SPEC-011 | [零信任静态代码导航、LSP 降级与有界运行时语法](11-static-code-navigation-and-lsp-fallback.md) | 语义优先与进程内零外部执行静态降级、词法过滤与局部作用域隔离、抗 ReDoS 运行时语法扩展 |
| SPEC-012 | [外部格式化器、多生态任务发现与内容绑定审批](12-external-formatters-and-task-execution.md) | 仓库配置命令注入边界、SHA-256 指纹绑定审批、外部格式化与进程组宽限清理、只读多生态任务发现 |
| SPEC-013 | [工作区搜索、自适应正则引擎与安全替换](13-workspace-search-and-replace.md) | 统一排除语义、AST 松弛预过滤自适应正则、脏缓冲叠加、时间片文件内查找与防 TOCTOU 批量替换 |
| SPEC-014 | [命令行交接协议、本地 IPC 与全局模态键盘导航](14-cli-handoff-and-modal-navigation.md) | 存在优先位置解析、权限受控 IPC 与 `--wait` 阻塞等待、并发隔离流式 Stdin、无头模态导航与薄面板适配 |
| SPEC-015 | [交互式 Diff、无闪烁 Blame 与原生富文档预览](15-interactive-diff-blame-and-previews.md) | 退化保护与原地可编辑 Diff、合并未提交视图、防竞态部分暂存、平移无闪烁 Blame、锚点缩放预览与拾色回写 |
| SPEC-016 | [模块化子系统治理、配置态分离与声明式主题/扩展](16-modular-subsystems-themes-and-extensions.md) | 人类配置与机器状态分离、便携模式、真实停机开关、独立深浅色背压终端、热重载主题与逐项授权扩展 |
| SPEC-017 | [架构边界静态守卫与端到端性能预算](17-architecture-guards-and-perf-budgets.md) | 可执行 DAG 分层白名单、危险原语禁调守卫、全量 i18n 门禁、主线程禁阻哨兵与真实二进制性能预算测试 |
| SPEC-018 | [供应链加固发布、多渠道分发与更新后生命周期](18-release-distribution-and-update-lifecycle.md) | 不可变源码钉住、钥匙隔离与自动发布门禁、两阶段签名、真环境 ABI/安装烟雾验证、渠道感知更新与诊断闭环 |

## 规格组合关系

`SPEC-010` ~ `SPEC-018` 在具体产品域上复用并细化基础契约：

- **存储、编码与原子写**：`SPEC-010` 扩展 [SPEC-008](08-streaming-range-io.md) 的范围访问与 [SPEC-003](03-transactional-write-lifecycle.md) 的事务式发布，将流式转码与原像指纹对齐到同一底层身份模型（[SPEC-009](09-round2-advanced-mechanisms.md) §B/§C）。
- **外部进程、路径与威胁边界**：`SPEC-011`、`SPEC-012` 与 `SPEC-013` 组合 [SPEC-005](05-external-tool-lifecycle.md) 的进程生命周期、[SPEC-006](06-resource-identity-paths.md) 的磁盘拼写与根目录边界约束、[SPEC-004](04-structured-error-retry.md) 的取消与错误分类，以及 [SPEC-009](09-round2-advanced-mechanisms.md) §F 的显式威胁模型。
- **配置、状态与安全扩展**：`SPEC-016` 建立在 [SPEC-007](07-versioned-configuration.md) 的版本化配置加载与备份之上，进一步隔离可分享偏好与机器安全审批态。
- **工程验证与发布闭环**：`SPEC-017` 与 `SPEC-018` 把 [SPEC-000](00-verification-framework.md) 的真实验证要求落地为可执行分层/原语守卫、真实发布产物端到端性能预算与供应链安全发布流。

## 如何使用

1. 先读 [SPEC-000](00-verification-framework.md)，建立验收方式和证据标准。
2. 按目标系统需要选择规格，不要求一次实现全部。
3. 对每条 normative requirement 建立需求追踪记录：`需求 ID -> 用户流程/接口 -> 实现位置 -> 行为证据 -> 状态`。
4. 验收必须从真实用户流程或真实外部边界出发；单元测试只能作为补充证据。
5. 如果目标系统架构不同，优先保留“本质机制”，替换“实现选择”。每份规格都明确区分二者。

## 通用术语

- **MUST / MUST NOT**：不实现即不符合规格。
- **SHOULD / SHOULD NOT**：有充分理由才能偏离；偏离必须记录并验证风险。
- **MAY**：实现者可选，不影响符合性。
- **外部可观察行为**：用户、调用方、文件系统、进程、网络服务或日志能观察到的结果。
- **真实行为证据**：运行系统得到的录屏、日志、文件状态、进程状态、网络交互或行为测试输出。
- **参考行为**：参考项目在外部边界上表现出的行为，不是其内部类名、模块名或依赖。

## 不符合规格的证据

以下证据不能单独证明需求已实现：

- 编译、lint、类型检查通过；
- 单元测试或 mock 测试通过；
- 代码中存在同名类型、函数、目录或接口；
- 理论上可以工作；
- 覆盖率百分比；
- 开发者口头说明。

这些只能作为辅助证据。最终状态必须来自真实行为验收和需求追踪矩阵。
