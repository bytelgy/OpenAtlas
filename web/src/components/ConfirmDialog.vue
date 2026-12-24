<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title: string
    message: string
    confirmLabel?: string
    cancelLabel?: string
    danger?: boolean
    busy?: boolean
  }>(),
  { confirmLabel: '确定', cancelLabel: '取消', danger: false, busy: false },
)
const emit = defineEmits<{ (e: 'confirm'): void; (e: 'cancel'): void }>()

function onKey(e: KeyboardEvent): void {
  if (e.key === 'Escape' && props.open && !props.busy) {
    emit('cancel')
  }
}

onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="modal-backdrop" @click.self="!busy && emit('cancel')">
      <div class="modal-card" role="dialog" aria-modal="true" :aria-label="title">
        <h2 class="modal-title">{{ title }}</h2>
        <p class="modal-message">{{ message }}</p>
        <div class="modal-actions">
          <button type="button" class="ghost-btn" :disabled="busy" @click="emit('cancel')">{{ cancelLabel }}</button>
          <button type="button" class="primary-btn" :class="{ 'danger-btn': danger }" :disabled="busy" @click="emit('confirm')">
            {{ busy ? '处理中…' : confirmLabel }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>