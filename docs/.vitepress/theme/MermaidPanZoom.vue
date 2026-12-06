<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'
import { useMermaidPanZoom } from 'vitepress-plugin-mermaid-pan-zoom'

// 该插件依赖 svg-pan-zoom，而 svg-pan-zoom 在模块加载时就会访问 window/document，
// 所以这个组件只能由主题入口在客户端动态挂载，不能参与 SSR。
useMermaidPanZoom()

let pointerDownX = 0
let pointerDownY = 0

function handlePointerDown(event: PointerEvent) {
  pointerDownX = event.clientX
  pointerDownY = event.clientY
}

function handleClick(event: MouseEvent) {
  const target = event.target as Element | null
  const container = target?.closest('.mermaid')
  if (!container) return

  // 控制按钮和图表内链接保持原有行为
  if (target!.closest('.mermaid-fullscreen-btn, .mermaid-inline-zoom-display, a')) return

  // 拖拽平移后不触发全屏
  if (Math.hypot(event.clientX - pointerDownX, event.clientY - pointerDownY) > 6) return

  container.querySelector<HTMLButtonElement>('.mermaid-fullscreen-btn')?.click()
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return

  const modal = document.querySelector<HTMLElement>('#mermaid-fullscreen-modal')
  if (!modal || getComputedStyle(modal).display === 'none') return

  event.preventDefault()
  // 插件没有导出 closeModal，复用它的关闭按钮逻辑
  modal.querySelector<HTMLButtonElement>('.mermaid-modal-close-btn')?.click()
}

onMounted(() => {
  document.addEventListener('pointerdown', handlePointerDown, true)
  document.addEventListener('click', handleClick)
  document.addEventListener('keydown', handleKeydown)
})

onUnmounted(() => {
  document.removeEventListener('pointerdown', handlePointerDown, true)
  document.removeEventListener('click', handleClick)
  document.removeEventListener('keydown', handleKeydown)
})
</script>

<template>
  <span class="mermaid-pan-zoom-anchor" aria-hidden="true" />
</template>
