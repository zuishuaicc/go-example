import { createRequire } from 'node:module'
import { dirname, join } from 'node:path'
import { defineConfig } from 'vitepress'
import { withMermaid } from 'vitepress-plugin-mermaid'

// 以项目根目录为基准解析依赖，避免 pnpm 的软链布局下拿到相对路径
const require = createRequire(join(process.cwd(), 'package.json'))
const dayjsDir = dirname(require.resolve('dayjs/package.json'))

// GitHub Pages 项目站点地址是 https://<user>.github.io/<repo>/，
// 所以 base 必须带上仓库名，否则 CSS/JS 会 404，页面白屏。
// 本地想跑在根路径时，可临时用 DOCS_BASE=/ pnpm dev 覆盖。
function normalizeBase(input: string): string {
  const trimmed = input.trim()
  if (!trimmed || trimmed === '/') return '/'
  return `/${trimmed.replace(/^\/+|\/+$/g, '')}/`
}

const base = normalizeBase(process.env.DOCS_BASE ?? '/go-example/')

const config = withMermaid(defineConfig({
  lang: 'zh-CN',
  title: '从 0 搭建企业级 Go Web 服务',
  description: '以 go-example 为蓝本的 Go 工程实战课，23 章，每章可运行、可验收。',

  base,

  // Markdown 源目录：docs/tutorial
  srcDir: 'tutorial',

  // 代码块显示行号，方便课堂讲解
  markdown: {
    lineNumbers: true,
  },

  lastUpdated: true,

  themeConfig: {
    nav: [
      { text: '首页', link: '/' },
      { text: '课程总览', link: '/README.html' },
      { text: '开始学习', link: '/00-overview.html' },
    ],

    sidebar: [
      {
        text: '导读',
        items: [
          { text: '课程总览', link: '/README.html' },
          { text: '00 项目全景与请求生命周期', link: '/00-overview.html' },
        ],
      },
      {
        text: '一、最小骨架',
        collapsed: false,
        items: [
          { text: '01 初始化工程与目录约定', link: '/01-init.html' },
          { text: '02 Gin 起步与健康检查', link: '/02-gin.html' },
          { text: '03 统一响应体与全局错误码', link: '/03-response-errno.html' },
          { text: '04 路由分组与 404/405 兜底', link: '/04-router.html' },
        ],
      },
      {
        text: '二、配置与可观测',
        collapsed: false,
        items: [
          { text: '05 Viper 配置管理', link: '/05-config.html' },
          { text: '06 Zap 结构化日志', link: '/06-logger.html' },
          { text: '07 trace_id 全链路追踪', link: '/07-trace-id.html' },
        ],
      },
      {
        text: '三、业务分层',
        collapsed: false,
        items: [
          { text: '08 领域模型与 GORM 映射', link: '/08-model.html' },
          { text: '09 仓储接口与内存实现', link: '/09-repository.html' },
          { text: '10 Service 业务逻辑层', link: '/10-service.html' },
          { text: '11 Handler 参数校验与错误翻译', link: '/11-handler.html' },
          { text: '12 依赖装配与启动流程', link: '/12-wiring.html' },
        ],
      },
      {
        text: '四、接入数据库',
        collapsed: false,
        items: [
          { text: '13 PostgreSQL 连接与连接池', link: '/13-database.html' },
          { text: '14 AutoMigrate 与唯一索引', link: '/14-migrate.html' },
          { text: '15 PostgreSQL 仓储实现', link: '/15-postgres-repo.html' },
          { text: '16 SQL 日志与慢查询', link: '/16-sql-log.html' },
        ],
      },
      {
        text: '五、生产加固',
        collapsed: false,
        items: [
          { text: '17 中间件与洋葱模型', link: '/17-middleware.html' },
          { text: '18 优雅退出与 HTTP 超时', link: '/18-graceful-shutdown.html' },
          { text: '19 单元与集成测试', link: '/19-testing.html' },
          { text: '20 Makefile 与版本注入', link: '/20-makefile.html' },
          { text: '21 Docker 多阶段构建与 Compose', link: '/21-docker.html' },
        ],
      },
      {
        text: '六、收尾',
        items: [
          { text: '22 扩展指南与最佳实践', link: '/22-extension.html' },
        ],
      },
      {
        text: '附录',
        items: [
          { text: '错误码 · 排错 · ADR · 自测题', link: '/appendix.html' },
        ],
      },
    ],

    outline: {
      level: [2, 3],
      label: '本页目录',
    },

    docFooter: {
      prev: '上一章',
      next: '下一章',
    },

    lastUpdatedText: '最后更新',
    returnToTopLabel: '回到顶部',
    sidebarMenuLabel: '菜单',
    darkModeSwitchLabel: '主题',
    lightModeSwitchLabel: '浅色模式',
    langMenuLabel: '语言',

    search: {
      provider: 'local',
    },

    footer: {
      message: '基于 go-example 项目整理 · 每章可运行、可验收',
      copyright: '仅供学习交流使用',
    },
  },

  mermaid: {
    // 可按需覆盖 Mermaid 主题，例如：
    // theme: 'neutral',
  },

  vite: {
    resolve: {
      alias: [
        // dayjs 的 package.json 只声明了 CJS 入口 dayjs.min.js，而 Mermaid 用的是
        // ESM 写法 import dayjs from 'dayjs'。pnpm 的严格布局下 Vite 有时会把
        // dayjs.min.js 原样下发给浏览器，报 "does not provide an export named 'default'"。
        // 这里统一指向官方 ESM 构建，并且必须是绝对路径。
        { find: /^dayjs$/, replacement: join(dayjsDir, 'esm/index.js') },
        { find: /^dayjs\/plugin\/(.+)\.js$/, replacement: join(dayjsDir, 'esm/plugin/$1/index.js') },
      ],
    },
    optimizeDeps: {
      // 预构建 Mermaid，把它的 CJS 依赖一起转成 ESM
      include: ['mermaid'],
    },
  },
}))

// vitepress-plugin-mermaid 会把自己的 include 列表追加进来，里面是 Mermaid 的
// 传递依赖（@braintree/sanitize-url、debug、cytoscape 等）。pnpm 不会把它们提升到
// 项目根 node_modules，强制 include 只会报 "Failed to resolve dependency"。
// 这里覆盖掉，交给 Vite 从 Mermaid 自身解析并打包。
config.vite!.optimizeDeps!.include = ['mermaid']

export default config
