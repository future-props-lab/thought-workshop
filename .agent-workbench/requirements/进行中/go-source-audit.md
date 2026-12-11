# 思绪 Go 来源迁入核验

本阶段已具备提供方独立的离线命令 `fpl-migrate-thought`。命令通过 Core 公开 [sourcebusiness.Reader](../../../../fpl-core/packages/go/apphost/sourcebusiness/README.md) 复制并核对显式冻结数据库，仅解释本应用自己的历史表、账号归属及引用槽位。源服务不启动，原数据库不由 SQLite 打开。

```sh
go run ./cmd/fpl-migrate-thought inspect --request /absolute/private/requests/inspect.json
go run ./cmd/fpl-migrate-thought export-selectors --request /absolute/private/requests/export.json
```

从本仓库执行。请求是仅本人可读的 JSON 文件，父目录及其上一级目录须已存在且仅本人可访问；不提交请求、清单或账号数据。

| 请求字段 | 要求 |
| --- | --- |
| `source_revision` | `ef9839797833729c62b7e01eadba1ae323ec03dd` |
| `snapshot_root` | 明确的冻结来源绝对路径 |
| `manifest`、`database` | 各含 `path`、`bytes`、`sha256`，必须与实际文件及清单一致 |
| `database.path` | 来源根下的 `.runtime/independent-services/targets/thought/service.db` |
| `temp_dir` | 已存在、仅本人可访问、位于来源根外的隔离 scratch 目录 |
| `owner_id` | 已确认的原账号；不创建新账号 |
| `output` | 仅 export-selectors 提供，指向来源和 scratch 之外的明确私有文件 |

`inspect` 的 stdout 只包含状态、计数、摘要与固定失败阶段。未知历史会使 `database_references_complete=false`，不会递归搜索任意 ID。导出等待完整读取、来源重验及已知数据库引用闭包成功后才发布 0600 清单。重复请求核对相同字节；不同内容、取消、来源变化或不完整扫描不覆盖既有清单。并发不同账号不能相互覆盖。清单保留所有引用发生次数，另按完整定位字段去重。

补齐未完成的来源迁入模块及多维表格历史读取。按各修订的字段类型重建变更前后两侧，保留附件列转成文本、删除字段与旧历史的原件引用；普通文本不成为素材授权。沿用旧提供方对可选元数据的规范化，兼容 SQL NULL 与 JSON null；检查历史链、检查点、所属账号及附件 pin，不重放同步或官方导入。

2026-12-06 已使用原冻结清单和原账号成功核验 13,141 条本账号业务记录，导出 24,695 条去重定位记录，覆盖 33,393 次引用。它们包括原件 ID、外部回执和其他明确声明的引用类别，不能将定位数量当作原件数量。清单本身留在私有运行目录，公开组合回执见[三工坊核验记录](../../../../../.agent-workbench/requirements/%E8%BF%9B%E8%A1%8C%E4%B8%AD/go/three-workshops-source-audit-2026-12-06.md)。

三个提供方共 35 个包结果的完整 `go test -race` 通过；定向验证包含真实合成旧库、公开冻结 Reader、账号隔离、损坏/未知历史、清单失败不落盘、冲突保留、并发发布及私有请求拒绝。未调用模型。

`inspect` / `export-selectors` 返回的 `database_references_verified_only` 仅表示数据库保全计划（`bundle_complete=false`、`activated=false`），不代表运行目录可用。后续显式装配现已完成：

```sh
go run ./cmd/fpl-migrate-thought assemble-runtime --request /absolute/private/requests/assembly.json
go run ./cmd/fpl-migrate-thought activate-runtime --request /absolute/private/requests/activate.json
```

装配先校验冻结源、账号与提供方闭包，再通过公共 `maintenance/application` 保全本应用历史树、升级空目标中的业务库、装配并验证原件。已有目标只接受相同回执，不覆盖其他目录。原账号发布由 Core 公开的全账号屏障核对；`activate-runtime` 只接受该应用精确发布摘要。来源原件使用本应用 scope、账号和内容摘要的绑定，读取时再校验授权。

2026-12-06 实际装配验证原件 1,750 个，原账号发布与本地进入成功。历史原件、原项目页面、新建独立内容的编辑保存、实际本地导出、明暗宽窄屏、重载和正常同目录 stop/start 均已验收；模型调用为 0。验收 run `2026-12-06T06-26-24-269Z-5148d818` 的截图仍待人审阅。

真实来源候选当前为显式外部迁入兼容模式；已接入的独立嵌入式入口另在隔离新根验证。原账号目录切换须等 Core 公开原身份交接接口完成，不允许用新账号或空库替代。不会解除未知任务屏障、扩展授权或重放旧任务。

6 条旧上传仍为 staged、结果未知。启动时 `SourceUploadHistory` 校验冻结历史树、原始行和全部暂存字节；仅这些完全一致的历史登记不再阻塞当前新进程退出。新增、被修改或丢失暂存字节的上传继续阻止停止。`GET /v1/thought-workshop/source-recovery` 经当前账号授权返回 `pending_uploads`、`preserved_unknown` 和恒为 false 的 `replayed`，不返回凭据或上传正文。真实候选升级前、页面验收和正常重启后，六条原始行及暂存字节摘要完全一致；没有确认、删除、重传或重放。

既有 Electron 源码外壳的原账号进入、新建验收内容编辑后直接关闭、保存协议完成后仅停止本工坊后端，以及同目录重启恢复编辑也已通过；不改动历史项目。页面和原生窗口分别保留 TestWithProof 步骤、截图与 trace，尚待实际用户审阅。
