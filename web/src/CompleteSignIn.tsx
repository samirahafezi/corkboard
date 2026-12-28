import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'

import { meQueryKey, signIn, tokenFromHash } from './auth'

interface Props {
  // onDone leaves the sign-in page, once signed in or to start again.
  onDone: () => void
}

// CompleteSignIn is the page a sign-in link opens. Signing in waits for a
// click, because email scanners open links and some run their JavaScript,
// which would otherwise use up the token before the user does.
function CompleteSignIn({ onDone }: Props) {
  const queryClient = useQueryClient()
  // Read the token once, when the page first renders.
  const [token] = useState(() => tokenFromHash(window.location.hash))

  const complete = useMutation({
    mutationFn: signIn,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: meQueryKey })
      onDone()
    },
  })

  if (!token) {
    return (
      <section aria-labelledby="complete-heading">
        <h2 id="complete-heading">This link isn't complete</h2>
        <p>Open the link from your email again, or request a new one.</p>
        <button type="button" onClick={onDone}>
          Request a new link
        </button>
      </section>
    )
  }

  return (
    <section aria-labelledby="complete-heading">
      <h2 id="complete-heading">Finish signing in</h2>
      <button type="button" onClick={() => complete.mutate(token)} disabled={complete.isPending}>
        {complete.isPending ? 'Signing in…' : 'Sign in to Corkboard'}
      </button>
      {complete.isError && (
        <>
          <p role="alert">{complete.error.message}</p>
          <button type="button" onClick={onDone}>
            Request a new link
          </button>
        </>
      )}
    </section>
  )
}

export default CompleteSignIn
