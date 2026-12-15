# 剪贴板图片的编码边界

`imageClipboardCodec.ts` 是应用私有的浏览器字节转换模块，不导入 React、Tiptap、账号或服务；它使用 Uint8Array、File、btoa 与 atob。`clipboard.ts` 继续持有浏览器剪贴板I/O、远端图片迁移、上传和编辑器插入，字节转换不取得这些操作的所有权。

## 编码与文件信息

base64 编码按0x8000字节分块，解码按原字符逐字节恢复。data URL 仍只使用现有 base64 语法；无效语法返回空结果或沿用原 atob 错误，不扩展新的来源协议。

图片类型继续沿用既有顺序：支持的声明MIME优先；未声明、未知类型或 application/octet-stream 才按已有头部识别，最后回落PNG。这里只维护已有图片上传命名策略，不构成文件内容安全校验或新的格式兼容承诺。文件名保留原Unicode与最后扩展名替换策略，上传与后端原件校验仍在原入口。

回归核对大于分块尺寸的字节往返、声明与识别优先级、PNG/JPEG/GIF/WebP、文件名和无效data URL；旧新函数比较File的字节、名称、类型和大小，不要求每次构造的lastModified时间戳相同。实际HTML图片粘贴另验证上传后取回字节、正文保存和图片显示；DOM事件注入不等于所有系统剪贴板来源已验收。

实现与回归：[codec](../web/src/features/thought-workshop/imageClipboardCodec.ts)、[协调器](../web/src/features/thought-workshop/clipboard.ts)、[行为测试](../web/tests/image-clipboard-codec.test.ts)。


## 剪贴板格式与HTML转换

应用私有剪贴板分三层：`clipboardModel.ts` 持有格式版本、错误类型、资产校验与ID改写；`clipboardHtml.ts` 只处理DOM转换、跨空间引用和可迁移图片/画板的识别；`clipboard.ts` 协调浏览器剪贴板、读取、上传和编辑器事务。`RichEditor` 直接从所属模块使用格式错误与HTML策略，避免HTML处理为了校验数据而依赖上传入口。

模型和HTML转换不调用网络或浏览器剪贴板；实际粘贴仍由协调器完成。此次分层保持已有128MiB总量限制、MIME/文件名策略、同空间引用和跨空间资产迁移行为，不新增支持格式，也不将DOM粘贴事件测试视为操作系统剪贴板验收。
