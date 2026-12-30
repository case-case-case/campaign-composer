import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import BriefForm from './BriefForm.vue'

const open = (props: object = {}) =>
  mount(BriefForm, { props: { saved: 'Eski istek', action: 'Yeniden oluştur', busy: false, problem: '', ...props }, attachTo: document.body })

describe('BriefForm', () => {
  it('tells whether the brief has changed, and not because of spaces around it', async () => {
    const form = open()
    await form.get('[data-testid="brief"]').setValue('  Eski istek\n')
    await form.get('[data-testid="generate"]').trigger('click')
    await form.get('[data-testid="brief"]').setValue('Yeni istek')
    expect(form.text()).toContain('henüz uygulanmadı')
    await form.get('[data-testid="generate"]').trigger('click')
    expect(form.emitted('submit')).toEqual([
      ['  Eski istek\n', false],
      ['Yeni istek', true],
    ])
  })

  it('can take a change back', async () => {
    const form = open()
    await form.get('[data-testid="brief"]').setValue('Yeni istek')
    await form.findAll('button').find((b) => b.text() === 'Değişikliği geri al')!.trigger('click')
    expect(form.get<HTMLTextAreaElement>('[data-testid="brief"]').element.value).toBe('Eski istek')
    expect(form.text()).not.toContain('henüz uygulanmadı')
  })

  it('takes over a new saved brief only if nothing was typed', async () => {
    const form = open()
    const text = form.get<HTMLTextAreaElement>('[data-testid="brief"]')
    await form.setProps({ saved: 'Başka istek' })
    expect(text.element.value).toBe('Başka istek')
    await text.setValue('Benim yazdığım')
    await form.setProps({ saved: 'Üçüncü istek' })
    expect(text.element.value).toBe('Benim yazdığım')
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
