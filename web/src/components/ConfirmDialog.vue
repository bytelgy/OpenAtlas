<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted } from 'vue'
import { t } from '../i18n'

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
  { danger: false, busy: false },
)
const emit = defineEmits<{ (e: 'confirm'): void; (e: 'cancel'): void }>()

const confirmText = computed(() => props.confirmLabel || t('common.confirm'))
const cancelText = computed(() => props.cancelLabel || t('common.cancel'))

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
          <button type="button" class="ghost-btn" :disabled="busy" @click="emit('cancel')">{{ cancelText }}</button>
          <button type="button" class="primary-btn" :class="{ 'danger-btn': danger }" :disabled="busy" @click="emit('confirm')">
            {{ busy ? t('common.processing') : confirmText }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>