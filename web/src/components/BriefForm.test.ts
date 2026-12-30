import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import BriefForm from './BriefForm.vue'

function open(props: object = {}) {
  const form = mount(BriefForm, {
    props: {
      saved: 'Eski istek', modelValue: 'Eski istek', action: 'Yeniden oluştur', busy: false, problem: '',
      'onUpdate:modelValue': (text: string) => form.setProps({ modelValue: text }),
      ...props,
    },
    attachTo: document.body,
  })
  return form
}

describe('BriefForm', () => {
  it('tells whether the brief has changed, and not because of spaces around it', async () => {
    const form = open()
    await form.get('[data-testid="brief"]').setValue('  Eski istek\n')
    expect(form.text()).not.toContain('henüz uygulanmadı')
    expect(form.get('[data-testid="generate"]').text()).toBe('Yeniden oluştur')
    await form.get('[data-testid="brief"]').setValue('Yeni istek')
    expect(form.text()).toContain('henüz uygulanmadı')
    expect(form.get('[data-testid="generate"]').text()).toBe('İsteği uygula ve yeniden oluştur')
    // Only if there is something below that belongs to the old one.
    expect(form.text()).not.toContain('önceki isteğe ait')
    await form.setProps({ second: true })
    expect(form.text()).toContain('önceki isteğe ait')
  })

  it('can take a change back', async () => {
    const form = open()
    await form.get('[data-testid="brief"]').setValue('Yeni istek')
    await form.findAll('button').find((b) => b.text() === 'Değişikliği geri al')!.trigger('click')
    expect(form.get<HTMLTextAreaElement>('[data-testid="brief"]').element.value).toBe('Eski istek')
    expect(form.text()).not.toContain('henüz uygulanmadı')
  })

  it('ties a problem to the field', () => {
    const text = open({ problem: 'Kampanya isteği boş.' }).get('[data-testid="brief"]')
    expect(text.attributes('aria-invalid')).toBe('true')
    const described = text.attributes('aria-describedby')!.split(' ').map((name) => document.getElementById(name)?.textContent)
    expect(described.join(' ')).toContain('Kampanya isteği boş.')
  })

  it('sends nothing while it is busy, but keeps the focus on the button', async () => {
    const form = open({ busy: true })
    const button = form.get<HTMLButtonElement>('[data-testid="generate"]')
    await button.trigger('click')
    expect(form.emitted('submit')).toBeUndefined()
    expect(button.element.disabled).toBe(false)
    expect(button.attributes('aria-disabled')).toBe('true')
    expect(form.get<HTMLTextAreaElement>('[data-testid="brief"]').element.disabled).toBe(true)
  })
})
