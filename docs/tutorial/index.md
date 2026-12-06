---
layout: home

hero:
  name: "从 0 搭建企业级 Go Web 服务"
  text: "以 go-example 为蓝本的工程实战课"
  tagline: 23 章 · 每章可运行 · 每章可验收
  actions:
    - theme: brand
      text: 开始学习
      link: /00-overview.html
    - theme: alt
      text: 课程总览
      link: /README.html

features:
  - title: 渐进式重建
    details: 从空目录开始，每章只加一层能力，最终得到完整的企业级脚手架。
  - title: 讲清设计取舍
    details: 不只贴代码，还解释为什么这样分层、为什么需要 trace_id、为什么要优雅退出。
  - title: 可运行检查点
    details: 每章都有验收命令和预期输出，跑通再进入下一章，避免“看懂了但写不出”。
  - title: 覆盖生产加固
    details: 配置、日志、连接池、中间件、测试、Docker、Compose 一次讲透。
---

## 这门课适合谁

- 会 Go 基础语法，写过 `net/http` 小 demo；
- 了解 SQL，但没做过完整的企业级服务端；
- 想搞清楚分层架构、统一响应、链路追踪、优雅退出、容器化怎么落地；
- 准备面试或接手公司项目，需要一套能讲清楚的工程模板。

## 学习方式

1. 按左侧目录顺序阅读，每章末尾都有验收命令；
2. 跟着敲代码，不要复制粘贴；
3. 每完成一章打一个 git tag（`ch01`、`ch02`…），方便回看；
4. 卡住时先查 [附录](./appendix.md) 的常见问题排查。

## 课程结构

| 部分 | 内容 | 难度 |
|------|------|------|
| 一、最小骨架 | 工程初始化、Gin、统一响应、路由兜底 | ⭐ |
| 二、配置与可观测 | Viper、Zap、trace_id | ⭐⭐ |
| 三、业务分层 | 模型、仓储、Service、Handler、装配 | ⭐⭐⭐ |
| 四、接入数据库 | 连接池、迁移、PostgreSQL 仓储、SQL 日志 | ⭐⭐⭐ |
| 五、生产加固 | 中间件、优雅退出、测试、Makefile、Docker | ⭐⭐⭐ |
| 六、收尾 | 扩展指南与最佳实践 | ⭐⭐ |

> 完整目录和每章用时见 [课程总览](./README.md)。
