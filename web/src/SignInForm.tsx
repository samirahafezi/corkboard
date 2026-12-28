import { useMutation } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'

import { requestMagicLink } from './auth'

function SignInForm() {
  const [email, setEmail] = useState('')
  const request = useMutation({ mutationFn: requestMagicLink })

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    request.mutate(email.trim())
  }

  if (request.isSuccess) {
    return (
      <section aria-labelledby="check-email-heading">
        <h2 id="check-email-heading">Check your email</h2>
        <p role="status">
          If {request.variables} has a Corkboard account, we've sent it a sign-in link. The link works once, for 15
          minutes.
        </p>
        <button type="button" onClick={() => request.reset()}>
          Use a different email
        </button>
      </section>
    )
  }

  return (
    <section aria-labelledby="sign-in-heading">
      <h2 id="sign-in-heading">Sign in</h2>
      <p>Enter your school email address and we'll send you a link to sign in.</p>
      <form onSubmit={handleSubmit}>
        <label htmlFor="email">Email address</label>
        <input
          id="email"
          type="email"
          autoComplete="email"
          required
          maxLength={254}
          value={email}
          onChange={(event) => setEmail(event.target.value)}
        />
        <button type="submit" disabled={request.isPending}>
          {request.isPending ? 'Sending…' : 'Send sign-in link'}
        </button>
      </form>
      {request.isError && <p role="alert">{request.error.message}</p>}
    </section>
  )
}

export default SignInForm
