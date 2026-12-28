import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import TokenManager from './TokenManager.vue'

const token = {
  id: 't1',
  name: 'laptop',
  prefix: 'gpt_pat_AbCd',
  kind: 'personal' as const,
  scope: 'read' as const,
  created_at: '2026-12-28T10:00:00Z',
}

const base = { tokens: [], isLoading: false, error: null, secret: null }

describe('TokenManager', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
  })

  it('shows the empty and the loading state', () => {
    expect(
      mount(TokenManager, { props: base }).find('[data-test="empty"]').text()
    ).toBe('No access tokens')

    expect(
      mount(TokenManager, { props: { ...base, isLoading: true } })
        .find('[data-test="loading"]')
        .exists()
    ).toBe(true)
  })

  it('shows an error', () => {
    const wrapper = mount(TokenManager, { props: { ...base, error: 'broken' } })

    expect(wrapper.find('[role="alert"]').text()).toBe('broken')
  })

  it('lists the tokens by prefix and never by secret', () => {
    const wrapper = mount(TokenManager, { props: { ...base, tokens: [token] } })
    const row = wrapper.find('[data-test="row"]')

    expect(row.text()).toContain('laptop')
    expect(row.text()).toContain('gpt_pat_AbCd')
    expect(row.text()).toContain('Read only')
    expect(row.text()).toContain('Never')
  })

  it('creates a token from the dialog', async () => {
    const wrapper = mount(TokenManager, {
      props: base,
      attachTo: document.body,
    })

    await wrapper.find('[data-test="new"]').trigger('click')

    const name = document.body.querySelector(
      '[data-test="name"]'
    ) as HTMLInputElement
    name.value = 'ci'
    name.dispatchEvent(new Event('input'))

    const scope = document.body.querySelector(
      '[data-test="scope"]'
    ) as HTMLSelectElement
    scope.value = 'read'
    scope.dispatchEvent(new Event('change'))

    const form = document.body.querySelector('form') as HTMLFormElement
    await wrapper.vm.$nextTick()
    form.dispatchEvent(new Event('submit', { cancelable: true }))
    await wrapper.vm.$nextTick()

    expect(wrapper.emitted('create')?.[0]).toEqual([
      { name: 'ci', scope: 'read' },
    ])

    wrapper.unmount()
  })

  it('shows the secret once and copies it', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    })

    const wrapper = mount(TokenManager, {
      props: { ...base, secret: 'gpt_pat_secret' },
      attachTo: document.body,
    })
    await wrapper.vm.$nextTick()

    expect(
      document.body.querySelector('[data-test="secret"]')?.textContent
    ).toContain('gpt_pat_secret')

    ;(document.body.querySelector('[data-test="copy"]') as HTMLElement).click()
    await vi.waitFor(() =>
      expect(writeText).toHaveBeenCalledWith('gpt_pat_secret')
    )
    await vi.waitFor(() =>
      expect(document.body.querySelector('[data-test="copied"]')).not.toBeNull()
    )

    ;(document.body.querySelector('[data-test="done"]') as HTMLElement).click()

    expect(wrapper.emitted('dismiss')).toHaveLength(1)

    wrapper.unmount()
  })

  it('tells when copying fails', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
      configurable: true,
    })

    const wrapper = mount(TokenManager, {
      props: { ...base, secret: 'gpt_pat_secret' },
      attachTo: document.body,
    })
    await wrapper.vm.$nextTick()
    ;(document.body.querySelector('[data-test="copy"]') as HTMLElement).click()

    await vi.waitFor(() =>
      expect(
        document.body.querySelector('[data-test="copy-failed"]')
      ).not.toBeNull()
    )

    wrapper.unmount()
  })

  it('asks before it revokes', async () => {
    const wrapper = mount(TokenManager, {
      props: { ...base, tokens: [token] },
      attachTo: document.body,
    })

    await wrapper.find('[data-test="revoke"]').trigger('click')

    expect(wrapper.emitted('revoke')).toBeUndefined()
    ;(
      document.body.querySelector('[data-test="confirm"]') as HTMLElement
    ).click()

    expect(wrapper.emitted('revoke')?.[0]).toEqual(['t1'])

    wrapper.unmount()
  })
})
