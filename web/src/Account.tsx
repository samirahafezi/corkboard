import { useMutation, useQueryClient } from '@tanstack/react-query'

import { meQueryKey, signOut, type Me } from './auth'

interface Props {
  me: Me
}

// Account shows who is signed in, with a way to sign out.
function Account({ me }: Props) {
  const queryClient = useQueryClient()
  const signOutMutation = useMutation({
    mutationFn: signOut,
    onSuccess: () => queryClient.setQueryData(meQueryKey, null),
  })

  return (
    <section aria-label="Your account">
      <p>
        Signed in as <strong>{me.email}</strong> ({me.role})
      </p>
      <button type="button" onClick={() => signOutMutation.mutate()} disabled={signOutMutation.isPending}>
        Sign out
      </button>
      {signOutMutation.isError && <p role="alert">{signOutMutation.error.message}</p>}
    </section>
  )
}

export default Account
