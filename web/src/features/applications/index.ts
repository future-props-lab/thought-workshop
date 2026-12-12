import { BookOpen } from "lucide-react";
import type { components } from "@generated/api";

export const THOUGHT_WORKSHOP_DEFINITION = {
  id: "thought-workshop",
  serviceId: "thought" satisfies components["schemas"]["ServiceId"],
  name: "思绪工坊",
  category: "productivity",
  description:
    "记录灵感，整理思绪。支持丰富排版、公式图表；AI 写作经 Agent/SDK 接入。",
  capabilities: ["笔记", "富文本"],
  path: "/apps/thought-workshop",
  icon: BookOpen,
  brandImage: "/brand/thought-workshop-mark.png",
} as const;

export type ApplicationDefinition = typeof THOUGHT_WORKSHOP_DEFINITION;

// Conversation groups only display a workshop name and its local mark.
function workshop(id: string, name: string) {
  return { id, name, brandImage: `/brand/${id}-mark.png` };
}

export const APPLICATION_DEFINITIONS = [
  workshop("presentation-workshop", "演示工坊"),
  THOUGHT_WORKSHOP_DEFINITION,
  workshop("interview-assistant", "面试助手"),
  workshop("visual-workshop", "视觉创作工坊"),
  workshop("galgame-workshop", "Galgame 工坊"),
  workshop("video-editor", "视频剪辑工坊"),
  workshop("motion-compositor", "特效制作工坊"),
  workshop("audio-annotation", "录音标注工坊"),
  workshop("director-desk", "导演台"),
  workshop("spreadsheet-workshop", "表格工坊"),
] as const;
