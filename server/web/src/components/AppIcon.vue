<script setup lang="ts">
/*
 * Inline SVG icon set — simple linear style, stroke inherits currentColor.
 * No icon library: every path lives here.
 */

const ICONS = {
  logo: '<circle cx="6.5" cy="6.5" r="2.7"/><circle cx="17.5" cy="17.5" r="2.7"/><path d="M9.2 8.3c3.4 1 5.5 3 6.3 6.6"/><path d="M4 14.5v.01M19.5 4v.01" opacity="0"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  close: '<path d="M6 6l12 12M18 6L6 18"/>',
  check: '<path d="M5 12.5l4.2 4.2L19 7"/>',
  copy: '<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4.5A2.5 2.5 0 0 1 2 12.5v-8A2.5 2.5 0 0 1 4.5 2h8A2.5 2.5 0 0 1 15 4.5V5"/>',
  edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
  trash: '<path d="M4.5 7h15"/><path d="M9.5 7V4.8c0-.4.4-.8.8-.8h3.4c.4 0 .8.4.8.8V7"/><path d="M6.5 7l.9 12.3c0 .4.4.7.8.7h7.6c.4 0 .8-.3.8-.7L17.5 7"/><path d="M10 11v5M14 11v5"/>',
  pause: '<rect x="6.5" y="4.5" width="3.6" height="15" rx="1"/><rect x="13.9" y="4.5" width="3.6" height="15" rx="1"/>',
  play: '<path d="M8 5.5v13l10.5-6.5Z"/>',
  settings: '<path d="M4 7.5h16M4 12h16M4 16.5h16"/><circle cx="9.5" cy="7.5" r="1.9" class="knob"/><circle cx="15" cy="12" r="1.9" class="knob"/><circle cx="8" cy="16.5" r="1.9" class="knob"/>',
  logout: '<path d="M10 21H6a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="M16 17l5-5-5-5"/><path d="M21 12H9"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5 5l1.4 1.4M17.6 17.6L19 19M19 5l-1.4 1.4M6.4 17.6L5 19"/>',
  moon: '<path d="M20.8 13.2A8.5 8.5 0 1 1 10.8 3.2a6.9 6.9 0 0 0 10 10Z"/>',
  monitor: '<rect x="3" y="4.5" width="18" height="13" rx="2"/><path d="M9 21h6M12 17.5V21"/>',
  globe: '<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17"/><path d="M12 3.5c2.7 2.5 2.7 14.5 0 17-2.7-2.5-2.7-14.5 0-17Z"/>',
  'chevron-down': '<path d="M6 9.5l6 6 6-6"/>',
  'chevron-right': '<path d="M9.5 6l6 6-6 6"/>',
  'chevron-left': '<path d="M14.5 6l-6 6 6 6"/>',
  device: '<rect x="5.5" y="5.5" width="13" height="13" rx="2"/><rect x="10" y="10" width="4" height="4" rx="0.8"/><path d="M9.5 2.5v3M14.5 2.5v3M9.5 18.5v3M14.5 18.5v3M2.5 9.5h3M2.5 14.5h3M18.5 9.5h3M18.5 14.5h3"/>',
  grid: '<rect x="4" y="4" width="6.8" height="6.8" rx="1.6"/><rect x="13.2" y="4" width="6.8" height="6.8" rx="1.6"/><rect x="4" y="13.2" width="6.8" height="6.8" rx="1.6"/><rect x="13.2" y="13.2" width="6.8" height="6.8" rx="1.6"/>',
  lock: '<rect x="5" y="10.5" width="14" height="10" rx="2"/><path d="M8.5 10.5V7.7a3.5 3.5 0 0 1 7 0v2.8"/>',
  key: '<circle cx="8" cy="15.8" r="3.8"/><path d="M10.8 13L20 3.8"/><path d="M16.5 7.3l3 3M13.5 10.3l2 2"/>',
  shield: '<path d="M12 3l7 2.8v5.4c0 4.4-2.9 7.3-7 9.8-4.1-2.5-7-5.4-7-9.8V5.8Z"/>',
  download: '<path d="M12 4v10.5"/><path d="M7.5 10.5l4.5 4.5 4.5-4.5"/><path d="M4.5 20h15"/>',
  refresh: '<path d="M20.5 12a8.5 8.5 0 1 1-2.5-6"/><path d="M20.5 3.5V9H15"/>',
  warning: '<path d="M12 4L2.8 19.5h18.4Z"/><path d="M12 10v4M12 16.8v.2"/>',
  info: '<circle cx="12" cy="12" r="8.5"/><path d="M12 11v5M12 7.8v.2"/>',
  'check-circle': '<circle cx="12" cy="12" r="8.5"/><path d="M8.2 12.4l2.6 2.6 4.9-5.2"/>',
  'x-circle': '<circle cx="12" cy="12" r="8.5"/><path d="M9.3 9.3l5.4 5.4M14.7 9.3l-5.4 5.4"/>',
  clock: '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.2V12l3.2 2.1"/>',
  question: '<circle cx="12" cy="12" r="8.5"/><path d="M9.4 9.2a2.6 2.6 0 1 1 3.8 2.4c-.8.4-1.2 1-1.2 1.9v.2"/><path d="M12 16.8v.2"/>',
  network: '<circle cx="5.5" cy="7" r="2.3"/><circle cx="18.5" cy="7" r="2.3"/><circle cx="12" cy="17.5" r="2.3"/><path d="M7.6 8.2l3 7M16.4 8.2l-3 7M7.8 7h8.4"/>',
  server: '<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5v.01M7 16.5v.01"/>',
  terminal: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7.5 9l3 3-3 3"/><path d="M12.5 15H17"/>',
  'arrow-up': '<path d="M12 19V5"/><path d="M5.5 11.5L12 5l6.5 6.5"/>',
  'arrow-down': '<path d="M12 5v14"/><path d="M5.5 12.5L12 19l6.5-6.5"/>',
  globeApp: '<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17"/><path d="M12 3.5c2.7 2.5 2.7 14.5 0 17-2.7-2.5-2.7-14.5 0-17Z"/>',
} as const

export type IconName = keyof typeof ICONS

withDefaults(defineProps<{ name: IconName; size?: number }>(), { size: 18 })
</script>

<template>
  <svg
    class="app-icon"
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.8"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    v-html="ICONS[name]"
  />
</template>

<style scoped>
/* slider knobs punch out the line behind them; content comes via v-html */
.app-icon :deep(.knob) {
  fill: var(--surface);
}
</style>
