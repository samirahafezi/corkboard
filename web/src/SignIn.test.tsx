import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from './api/client'
import App from './App'
import { tokenFromHash } from './auth'
import CompleteSignIn from './CompleteSignIn'

vi.mock('./api/client', () => ({
  api: { GET: vi.fn(), POST: vi.fn() },
}))

const get = vi.mocked(api.GET)
const post = vi.mocked(api.POST)

function jsonResponse(status: number) {
  return new Response(null, { status })
}

// mockMe makes GET /me answer with a user, or 401 when me is null. GET
// /health always answers ok.
function mockMe(me: { email: string; role: 'student' | 'staff' | 'admin' } | null) {
  get.mockImplementation(((path: string) => {
    if (path === '/health') {
      return Promise.resolve({ data: { status: 'ok' }, response: jsonResponse(200) })
    }
    return Promise.resolve(me ? { data: me, response: jsonResponse(200) } : { error: { message: 'Sign in to continue.' }, response: jsonResponse(401) })
  }) as never)
}

function renderWithQueryClient(ui: ReactNode) {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false } } })
  return render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  get.mockReset()
  post.mockReset()
  window.history.replaceState(null, '', '/')
})

describe('signing in', () => {
  it('shows the sign-in form when nobody is signed in', async () => {
    mockMe(null)

    renderWithQueryClient(<App />)

    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument()
    expect(screen.getByLabelText('Email address')).toBeInTheDocument()
  })

  it('sends a sign-in link and says to check email', async () => {
    mockMe(null)
    post.mockResolvedValue({ response: jsonResponse(202) } as never)
    renderWithQueryClient(<App />)

    fireEvent.change(await screen.findByLabelText('Email address'), { target: { value: ' sam@school.org ' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send sign-in link' }))

    expect(await screen.findByRole('heading', { name: 'Check your email' })).toBeInTheDocument()
    expect(screen.getByText(/If sam@school.org has a Corkboard account/)).toBeInTheDocument()
    expect(post).toHaveBeenCalledWith('/auth/magic-link', { body: { email: 'sam@school.org' } })
  })

  it("shows the API's message when the email is rejected", async () => {
    mockMe(null)
    post.mockResolvedValue({ error: { message: 'Enter a valid email address.' }, response: jsonResponse(400) } as never)
    renderWithQueryClient(<App />)

    fireEvent.change(await screen.findByLabelText('Email address'), { target: { value: 'sam@school' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send sign-in link' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Enter a valid email address.')
  })

  it('shows who is signed in, and signs out', async () => {
    mockMe({ email: 'sam@school.org', role: 'student' })
    post.mockResolvedValue({ response: jsonResponse(204) } as never)
    renderWithQueryClient(<App />)

    expect(await screen.findByText('sam@school.org')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Sign out' }))

    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument()
    expect(post).toHaveBeenCalledWith('/auth/sign-out')
  })
})

describe('the sign-in link page', () => {
  it('signs in only when the button is clicked', async () => {
    window.history.replaceState(null, '', '/sign-in#token=abc123')
    post.mockResolvedValue({ response: jsonResponse(204) } as never)
    const onDone = vi.fn()
    renderWithQueryClient(<CompleteSignIn onDone={onDone} />)

    const button = screen.getByRole('button', { name: 'Sign in to Corkboard' })
    expect(post).not.toHaveBeenCalled()

    fireEvent.click(button)

    await vi.waitFor(() => expect(onDone).toHaveBeenCalled())
    expect(post).toHaveBeenCalledWith('/auth/sign-in', { body: { token: 'abc123' } })
  })

  it('explains an invalid or expired link', async () => {
    window.history.replaceState(null, '', '/sign-in#token=used')
    post.mockResolvedValue({
      error: { message: 'This sign-in link is invalid or has expired. Request a new one.' },
      response: jsonResponse(400),
    } as never)
    renderWithQueryClient(<CompleteSignIn onDone={vi.fn()} />)

    fireEvent.click(screen.getByRole('button', { name: 'Sign in to Corkboard' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('invalid or has expired')
    expect(screen.getByRole('button', { name: 'Request a new link' })).toBeInTheDocument()
  })

  it('explains a link without a token', () => {
    window.history.replaceState(null, '', '/sign-in')

    renderWithQueryClient(<CompleteSignIn onDone={vi.fn()} />)

    expect(screen.getByRole('heading', { name: "This link isn't complete" })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Sign in to Corkboard' })).not.toBeInTheDocument()
  })

  it.each([
    ['#token=abc', 'abc'],
    ['token=abc', 'abc'],
    ['#other=1&token=abc', 'abc'],
    ['', null],
    ['#', null],
  ])('reads the token from %j', (hash, want) => {
    expect(tokenFromHash(hash)).toBe(want)
  })
})
