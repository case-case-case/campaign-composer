import { expect, test as base, type APIRequestContext, type Locator, type Page } from '@playwright/test'

const brief =
  "Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ve kısa olsun."

/** Every test fails on an error in the console of the browser. */
const test = base.extend<{ cleanConsole: void }>({
  cleanConsole: [
    async ({ page }, use) => {
      const errors: string[] = []
      page.on('console', (message) => {
        if (message.type() === 'error') errors.push(message.text())
      })
      page.on('pageerror', (error) => errors.push(String(error)))
      await use()
      expect(errors, 'errors in the console of the browser').toEqual([])
    },
    { auto: true },
  ],
})

const ready = (page: Page) => page.getByRole('heading', { name: 'Onaya hazır' })
const approve = (page: Page) => page.getByTestId('approve')
const texts = (page: Page) => [page.getByLabel('SMS metni'), page.getByLabel('E-posta konusu'), page.getByLabel('E-posta metni')]
const written = (page: Page) => Promise.all(texts(page).map((field) => field.inputValue()))

/** The numbers in a Turkish text: "3.497 SMS ve 12 e-posta" has 3497 and 12. */
const numbers = async (words: Locator) =>
  ((await words.innerText()).match(/\d[\d.]*/g) ?? []).map((n) => Number(n.replaceAll('.', '')))

/** From the first page to a complete draft that is ready for the approval. */
async function generate(page: Page) {
  await page.goto('/')
  // Asking a real model would cost money.
  await expect(page.getByText('Mock LLM')).toBeVisible()

  // The form is open by itself as long as there is no campaign.
  const another = page.getByRole('button', { name: 'Yeni kampanya' })
  const form = page.getByTestId('brief')
  await expect(another.or(form)).toBeVisible()
  if (await another.isVisible()) await another.click()
  await form.fill(brief)
  await page.getByTestId('generate').click()
  await expect(ready(page)).toBeVisible()
}

/** How many messages the mock provider has accepted, by its own log of all requests. */
async function delivered(request: APIRequestContext, channel: string): Promise<number> {
  const answer = await request.get('http://mock-provider:8081/v1/log')
  const log = (await answer.json()) as { channel: string; delivered: boolean }[]
  return log.filter((entry) => entry.channel === channel && entry.delivered).length
}

test('brief to completed', async ({ page, request }) => {
  await generate(page)

  const audience = page.getByRole('region', { name: 'Hedef kitle' })
  await expect(audience).toContainText('İstanbul')
  await expect(audience).toContainText(/[1-9][\d.]* kişi bu koşullara uyuyor/)
  for (const field of texts(page)) await expect(field).not.toHaveValue('')

  // 160 characters is the limit for an SMS. One more blocks the approval and says why.
  const longest = 'Sepetindeki ürünlerde %30 indirim seni bekliyor. '.padEnd(160, '!')
  const reason = page.getByRole('button', { name: 'SMS metni: 161 karakter, en fazla 160 olabilir.' })
  await page.getByTestId('sms-body').fill(`${longest}!`)
  await expect(reason).toBeVisible()
  await expect(approve(page)).toBeDisabled()
  await page.getByTestId('sms-body').fill(longest)
  await expect(ready(page)).toBeVisible()
  await expect(reason).toBeHidden()

  // The question repeats the numbers of the audience.
  const [sms, email] = await numbers(audience.getByText('Onaylarsanız'))
  await approve(page).click()
  const question = page.getByRole('dialog', { name: 'Kampanya onaylansın mı?' })
  await expect(question).toContainText(`${sms!.toLocaleString('tr')} SMS ve ${email!.toLocaleString('tr')} e-posta`)
  const answer = page.waitForResponse((response) => response.url().endsWith('/approve'))
  await question.getByTestId('confirm-approve').click()

  // The approval selects the people again. With the seed data the first one leaves
  // this audience 41 minutes after the first start, so the numbers are the same.
  const { approval } = (await (await answer).json()) as { approval: { sms: number; email: number } }
  expect(approval, 'the approval reaches the people whom the page has shown').toEqual({ sms, email })

  await expect(page).toHaveURL(/\/tracking$/)
  await expect(page.getByTestId('status')).toHaveText('Tamamlandı', { timeout: 5 * 60_000 })

  for (const channel of ['sms', 'email'] as const) {
    const count = async (state: string) => (await numbers(page.getByTestId(`${channel}-${state}`)))[0]!
    const [sent, unknown] = [await count('sent'), await count('unknown')]
    expect(sent).toBeGreaterThan(0)
    expect(sent + (await count('failed')) + (await count('skipped')) + unknown, `settled: ${channel}`).toBe(approval[channel])

    // The provider sometimes accepts a message and drops the connection. If no
    // later attempt gets an answer either, we don't know, and the page says so.
    const accepted = await delivered(request, channel)
    expect(accepted, `the provider has accepted what the page says: ${channel}`).toBeGreaterThanOrEqual(sent)
    expect(accepted, `nobody gets a message twice: ${channel}`).toBeLessThanOrEqual(sent + unknown)
  }

  // Too late: the message of this person is with the provider.
  const recipients = page.getByRole('region', { name: 'Alıcılar' })
  await recipients.getByRole('combobox', { name: 'Durum' }).selectOption('Kabul edildi')
  await expect(page).toHaveURL(/state=sent/)
  await expect(recipients.getByRole('table')).toHaveAttribute('aria-busy', 'false')
  const person = recipients.getByTestId('recipient').first()
  await person.getByTestId('opt-out').click()
  await expect(person).toContainText('Sağlayıcı bu mesajı kabul etti, geri alınamaz.')
  await expect(person).toContainText('Kabul edildi')
  await expect(person.getByTestId('opt-out')).toContainText('Yeniden ekle (simülasyon)')
})

test('reload keeps the draft', async ({ page }) => {
  await generate(page)
  // Changed by hand, because the mock would write its own text again word for word.
  await page.getByTestId('sms-body').fill('Sepetindeki ürünlerde %30 indirim var. Son gün yarın!')
  await expect(page.getByText('Tüm değişiklikler kaydedildi.')).toBeVisible()
  await expect(ready(page)).toBeVisible()
  const before = await written(page)

  await page.reload()

  await expect(ready(page)).toBeVisible()
  expect(await written(page)).toEqual(before)
  await expect(approve(page)).toBeEnabled()
})
