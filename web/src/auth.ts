import { useQuery } from '@tanstack/react-query'

import { api } from './api/client'
import type { components } from './api/schema.gen'

export type Me = components['schemas']['Me']

export const meQueryKey = ['me']

const fallbackError = 'Something went wrong. Please try again.'

// fetchMe returns the signed-in user, or null when nobody is signed in.
async function fetchMe(): Promise<Me | null> {
  const { data, response } = await api.GET('/me')
  if (response.status === 401) {
    return null
  }
  if (!data) {
    throw new Error(fallbackError)
  }
  return data
}

export function useMe() {
  return useQuery({ queryKey: meQueryKey, queryFn: fetchMe, retry: false })
}

// tokenFromHash reads the token from a link like /sign-in#token=abc. The
// token is after "#" so browsers never send it to a server.
export function tokenFromHash(hash: string): string | null {
  return new URLSearchParams(hash.replace(/^#/, '')).get('token')
}

// The functions below throw an Error whose message can be shown to the user.

export async function requestMagicLink(email: string): Promise<void> {
  const { error, response } = await api.POST('/auth/magic-link', { body: { email } })
  if (!response.ok) {
    throw new Error(error?.message ?? fallbackError)
  }
}

export async function signIn(token: string): Promise<void> {
  const { error, response } = await api.POST('/auth/sign-in', { body: { token } })
  if (!response.ok) {
    throw new Error(error?.message ?? fallbackError)
  }
}

export async function signOut(): Promise<void> {
  const { response } = await api.POST('/auth/sign-out')
  if (!response.ok) {
    throw new Error(fallbackError)
  }
}
