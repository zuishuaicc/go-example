import { defineAsyncComponent, defineComponent, h, onMounted, ref } from 'vue'
import DefaultTheme from 'vitepress/theme'
import 'vitepress-plugin-mermaid-pan-zoom/dist/style.css'

// 动态引入：SSR 阶段不会执行 svg-pan-zoom 的模块顶层代码
const MermaidPanZoom = defineAsyncComponent(() => import('./MermaidPanZoom.vue'))

const Layout = defineComponent({
  setup() {
    const mounted = ref(false)
    onMounted(() => {
      mounted.value = true
    })

    return () =>
      h(DefaultTheme.Layout, null, {
        // 只在浏览器端挂载，避免 window is not defined
        'layout-bottom': () => (mounted.value ? h(MermaidPanZoom) : null),
      })
  },
})

export default {
  extends: DefaultTheme,
  Layout,
}
