import { flushPromises, mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import { finished } from '../testing/data'
import { fakeApi } from '../testing/fakeApi'
import LlmBadge from './LlmBadge.vue'

it('names the mock and explains it', async () => {
  fakeApi(finished())
  const badge = mount(LlmBadge)
  await flushPromises()
  expect(badge.text()).toContain('Mock LLM')
  expect(badge.text()).toContain('gerçek yapay zekâ değil')
})

it('names the model of Claude', async () => {
  fakeApi(finished()).meta.llm = 'claude-opus-5-6'
  const badge = mount(LlmBadge)
  await flushPromises()
  expect(badge.text()).toContain('claude-opus-5-6')
  expect(badge.text()).not.toContain('Mock')
})
