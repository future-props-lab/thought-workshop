<div align="center">

# 思绪工坊

**给零散的灵感，一个可以继续生长的地方。**

<sub>Thought Workshop · Future Props Lab</sub>

<p>
  <a href="#quick-start">快速开始</a> ·
  <a href="#showcase">功能展示</a> ·
  <a href="#documentation">使用文档</a> ·
  <a href="#ecosystem">更多工坊</a>
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/readme/cover-dark.webp" />
  <img src="docs/images/readme/cover.webp" alt="思绪工坊首页：标题、操作入口与演示项目（已脱敏）" width="100%" />
</picture>

</div>

把资料、笔记、表格和附件收进知识库，用清晰的目录整理想法。继续写作、查看历史，或把内容同步到飞书，让研究与创作留得下来、接得下去。

## 创作亮点

| 能力 | 你可以做什么 |
| --- | --- |
| **知识库与目录** | 按项目组织文档、标签、收藏与附件。 |
| **富文本与表格** | 把正文、清单与结构化记录放在一起。 |
| **写作助手** | 使用 Core 中已配置的公共模型能力。 |
| **历史与同步** | 历史记录、备份、导出与飞书同步。 |

**使用流程**：创建知识库 → 收集资料与附件 → 写作和整理表格 → 查看历史 → 导出或同步。

<a id="showcase"></a>

## 看看实际工作界面

### 从一条想法，到一整个知识库

用目录、标签与收藏整理文档，把故事设定、研究资料和日常笔记放在可以找回的位置。

<a href="docs/images/readme/editor.webp"><img src="docs/images/readme/editor.webp" alt="思绪工坊：从一条想法，到一整个知识库" width="100%" /></a>

<table>
  <tr>
    <td width="50%" valign="top">
      <strong>文字、表格与资料，放在同一页</strong><br /><br />
      <a href="docs/images/readme/table.webp"><img src="docs/images/readme/table.webp" alt="文字、表格与资料，放在同一页" width="100%" /></a>
      <p>在富文本里组织标题、引用、列表与表格，让创作清单、研究记录和正文一起维护。</p>
    </td>
    <td width="50%" valign="top">
      <strong>写到哪里，就从哪里继续</strong><br /><br />
      <a href="docs/images/readme/assistant.webp"><img src="docs/images/readme/assistant.webp" alt="写到哪里，就从哪里继续" width="100%" /></a>
      <p>从文档打开 Core 对话，使用自己配置的模型继续探索写作思路。</p>
    </td>
  </tr>
</table>

### 改过的内容，也有迹可循

查看文档历史与修订，保留回到先前版本的入口；需要对外协作时，也能预览并同步到飞书。

<a href="docs/images/readme/history.webp"><img src="docs/images/readme/history.webp" alt="思绪工坊：改过的内容，也有迹可循" width="100%" /></a>

配图来自公开演示项目「海风书屋」。封面为已脱敏的实际首页，功能图为实际界面；模型能力需配置对应服务。

<a id="quick-start"></a>

## 开始你的第一次创作

准备 Git、Python 3.11+、Node.js 22.12+、pnpm、uv 和 FFmpeg/ffprobe，然后执行：

```sh
git clone https://github.com/future-props-lab/thought-workshop.git
cd thought-workshop
pnpm run setup --desktop
pnpm --dir desktop start
```

安装脚本会按 `fpl-core.lock.json` 获取固定版本的公共 Core，并准备依赖和界面，无需手动克隆 Core。桌面入口将公共能力内嵌运行。当前桌面支持范围、构建说明与验收状态见[桌面文档](docs/desktop.md)。

<a id="documentation"></a>

## 使用与开发文档

| 入口 | 内容 |
| --- | --- |
| [使用、运行与维护](docs/usage-and-maintenance.md) | 源码安装、兼容服务、账号、存储、迁移与恢复 |
| [桌面开发与构建](docs/desktop.md) | 桌面运行、支持范围与当前交付状态 |
| [DSH 插件接入](docs/PLUGIN.zh.md) | 通过 DeepSeek Harness 连接与使用 |
| [验证记录](.agent-workbench/verification/README.md) | 已验证能力与实际验收边界 |
| [展示素材说明](docs/readme-media.md) | 封面来源、示例内容和功能图对应关系 |


<a id="ecosystem"></a>

## 让创作继续

[视觉创作工坊](https://github.com/future-props-lab/visual-workshop) · [视频剪辑工坊](https://github.com/future-props-lab/video-editor) · [演示工坊](https://github.com/future-props-lab/presentation-workshop) · [Galgame 工坊](https://github.com/future-props-lab/galgame-workshop) · [录音标注工坊](https://github.com/future-props-lab/audio-annotation)

公共能力：[FPL Core](https://github.com/future-props-lab/fpl-core) · 整套项目：[未来道具研究所](https://github.com/future-props-lab/fpl-workspace)


目录与文件归档说明见[目录导航](.agent-workbench/structure.md)。
