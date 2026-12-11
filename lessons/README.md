# lessons（goPi Go 源码带读课程）

本目录是**逐文件、逐函数精读 goPi 真实 Go 源码**的 Lesson 系列，与根目录下的 6 章交互式概念教程 [tutorial/](../tutorial/README.md) 各自独立、互为补充：

- **课程总目录**：[gopi-tour.md](gopi-tour.md)（共规划 15 课，聚焦 Agent Harness 核心：Agent Loop、Tool Use、Context、Skills、Session 与 LLM 协议层，不讲 Web/HTTP/UI；当前第 1 课 [全景与包分层](gopi-tour/lesson1-overview.md) 已完成，第 2–15 课持续更新中）
- **配图与脚本**：[images/](images/) 存放每课的 SVG 配图（`gopi-lessonN-<topic>.svg`）及生成脚本 [gen_svg.py](images/gen_svg.py)

## 与其他学习目录的分工

| 目录 | 定位 |
|---|---|
| [lessons/](.) | **源码带读 Lesson（本目录）**：按 15 课顺序精读 goPi 核心包（`ai` / `agent` / `tools` / `coding` / `session` / `protocol`）的 Go 源码 |
| [tutorial/](../tutorial/README.md) | **概念与原理教程**：面向 Agent Harness 的 6 章交互式 React 教程（配图 + 3 个交互模拟器） |
| [awesome-learning/](../awesome-learning/README.md) | **主题知识沉淀**：架构决策、Provider 踩坑、Windows 细节与设计笔记 |
| [study/](../study/README.md) | `pi-mono` 对照源码（含中文导读注释）与中文翻译文档 |
| [docs/](../docs/roadmap.md) | 项目路线图、线上事件契约与早期阶段笔记 |
