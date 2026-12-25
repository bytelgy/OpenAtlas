<script setup lang="ts">
import { computed } from 'vue'
import type { Repo } from '../types'
import { avatarGradient, formatCompact, formatDate, formatRelative, initialOf, languageColor } from '../format'

const props = defineProps<{ repo: Repo }>()
defineEmits<{ (e: 'toggle-favorite', repo: Repo): void }>()

const visibleTopics = computed(() => props.repo.topics.slice(0, 4))
const moreTopics = computed(() => Math.max(0, props.repo.topics.length - 4))
const pushDate = computed(() => props.repo.github_pushed_at || props.repo.github_updated_at)
const updatedText = computed(() => formatRelative(pushDate.value))
const pushedTitle = computed(() => `最近推送：${formatDate(pushDate.value)}`)
const reviewTitle = computed(() => {
  const parts: string[] = []
  if (props.repo.last_reviewed_at) parts.push(`最近复核：${formatDate(props.repo.last_reviewed_at)}`)
  if (props.repo.invalidated_at) parts.push(`上游已失效：${formatDate(props.repo.invalidated_at)}`)
  return parts.join(' · ')
})
const starsText = computed(() => formatCompact(props.repo.stars))
const forksText = computed(() => formatCompact(props.repo.forks))
</script>

<template>
  <article class="repo-card" :data-repo-id="repo.id" :data-full-name="repo.full_name">
    <header class="repo-head">
      <div class="repo-avatar" :style="{ backgroundImage: avatarGradient(repo.owner || repo.full_name) }" aria-hidden="true">
        {{ initialOf(repo.owner || repo.full_name) }}
      </div>
      <div class="repo-heading">
        <a class="repo-title" :href="repo.html_url" target="_blank" rel="noopener noreferrer" :title="repo.full_name">
          <span class="repo-owner">{{ repo.owner }}/</span><span class="repo-name">{{ repo.name }}</span>
        </a>
        <div class="repo-badges">
          <span class="badge" :class="`badge-type type-${repo.resource_type}`">{{ repo.resource_type_label }}</span>
          <span class="badge badge-cat">{{ repo.category_label }}</span>
          <span v-if="repo.archived" class="badge badge-archived">已归档</span>
          <span v-if="repo.is_fork" class="badge badge-fork">Fork</span>
          <span v-if="repo.invalidated_at" class="badge badge-invalid" title="上游仓库已不可访问；仅因收藏而保留">已失效</span>
        </div>
      </div>
    </header>

    <p class="repo-desc" :class="{ 'is-empty': !repo.description }">
      {{ repo.description || '暂无项目简介' }}
    </p>

    <div v-if="repo.topics.length" class="topic-list" aria-label="主题标签">
      <span v-for="t in visibleTopics" :key="t" class="topic">#{{ t }}</span>
      <span v-if="moreTopics > 0" class="topic topic-more" :title="repo.topics.slice(4).join(', ')">+{{ moreTopics }}</span>
    </div>

    <div class="repo-meta">
      <span class="meta-item" title="GitHub Stars">
        <svg viewBox="0 0 24 24" class="icon icon-star" aria-hidden="true"><path d="M12 2.6l2.9 5.9 6.5.95-4.7 4.6 1.1 6.5L12 17.5l-5.8 3.05 1.1-6.5-4.7-4.6 6.5-.95L12 2.6z"/></svg>
        {{ starsText }}
      </span>
      <span class="meta-item" title="Forks">
        <svg viewBox="0 0 24 24" class="icon icon-fork" aria-hidden="true"><circle cx="6" cy="5" r="2.2"/><circle cx="18" cy="5" r="2.2"/><circle cx="12" cy="19" r="2.2"/><path d="M6 7.2v2.3c0 2 1.6 3.5 3.5 3.5h5c1.9 0 3.5-1.5 3.5-3.5V7.2M12 13v3.8" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>
        {{ forksText }}
      </span>
      <span v-if="repo.language" class="meta-item">
        <i class="lang-dot" :style="{ backgroundColor: languageColor(repo.language) }"></i>{{ repo.language }}
      </span>
      <span v-if="repo.license" class="meta-item" :title="'许可证: ' + (repo.license === 'Other' ? '其他许可证（GitHub 未识别为常见 SPDX 许可证）' : repo.license)">{{ repo.license === 'Other' ? '其他许可证' : repo.license }}</span>
      <span class="meta-item meta-updated" :title="[pushedTitle, reviewTitle].filter(Boolean).join(' · ')" :class="{ 'is-invalidated': !!repo.invalidated_at }">{{ updatedText }}</span>
    </div>

    <footer class="repo-foot">
      <button
        type="button"
        class="fav-btn"
        :class="{ active: repo.is_favorite }"
        :aria-pressed="repo.is_favorite"
        :aria-label="repo.is_favorite ? '取消收藏 ' + repo.full_name : '收藏 ' + repo.full_name"
        @click="$emit('toggle-favorite', repo)"
      >
        <svg viewBox="0 0 24 24" class="icon" aria-hidden="true">
          <path
            d="M12 20.4l-1.45-1.32C5.4 14.36 2.5 11.72 2.5 8.5 2.5 5.9 4.54 4 7.1 4c1.5 0 2.95.7 3.9 1.82C11.95 4.7 13.4 4 14.9 4 17.46 4 19.5 5.9 19.5 8.5c0 3.22-2.9 5.86-8.05 10.58L12 20.4z"
            :fill="repo.is_favorite ? 'currentColor' : 'none'"
            stroke="currentColor"
            stroke-width="1.8"
            stroke-linejoin="round"
          />
        </svg>
        <span>{{ repo.is_favorite ? '已收藏' : '收藏' }}</span>
      </button>
      <a class="github-btn" :href="repo.html_url" target="_blank" rel="noopener noreferrer" :aria-label="'在 GitHub 查看 ' + repo.full_name">
        <span>在 GitHub 查看</span>
        <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><path d="M7 17L17 7M9 7h8v8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
      </a>
    </footer>
  </article>
</template>